//go:build windows

package main

import (
	"encoding/json"
	"fmt"
	"time"
)

// ListCameras 列出可用摄像头设备
func (ui *WindowsUI) ListCameras() []string {
	if ui.app.CamPusher == nil || !ui.app.CamPusher.Available() {
		return nil
	}
	cameras, err := ui.app.CamPusher.ListCameras()
	if err != nil {
		logf("[cam] list cameras error: %v", err)
		return nil
	}
	return cameras
}

// StartCameraPush 启动推流（camName 摄像头名，空=不推视频；micName 麦克风名，空=不推音频；
// src 视频源："cam"=真实摄像头 / "screenDevice"=窗口画面 / "screenDesktop"=电脑桌面；
// transport 传输层：""/"tcp"=TLV（默认），"whip"=WHIP 固定端口链路——未启用时
// CamPusher 内部按回退语义落 TLV）
func (ui *WindowsUI) StartCameraPush(camName, micName, src, transport string) bool {
	if ui.app.CamPusher == nil || !ui.app.CamPusher.Available() {
		return false
	}
	if err := ui.app.CamPusher.StartT(camName, micName, src, transport); err != nil {
		logf("[cam] start push error: %v", err)
		return false
	}
	logf("[cam] push started: src=%s transport=%s cam=%s mic=%s", srcLabel(src), transportOrTcp(transport), camName, micName)
	return true
}

// StopCameraPush 停止推流
func (ui *WindowsUI) StopCameraPush() {
	if ui.app.CamPusher == nil {
		return
	}
	ui.app.CamPusher.Stop()
	logf("[cam] push stopped")
}

// CameraPushRunning 推流是否正在运行
func (ui *WindowsUI) CameraPushRunning() bool {
	if ui.app.CamPusher == nil {
		return false
	}
	return ui.app.CamPusher.IsRunning()
}

// SetSpeakerOff 开关听筒（false=播放设备声音，true=静音）。
// 切换时清空残余音频队列与 PCM 缓冲，避免取消静音瞬间吐出静音前积压的旧声音。
func (ui *WindowsUI) SetSpeakerOff(off bool) {
	prev := ui.app.SpeakerOff.Swap(off)
	logf("[speaker] off=%v", off)
	if prev != off {
		ui.app.drainAudioQueue()
		if aud := ui.app.Audio.Load(); aud != nil {
			aud.Clear()
		}
	}
}

// IsSpeakerOff 听筒是否关闭
func (ui *WindowsUI) IsSpeakerOff() bool {
	return ui.app.SpeakerOff.Load()
}

// EvalCameraList 将摄像头列表发送到侧边栏
func (ui *WindowsUI) EvalCameraList(cameras []string) {
	if ui.nativeSide != nil {
		list := append([]string(nil), cameras...)
		ui.postSideAsync(func() {
			if ui.nativeSide != nil {
				ui.nativeSide.SetCameraList(list)
			}
		})
		return
	}
	if ui.chromium == nil { return }
	b, _ := json.Marshal(cameras)
	js := fmt.Sprintf("if(window.updateCameraList)updateCameraList(%s)", string(b))
	ui.chromium.Eval(js)
}

// ListMics 列出可用麦克风设备
func (ui *WindowsUI) ListMics() []string {
	if ui.app.CamPusher == nil || !ui.app.CamPusher.Available() { return nil }
	mics, err := ui.app.CamPusher.ListMics()
	if err != nil {
		logf("[cam] list mics error: %v", err)
		return nil
	}
	return mics
}

// EvalMicList 将麦克风列表发送到侧边栏
func (ui *WindowsUI) EvalMicList(mics []string) {
	if ui.nativeSide != nil {
		list := append([]string(nil), mics...)
		ui.postSideAsync(func() {
			if ui.nativeSide != nil {
				ui.nativeSide.SetMicList(list)
			}
		})
		return
	}
	if ui.chromium == nil { return }
	b, _ := json.Marshal(mics)
	js := fmt.Sprintf("if(window.updateMicList)updateMicList(%s)", string(b))
	ui.chromium.Eval(js)
}

// EvalUploadDirs 将设备目录列表发送到侧边栏（目标目录选择器）。
func (ui *WindowsUI) EvalUploadDirs(dirs []string) {
	if ui.nativeSide != nil {
		list := append([]string(nil), dirs...)
		ui.postSideAsync(func() {
			if ui.nativeSide != nil {
				ui.nativeSide.SetUploadDirs(list)
			}
		})
		return
	}
	if ui.chromium == nil { return }
	b, _ := json.Marshal(dirs)
	ui.pushUploadJS(fmt.Sprintf("if(window.updateUploadDirs)updateUploadDirs(%s)", string(b)))
}

// pollCameraPushState 定时轮询共享状态并同步到侧边栏
func (ui *WindowsUI) pollCameraPushState() {
	if ui.app.CamPusher == nil || !ui.app.CamPusher.Available() { return }
	go func() {
		for {
			time.Sleep(1000 * time.Millisecond)
			if ui.app.CamPusher == nil { return }
			ui.syncStateToPanel()
		}
	}()
}
