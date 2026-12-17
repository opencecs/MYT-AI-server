//go:build darwin

package main

import (
	"encoding/json"
	"fmt"
	"time"
)

// ─── Render loop ────────────────────────────────────────────────────────

func (ui *DarwinUI) renderLoop() {
	ticker := time.NewTicker(16 * time.Millisecond)
	defer ticker.Stop()
	for {
		select {
		case <-ticker.C:
			func() {
				defer func() {
					if r := recover(); r != nil {
						logf("[renderLoop] recovered: %v\n", r)
					}
				}()
				ui.processEvents()
				ui.processSidebarMessages()
				ui.processDropPaths()
				// 首帧适配串行化：与事件/布局/Present 同一 tick 内串行执行，
				// 确保 fit（UpdateSize 置 pending + cResizeWindow/cLayoutViews
				// 入主队列）完成后，本 tick 尾部的 ren.Present() → MetalR_Resize
				// （dispatch_sync 排在 setFrame 块之后，读到新 bounds）当帧以
				// 正确几何上屏——首帧不再出现旧比例的过渡帧。
				select {
				case <-ui.firstFrameCh:
					ui.onFirstFrame()
				default:
				}
				if ren := ui.app.MetalRen.Load(); ren != nil {
					if ren.Present() {
						ui.app.firstFramePresented.Store(true)
						if action, _ := ui.app.overlay.OnFramePresented(false); action != overlayHideNone {
							ui.applyConnOverlay()
						}
					}
				}
				select {
				case <-ui.overlayDirtyCh:
					ui.applyConnOverlay()
				default:
				}
			}()
		case <-ui.app.shutdownCh:
			return
		}
	}
}

// ─── Resize ────────────────────────────────────────────────────────────

func (ui *DarwinUI) handleResize(w, h int) {
	ui.mu.Lock()
	fs := ui.fullscreen
	ui.mu.Unlock()
	if !fs {
		h -= darwinNavBarH
	}
	if h < 0 {
		h = 0
	}
	if ren := ui.app.MetalRen.Load(); ren != nil {
		ren.UpdateSize(int32(w), int32(h))
	}
}

// ─── State sync ────────────────────────────────────────────────────────

func (ui *DarwinUI) syncSidebarState() {
	js := "if(window.updateState)updateState(" + ui.app.stateJSON() + ")"
	cEvalSidebarJS(js)
}

func (ui *DarwinUI) applyConnOverlay() {
	text, clickable := ui.app.overlay.CurrentSnapshot()
	if text == "" {
		cHideConnOverlay()
	} else {
		cShowConnOverlay(text, clickable)
	}
}

// ─── MessageHost interface ──────────────────────────────────────────────

func (ui *DarwinUI) ToggleTopmost() {
	ui.app.ToggleTopmost()
	on := ui.app.Topmost.Load()
	cSetTopmost(on)
	ui.syncSidebarState()
}

func (ui *DarwinUI) ToggleRotate()           { ui.doToggleRotate() }
func (ui *DarwinUI) TogglePanel(expand bool) { ui.doTogglePanel(expand) }
func (ui *DarwinUI) ToggleFullscreen()       { ui.doToggleFullscreen() }
func (ui *DarwinUI) SyncState()              { ui.syncSidebarState() }

func (ui *DarwinUI) ReadClipboardText() string { return darwinReadClipboard() }

func (ui *DarwinUI) ArrangeWindows() { ui.doArrangeWindows() }

func (ui *DarwinUI) SetIPLocation(ip, lang string)     { darwinSetIPLocation(ui.app, ip, lang) }
func (ui *DarwinUI) SendSMS(address, body string)      { darwinSendSMS(ui.app, address, body) }
func (ui *DarwinUI) AddContact(name, phone string)     { darwinAddContact(ui.app, name, phone) }
func (ui *DarwinUI) UploadFile()                       { darwinUploadFile(ui.app) }
func (ui *DarwinUI) UploadFileBase64(name, b64 string) { darwinUploadFileBase64(ui.app, name, b64) }

func (ui *DarwinUI) BroadcastPrimary(addr string) {
	broadcastPrimary(addr)
}
func (ui *DarwinUI) ListCameras() []string {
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

func (ui *DarwinUI) ListMics() []string {
	if ui.app.CamPusher == nil || !ui.app.CamPusher.Available() {
		return nil
	}
	mics, err := ui.app.CamPusher.ListMics()
	if err != nil {
		logf("[cam] list mics error: %v", err)
		return nil
	}
	return mics
}

// StartCameraPush 启动推流（camName 摄像头名，空=不推视频；micName 麦克风名，空=不推音频；
// src 视频源："cam"=真实摄像头 / "screenDevice"=窗口画面 / "screenDesktop"=电脑桌面）。
// 实现对齐 ui_windows_camera.go 的 WindowsUI 版本。
func (ui *DarwinUI) StartCameraPush(camName, micName, src, transport string) bool {
	if ui.app.CamPusher == nil || !ui.app.CamPusher.Available() {
		return false
	}
	if err := ui.app.CamPusher.StartT(camName, micName, src, transport); err != nil {
		logf("[cam] start push error: %v", err)
		return false
	}
	logf("[cam] push started: src=%s cam=%s mic=%s", srcLabel(src), camName, micName)
	return true
}

func (ui *DarwinUI) StopCameraPush() {
	if ui.app.CamPusher == nil {
		return
	}
	ui.app.CamPusher.Stop()
	logf("[cam] push stopped")
}

// EvalCameraList 将摄像头列表发送到侧边栏（对齐 ui_windows_camera.go；
// app_dispatch.go 的 cam_list/mic_list 分发经此可选接口回传枚举结果）。
func (ui *DarwinUI) EvalCameraList(cameras []string) {
	b, _ := json.Marshal(cameras)
	cEvalSidebarJS(fmt.Sprintf("if(window.updateCameraList)updateCameraList(%s)", string(b)))
}

func (ui *DarwinUI) EvalMicList(mics []string) {
	b, _ := json.Marshal(mics)
	cEvalSidebarJS(fmt.Sprintf("if(window.updateMicList)updateMicList(%s)", string(b)))
}

func (ui *DarwinUI) SetSpeakerOff(bool) {}
func (ui *DarwinUI) IsSpeakerOff() bool { return false }

func (ui *DarwinUI) CameraPushRunning() bool {
	if ui.app.CamPusher == nil {
		return false
	}
	return ui.app.CamPusher.IsRunning()
}

// EvalUploadDirs 将设备目录列表发送到侧边栏（目标目录选择器，cgo 主线程 Eval）。
func (ui *DarwinUI) EvalUploadDirs(dirs []string) {
	b, _ := json.Marshal(dirs)
	cEvalSidebarJS(fmt.Sprintf("if(window.updateUploadDirs)updateUploadDirs(%s)", string(b)))
}
