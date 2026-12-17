// Package iscsisvc iSCSI 无盘 Wails 服务层：发现/挂载/卸载/本地磁盘查询
// 与 Target 配置（Target 管理经 internal/iscsitarget）。
package iscsisvc

import (
	"errors"
	"fmt"
	"log"
	"net"
	"strings"
	"sync"
	"time"

	"github.com/moyunteng/myt/internal/iscsitarget"

	"github.com/moyunteng/myt/internal/config"
	mytsdkapi "github.com/moyunteng/myt/internal/sdkapi"
	"github.com/moyunteng/myt/internal/util"
	sdkapisvc "github.com/moyunteng/myt/services/sdkapi"
)

type LocalNicInfo struct {
	Name string `json:"name"`
	IP   string `json:"ip"`
	Mac  string `json:"mac"`
}

type LocalDiskInfo struct {
	Drive      string `json:"drive"`
	Label      string `json:"label"`
	TotalBytes uint64 `json:"totalBytes"`
	FreeBytes  uint64 `json:"freeBytes"`
}

type IscsiServiceWrapper struct {
	sdkApiSvc         sdkapisvc.ClientFactory
	targetMgr         *iscsitarget.Manager
	targetSvc         *IscsiTargetServiceWrapper
	iqn               string
	configMgr         *config.Manager
	onAndroidsChanged func(deviceIPs []string) // 挂载/卸载后触发容器列表即时刷新

	// IQN→IP 映射缓存（60s）：无盘页每 5s 轮询 GetOccupiedDisks，无缓存时每轮
	// 对全部在线设备并发 ListIscsi——千台规模 = 洪峰千余 req/s 打设备。映射
	// 实际变化只在挂载/卸载时（invalidateIQNCache 主动失效）。
	iqnCacheMu   sync.Mutex
	iqnCache     map[string]string
	iqnCacheAt   time.Time
	iqnCacheBusy bool // 查询进行中：后来者等待共享结果，不重复发起
}

// NewIscsiServiceWrapper 创建 iSCSI 服务。
func NewIscsiServiceWrapper(sdkApiSvc sdkapisvc.ClientFactory) *IscsiServiceWrapper {
	return &IscsiServiceWrapper{
		sdkApiSvc: sdkApiSvc,
	}
}

// SetIscsiTargetManager 注入 Target 管理器与 IQN。
//
//wails:ignore
func (s *IscsiServiceWrapper) SetIscsiTargetManager(mgr *iscsitarget.Manager, iqn string) {
	s.targetMgr = mgr
	s.iqn = iqn
}

// SetIscsiTargetService 注入 Target 配置服务。
//
//wails:ignore
func (s *IscsiServiceWrapper) SetIscsiTargetService(svc *IscsiTargetServiceWrapper) {
	s.targetSvc = svc
}

// SetOnAndroidsChanged 设置容器列表变更回调，挂载/卸载成功后触发即时刷新
//
//wails:ignore
func (s *IscsiServiceWrapper) SetOnAndroidsChanged(fn func(deviceIPs []string)) {
	s.onAndroidsChanged = fn
}

// ListLocalNics 获取本机物理网卡列表（过滤虚拟网卡）
func (s *IscsiServiceWrapper) ListLocalNics() ([]LocalNicInfo, error) {
	interfaces, err := net.Interfaces()
	if err != nil {
		return nil, err
	}
	var result []LocalNicInfo
	for _, iface := range interfaces {
		if iface.Flags&net.FlagUp == 0 || iface.Flags&net.FlagLoopback != 0 {
			continue
		}
		name := iface.Name
		if isVirtualNic(name, iface.HardwareAddr.String()) {
			continue
		}
		addrs, err := iface.Addrs()
		if err != nil {
			continue
		}
		for _, addr := range addrs {
			ipNet, ok := addr.(*net.IPNet)
			if !ok || ipNet.IP.IsLoopback() || ipNet.IP.To4() == nil {
				continue
			}
			if isPrivateVirtualIP(ipNet.IP) {
				continue
			}
			result = append(result, LocalNicInfo{
				Name: name,
				IP:   ipNet.IP.String(),
				Mac:  iface.HardwareAddr.String(),
			})
		}
	}
	return result, nil
}

// isPrivateVirtualIP 判断是否为 VPC 等虚拟网段的 IP
func isPrivateVirtualIP(ip net.IP) bool {
	virtualCIDR := "192.168.224.0/19"
	_, ipNet, _ := net.ParseCIDR(virtualCIDR)
	if ipNet != nil && ipNet.Contains(ip) {
		return true
	}
	return false
}

func isAuthError(err error) bool {
	if err == nil {
		return false
	}
	var authErr *mytsdkapi.AuthError
	if errors.As(err, &authErr) {
		return true
	}
	msg := err.Error()
	return strings.Contains(msg, "HTTP 401") || strings.Contains(msg, "code=61") || strings.Contains(msg, "Authentication Failed")
}

func isNotFoundError(err error) bool {
	if err == nil {
		return false
	}
	low := strings.ToLower(err.Error())
	return strings.Contains(low, "not found") || strings.Contains(low, "http 404") || strings.Contains(low, "status 404")
}

func isTimeoutError(err error) bool {
	if err == nil {
		return false
	}
	low := strings.ToLower(err.Error())
	return strings.Contains(low, "timeout") || strings.Contains(low, "context deadline exceeded") || strings.Contains(low, "client.timeout")
}

// ─── 设备端 iSCSI 操作 ───

// DiscoverIscsi 发现 iSCSI Target。
func (s *IscsiServiceWrapper) DiscoverIscsi(deviceIP, portal string) ([]mytsdkapi.IscsiTargetInfo, error) {
	if err := s.localOnly(); err != nil {
		return nil, err
	}
	targets, err := s.sdkApiSvc.NewClientWithTimeout(deviceIP, 30*time.Second).DiscoverIscsi(portal)
	log.Printf("[iSCSI] DiscoverIscsi: deviceIP=%s portal=%s targets=%d err=%v", deviceIP, portal, len(targets), err)
	return targets, err
}

// LoginIscsi 登录 iSCSI Target。
func (s *IscsiServiceWrapper) LoginIscsi(deviceIP, portal, iqn, localIP string) error {
	if err := s.localOnly(); err != nil {
		return err
	}
	return s.sdkApiSvc.NewClientWithTimeout(deviceIP, 30*time.Second).LoginIscsi(portal, iqn, localIP)
}

// LogoutIscsi 登出 iSCSI Target。
func (s *IscsiServiceWrapper) LogoutIscsi(deviceIP, portal, iqn string) error {
	if err := s.localOnly(); err != nil {
		return err
	}
	return s.sdkApiSvc.NewClientWithTimeout(deviceIP, 15*time.Second).LogoutIscsi(portal, iqn)
}

// ListIscsi 列出设备 iSCSI 会话。
func (s *IscsiServiceWrapper) ListIscsi(deviceIP string) ([]mytsdkapi.IscsiSessionInfo, error) {
	if err := s.localOnly(); err != nil {
		return nil, err
	}
	sessions, err := s.sdkApiSvc.NewClient(deviceIP).ListIscsi()
	if isNotFoundError(err) {
		return nil, nil
	}
	for i, ses := range sessions {
		log.Printf("[iSCSI] ListIscsi[%d]: iqn=%q portal=%q device=%q", i, ses.IQN, ses.Portal, ses.Device)
	}
	log.Printf("[iSCSI] ListIscsi: deviceIP=%s count=%d err=%v", deviceIP, len(sessions), err)
	return sessions, err
}

// ListDeviceNics 列出设备网卡。
func (s *IscsiServiceWrapper) ListDeviceNics(deviceIP string) ([]mytsdkapi.IscsiNicInfo, error) {
	if err := s.localOnly(); err != nil {
		return nil, err
	}
	return s.sdkApiSvc.NewClient(deviceIP).ListIscsiNic()
}

// PartitionIscsi 对 iSCSI 磁盘分区。
func (s *IscsiServiceWrapper) PartitionIscsi(deviceIP, device, label string) ([]string, error) {
	if err := s.localOnly(); err != nil {
		return nil, err
	}
	return s.sdkApiSvc.NewClientWithTimeout(deviceIP, 30*time.Second).PartitionIscsi(device, label)
}

// FormatIscsi 格式化 iSCSI 磁盘分区。
func (s *IscsiServiceWrapper) FormatIscsi(deviceIP, partition, fsType string) error {
	if err := s.localOnly(); err != nil {
		return err
	}
	return s.sdkApiSvc.NewClientWithTimeout(deviceIP, 600*time.Second).FormatIscsi(partition, fsType)
}

// ─── Mount/Umount 一体化接口 ───

// MountIscsi 挂载 iSCSI 磁盘（一体化：登录+分区格式化+挂载+切换 Docker data-root）
func (s *IscsiServiceWrapper) MountIscsi(deviceIP, portal, iqn string, autoInit bool, localIP string) (*mytsdkapi.IscsiMountResult, error) {
	if err := s.localOnly(); err != nil {
		return nil, err
	}
	result, err := s.sdkApiSvc.NewClientWithTimeout(deviceIP, 600*time.Second).MountIscsi(portal, iqn, autoInit, localIP)
	if err == nil && result != nil && result.Success {
		s.notifyAndroidsChanged(deviceIP)
		return result, nil
	}
	if isAuthError(err) {
		return nil, fmt.Errorf("设备 SDK 鉴权失败（401/code=61），请先在设备详情配置正确密码: %w", err)
	}
	if isNotFoundError(err) {
		// 仅老固件不支持 /mytIscsi/mount（404）时才走 SSH fallback
		log.Printf("[iSCSI] 设备 %s 不支持 SDK MountIscsi 接口（404），启用 SSH 回退", deviceIP)
		mountResult, mountErr := s.mountIscsiSSH(deviceIP, portal, iqn, autoInit, localIP)
		if mountErr == nil && mountResult != nil && mountResult.Success {
			s.notifyAndroidsChanged(deviceIP)
		}
		return mountResult, mountErr
	}
	// SDK 600s 超时绝不盲目切 SSH（SDK 后台可能仍在执行 mkfs.ext4，并发 SSH 会双挂抢盘）
	if isTimeoutError(err) {
		return nil, fmt.Errorf("SDK 挂载超时（600s），请检查网络或 Target 状态后重试: %w", err)
	}
	// 快速业务/会话错误：尝试 cleanup + 重试一次 SDK，仍失败则直接返回 SDK 真实报错
	log.Printf("[iSCSI] SDK mount 快速失败，尝试清理残留会话后重试 SDK: %v", err)
	if cleanupErr := s.sdkApiSvc.NewClientWithTimeout(deviceIP, 30*time.Second).CleanupIscsi(portal, iqn, true); cleanupErr == nil {
		result2, err2 := s.sdkApiSvc.NewClientWithTimeout(deviceIP, 600*time.Second).MountIscsi(portal, iqn, autoInit, localIP)
		if err2 == nil && result2 != nil && result2.Success {
			s.notifyAndroidsChanged(deviceIP)
			return result2, nil
		}
		if err2 != nil {
			err = err2
		}
	}
	if err == nil {
		err = fmt.Errorf("挂载失败")
	}
	return nil, err
}

// UmountIscsi 卸载 iSCSI 磁盘（一体化：切换 Docker+卸载+登出）
func (s *IscsiServiceWrapper) UmountIscsi(deviceIP, portal, iqn string, force bool) (*mytsdkapi.IscsiUmountResult, error) {
	if err := s.localOnly(); err != nil {
		return nil, err
	}
	result, err := s.sdkApiSvc.NewClientWithTimeout(deviceIP, 180*time.Second).UmountIscsi(portal, iqn, force)
	if err == nil && result != nil && result.Success {
		s.notifyAndroidsChanged(deviceIP)
		return result, nil
	}
	if isAuthError(err) {
		return nil, fmt.Errorf("设备 SDK 鉴权失败（401/code=61），请先在设备详情配置正确密码: %w", err)
	}
	if !isNotFoundError(err) {
		if err == nil {
			err = fmt.Errorf("卸载失败")
		}
		return nil, err
	}
	// 仅 SDK 返回 404 时才通过 SSH 回退
	umountResult, umountErr := s.umountIscsiSSH(deviceIP, portal, iqn)
	if umountErr == nil && umountResult != nil && umountResult.Success {
		s.notifyAndroidsChanged(deviceIP)
	}
	return umountResult, umountErr
}

// notifyAndroidsChanged 异步通知容器列表变更
func (s *IscsiServiceWrapper) notifyAndroidsChanged(deviceIP string) {
	s.invalidateIQNCache() // 挂载/卸载改变 IQN→IP 映射：失效缓存让下轮查询重建
	if s.onAndroidsChanged == nil {
		return
	}
	util.GoSafe(func() { s.onAndroidsChanged([]string{deviceIP}) })
}

// CleanupIscsi 手动清理 iSCSI 残留状态（session、挂载、node 记录）
func (s *IscsiServiceWrapper) CleanupIscsi(deviceIP, portal, iqn string, force bool) error {
	if err := s.localOnly(); err != nil {
		return err
	}
	return s.sdkApiSvc.NewClientWithTimeout(deviceIP, 30*time.Second).CleanupIscsi(portal, iqn, force)
}

// iscsi 是 local 模式专属功能（直连设备挂载本地磁盘），public/v2/v4 无此语义：
// 非 local 直接短路，防止拿 local 设备 IP 当 deviceID 打公网网关（全 401 洪峰）。
func (s *IscsiServiceWrapper) localOnly() error {
	if s.configMgr != nil && s.configMgr.GetDeployMode() != "local" {
		return fmt.Errorf("iSCSI 功能仅在本地模式可用（当前模式 %s）", s.configMgr.GetDeployMode())
	}
	return nil
}

// InvalidateIQNCache 使 IQN→IP 映射缓存失效（部署模式切换钩子调用：
// 跨模式残留的映射会指向已不在当前模式设备列表里的 IP）。
func (s *IscsiServiceWrapper) InvalidateIQNCache() { s.invalidateIQNCache() }

// GetStorageMode 查询设备当前存储模式
func (s *IscsiServiceWrapper) GetStorageMode(deviceIP string) string {
	status, err := s.GetIscsiStatus(deviceIP)
	if err != nil {
		log.Printf("[iSCSI] GetStorageMode fallback: deviceIP=%s err=%v", deviceIP, err)
		return "local"
	}
	return status.StorageMode
}

// GetIscsiStatus 查询设备 iSCSI 存储状态。非 local 模式直接报错（模式闸门，
// 防止 local 设备 IP 被当 deviceID 走公网网关透传）。
func (s *IscsiServiceWrapper) GetIscsiStatus(deviceIP string) (*mytsdkapi.IscsiStorageStatus, error) {
	if err := s.localOnly(); err != nil {
		return nil, err
	}
	status, err := s.sdkApiSvc.NewClient(deviceIP).GetIscsiStatus()
	if isNotFoundError(err) {
		return &mytsdkapi.IscsiStorageStatus{StorageMode: "local"}, nil
	}
	if err != nil {
		return nil, err
	}

	// 自动修正：isMounted=true 但 storageMode 还是 local（外部挂载未经过 SDK）
	if status.IsMounted && status.StorageMode != "iscsi" {
		log.Printf("[iSCSI] GetIscsiStatus: 自动修正 storageMode %s → iscsi（isMounted=true）", status.StorageMode)
		status.StorageMode = "iscsi"
	}

	log.Printf("[iSCSI] GetIscsiStatus: deviceIP=%s mode=%s mounted=%v device=%s total=%dMB used=%dMB avail=%dMB",
		deviceIP, status.StorageMode, status.IsMounted, status.Device, status.TotalMB, status.UsedMB, status.AvailMB)

	// 挂载时用无盘存储空间更新设备列表的磁盘显示
	if s.configMgr != nil && status.IsMounted {
		deviceID := s.sdkApiSvc.GetDeviceIDByIP(deviceIP)
		if deviceID != "" {
			s.configMgr.UpdateDeviceDisk(deviceID, status.UsedMB*1024*1024, status.TotalMB*1024*1024)
		}
	}

	return status, nil
}

// ─── 本地 Target Manager 磁盘管理 ───

// CreateDiskImage/ResizeDiskImage/DeleteDiskImage/CloseIscsiSession/ListDiskImages
// 已拆分到 iscsi_service_disk.go
