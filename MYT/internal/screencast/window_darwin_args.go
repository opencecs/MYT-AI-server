//go:build darwin

package screencast

import (
	"fmt"
	"strconv"
)

// buildGoLegacyArgs 构建 go_legacy 的命令行参数（tebox 模式 + RTSP 本地模式）
func (w *ProjectionWindow) buildGoLegacyArgs() []string {
	// tebox 模式（QEMU Android 模拟器：TCP 帧流 + UDP JSON 事件，见 tebox.go）。
	// 参数集与 window_windows_args.go 的 tebox 分支对齐（darwin 无本地
	// control-port 预留，不追加 -control-port）。
	if w.config.CastMode == "tebox" {
		args := []string{
			"-cast-mode", "tebox",
			"-cast-host", w.config.CastHost,
			"-cast-id", w.config.CastID,
			"-cast-port", fmt.Sprintf("%d", w.config.CastPort),
			"-ctrl-port", fmt.Sprintf("%d", w.config.CastCtrlPort),
		}
		// 独立音频 TCP 端口（上游 0360f5e 拆分后的新部署）：0=不传（旧部署，
		// 音频走 cast 流内 codec=16；tebox-1=9904 / coloros-1=9914，每实例 +10）
		if w.config.CastAudioPort > 0 {
			args = append(args, "-audio-port", fmt.Sprintf("%d", w.config.CastAudioPort))
		}
		if w.config.Title != "" {
			args = append(args, "-title", w.config.Title)
		}
		if w.config.InitDelay > 0 {
			args = append(args, "-initdelay", fmt.Sprintf("%d", w.config.InitDelay))
		}
		// GPU 硬件加速：默认 true（硬解），关闭后传 -hwaccel=false 走 CPU 软解
		if !w.config.GpuAccel {
			args = append(args, "-hwaccel=false")
		}
		// 窗口尺寸：WinW>0 表示定尺寸投屏，传给 go_legacy 固定窗口大小
		if w.config.WinW > 0 {
			args = append(args, "-winw", fmt.Sprintf("%d", w.config.WinW))
			args = append(args, "-winh", fmt.Sprintf("%d", w.config.WinH))
		}
		// 窗口位置：哨兵 WinPosUnset = 未设（居中）。0 是合法位置必须保留。
		if w.config.WinX != WinPosUnset {
			args = append(args, "-winx", fmt.Sprintf("%d", w.config.WinX))
		}
		if w.config.WinY != WinPosUnset {
			args = append(args, "-winy", fmt.Sprintf("%d", w.config.WinY))
		}
		if w.config.NotifyPort > 0 {
			args = append(args, "-notifyport", fmt.Sprintf("%d", w.config.NotifyPort))
		}
		return args
	}

	// RTSP 模式（原有逻辑，行为不变）
	args := []string{
		"-ip", w.config.DeviceIP,
		"-vport", fmt.Sprintf("%d", w.config.VideoPort),
		"-cport", fmt.Sprintf("%d", w.config.ControlPort),
		"-rtsp_tcp",
		"-playarg", "imagelevel#1#platform#1",
	}
	// 容器安装上下文：侧边栏上传 APK 安装走 SDK /android/exec（与客户端 UploadToCloud 同路径）
	if w.config.ContainerName != "" {
		args = append(args, "-container", w.config.ContainerName)
	}
	if w.config.SdkHost != "" {
		args = append(args, "-sdkhost", w.config.SdkHost)
	}
	if w.config.SdkPassword != "" {
		args = append(args, "-sdkpwd", w.config.SdkPassword)
	}
	// V2 部署模式：主机无 8000 SDK，安装命令改走 81 /and_api/v1/shell（播放器 sdkExec 分支）
	if w.config.V2Mode {
		args = append(args, "-v2mode")
	}
	if w.config.ApiPort > 0 {
		args = append(args, "-apiport", fmt.Sprintf("%d", w.config.ApiPort))
	}
	if w.config.Title != "" {
		args = append(args, "-title", w.config.Title)
	}
	if w.config.CtrlList != "" {
		args = append(args, "-list", w.config.CtrlList)
	}
	if w.config.AllCtrlList != "" {
		args = append(args, "-alllist", w.config.AllCtrlList)
	}
	if w.config.SelfAddr != "" {
		args = append(args, "-self", w.config.SelfAddr)
	}
	if w.config.Controlled {
		args = append(args, "-controlled")
	}
	if w.config.PrimaryAddr != "" {
		args = append(args, "-primary", w.config.PrimaryAddr)
	}
	if w.config.Scale > 0 {
		args = append(args, "-scale", fmt.Sprintf("%.2f", w.config.Scale))
	}
	if w.config.Landscape {
		args = append(args, "-landscape")
	}
	// 摄像头推流：CamPushExe 非空（darwin 恒为哨兵 "builtin"，见 camera_service_darwin.go）
	// 且具备 camera TCP 或 WHIP 信令端点时透传，与 window_windows_args.go 对齐。
	// tebox 分支不传（与 windows 一致）。
	if w.config.CamPushExe != "" && (w.config.CamTCPPort > 0 || w.config.CamWhipSignal != "" || w.config.CamWhipPort > 0) {
		args = append(args, "-cam-ffmpeg", w.config.CamPushExe)
		if w.config.CamTCPPort > 0 {
			args = append(args, "-cam-tcp-port", fmt.Sprintf("%d", w.config.CamTCPPort))
		}
	}
	// 摄像头 WHIP 推流参数透传（与 window_windows_args.go 对齐；darwin 暂走 TLV）
	if w.config.CamWhipSignal != "" {
		args = append(args, "-cam-whip-signal", w.config.CamWhipSignal)
	}
	if w.config.CamWhipMedia != "" {
		args = append(args, "-cam-whip-media", w.config.CamWhipMedia)
	}
	if w.config.CamWhipPort > 0 {
		args = append(args, "-cam-whip-port", strconv.Itoa(w.config.CamWhipPort))
	}
	return args
}

// buildLegacyArgs 构建 player 的命令行参数
func (w *ProjectionWindow) buildLegacyArgs() []string {
	args := []string{
		"-ip", w.config.DeviceIP,
		"-vport", fmt.Sprintf("%d", w.config.VideoPort),
		"-cport", fmt.Sprintf("%d", w.config.ControlPort),
	}
	if w.config.ApiPort > 0 {
		args = append(args, "-apiport", fmt.Sprintf("%d", w.config.ApiPort))
	}
	if w.config.Title != "" {
		args = append(args, "-term", w.config.Title)
	}
	return args
}
