//go:build darwin

package camerapush

// camPushBuiltinSentinel darwin 摄像头推流哨兵值：macOS 无外部 ffmpeg，采集编码
// 内置在 camerapush.dylib（见 camera_service_darwin.go 的 EnsureFFmpegExe 注释）。
const camPushBuiltinSentinel = "builtin"

// 以下包级函数是 macOS 实现/桩：camera_service.go（//go:build windows）在 darwin
// 不参与编译，但跨平台文件 screencast_service.go / screencast_service_batch.go /
// stream_service.go 引用了这些符号。

// EnsureFFmpegExe 跨平台文件 screencast_service.go / screencast_service_batch.go
// 调用。macOS 不用外部 ffmpeg（采集+硬编走 camerapush.dylib，AVFoundation +
// VideoToolbox，见 myt-client-player/camera_push_darwin.go），但 CamPushExe 这套
// 参数体系仍承担「是否可用」判定：返回哨兵值 "builtin"（非空、无错误）让
// SetCamPushExe 生效 → 窗口参数透传 -cam-ffmpeg builtin -cam-tcp-port <port> →
// 播放器 main.go 据此创建 CameraPusher（darwin 版忽略 camFFmpeg 参数）。
// camerapush.dylib 缺席时由播放器侧 Available() 判不可用，UI 隐藏入口。
func EnsureFFmpegExe() (string, error) {
	return camPushBuiltinSentinel, nil
}

// StartWindowsPusher 旧外挂推流入口（已退役，返回下线提示）。
func StartWindowsPusher(args []string) map[string]interface{} {
	return map[string]interface{}{"success": false, "message": "macOS 不支持摄像头推流"}
}

// StopWindowsPusher 旧入口（无活动会话，返回成功）。
func StopWindowsPusher(id int) map[string]interface{} {
	return map[string]interface{}{"success": true, "message": "会话不存在"}
}

// StopAllWindowsPushers 旧入口（no-op）。
func StopAllWindowsPushers() {}

// CapturePreviewFrame 旧预览抓帧入口（已退役）。
func CapturePreviewFrame(camName string, width, height int) map[string]interface{} {
	return map[string]interface{}{"success": false, "message": "macOS 不支持摄像头推流"}
}

// ListCameraDevices 枚举摄像头设备（非 Windows 平台返回不支持）。
func ListCameraDevices() map[string]interface{} {
	return map[string]interface{}{"success": false, "message": "macOS 不支持摄像头推流", "cameras": []string{}}
}
