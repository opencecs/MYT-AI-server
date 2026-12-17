package v2hostsvc

import (
	"context"
	"fmt"

	"log"

	"github.com/moyunteng/myt/internal/config"
	"github.com/moyunteng/myt/internal/device/discover"
	"github.com/moyunteng/myt/internal/util"
	"github.com/moyunteng/myt/internal/v2host"
	discoversvc "github.com/moyunteng/myt/services/discover"
)

// ProbeV2Hosts 批量探测主机（添加设备第一步：输入 IP → 展示探测结果）。
// 入参为逗号/空格/换行分隔的 IP 列表，与本地手动添加的 parseIPList 同口径。
// 探测走准入语义（2375 可达即通过，81 降级为超级 SDK 就绪度状态探测，
// 见 v2host.AdmissionProbe）。
func (s *V2ServiceWrapper) ProbeV2Hosts(ips string) []v2host.ProbeResult {
	ipList := discoversvc.ParseIPList(ips)
	if len(ipList) == 0 {
		return nil
	}
	return s.client.AdmissionProbeBatch(context.Background(), ipList)
}

// V2AddHostsResult 添加主机结果：
//   - added/exists=UDP 应答 + 2375 准入通过并已入列（含 81 未就绪的，前端按 SuperSdkReady 标注）
//   - failed=UDP 7678 无回复或 2375 不可达（拒绝添加）
type V2AddHostsResult struct {
	Added  []v2host.ProbeResult `json:"added"`
	Exists []v2host.ProbeResult `json:"exists"`
	Failed []v2host.ProbeResult `json:"failed"`
}

// AddV2Hosts 探测并添加主机进 v2 设备列表。仅 v2 模式生效。
// UDP 7678 单播（lgcloud 魔术字节）是设备身份的唯一来源：无回复 → 直接添加失败
// （不查 81、不查 Docker——完全对齐壳子，设备序列号身份不做任何 HTTP 兜底）。
// UDP 应答后再经 2375 /info 验证 Docker daemon 可达性；81 缺失不拒绝：正常入列
// 并标记 SuperSdkReady=false，用户在设备详情点「安装超级 SDK」补装（InstallSuperSdk）。
// DeviceID 用 UDP 协议的设备序列号——与扫描路径（ScanV2Hosts）一致，同一台主机
// 两条路径添加不会产生重复条目。
// 添加成功的主机异步拉取容器列表，前端经 androidlist:updated 自动刷新。
func (s *V2ServiceWrapper) AddV2Hosts(ips string) V2AddHostsResult {
	result := V2AddHostsResult{}
	if s.configManager.GetDeployMode() != "v2" {
		log.Printf("[v2] AddV2Hosts 非 v2 模式调用，忽略")
		return result
	}
	ipList := discoversvc.ParseIPList(ips)
	if len(ipList) == 0 {
		return result
	}

	// UDP 单播批量探测：拿设备序列号（一次会话收全部回复，~1s；不过滤后缀——
	// v3 设备开启 2375 后同样可被 V2 模式管理，序列号对所有代数设备通用）。
	// 无回复的 IP 直接进 failed，不做 81 /systeminfo 或 Docker 兜底。
	udpByIP := make(map[string]discover.Device, len(ipList))
	// P2-5 错误归因：探测器内部失败（UDP 监听创建失败等）与「设备无响应」区分——
	// 前者报 discover 内部错误（含原始 err），后者才报「设备无响应（UDP 7678）」。
	found, _, discoverErr := s.discoverer.DiscoverManuallyErr(context.Background(), ipList)
	if discoverErr != nil {
		log.Printf("[v2] 添加主机: 探测器内部失败: %v", discoverErr)
		for _, ip := range ipList {
			result.Failed = append(result.Failed, v2host.ProbeResult{
				IP:  ip,
				OK:  false,
				Err: fmt.Sprintf("探测失败（%v）", discoverErr),
			})
		}
		return result
	}
	for _, dev := range found {
		if _, dup := udpByIP[dev.IP]; !dup {
			udpByIP[dev.IP] = dev
		}
	}

	// UDP 无回复的 IP：不查 81、不查 Docker，直接失败
	for _, ip := range ipList {
		if _, ok := udpByIP[ip]; !ok {
			result.Failed = append(result.Failed, v2host.ProbeResult{
				IP:  ip,
				OK:  false,
				Err: "设备无响应（UDP 7678）",
			})
			log.Printf("[v2] 添加主机失败: ip=%s UDP 7678 无响应", ip)
		}
	}

	// UDP 应答的主机：准入探测（2375 /info + 81 就绪度），2375 不可达才进 failed
	udpIPs := make([]string, 0, len(udpByIP))
	for ip := range udpByIP {
		udpIPs = append(udpIPs, ip)
	}
	for _, probe := range s.client.AdmissionProbeBatch(context.Background(), udpIPs) {
		if !probe.OK {
			result.Failed = append(result.Failed, probe)
			continue
		}
		ip := probe.IP
		// DeviceID/名称/型号：UDP 回复（与扫描路径同一标识，序列号唯一身份）
		// DeviceType 存 UDP 的真实型号（a1/q1/p1_v3...）——创建表单按它过滤适配镜像
		// （壳子同款 ttype==dType 分类），不能硬编码 "v2host"
		udpDev := udpByIP[ip]
		deviceID := udpDev.DeviceID
		deviceName := udpDev.DeviceName
		deviceType := udpDev.DeviceType
		probe.HostID = deviceID
		probe.HostName = deviceName
		cacheItem := config.DeviceCache{
			DeviceID:      deviceID,
			IP:            ip,
			DeviceType:    deviceType,
			DeviceName:    deviceName,
			// 代际与扫描路径（v2_service_scan.go）同口径：从 UDP 回复的名称解析
			// （lgcloud_序列号_q1_v3 → v3）。解析失败/裸名得 v0，降级留空走原行为
			// （等心跳补），不落无效值。
			Version:       versionFromName(deviceName),
			HostType:      udpDev.HostType, // lgcloud/lgcloudpro，镜像分类与配额校验用
			State:         0, // 探测通过即在线
			Order:         0,
			SuperSdkReady: probe.SuperSdkReady,
		}
		isNew := s.configManager.UpsertDeviceCheck(cacheItem)
		if isNew {
			result.Added = append(result.Added, probe)
			log.Printf("[v2] 添加主机: id=%s ip=%s name=%s sdkReady=%v", shortID(deviceID), probe.IP, deviceName, probe.SuperSdkReady)
		} else {
			// 已在列表：同步刷新就绪状态（设备可能被用户手动补装了超级 SDK）
			result.Exists = append(result.Exists, probe)
			s.configManager.UpdateDeviceSuperSdkReady(deviceID, probe.SuperSdkReady)
		}
		// 手动添加成功即从待添加列表移除（Added/Exists 都清，与 local 模式
		// discover_service_manual.go 的做法对齐），否则残留条目继续出现在弹窗
		s.configManager.RemovePendingDevice(deviceID)
	}
	s.configManager.SortDeviceListByIP()
	s.emitDeviceList()
	if s.app != nil && s.app.Event != nil {
		s.app.Event.Emit("pendinglist:updated", s.configManager.GetPendingDevices())
	}

	// 新主机异步拉容器列表（androidlist:updated 事件驱动前端刷新）
	for _, probe := range result.Added {
		probe := probe
		util.GoSafe(func() {
			if _, err := s.RefreshV2ContainersByIP(probe.IP); err != nil {
				log.Printf("[v2] 新主机容器拉取失败: ip=%s err=%v", probe.IP, err)
			}
		})
	}
	// SDK 自动部署：8000 有服务不管，无则部署 myt-sdk-go-v2（Added+Exists 都检测——
	// 用户「添加进来的时候」含已在列表的主机；幂等，CheckV2SdkAlive 直接跳过）
	for _, probe := range result.Added {
		probe := probe
		util.GoSafe(func() { s.maybeDeployV2Sdk(probe.IP) })
	}
	for _, probe := range result.Exists {
		probe := probe
		util.GoSafe(func() { s.maybeDeployV2Sdk(probe.IP) })
	}
	return result
}
