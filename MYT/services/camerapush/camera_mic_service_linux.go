//go:build linux

package camerapush

import (
	"github.com/moyunteng/myt/internal/config"
)

// CameraMicServiceWrapper 是 Linux 桩（对齐 camera_mic_service_darwin.go 模式）：
// 摄像头+麦克风推流依赖 Windows 专用二进制（ffmpeg.exe + libx264-165.dll +
// libgcc_s_seh-1.dll + libwinpthread-1.dll + WindowsPusher.exe），Linux 上不可用。
// setup.go 无条件构造此类型并注册为 Wails service，故需保留类型与方法签名，
// 运行时统一返回"不支持"。
type CameraMicServiceWrapper struct{}

// NewCameraMicServiceWrapper 创建摄像头推流服务（Linux 桩，签名对齐 Windows 版）。
func NewCameraMicServiceWrapper() *CameraMicServiceWrapper {
	return &CameraMicServiceWrapper{}
}

// SetConfigManager 注入配置管理器（桩无操作）。
func (s *CameraMicServiceWrapper) SetConfigManager(cm *config.Manager) {}

// StartCameraMic 返回不支持（Linux 不支持摄像头推流）。
func (s *CameraMicServiceWrapper) StartCameraMic(deviceIP string, indexNum int, camName, micName string) map[string]interface{} {
	return map[string]interface{}{"success": false, "message": "Linux 不支持摄像头推流"}
}

// StopCameraMic 返回会话不存在（桩）。
func (s *CameraMicServiceWrapper) StopCameraMic(id int) map[string]interface{} {
	return map[string]interface{}{"success": true, "message": "会话不存在"}
}

// StopAll 无活动会话（桩）。
func (s *CameraMicServiceWrapper) StopAll() {}

// ListCameraDevices 返回不支持（Linux 不支持摄像头推流）。
func (s *CameraMicServiceWrapper) ListCameraDevices() map[string]interface{} {
	return map[string]interface{}{"success": false, "message": "Linux 不支持摄像头推流", "cameras": []string{}, "mics": []string{}}
}

// IsCameraMicRunning 返回未运行（桩）。
func (s *CameraMicServiceWrapper) IsCameraMicRunning(deviceIP string, indexNum int) map[string]interface{} {
	return map[string]interface{}{"running": false}
}
