package sdkapi

import (
	"log"
	"net"

	"github.com/moyunteng/myt/internal/config"
)

// --- IP 映射 ---

// UpdateIPMapping 更新 IP → deviceID 映射（心跳刷新后调用）
func (s *SdkApiServiceWrapper) UpdateIPMapping(ip, deviceID string) {
	s.passwordsMu.Lock()
	s.ipToDeviceID[ip] = deviceID
	s.passwordsMu.Unlock()
}

// GetDeviceIDByIP 通过 IP 查找 deviceID
func (s *SdkApiServiceWrapper) GetDeviceIDByIP(deviceIP string) string {
	s.passwordsMu.RLock()
	defer s.passwordsMu.RUnlock()
	return s.ipToDeviceID[deviceIP]
}

// UpdateDevicePasswordForIP 通过 IP 更新设备密码（兼容旧调用方）
func (s *SdkApiServiceWrapper) UpdateDevicePasswordForIP(deviceIP, password string) error {
	return s.UpdateDevicePassword("", deviceIP, password)
}

// UpdateDevicePassword 保存设备 8000 SDK 密码（兼容 local 按 IP 与 public 按 deviceID，ip 可为空）。
// 当旧调用方经 UpdateDevicePasswordForIP 传入 public deviceID 时，反查 config.GetDevice
// 或对非 IP 标识直接按 deviceID 落盘，避免静默丢弃。
func (s *SdkApiServiceWrapper) UpdateDevicePassword(deviceID, deviceIP, password string) error {
	if deviceID == "" && deviceIP != "" {
		deviceID = s.GetDeviceIDByIP(deviceIP)
		if deviceID == "" && s.cm != nil {
			if dev := s.cm.GetDeviceByIP(deviceIP); dev != nil {
				deviceID = dev.DeviceID
			} else if dev := s.cm.GetDevice(deviceIP); dev != nil {
				deviceID = dev.DeviceID
			}
		}
		if deviceID == "" && net.ParseIP(deviceIP) == nil {
			deviceID = deviceIP
		}
	}
	s.passwordsMu.Lock()
	if deviceID != "" {
		if password == "" {
			delete(s.devicePasswords, deviceID)
		} else {
			s.devicePasswords[deviceID] = password
		}
	}
	if deviceIP != "" && deviceID != "" && deviceIP != deviceID {
		s.ipToDeviceID[deviceIP] = deviceID
	}
	s.passwordsMu.Unlock()
	if s.cm != nil && deviceID != "" {
		if err := s.cm.SetDevicePasswordInConfig(deviceID, password); err != nil {
			log.Printf("[sdkapi] 持久化设备密码失败: %v", err)
		}
	}
	return nil
}

// RebuildIPMappings 从设备列表重建 IP → deviceID 映射（启动时调用，跳过空 IP 防止公网设备污染 "" 键）
func (s *SdkApiServiceWrapper) RebuildIPMappings(devices []config.DeviceCache) {
	s.passwordsMu.Lock()
	for _, d := range devices {
		if d.IP != "" && d.DeviceID != "" {
			s.ipToDeviceID[d.IP] = d.DeviceID
		}
	}
	s.passwordsMu.Unlock()
}
