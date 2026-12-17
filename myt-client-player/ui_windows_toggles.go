//go:build windows

package main

import (
	"os"
	"time"
	"unsafe"
)

// --- 窗口状态切换（置顶/全屏/旋转/侧栏/同步/填屏/视频源尺寸）---

func (ui *WindowsUI) ToggleTopmost() {
	newVal := !ui.app.Topmost.Load()
	ui.app.Topmost.Store(newVal)
	f := uintptr(HWND_NOTOPMOST)
	if newVal {
		f = uintptr(HWND_TOPMOST)
	}
	procSetWindowPos.Call(uintptr(ui.hParent), f, 0, 0, 0, 0, SWP_NOMOVE|SWP_NOSIZE)
	ui.syncStateToPanel()
}

func (ui *WindowsUI) ToggleFullscreen() {
	ui.mu.Lock()
	ui.fullscreen = !ui.fullscreen
	fs := ui.fullscreen
	ui.mu.Unlock()

	hwnd := uintptr(ui.hParent)
	if fs {
		var rect [4]int32
		procGetWindowRect.Call(hwnd, uintptr(unsafe.Pointer(&rect)))
		ui.fsRestoreRect = rect
		ui.fsRestoreRotated = ui.app.Rotated.Load()
		dwmDisable := int32(1)
		procDwmSetWindowAttribute.Call(hwnd, 3, uintptr(unsafe.Pointer(&dwmDisable)), 4)
		style, _, _ := procGetWindowLongW.Call(hwnd, uintptr(GWL_STYLE))
		procSetWindowLongW.Call(hwnd, uintptr(GWL_STYLE), style & ^uintptr(WS_OVERLAPPEDWINDOW))
		hMonitor, _, _ := procMonitorFromWindow.Call(hwnd, uintptr(MONITOR_DEFAULTTOPRIMARY))
		var monitorInfo struct {
			cbSize    uint32
			rcMonitor [4]int32
			rcWork    [4]int32
			dwFlags   uint32
		}
		monitorInfo.cbSize = uint32(unsafe.Sizeof(monitorInfo))
		procGetMonitorInfoW.Call(hMonitor, uintptr(unsafe.Pointer(&monitorInfo)))
		// 用 rcWork（工作区，排除任务栏）而非 rcMonitor（整屏）。投屏全屏保留任务栏可见，
		// 避免窗口底部 navBar/视频被任务栏遮挡。若任务栏已自动隐藏，rcWork≈rcMonitor 无影响。
		m := monitorInfo.rcWork
		procSetWindowPos.Call(hwnd, uintptr(HWND_TOPMOST),
			uintptr(m[0]), uintptr(m[1]), uintptr(m[2]-m[0]), uintptr(m[3]-m[1]),
			SWP_NOCOPYBITS|SWP_NOACTIVATE|SWP_FRAMECHANGED)
		ui.layoutChildren()
	} else {
		dwmDisable := int32(0)
		procDwmSetWindowAttribute.Call(hwnd, 3, uintptr(unsafe.Pointer(&dwmDisable)), 4)
		style, _, _ := procGetWindowLongW.Call(hwnd, uintptr(GWL_STYLE))
		procSetWindowLongW.Call(hwnd, uintptr(GWL_STYLE), style|uintptr(WS_OVERLAPPEDWINDOW))
		zOrder := uintptr(HWND_NOTOPMOST)
		if ui.app.Topmost.Load() {
			zOrder = uintptr(HWND_TOPMOST)
		}
		r := ui.fsRestoreRect
		rectW := r[2] - r[0]
		rectH := r[3] - r[1]
		procSetWindowPos.Call(hwnd, zOrder,
			uintptr(r[0]), uintptr(r[1]), uintptr(rectW), uintptr(rectH),
			SWP_NOCOPYBITS|SWP_NOACTIVATE|SWP_FRAMECHANGED)
		// 还原尺寸校正：全屏中旋转过（fsRestoreRotated ≠ 当前）时还原矩形形状与
		// 当前视频方向失配 → letterbox 大黑边。互换/收窄逻辑见 correctWindowShapeToVideo。
		ui.correctWindowShapeToVideo(ui.fsRestoreRotated != ui.app.Rotated.Load(), "fsRestore")
		ui.layoutChildren()
	}
	ui.syncStateToPanel()
}

func (ui *WindowsUI) ToggleRotate() {
	// 全屏/最大化:窗口尺寸固定,只翻内容方向不互换窗口(互换会把全屏窗口拽成小窗)。
	if ui.fillScreen() {
		// WebURL 模式仍走退出重开(主程序翻转 orientation)
		if ui.app.WebURL != "" {
			logf("[rotate] WebURL fullscreen, exiting with code %d to request reopen\n", ExitCodeRotate)
			os.Exit(ExitCodeRotate)
			return
		}
		ui.app.ToggleRotate()
		ui.layoutChildren()      // 无窗口 resize,手动触发 LBGeo 重算(否则映射用旧旋转几何)
		ui.repaintKeymapOverlay() // 键位标记立即按新几何重绘(不等 pump,否则标记留在旧位置)
		ui.syncStateToPanel()
		ui.showToast("画面已旋转", "全屏窗口尺寸保持不变", "", nil)
		return
	}
	// 防抖：500ms 内只处理一次旋转（WebView2 连续 resize 会崩溃）
	if ui.rotating {
		return
	}
	ui.rotating = true
	defer func() {
		time.AfterFunc(500*time.Millisecond, func() { ui.rotating = false })
	}()

	ui.app.ToggleRotate()

	// WebURL 模式：用特殊退出码通知主程序以翻转 orientation 重新打开
	if ui.app.WebURL != "" {
		logf("[rotate] WebURL mode, exiting with code %d to request reopen\n", ExitCodeRotate)
		os.Exit(ExitCodeRotate)
		return
	}

	ui.applyRotateWindowResize()
	ui.syncStateToPanel()
}

// clampVideoSizeKeepAspect 将视频区 (w, h) 等比内接到工作区上限 (maxW, maxH) 内；
// 若已知有效视频比例 (effW:effH)，确保结果严格贴合该比例，彻底杜绝单边截断出黑边。
func clampVideoSizeKeepAspect(w, h, effW, effH, maxW, maxH int32) (int32, int32) {
	if w <= 0 || h <= 0 {
		return w, h
	}
	if maxW > 0 && w > maxW || maxH > 0 && h > maxH {
		scale := 1.0
		if maxW > 0 && w > maxW {
			if s := float64(maxW) / float64(w); s < scale {
				scale = s
			}
		}
		if maxH > 0 && h > maxH {
			if s := float64(maxH) / float64(h); s < scale {
				scale = s
			}
		}
		w = int32(float64(w)*scale + 0.5)
		h = int32(float64(h)*scale + 0.5)
	}
	if effW > 0 && effH > 0 && w > 0 && h > 0 {
		// 内接对齐真实视频比例：绝不撑破 maxW/maxH
		if w*effH > h*effW {
			w = (h*effW + effH/2) / effH
		} else {
			h = (w*effH + effW/2) / effW
		}
		if maxW > 0 && w > maxW {
			w = maxW
			h = (w*effH + effW/2) / effW
		}
		if maxH > 0 && h > maxH {
			h = maxH
			w = (h*effW + effH/2) / effH
		}
	}
	if w < 1 {
		w = 1
	}
	if h < 1 {
		h = 1
	}
	return w, h
}

// computeRotatedVideoSize 计算旋转后的目标视频区尺寸：
// 1. 互换当前视频区宽高；2. 按真实视频有效比例 (effW:effH) 精准校准短边；
// 3. 非受控转横时保证舒适下限 comfortLandscapeVideoW；4. 等比内接到工作区，零黑边。
func computeRotatedVideoSize(oldVideoW, oldVideoH, effW, effH, maxVideoW, maxVideoH int32, controlled bool) (int32, int32) {
	newW, newH := oldVideoH, oldVideoW
	if newW <= 0 || newH <= 0 {
		return newW, newH
	}
	if effW > 0 && effH > 0 {
		if effW >= effH {
			// 转横屏：以宽度为基准，按真实视频比例算高度
			if !controlled && newW < comfortLandscapeVideoW {
				newW = comfortLandscapeVideoW
			}
			newH = (newW*effH + effW/2) / effW
		} else {
			// 转竖屏：以高度为基准，按真实视频比例算宽度
			newW = (newH*effW + effH/2) / effH
		}
	} else if !controlled && newW > newH && newW < comfortLandscapeVideoW {
		scale := float64(comfortLandscapeVideoW) / float64(newW)
		newW = comfortLandscapeVideoW
		newH = int32(float64(newH)*scale + 0.5)
	}
	return clampVideoSizeKeepAspect(newW, newH, effW, effH, maxVideoW, maxVideoH)
}

// applyRotateWindowResize 旋转落地后的窗口尺寸互换与视频比例对齐（手动/自动旋转共用）。
func (ui *WindowsUI) applyRotateWindowResize() {
	ui.ensureFrameChrome()

	var rcOld struct{ Left, Top, Right, Bottom int32 }
	procGetWindowRect.Call(uintptr(ui.hParent), uintptr(unsafe.Pointer(&rcOld)))
	oldW := rcOld.Right - rcOld.Left
	oldH := rcOld.Bottom - rcOld.Top
	sideW := ui.sideCollapsedW
	if ui.panelExpanded {
		sideW = ui.sideExpandedW
	}
	videoW := oldW - ui.frameChromeW - sideW
	videoH := oldH - ui.frameChromeH - ui.navBarHeight
	if videoW <= 0 || videoH <= 0 {
		return
	}

	effW, effH := ui.videoEffSize()
	var maxVideoW, maxVideoH int32
	if workW, workH, ok := ui.workArea(); ok {
		maxVideoW = workW - sideW - ui.frameChromeW
		maxVideoH = workH - ui.navBarHeight - ui.frameChromeH
	}
	newVideoW, newVideoH := computeRotatedVideoSize(videoW, videoH, effW, effH, maxVideoW, maxVideoH, ui.app.Controlled)

	ui.baseWinW = newVideoW + ui.sideCollapsedW
	ui.baseWinH = newVideoH + ui.navBarHeight
	frameW := newVideoW + sideW + ui.frameChromeW
	frameH := newVideoH + ui.navBarHeight + ui.frameChromeH

	// 同步 lastFitSrc，避免下一拍定时泵重复触发 fit
	if sw, sh := ui.videoSourceSize(); sw > 0 && sh > 0 {
		ui.lastFitSrc.w, ui.lastFitSrc.h, ui.lastFitSrc.rotated = sw, sh, ui.app.Rotated.Load()
	}

	logf("[winsz] handleSizing: %dx%d → %dx%d (rotate swap, video %dx%d → %dx%d, eff %dx%d)\n",
		oldW, oldH, frameW, frameH, videoW, videoH, newVideoW, newVideoH, effW, effH)
	procSetWindowPos.Call(uintptr(ui.hParent), 0,
		uintptr(rcOld.Left), uintptr(rcOld.Top), uintptr(frameW), uintptr(frameH), SWP_NOZORDER|SWP_NOMOVE)
}

func (ui *WindowsUI) TogglePanel(expand bool) {
	if ui.panelExpanded == expand {
		return
	}
	// 全屏/最大化:窗口尺寸固定,展开/收起只重排布局,不动窗口
	// (侧栏在全屏可见后,这里 SetWindowPos 会把全屏窗口拽成小窗、破坏全屏态)。
	if ui.fillScreen() {
		ui.panelExpanded = expand
		ui.panelDelta = 0
		ui.layoutChildren()
		ui.syncStateToPanel()
		if !expand && ui.hSdlArea != 0 {
			procSetFocus.Call(uintptr(ui.hSdlArea)) // 收起还焦点,F9 恢复可用
		}
		return
	}

	ui.ensureFrameChrome()
	ui.updateMatrixUIScale()

	var rc struct{ Left, Top, Right, Bottom int32 }
	procGetWindowRect.Call(uintptr(ui.hParent), uintptr(unsafe.Pointer(&rc)))
	oldW := rc.Right - rc.Left
	oldH := rc.Bottom - rc.Top

	var delta int32
	if expand {
		delta = ui.sideExpandedW - ui.sideCollapsedW
		if delta < 0 {
			delta = 0
		}
		ui.panelDelta = delta
	} else {
		if ui.panelDelta > 0 {
			delta = -ui.panelDelta
		} else {
			delta = -(ui.sideExpandedW - ui.sideCollapsedW)
		}
		ui.panelDelta = 0
	}

	// 只在窗口右侧精确增减面板宽度，保持窗口高度与左侧视频区宽高 100% 不动
	frameW := oldW + delta
	if frameW < 100 {
		frameW = 100
	}
	frameH := oldH

	ui.panelExpanded = expand
	// 同步回写基准客户区尺寸（收起态整客户区宽/高），避免与其他路径读到过期值
	collapsedClientW := frameW - ui.frameChromeW
	if expand {
		collapsedClientW -= ui.panelDelta
	}
	if collapsedClientW > 0 {
		ui.baseWinW = collapsedClientW
	}
	if ch := frameH - ui.frameChromeH; ch > 0 {
		ui.baseWinH = ch
	}

	procSetWindowPos.Call(uintptr(ui.hParent), 0,
		uintptr(rc.Left), uintptr(rc.Top), uintptr(frameW), uintptr(frameH), SWP_NOZORDER|SWP_NOMOVE)
	if !expand && ui.hSdlArea != 0 {
		procSetFocus.Call(uintptr(ui.hSdlArea)) // 收起还焦点:F9/键盘直通恢复可用
	}
	logf("[winsz] TogglePanel(expand=%v): %dx%d → %dx%d (delta=%d)\n", expand, oldW, oldH, frameW, frameH, delta)
}

func (ui *WindowsUI) SyncState() {
	ui.syncStateToPanel()
}

// fillScreen 返回窗口是否处于"填满屏幕"状态：显式全屏(ToggleFullscreen) 或系统最大化。
// 该状态下窗口尺寸由系统固定，播放器不得再通过 fit 去缩放窗口（否则用户点全屏后
// 窗口会被拽回/缩回，表现为"自动靠左"）。
// videoEffSize 当前视频有效显示尺寸（源尺寸按旋转态互换；无源返回 0）。
func (ui *WindowsUI) videoEffSize() (int32, int32) {
	w, h := ui.videoSourceSize()
	if w <= 0 || h <= 0 {
		return 0, 0
	}
	if ui.app.Rotated.Load() {
		return h, w
	}
	return w, h
}

// correctWindowShapeToVideo 校正当前窗口形状到视频方向（最大化/全屏还原后调用）。
// rotatedSinceEnter 为真（还原前的旋转态 ≠ 当前）→ 视频区互换（面积保持，与
// ToggleRotate 非全屏路径同语义）；否则仅收窄（只收不放）。差异 ≤2px 不调整防抖。
func (ui *WindowsUI) correctWindowShapeToVideo(rotatedSinceEnter bool, src string) {
	effW, effH := ui.videoEffSize()
	if effW <= 0 || effH <= 0 {
		return
	}
	var rc struct{ Left, Top, Right, Bottom int32 }
	procGetWindowRect.Call(uintptr(ui.hParent), uintptr(unsafe.Pointer(&rc)))
	rectW, rectH := rc.Right-rc.Left, rc.Bottom-rc.Top
	sideW := ui.sideCollapsedW
	if ui.panelExpanded {
		sideW = ui.sideExpandedW
	}
	videoW := rectW - ui.frameChromeW - sideW
	videoH := rectH - ui.frameChromeH - ui.navBarHeight
	if videoW <= 0 || videoH <= 0 {
		return
	}
	newW, newH := videoW, videoH
	if rotatedSinceEnter {
		newW, newH = videoH, videoW // 全屏/最大化中旋转过：互换保持面积
	}
	// 统一按当前视频方向等比校正 + 工作区内接（杜绝单边超屏幕破坏比例出黑边）
	var maxW, maxH int32
	if workW, workH, ok := ui.workArea(); ok {
		maxW = workW - sideW - ui.frameChromeW
		maxH = workH - ui.navBarHeight - ui.frameChromeH
	}
	newW, newH = clampVideoSizeKeepAspect(newW, newH, effW, effH, maxW, maxH)
	if abs32(newW-videoW) <= 2 && abs32(newH-videoH) <= 2 {
		return // 整数截断残余级差异，不动（防抖）
	}
	ui.baseWinW = newW + ui.sideCollapsedW
	ui.baseWinH = newH + ui.navBarHeight
	procSetWindowPos.Call(uintptr(ui.hParent), 0,
		uintptr(rc.Left), uintptr(rc.Top),
		uintptr(newW+sideW+ui.frameChromeW), uintptr(newH+ui.navBarHeight+ui.frameChromeH),
		SWP_NOZORDER|SWP_NOMOVE)
	logf("[winsz] %s 校正: video %dx%d → %dx%d\n", src, videoW, videoH, newW, newH)
}

func (ui *WindowsUI) fillScreen() bool {
	if ui.fullscreen {
		return true
	}
	if r, _, _ := procIsZoomed.Call(uintptr(ui.hParent)); r != 0 {
		return true
	}
	return false
}

func (ui *WindowsUI) videoSourceSize() (int32, int32) {
	if s := ui.activeScaler(); s != nil {
		return s.SourceSize()
	}
	// 公网投屏（WebURL）无本地 scaler，用页面汇报的视频真实尺寸来 fit 窗口比例。
	if ui.app.WebURL != "" {
		if w, h := ui.webVideoW.Load(), ui.webVideoH.Load(); w > 0 && h > 0 {
			return w, h
		}
	}
	return 0, 0
}
