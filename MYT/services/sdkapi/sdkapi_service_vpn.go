package sdkapi

import (
	"time"

	"github.com/moyunteng/myt/internal/sdkapi"
)

// VPN 客户端管理（转发到设备端 SDK API /mytVpn/*）

// GetVpnStatus 查询设备 VPN 客户端状态
func (s *SdkApiServiceWrapper) GetVpnStatus(deviceIP string) (*sdkapi.VpnStatus, error) {
	return s.NewClient(deviceIP).GetVpnStatus()
}

// GetVpnStatusFast 快速查询设备 VPN 客户端状态（3s 超时）。
// 供前端批量巡检用：拨号不通的设备 3s 即失败让位，不占 15s 默认超时拖慢整队。
func (s *SdkApiServiceWrapper) GetVpnStatusFast(deviceIP string) (*sdkapi.VpnStatus, error) {
	return s.NewClientWithTimeout(deviceIP, 3*time.Second).GetVpnStatus()
}

// StartVpn 启动设备 VPN 客户端
func (s *SdkApiServiceWrapper) StartVpn(deviceIP string) error {
	return s.NewClient(deviceIP).StartVpn()
}

// StopVpn 停止设备 VPN 客户端
func (s *SdkApiServiceWrapper) StopVpn(deviceIP string) error {
	return s.NewClient(deviceIP).StopVpn()
}

// ReinstallVpn 重装设备 VPN 客户端（安装/重安装，超时 5 分钟）
func (s *SdkApiServiceWrapper) ReinstallVpn(deviceIP string) error {
	return s.NewClientWithTimeout(deviceIP, 5*time.Minute).ReinstallVpn()
}

// UninstallVpn 卸载设备 VPN 客户端
func (s *SdkApiServiceWrapper) UninstallVpn(deviceIP string) error {
	return s.NewClient(deviceIP).UninstallVpn()
}
