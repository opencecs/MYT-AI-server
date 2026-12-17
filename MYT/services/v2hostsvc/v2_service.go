// Package v2hostsvc V2 主机（裸 Docker）服务层：主机扫描/待添加/容器管理
// 与超级 SDK 部署，走 2375 Docker API。
package v2hostsvc

import (
	"context"
	"errors"
	"github.com/moyunteng/myt/services/containerdomain"
	"log"
	"strings"
	"sync"
	"time"

	"github.com/moyunteng/myt/internal/config"
	"github.com/moyunteng/myt/internal/device/discover"
	"github.com/moyunteng/myt/internal/device/protocol"
	"github.com/moyunteng/myt/internal/taskqueue"
	"github.com/moyunteng/myt/internal/util"
	"github.com/moyunteng/myt/internal/v2host"
	"github.com/wailsapp/wails/v3/pkg/application"
)

// errV2DeviceNotFound 主机不在 v2 设备列表中（或 IP 为空）
var errV2DeviceNotFound = errors.New("V2 主机不存在或 IP 为空")

// errV2ScanBusy 扫描防重入错误：ScanV2Hosts / 后台扫描 / 定向状态刷新共用
// scanGuard 互斥锁，用户扫描撞上另一轮用户扫描时明确报错（此前静默返回空结果，
// 前端把"忙"当成"没有设备"）。撞上后台批次时不会走到这里——用户优先，取消
// 对方后接管（见 v2_service_guard.go / v2_service_scan.go）。
var errV2ScanBusy = errors.New("正在扫描或刷新设备状态，请稍后再试")

// V2ServiceWrapper V2 模式服务：设备数据源对接云机主机（宿主机）的 Docker Engine API（2375）。
// 发现复用本地 UDP 7678 广播（V2 主机 = MYT 设备，回复 _v2 后缀），容器数据走 Docker API。
type V2ServiceWrapper struct {
	discoverer    *discover.Discoverer
	client        *v2host.Client
	configManager *config.Manager
	containers    containerdomain.ContainerMutationStore
	app           *application.App
	// scan 扫描/状态刷新互斥守卫（v2_service_guard.go）：用户扫描优先，
	// 后台批次（模式切换扫描/定向刷新）被抢占时静默让位
	scan scanGuard

	// 心跳循环（v2_service_heartbeat.go）：常驻 UDP 单播测活，对齐壳子
	hbMu      sync.Mutex
	hbStarted bool
	hbStopCh  chan struct{}

	// 主动就绪探测循环（v2_service_probe_bg.go，P2-2）：低频探测 SuperSdkReady=false
	probeMu      sync.Mutex
	probeStarted bool
	probeStopCh  chan struct{}

	// tokenGetter 当前登录账号 token 来源（setup 注入 paymentSvc.GetToken，
	// 注入模式——云端插件元数据需要登录态）
	tokenGetter func() (string, error)

	// hbFailCount 心跳离线迟滞计数：IP → 连续探测失败轮数。只在心跳循环
	// 单 goroutine（heartbeatLoop → heartbeatTick）内读写，HeartbeatBatch
	// 只返回结果 map 不触碰本 map，无需加锁。设备从列表消失后条目残留无副作用
	// （下一 tick 顺带清理，见 heartbeatTick）。
	hbFailCount map[string]int

	// androidsRefresher 主机上线后触发容器列表重查（setup 注入 androidListSvc.
	// QueryDeviceByIdent）。v2 设备状态由本服务直接写（定向状态刷新/心跳，
	// 绕过 device_state_reporter），而 reporter 的「离线首报清容器缓存」对所有
	// 模式生效——启动时磁盘恢复的容器缓存被清掉后，若无此回调，在线后没人重查
	// （reporter 的 queryOnce 是 8000 通道，v2 无），表现为截图全无 + 容器显示
	// 「开机中」，要手动刷新才恢复。
	androidsRefresher func(ident string)

	// screenshotInvalidator 主机离线后清该主机截图缓存（setup 注入
	// screenshotSvc.InvalidateDevice，含 screenshot:invalidated 前端推送）。
	// v2 状态由本服务直接写，reporter 的「离线清截图」分支对 v2 永不触发——
	// 不注入的话离线主机旧图会以版本静止的僵尸状态挂在卡片上（在线过滤只是
	// 不再抓新图，不清旧图）。
	screenshotInvalidator func(ip string)
	// terminalCloser 主机离线时的终端会话清理（SetTerminalCloser 注入，
	// P2-7：离线主机的 v2t 终端会话立即关闭而非等超时）
	terminalCloser func(hostIP string)

	// SDK 自动部署（v2_service_sdk.go）：添加设备后检测 8000，无则部署 myt-sdk-go-v2
	sdkDeployMu       sync.Mutex
	sdkDeployInFlight map[string]bool

	// sdkAuto 自动安装状态机（v2_service_sdk.go）：per-IP 记录失败探测计数/
	// 尝试轮数/放弃标记，统一自动安装触发决策（版本查询失败/心跳翻转/启动
	// 对账/添加主机四个触发点汇聚到 shouldAttempt 决策，内存态不持久化——
	// 重启客户端后重新探测，语义自洽）
	sdkAutoMu sync.Mutex
	sdkAuto   map[string]*v2SdkAutoState

	// installMu 兼容旧单测注入的全局锁；生产优先走按设备互斥回调（tryLockInstall/unlockInstall），
	// 避免多台设备并发安装或自动部署互相阻断。
	installMu      *sync.Mutex
	tryLockInstall func(ident string) bool
	unlockInstall  func(ident string)

	// taskSvc 任务队列服务（setup 注入）：超级 SDK 安装提交 superSdkInstall
	// 任务（v2_service_supersdk.go），执行/进度/持久化全由任务队列接管
	taskSvc *taskqueue.Service

	// sdkProbe 低频 81 就绪探测记账（v2_service_supersdk.go probeSuperSdkReadyAsync）：
	// IP → 冷却时间/在途标记。锁保护（容器刷新多触发点并发进入）。
	sdkProbeMu sync.Mutex
	sdkProbe   map[string]*sdkProbeState
}

// sdkProbeState 单主机的 81 就绪探测记账（见 probeSuperSdkReadyAsync）
type sdkProbeState struct {
	lastAt   time.Time // 上次触发时间（含失败——冷却窗口统一从触发起算）
	inFlight bool      // 在途标记（同主机只保留一轮在途探测）
}

// NewV2ServiceWrapper 创建 V2 主机服务。
func NewV2ServiceWrapper(cm *config.Manager, d *discover.Discoverer) *V2ServiceWrapper {
	return &V2ServiceWrapper{
		discoverer:        d,
		client:            v2host.NewClient(),
		configManager:     cm,
		sdkDeployInFlight: make(map[string]bool),
		sdkAuto:           make(map[string]*v2SdkAutoState),
		hbFailCount:       make(map[string]int),
		sdkProbe:          make(map[string]*sdkProbeState),
	}
}

// SetApp 注入 Wails 应用实例。
func (s *V2ServiceWrapper) SetApp(app *application.App) { s.app = app }

// SetInstallMutex 注入 SDK 安装链路的互斥锁（兼容旧单测；生产推荐 SetDeviceInstallLocker）。
func (s *V2ServiceWrapper) SetInstallMutex(mu *sync.Mutex) { s.installMu = mu }

// SetDeviceInstallLocker 注入按设备粒度的安装互斥回调（setup 注入 sdkApiSvc.TryLockDeviceInstall / UnlockDeviceInstall）。
func (s *V2ServiceWrapper) SetDeviceInstallLocker(tryLock func(ident string) bool, unlock func(ident string)) {
	s.tryLockInstall = tryLock
	s.unlockInstall = unlock
}

// DockerOps 暴露 v2host.Client 供 sdkapi.Client 的 v2 派发层直连 2375
// （setup 注入 sdkApiSvc.SetV2OpsProvider；容器操作实现见 v2host/dockerops*.go）。
func (s *V2ServiceWrapper) DockerOps(hostIP string) *v2host.Client { return s.client }

// OnPendingAdded 待添加主机移入正式列表后的 v2 联动（发现服务注入回调）：
// 逐台拉取容器列表（androidlist:updated 驱动前端）+ 探测刷新在线状态。
func (s *V2ServiceWrapper) OnPendingAdded(deviceIDs []string) {
	for _, id := range deviceIDs {
		deviceID := id
		util.GoSafe(func() {
			if _, err := s.RefreshV2Containers(deviceID); err != nil {
				log.Printf("[v2] 新添加主机容器拉取失败: id=%s err=%v", shortID(deviceID), err)
			}
		})
	}
	// 只对本轮新增主机做定向状态刷新（原全量刷新串行持扫描锁 N×20s，会挡住
	// 用户的扫描/手动刷新；并发核心见 v2_service_refresh.go）
	util.GoSafe(func() {
		ips := make([]string, 0, len(deviceIDs))
		for _, id := range deviceIDs {
			if dev := s.configManager.GetDevice(id); dev != nil && dev.IP != "" {
				ips = append(ips, dev.IP)
			}
		}
		s.RefreshHostStatesByIPs(ips)
	})
	// SDK 自动部署（与 AddV2Hosts 同款，v2_service_add.go）：扫描→待添加→确认
	// 入列的设备此前不触发部署，导致 8000 上永远没有 myt-sdk-go-v2。逐台按 ID
	// 取 IP 异步检测；maybeDeployV2Sdk 内部有模式门卫 + 8000 存活检查，幂等
	for _, id := range deviceIDs {
		deviceID := id
		util.GoSafe(func() {
			if dev := s.configManager.GetDevice(deviceID); dev != nil && dev.IP != "" {
				s.maybeDeployV2Sdk(dev.IP)
			}
		})
	}
}

// RefreshV2Containers 拉取指定主机的容器列表 → 合并进 androidlist → 推送事件。
// 返回容器数。主机不在线/查询失败返回 error（前端提示，保留旧缓存）。
func (s *V2ServiceWrapper) RefreshV2Containers(deviceID string) (int, error) {
	dev := s.configManager.GetDevice(deviceID)
	if dev == nil || dev.IP == "" {
		return 0, errV2DeviceNotFound
	}
	return s.refreshContainersFor(dev.DeviceID, dev.IP)
}

// RefreshV2ContainersByIP 按 IP 拉容器列表（添加主机时设备 ID 可能刚入列，
// 直接以 IP 为锚，容器归属的 DeviceID 按列表中该 IP 的设备解析）。
func (s *V2ServiceWrapper) RefreshV2ContainersByIP(ip string) (int, error) {
	deviceID := s.deviceIDByIP(ip)
	if deviceID == "" {
		return 0, errV2DeviceNotFound
	}
	return s.refreshContainersFor(deviceID, ip)
}

// refreshContainersFor 拉取并合并容器列表（DeviceID + IP 已确定）。
// 走 2375 Docker API 直查（全量拉回后 IsCloudPhone 过滤）。
// 2375 查询成功不能证明超级 SDK 就绪（不再发 81 请求），就绪状态由
// 低频 81 探测（probeSuperSdkReadyAsync）异步维护——添加路径误标未就绪后，
// 待装机在后台探测成功时翻转。
func (s *V2ServiceWrapper) refreshContainersFor(deviceID, ip string) (int, error) {
	androids, err := s.listV2Androids(deviceID, ip)
	if err != nil {
		return 0, err
	}
	if deviceID != "" {
		s.containerStore().ReplaceAndroidListForDevice(deviceID, androids)
	}
	s.emitAndroidList()
	log.Printf("[v2] 容器列表刷新: host=%s ip=%s count=%d", shortID(deviceID), ip, len(androids))
	if deviceID != "" {
		s.probeSuperSdkReadyAsync(deviceID, ip)
	}
	return len(androids), nil
}

// listV2Androids 2375 Docker API 直查容器列表 → AndroidInfo。
// 端口取 Docker Ports 的全量 NAT 明细（PublicPort=宿主侧端口），比 81 dc 的
// 公式推断准（NAT 环境下公式必错）；ID 为 64 位 hex 容器 ID，与 81 通道透传的
// ID 同源（164/151 主机实测逐字段一致），历史缓存不失联。
// 宿主端口在多网卡绑定非 0.0.0.0 时取第一条 HostIP，无绑定记录时 HostIP 留空。
func (s *V2ServiceWrapper) listV2Androids(deviceID, ip string) ([]config.AndroidInfo, error) {
	containers, err := s.client.ListCloudPhones(context.Background(), ip)
	if err != nil {
		return nil, err
	}
	androids := make([]config.AndroidInfo, 0, len(containers))
	for _, ctr := range containers {
		a := v2host.ToAndroidInfo(ctr, deviceID, ip)
		if a.IndexNum <= 0 {
			continue // 无坑位号的云机命名残留（无法映射坑位表，81 通道同样丢弃）
		}
		androids = append(androids, a)
	}
	return androids, nil
}

// deviceIDByIP 在 v2 设备列表中按 IP 找设备 ID
func (s *V2ServiceWrapper) deviceIDByIP(ip string) string {
	for _, d := range s.configManager.GetDeviceList() {
		if d.IP == ip {
			return d.DeviceID
		}
	}
	return ""
}

// SetAndroidsRefresher 注入主机上线后的容器列表刷新回调（setup 装配，见字段注释）。
func (s *V2ServiceWrapper) SetAndroidsRefresher(fn func(ident string)) {
	s.androidsRefresher = fn
}

// SetScreenshotInvalidator 注入主机离线后的截图缓存失效回调（setup 装配，
// screenshotSvc.InvalidateDevice：清缓存并推 screenshot:invalidated 让前端同步回加载态）。
func (s *V2ServiceWrapper) SetScreenshotInvalidator(fn func(ip string)) {
	s.screenshotInvalidator = fn
}

// SetTerminalCloser 注入主机离线时的终端会话清理回调（setup 装配，
// terminalhub.TermHub.CloseADBByHost——main 包已 import 两边，依赖方向成立）。
// nil = 不清理（单测/非 v2 装配），行为与注入前一致。
func (s *V2ServiceWrapper) SetTerminalCloser(fn func(hostIP string)) {
	s.terminalCloser = fn
}

// onHostOffline 主机离线落库后的统一清理钩子：v2 状态由本服务直写，
// reporter 的离线清理分支不会触发，这里同步清三域容器并通知，再异步清截图。
// v2 截图 key 与设备缓存 key 同为真实 IP，无 public 模式的 device_id 前缀换算。
func (s *V2ServiceWrapper) onHostOffline(ip string) {
	if ip == "" {
		return
	}
	deviceID := ip
	if dev := s.configManager.GetDeviceByIP(ip); dev != nil && dev.DeviceID != "" {
		deviceID = dev.DeviceID
	}
	if s.containerStore().RemoveAndroidsByDevice(deviceID) > 0 {
		s.emitAndroidList()
	}
	if s.screenshotInvalidator != nil {
		invalidator := s.screenshotInvalidator
		util.GoSafe(func() { invalidator(ip) })
	}
	if s.terminalCloser != nil {
		closer := s.terminalCloser
		util.GoSafe(func() { closer(ip) }) // 终端挂在离线主机上只会等超时，主动关闭（P2-7）
	}
}

// RefreshHostStatesByIPs（在线状态定向刷新）移至 v2_service_refresh.go：
// 8-worker 并发探测，接入 scanGuard（用户扫描优先，后台批次静默让位）。
// 原全量 RefreshHostStates 已删除（零调用方，被 OnPendingAdded 的定向刷新取代）。

// ListAndroidsForDevice 供 androidlist.Service 注入的 v2 查询回调：
// 查容器列表并转为 AndroidInfo（不含事件推送，由 androidlist 统一通知）。
// 走 2375 Docker API 直查（全量拉回后 IsCloudPhone 过滤，端口为全量 NAT 明细）。
// ip 参数兼容序列号（androidlist 内部标识可能为序列号——resolveDevice 兜底解析）。
func (s *V2ServiceWrapper) ListAndroidsForDevice(deviceID, ip string) ([]config.AndroidInfo, error) {
	if dev := s.configManager.GetDeviceByIP(ip); dev == nil {
		// ip 不是已知主机的 IP——可能传的是序列号，解析为真实 IP
		if dev := s.configManager.GetDevice(deviceID); dev != nil && dev.IP != "" {
			ip = dev.IP
		} else if dev := s.configManager.GetDevice(ip); dev != nil && dev.IP != "" {
			ip = dev.IP
		}
	}
	androids, err := s.listV2Androids(deviceID, ip)
	if err != nil {
		return nil, err
	}
	// 伴随动作：顺带拉主机系统信息刷新设备行磁盘/内存条（失败静默）
	s.attachSystemInfo(ip)
	return androids, nil
}

// --- 内部工具 ---

func (s *V2ServiceWrapper) emitDeviceList() {
	if s.app != nil && s.app.Event != nil {
		s.app.Event.Emit("devicelist:updated", s.configManager.GetDeviceList())
	}
}

func (s *V2ServiceWrapper) emitAndroidList() {
	s.notifyContainers()
}

// splitIDs 解析逗号分隔的 ID 列表（去空白去重）
func splitIDs(input string) []string {
	seen := make(map[string]bool)
	var result []string
	for _, part := range strings.Split(input, ",") {
		id := strings.TrimSpace(part)
		if id != "" && !seen[id] {
			seen[id] = true
			result = append(result, id)
		}
	}
	return result
}

// shortID 日志用短 ID
func shortID(id string) string {
	if len(id) > 12 {
		return id[:12]
	}
	return id
}

// versionFromName 从 UDP 回复的设备名称解析代际（lgcloud_序列号_q1_v3 → v3）。
// 裸名/无法归类（v0）返回空串，cacheItem 留空走原行为（等心跳补齐），不落无效值。
func versionFromName(name string) string {
	if gen := protocol.ParseVersion(name); gen != "v0" {
		return gen
	}
	return ""
}

// containerStore/notifyContainers：容器域访问兜底（生产注入 *ContainerDomains，
// 测试未装配时回退 shared config.Manager）。
func (s *V2ServiceWrapper) containerStore() containerdomain.ContainerMutationStore {
	if s.containers != nil {
		return s.containers
	}
	return s.configManager
}
func (s *V2ServiceWrapper) notifyContainers() {
	if domains, ok := s.containers.(*containerdomain.ContainerDomains); ok {
		domains.NotifyUpdated()
		return
	}
	if s.app != nil && s.app.Event != nil {
		s.app.Event.Emit("androidlist:updated", s.configManager.GetAndroidList())
	}
}

// setup 装配注入（containers 字段 unexported）。
func (s *V2ServiceWrapper) SetContainers(cs containerdomain.ContainerMutationStore) {
	s.containers = cs
}
