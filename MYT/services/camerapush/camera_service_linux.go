//go:build linux

package camerapush

import "fmt"

// 以下包级函数是 Linux 桩（对齐 camera_service_darwin.go 模式）：camera_service.go
// （//go:build windows）在 Linux 不参与编译，但跨平台文件 screencast_service.go /
// screencast_service_batch.go / stream_service.go 引用了这些符号。Linux 上摄像头
// 推流功能不可用，统一返回"不支持"或 no-op，调用方已对空/错误结果做容错处理
// （CamPushExe 为空 = 不启用）。

// EnsureFFmpegExe 跨平台文件 screencast_service.go / screencast_service_batch.go
// 调用，返回错误让调用方跳过摄像头推流功能。
func EnsureFFmpegExe() (string, error) {
	return "", fmt.Errorf("Linux 不支持摄像头推流")
}

// StartWindowsPusher 旧外挂推流入口（已退役，返回下线提示）。
func StartWindowsPusher(args []string) map[string]interface{} {
	return map[string]interface{}{"success": false, "message": "Linux 不支持摄像头推流"}
}

// StopWindowsPusher 旧入口（无活动会话，返回成功）。
func StopWindowsPusher(id int) map[string]interface{} {
	return map[string]interface{}{"success": true, "message": "会话不存在"}
}

// StopAllWindowsPushers 旧入口（no-op）。
func StopAllWindowsPushers() {}

// CapturePreviewFrame 旧预览抓帧入口（已退役）。
func CapturePreviewFrame(camName string, width, height int) map[string]interface{} {
	return map[string]interface{}{"success": false, "message": "Linux 不支持摄像头推流"}
}

// ListCameraDevices 枚举摄像头设备（非 Windows 平台返回不支持）。
func ListCameraDevices() map[string]interface{} {
	return map[string]interface{}{"success": false, "message": "Linux 不支持摄像头推流", "cameras": []string{}}
}
