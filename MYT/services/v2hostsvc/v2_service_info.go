package v2hostsvc

import (
	"context"
	"fmt"
	"time"

	"github.com/moyunteng/myt/internal/config"
	"github.com/moyunteng/myt/internal/sdkapi"
	"github.com/moyunteng/myt/internal/v2host"
)

// --- V2 主机设备信息（myt_sdk 容器 :81/systeminfo）---
// 两个消费点：
//  1. DeviceInfoModal（设备信息弹窗）：SdkApiServiceWrapper.GetDeviceInfo 的 v2 分支
//     转发到 DeviceInfoByIP，返回与本地 /info/device 同构的 sdkapi.DeviceInfo
//  2. 设备行磁盘/内存条：容器列表查询时顺带拉取，写入 DeviceCache 后推
//     devicestats:updated（指标心跳频道，语义吻合、订阅者只有磁盘/内存条 UI）

// firmwareVersionForHost 固件版本降级链（保证固件页代际徽标/跨模式判定可用）：
//  1. 81 主通道 GetHostFirmwareVersion：真实固件串，自带 -vN 尾缀，原样使用；
//  2. 8000 /info 降级 FirmwareVersionViaSDK（myt_sdk 容器被清后 81 全部不可达，
//     实例 192.0.2.202）：新 SDK 已带 firmwareVersion 字段但无 -vN 尾缀，
//     用 dev.Version 的 UDP 代际标记（"v2"）补齐——dev.Version 可能已被 81
//     查询覆盖成真实固件串，所以覆盖前先取标记；标记不可用（为空/非 vN 短
//     标记/已是别的固件串）则不编造尾缀，返回空串走现状；
//  3. 都失败：空串，保持 dev.Version 代际标记现状（前端归一为未知）。
func (s *V2ServiceWrapper) firmwareVersionForHost(dev *config.DeviceCache) string {
	if v := s.client.GetHostFirmwareVersion(dev.IP); v != "" {
		return v
	}
	if v := s.client.FirmwareVersionViaSDK(dev.IP); v != "" {
		return v2host.WithGenSuffix(v, v2host.HostGenMarker(dev.Version))
	}
	return ""
}

// DeviceInfoByIP 组装 V2 主机的设备信息（弹窗展示用，字段口径对齐本地 /info/device）。
// 参数兼容序列号或 IP（前端 v2 的 getDeviceId 传序列号，旧数据传 IP——resolveDevice 兜底）。
func (s *V2ServiceWrapper) DeviceInfoByIP(ident string) (*sdkapi.DeviceInfo, error) {
	dev, err := s.resolveDevice(ident)
	if err != nil {
		return nil, err
	}
	ip := dev.IP
	// P2-6：15s 超时（与 sdkHC 口径一致），81 死主机不再无限挂起。
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	sys, err := s.client.SystemInfo(ctx, ip)
	if err != nil {
		// 81 不可达（myt_sdk 容器被清等）：SystemInfo 是 81 的接口，但固件版本
		// 有 8000 降级通道，直接整体报错会让固件页/弹窗在 8000 可用的主机上
		// 仍然显示「未知」。返回半量数据（磁盘/内存为 0 且不写 DeviceCache），
		// 版本照常走降级链。
		deviceID := dev.DeviceID
		return &sdkapi.DeviceInfo{
			DeviceID: deviceID,
			IP:       ip,
			Model:    dev.DeviceType,
			Version:  s.firmwareVersionForHost(dev),
			HwAddr:   v2host.LookupMAC(ip),
			MMCModel: "disk",
		}, nil
	}

	// 固件版本：dev.Version 是 UDP 回复的代际标记（"v2"，v2 主机协议无固件版本
	// 概念——81/2375 各数据源核实过，仅 /get_host_ver/{ip} 返回真实固件版本串）。
	// 降级链见 firmwareVersionForHost；查到非空串则覆盖，失败保持代际标记现状
	// （前端归一为未知，行为同旧）。
	model, version, deviceID := dev.DeviceType, dev.Version, dev.DeviceID
	if v := s.firmwareVersionForHost(dev); v != "" {
		version = v
	}
	memTotalMB := sys.MemTotal / 1024 / 1024
	memUseMB := int64(float64(sys.MemTotal) * sys.MemPercent / 100 / 1024 / 1024)
	diskTotalMB := sys.DiskTotal / 1024 / 1024
	diskUseMB := int64(float64(sys.DiskTotal) * sys.DiskPercent / 100 / 1024 / 1024)

	// 顺带刷新设备行磁盘/内存条数据（与弹窗同源，一次拉取两处受益）
	if deviceID != "" {
		s.configManager.UpdateDeviceDisk(deviceID, diskUseMB*1024*1024, diskTotalMB*1024*1024)
		s.configManager.UpdateDeviceMem(deviceID, memUseMB*1024*1024, memTotalMB*1024*1024)
		s.emitDeviceStats(deviceID)
	}

	// MAC：81 接口不提供，从系统 ARP 表取（刚与主机通信过，条目必然新鲜）
	return &sdkapi.DeviceInfo{
		DeviceID: deviceID,
		IP:       ip,
		Model:    model,
		Version:  version,
		HwAddr:   v2host.LookupMAC(ip),
		CPUTemp:  int(sys.Temperatures),
		CPULoad:  fmt.Sprintf("%.1f%%", sys.CPU),
		MemTotal: memTotalMB,
		MemUse:   memUseMB,
		MMCTotal: diskTotalMB,
		MMCUse:   diskUseMB,
		MMCModel: "disk",
	}, nil
}

// attachSystemInfo 容器列表查询的伴随动作：拉系统信息刷新设备行磁盘/内存条。
// 失败静默（伴随数据，不影响容器列表主流程）。
func (s *V2ServiceWrapper) attachSystemInfo(ip string) {
	// P2-6：独立 5s 超时——伴随动作不该拖慢容器刷新主流程（主机 81 死掉时
	// 15s 的 SystemInfo 会卡住刷新返回，5s 上限把最坏等待砍到 1/3）。
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	sys, err := s.client.SystemInfo(ctx, ip)
	if err != nil {
		return
	}
	deviceID := s.deviceIDByIP(ip)
	if deviceID == "" {
		return
	}
	memTotalMB := sys.MemTotal / 1024 / 1024
	memUseMB := int64(float64(sys.MemTotal) * sys.MemPercent / 100 / 1024 / 1024)
	diskTotalMB := sys.DiskTotal / 1024 / 1024
	diskUseMB := int64(float64(sys.DiskTotal) * sys.DiskPercent / 100 / 1024 / 1024)
	s.configManager.UpdateDeviceDisk(deviceID, diskUseMB*1024*1024, diskTotalMB*1024*1024)
	s.configManager.UpdateDeviceMem(deviceID, memUseMB*1024*1024, memTotalMB*1024*1024)
	s.emitDeviceStats(deviceID)
}

// emitDeviceStats 增量推送单台设备指标（devicestats:updated：仅四字段增量，不再全量广播列表）
func (s *V2ServiceWrapper) emitDeviceStats(deviceID string) {
	if s.app != nil && s.app.Event != nil && deviceID != "" {
		if patches := s.configManager.GetDeviceStatsPatches([]string{deviceID}); len(patches) > 0 {
			s.app.Event.Emit("devicestats:updated", patches)
		}
	}
}
