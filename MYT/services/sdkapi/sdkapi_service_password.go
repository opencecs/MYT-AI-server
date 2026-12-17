package sdkapi

import (
	"errors"
	"log"
	"strings"

	sdkclient "github.com/moyunteng/myt/internal/sdkapi"
)

// --- 设备密码管理 ---

// UpdateDevicePasswords 更新设备密码（启动时从配置恢复）
func (s *SdkApiServiceWrapper) UpdateDevicePasswords(passwords map[string]string) {
	s.passwordsMu.Lock()
	s.devicePasswords = passwords
	s.passwordsMu.Unlock()
}

// GetDevicePassword 获取指定设备的 8000 SDK 密码（兼容 deviceID 与局域网 IP）：
//  1. 先按 devicePasswords[ident] 直接命中（public 模式传的就是 deviceID）；
//  2. 再按 ipToDeviceID[ident] 映射命中（local 模式传局域网 IP）；
//  3. 映射未命中时回退 config.Manager 按 IP 反查 DeviceID，避免映射延迟导致空密码 401。
func (s *SdkApiServiceWrapper) GetDevicePassword(ident string) string {
	if ident == "" {
		return ""
	}
	s.passwordsMu.RLock()
	if pw := s.devicePasswords[ident]; pw != "" {
		s.passwordsMu.RUnlock()
		return pw
	}
	if id, ok := s.ipToDeviceID[ident]; ok && id != "" {
		pw := s.devicePasswords[id]
		s.passwordsMu.RUnlock()
		return pw
	}
	s.passwordsMu.RUnlock()

	if s.cm != nil {
		if dev := s.cm.GetDeviceByIP(ident); dev != nil && dev.DeviceID != "" {
			s.passwordsMu.RLock()
			pw := s.devicePasswords[dev.DeviceID]
			s.passwordsMu.RUnlock()
			return pw
		}
	}
	return ""
}

// GetAllDevicePasswords 获取所有设备密码
func (s *SdkApiServiceWrapper) GetAllDevicePasswords() map[string]string {
	s.passwordsMu.RLock()
	defer s.passwordsMu.RUnlock()
	cp := make(map[string]string)
	for k, v := range s.devicePasswords {
		cp[k] = v
	}
	return cp
}

// passwordTargetIdent 密码接口的目标路由标识：public（远控）模式走网关透传，
// NewClient 必须收 deviceID（传局域网 IP 会被 IPv4 护栏拒绝或打错路径）；
// local 等直连模式走 deviceIP（空时兜底 deviceID）。
func (s *SdkApiServiceWrapper) passwordTargetIdent(deviceID, deviceIP string) string {
	if s.cm != nil && s.cm.GetDeployMode() == "public" && deviceID != "" {
		return deviceID
	}
	if deviceIP != "" {
		return deviceIP
	}
	return deviceID
}

// isAuthFailureErr 判断设备接口返回是否为 401 / code=61 认证失败。
func isAuthFailureErr(err error) bool {
	if err == nil {
		return false
	}
	var authErr *sdkclient.AuthError
	if errors.As(err, &authErr) {
		return true
	}
	msg := err.Error()
	return strings.Contains(msg, "HTTP 401") || strings.Contains(msg, "code=61") || strings.Contains(msg, "Authentication Failed")
}

// runPasswordOp 执行密码写操作；public 模式若遇 401 先经 VerifyOrRefresh 排除 B 端网关 JWT 失效，
// 确属 JWT 失效则换新重试一次，否则直接返回（即设备 8000 当前密码错误）。
func (s *SdkApiServiceWrapper) runPasswordOp(deviceID, deviceIP, currentPwd string, op func(*sdkclient.Client) error) error {
	target := s.passwordTargetIdent(deviceID, deviceIP)
	isPublic := s.cm != nil && s.cm.GetDeployMode() == "public"
	var usedTok string
	if isPublic && s.cloudClient != nil {
		usedTok, _ = s.getPublicToken()
	}

	call := func() error {
		client := s.NewClient(target)
		if currentPwd != "" {
			client.SetPassword(currentPwd)
		}
		return op(client)
	}

	err := call()
	if err != nil && isPublic && s.cloudClient != nil && usedTok != "" && isAuthFailureErr(err) {
		if newTok, rerr := s.cloudClient.VerifyOrRefresh(usedTok); rerr == nil && newTok != "" && newTok != usedTok {
			err = call()
		}
	}
	return err
}

// SetDevicePassword 调用设备API设置/修改密码
func (s *SdkApiServiceWrapper) SetDevicePassword(deviceID, deviceIP, currentPwd, newPwd string) error {
	if err := s.runPasswordOp(deviceID, deviceIP, currentPwd, func(c *sdkclient.Client) error {
		return c.SetDevicePassword(newPwd, newPwd)
	}); err != nil {
		log.Printf("[sdkapi] SetDevicePassword 失败: deviceID=%s target=%s err=%v", deviceID, s.passwordTargetIdent(deviceID, deviceIP), err)
		return err
	}
	s.passwordsMu.Lock()
	s.devicePasswords[deviceID] = newPwd
	if deviceIP != "" && deviceIP != deviceID {
		s.ipToDeviceID[deviceIP] = deviceID
	}
	s.passwordsMu.Unlock()
	if s.cm != nil {
		if err := s.cm.SetDevicePasswordInConfig(deviceID, newPwd); err != nil {
			log.Printf("[sdkapi] 持久化设备密码失败: %v", err)
		}
	}
	return nil
}

// CloseDevicePassword 调用设备API关闭密码认证
func (s *SdkApiServiceWrapper) CloseDevicePassword(deviceID, deviceIP, currentPwd string) error {
	if err := s.runPasswordOp(deviceID, deviceIP, currentPwd, func(c *sdkclient.Client) error {
		return c.CloseAuth()
	}); err != nil {
		log.Printf("[sdkapi] CloseDevicePassword 失败: deviceID=%s target=%s err=%v", deviceID, s.passwordTargetIdent(deviceID, deviceIP), err)
		return err
	}
	s.passwordsMu.Lock()
	delete(s.devicePasswords, deviceID)
	s.passwordsMu.Unlock()
	if s.cm != nil {
		if err := s.cm.RemoveDevicePasswordFromConfig(deviceID); err != nil {
			log.Printf("[sdkapi] 移除设备密码失败: %v", err)
		}
	}
	return nil
}
