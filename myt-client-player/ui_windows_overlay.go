//go:build windows

package main

// ui_windows_overlay.go — 投屏连接状态胶囊（hOverlay）与消息提示浮窗（hToast）。
//
// 全部采用 GDI+ + UpdateLayeredWindow (ULW_ALPHA) 逐像素抗锯齿渲染：
//   - 无锯齿圆角 + 多层柔和阴影 + 深色毛玻璃质感；
//   - Toast 按内容自适应紧凑尺寸（自动适配竖屏窄窗），带语义图标（成功/警告/错误/提示）
//     与内联交互按钮，点击可立即关闭。

import (
	"strings"
	"syscall"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
)

type paintStruct struct {
	Hdc         uintptr
	Erase       int32
	RcPaint     struct{ Left, Top, Right, Bottom int32 }
	Restored    int32
	IncUpdate   int32
	RgbReserved [32]byte
}

// layeredSurface 32-bit 预乘 ARGB 离屏缓冲，供 UpdateLayeredWindow 逐像素透明提交。
type layeredSurface struct {
	dc   uintptr
	bmp  uintptr
	old  uintptr
	bits unsafe.Pointer
	w, h int32
}

func (s *layeredSurface) ensure(w, h int32) bool {
	if w <= 0 || h <= 0 {
		return false
	}
	if s.dc != 0 && s.w == w && s.h == h {
		return true
	}
	s.free()
	screenDC, _, _ := procGetDC.Call(0)
	if screenDC == 0 {
		return false
	}
	defer procReleaseDC.Call(0, screenDC)
	dc, _, _ := procCreateCompatibleDC.Call(screenDC)
	if dc == 0 {
		return false
	}
	var bmi struct {
		Size          uint32
		Width, Height int32
		Planes        uint16
		BitCount      uint16
		Compression   uint32
		SizeImage     uint32
		XPels, YPels  int32
		ClrUsed       uint32
		ClrImportant  uint32
	}
	bmi.Size = uint32(unsafe.Sizeof(bmi))
	bmi.Width = w
	bmi.Height = -h
	bmi.Planes = 1
	bmi.BitCount = 32
	var bits unsafe.Pointer
	bmp, _, _ := procCreateDIBSection.Call(dc, uintptr(unsafe.Pointer(&bmi)), 0, uintptr(unsafe.Pointer(&bits)), 0, 0)
	if bmp == 0 || bits == nil {
		procDeleteDC.Call(dc)
		return false
	}
	old, _, _ := procSelectObject.Call(dc, bmp)
	s.dc, s.bmp, s.old, s.bits = dc, bmp, old, bits
	s.w, s.h = w, h
	return true
}

func (s *layeredSurface) clear() {
	if s.bits != nil && s.w > 0 && s.h > 0 {
		clear(unsafe.Slice((*byte)(s.bits), int(s.w)*int(s.h)*4))
	}
}

func (s *layeredSurface) commit(hwnd windows.HWND, x, y int32) {
	if hwnd == 0 || s.dc == 0 || s.w <= 0 || s.h <= 0 {
		return
	}
	screenDC, _, _ := procGetDC.Call(0)
	if screenDC == 0 {
		return
	}
	defer procReleaseDC.Call(0, screenDC)
	ptDst := struct{ X, Y int32 }{x, y}
	sz := struct{ CX, CY int32 }{s.w, s.h}
	ptSrc := struct{ X, Y int32 }{0, 0}
	blend := struct {
		BlendOp             byte
		BlendFlags          byte
		SourceConstantAlpha byte
		AlphaFormat         byte
	}{AC_SRC_OVER, 0, 255, AC_SRC_ALPHA}
	procUpdateLayeredWindow.Call(
		uintptr(hwnd),
		screenDC,
		uintptr(unsafe.Pointer(&ptDst)),
		uintptr(unsafe.Pointer(&sz)),
		s.dc,
		uintptr(unsafe.Pointer(&ptSrc)),
		0,
		uintptr(unsafe.Pointer(&blend)),
		ULW_ALPHA,
	)
}

func (s *layeredSurface) free() {
	if s.dc != 0 {
		procSelectObject.Call(s.dc, s.old)
		procDeleteObject.Call(s.bmp)
		procDeleteDC.Call(s.dc)
		s.dc, s.bmp, s.old, s.bits = 0, 0, 0, nil
		s.w, s.h = 0, 0
	}
}

// ─── 连接状态浮窗（hOverlay）──────────────────────────────────────────────────

// overlayFixedW 固定胶囊内容宽（只增不减，避免「连接中 → 等待画面 → 重试中」文字切换时左右抖动）。
var overlayFixedW int32

const (
	ovlShadowPad int32 = 10
	ovlPillH     int32 = 36
)

func screenPillMaxW() int32 {
	r1, _, _ := procGetSystemMetrics.Call(SM_CXFULLSCREEN)
	maxW := int32(r1) - 60
	if maxW < 140 {
		maxW = 140
	}
	return maxW
}

func cleanOverlayText(text string) string {
	s := strings.TrimSpace(text)
	s = strings.TrimPrefix(s, "▶")
	return strings.TrimSpace(s)
}

func (ui *WindowsUI) overlaySize(text string) (int32, int32) {
	const padX int32 = 46 // 左侧状态点 + 左右留白
	if overlayFixedW == 0 {
		overlayFixedW = 136
	}
	clean := cleanOverlayText(text)
	if clean != "" && ui.hFontOverlay != 0 {
		hdc, _, _ := procGetDC.Call(0)
		if hdc != 0 {
			oldFont, _, _ := procSelectObject.Call(hdc, ui.hFontOverlay)
			textPtr, _ := syscall.UTF16PtrFromString(clean)
			calcRc := struct{ Left, Top, Right, Bottom int32 }{0, 0, 0, 0}
			procDrawTextW.Call(hdc, uintptr(unsafe.Pointer(textPtr)), ^uintptr(0),
				uintptr(unsafe.Pointer(&calcRc)), DT_CALCRECT|DT_SINGLELINE)
			if oldFont != 0 {
				procSelectObject.Call(hdc, oldFont)
			}
			procReleaseDC.Call(0, hdc)
			textW := calcRc.Right + padX
			if maxW := screenPillMaxW(); textW > maxW {
				textW = maxW
			}
			if textW > overlayFixedW {
				overlayFixedW = textW
			}
		}
	}
	return overlayFixedW + ovlShadowPad*2, ovlPillH + ovlShadowPad*2
}

func (ui *WindowsUI) overlayWndProc(hwnd, msg, wParam, lParam uintptr) uintptr {
	switch uint32(msg) {
	case WM_ERASEBKGND:
		return 1
	case WM_PAINT:
		procValidateRect.Call(hwnd, 0)
		return 0
	case WM_SETCURSOR:
		curID := uintptr(IDC_ARROW)
		if ui.app.kicked.Load() {
			curID = 32649 // IDC_HAND
		}
		hc, _, _ := procLoadCursorW.Call(0, curID)
		procSetCursor.Call(hc)
		return 1
	case WM_LBUTTONDOWN:
		if ui.app.kicked.Load() {
			go ui.app.ManualReconnect()
		}
		return 0
	case WM_TIMER:
		if wParam == TIMER_OVERLAY_HIDE {
			if ui.app.Connected.Load() {
				procShowWindow.Call(hwnd, 0)
			}
			procKillTimer.Call(hwnd, TIMER_OVERLAY_HIDE)
		}
		return 0
	}
	ret, _, _ := procDefWindowProcW.Call(hwnd, msg, wParam, lParam)
	return ret
}

func (ui *WindowsUI) renderOverlay(x, y, winW, winH int32, rawText string) {
	if ui.hOverlay == 0 || !ui.ovlSurf.ensure(winW, winH) {
		return
	}
	ui.ovlSurf.clear()
	c := newGdipCanvas(ui.ovlSurf.dc)
	if c == nil {
		return
	}
	c.SetTextAntiAlias()

	text := cleanOverlayText(rawText)
	px := float32(ovlShadowPad)
	py := float32(ovlShadowPad)
	pw := float32(winW - ovlShadowPad*2)
	ph := float32(winH - ovlShadowPad*2)
	rad := ph / 2

	// 柔和多层阴影
	c.FillRoundRect(px, py+3.5, pw, ph, rad, 0x22000000)
	c.FillRoundRect(px, py+1.5, pw, ph, rad, 0x1A000000)

	// 深色毛玻璃胶囊底 + 细腻亮边
	c.FillRoundRect(px, py, pw, ph, rad, 0xE2101624)
	c.StrokeRoundRect(px+0.5, py+0.5, pw-1, ph-1, rad, 1.0, 0x2EFFFFFF, false)

	// 左侧状态圆点（断线/抢占/失败用琥珀橙，正常连接用晴空蓝）
	dotCol := uint32(0xFF38BDF8)
	dotHalo := uint32(0x3638BDF8)
	if ui.app.kicked.Load() || strings.Contains(text, "断开") || strings.Contains(text, "失败") || strings.Contains(text, "重连") || strings.Contains(text, "超时") {
		dotCol = 0xFFF59E0B
		dotHalo = 0x38F59E0B
	}
	tw, _ := c.MeasureText(text, pw-40, 12, false, false, true)
	contentW := 14 + tw
	startX := px + (pw-contentW)/2
	if startX < px+14 {
		startX = px + 14
	}
	dotCX := startX + 4
	dotCY := py + ph/2
	c.FillCircle(dotCX, dotCY, 6.5, dotHalo)
	c.FillCircle(dotCX, dotCY, 3.3, dotCol)
	c.DrawText(text, startX+14, py, pw-(startX-px)-24, ph, 12, false, false, 0xFFF8FAFC, gdipStringAlignNear, gdipStringAlignCenter, true)
	c.Close()

	ui.ovlSurf.commit(ui.hOverlay, x, y)
}

func (ui *WindowsUI) showOverlay(text string) {
	if ui.hOverlay == 0 {
		return
	}
	ui.mu.Lock()
	ui.overlayText = text
	ui.mu.Unlock()
	if text == "" {
		procShowWindow.Call(uintptr(ui.hOverlay), 0)
		return
	}
	ovlW, ovlH := ui.overlaySize(text)
	cx, cy, _ := ui.sdlAreaCenter()
	x := cx - ovlW/2
	y := cy - ovlH/2
	ui.overlayLastX = x
	ui.overlayLastY = y
	zOrder := uintptr(HWND_NOTOPMOST)
	if ui.app.Topmost.Load() {
		zOrder = uintptr(HWND_TOPMOST)
	}
	ui.renderOverlay(x, y, ovlW, ovlH, text)
	procSetWindowPos.Call(uintptr(ui.hOverlay), zOrder,
		uintptr(x), uintptr(y), uintptr(ovlW), uintptr(ovlH), SWP_SHOWWINDOW|SWP_NOACTIVATE)
}

func (ui *WindowsUI) handleFramePresented(allowDelay bool) {
	ui.app.firstFramePresented.Store(true)
	action, gen := ui.app.overlay.OnFramePresented(allowDelay)
	switch action {
	case overlayHideImmediate:
		ui.showOverlay("")
		ui.syncKeymapOverlayVis()
	case overlayHideDelayed:
		go func(expectGen uint64) {
			time.Sleep(500 * time.Millisecond)
			procPostMessageW.Call(uintptr(ui.hParent), WM_APP_HIDE_OVERLAY, uintptr(expectGen), 0)
		}(gen)
	}
}

func (ui *WindowsUI) presentD3D11(d3d *D3D11Renderer) {
	if d3d.Present() {
		ui.handleFramePresented(true)
	}
}

func (ui *WindowsUI) renderGDI(ren *Renderer) {
	if ren.RenderFrame() {
		ui.handleFramePresented(false)
	}
}

func (ui *WindowsUI) repositionOverlay() {
	ui.repositionKeymapOverlay()
	if ui.hOverlay == 0 {
		return
	}
	visRet, _, _ := procIsWindowVisible.Call(uintptr(ui.hOverlay))
	if int32(visRet&0xFFFF) == 0 {
		return
	}
	zOrder := uintptr(HWND_NOTOPMOST)
	if ui.app.Topmost.Load() {
		zOrder = uintptr(HWND_TOPMOST)
	}
	ovlW, ovlH := ui.overlaySize("")
	cx, cy, _ := ui.sdlAreaCenter()
	x := cx - ovlW/2
	y := cy - ovlH/2
	if x != ui.overlayLastX || y != ui.overlayLastY {
		ui.overlayLastX = x
		ui.overlayLastY = y
		procSetWindowPos.Call(uintptr(ui.hOverlay), zOrder,
			uintptr(x), uintptr(y), 0, 0, SWP_NOSIZE|SWP_NOACTIVATE)
		return
	}
	procSetWindowPos.Call(uintptr(ui.hOverlay), zOrder,
		0, 0, 0, 0, SWP_NOMOVE|SWP_NOSIZE|SWP_NOACTIVATE)
}

// ─── 消息提示 Toast（hToast）──────────────────────────────────────────────────

type toastTone int

const (
	toastToneInfo toastTone = iota
	toastToneSuccess
	toastToneWarn
	toastToneError
)

const toastShadowPad int32 = 12

func classifyToastTone(line1, line2 string) toastTone {
	all := line1 + " " + line2
	for _, kw := range []string{"失败", "不支持", "无效", "错误", "冲突", "异常"} {
		if strings.Contains(all, kw) {
			return toastToneError
		}
	}
	for _, kw := range []string{"跳过", "已关闭", "未连接", "未配置"} {
		if strings.Contains(all, kw) {
			return toastToneWarn
		}
	}
	for _, kw := range []string{"成功", "已保存", "已启用", "已导出", "已切换"} {
		if strings.Contains(all, kw) {
			return toastToneSuccess
		}
	}
	return toastToneInfo
}

func (ui *WindowsUI) sdlAreaBounds() (cx, cy, areaW, areaH int32) {
	var rc struct{ Left, Top, Right, Bottom int32 }
	procGetClientRect.Call(uintptr(ui.hSdlArea), uintptr(unsafe.Pointer(&rc)))
	var pt struct{ X, Y int32 }
	procClientToScreen.Call(uintptr(ui.hSdlArea), uintptr(unsafe.Pointer(&pt)))
	areaW = rc.Right - rc.Left
	areaH = rc.Bottom - rc.Top
	cx = pt.X + areaW/2
	cy = pt.Y + areaH/2
	return
}

func (ui *WindowsUI) toastWndProc(hwnd, msg, wParam, lParam uintptr) uintptr {
	switch uint32(msg) {
	case WM_ERASEBKGND:
		return 1
	case WM_PAINT:
		procValidateRect.Call(hwnd, 0)
		return 0
	case WM_SETCURSOR:
		curID := uintptr(IDC_ARROW)
		if ui.toastBtnHover {
			curID = 32649 // IDC_HAND
		}
		hc, _, _ := procLoadCursorW.Call(0, curID)
		procSetCursor.Call(hc)
		return 1
	case WM_MOUSEMOVE:
		if !ui.toastTracking {
			type trackMouseEvent struct {
				CbSize      uint32
				DwFlags     uint32
				HwndTrack   uintptr
				DwHoverTime uint32
			}
			var tme trackMouseEvent
			tme.CbSize = uint32(unsafe.Sizeof(tme))
			tme.DwFlags = 0x0002 // TME_LEAVE
			tme.HwndTrack = hwnd
			procTrackMouseEvent.Call(uintptr(unsafe.Pointer(&tme)))
			ui.toastTracking = true
		}
		x := int32(int16(lParam & 0xFFFF))
		y := int32(int16((lParam >> 16) & 0xFFFF))
		hov := ui.toastBtnRect.W > 0 && ui.toastBtnRect.Contains(x, y)
		if hov != ui.toastBtnHover {
			ui.toastBtnHover = hov
			ui.refreshToastVisual()
		}
		return 0
	case WM_MOUSELEAVE:
		ui.toastTracking = false
		if ui.toastBtnHover {
			ui.toastBtnHover = false
			ui.refreshToastVisual()
		}
		return 0
	case WM_LBUTTONDOWN:
		x := int32(int16(lParam & 0xFFFF))
		y := int32(int16((lParam >> 16) & 0xFFFF))
		ui.mu.Lock()
		btnClick := ui.toastBtnClick
		ui.mu.Unlock()
		if btnClick != nil && ui.toastBtnRect.W > 0 && ui.toastBtnRect.Contains(x, y) {
			procKillTimer.Call(hwnd, TIMER_TOAST_HIDE)
			procShowWindow.Call(hwnd, 0)
			btnClick()
			return 0
		}
		// 点击提示卡片其他区域立即轻盈关闭
		procKillTimer.Call(hwnd, TIMER_TOAST_HIDE)
		procShowWindow.Call(hwnd, 0)
		return 0
	case WM_TIMER:
		if wParam == TIMER_TOAST_HIDE {
			procShowWindow.Call(hwnd, 0)
			procKillTimer.Call(hwnd, TIMER_TOAST_HIDE)
		}
		return 0
	}
	ret, _, _ := procDefWindowProcW.Call(hwnd, msg, wParam, lParam)
	return ret
}

func (ui *WindowsUI) computeToastLayout(line1, line2, btnText string, areaW int32) (cardW, cardH, btnW int32) {
	maxCardW := int32(360)
	if areaW > 80 && areaW-20 < maxCardW {
		maxCardW = areaW - 20
	}
	if maxCardW < 200 {
		maxCardW = 200
	}

	// 估算按钮宽度
	if btnText != "" {
		bw, _ := kmLabelSize(btnText)
		btnW = bw + 20
		if btnW < 72 {
			btnW = 72
		}
		if btnW > 108 {
			btnW = 108
		}
	}

	// 估算主/副文本宽度
	w1, _ := kmLabelSize(line1)
	w2, _ := kmLabelSize(line2)
	textW := w1
	if w2 > textW {
		textW = w2
	}
	// 14左内距 + 26图标 + 10间距 + textW + (按钮区) + 16右内距
	cardW = 14 + 26 + 10 + textW + 18
	if btnW > 0 {
		cardW += 10 + btnW
	}
	if cardW < 196 {
		cardW = 196
	}
	if cardW > maxCardW {
		cardW = maxCardW
	}
	cardH = 56
	if line2 == "" {
		cardH = 44
	}
	return cardW, cardH, btnW
}

func (ui *WindowsUI) renderToast(x, y, cardW, cardH, btnW int32, line1, line2, btnText string) {
	winW := cardW + toastShadowPad*2
	winH := cardH + toastShadowPad*2
	if ui.hToast == 0 || !ui.toastSurf.ensure(winW, winH) {
		return
	}
	ui.toastSurf.clear()
	c := newGdipCanvas(ui.toastSurf.dc)
	if c == nil {
		return
	}
	c.SetTextAntiAlias()

	px := float32(toastShadowPad)
	py := float32(toastShadowPad)
	cw := float32(cardW)
	ch := float32(cardH)
	rad := float32(13)

	// 柔和多层投影（无裁切毛刺）
	c.FillRoundRect(px, py+4.5, cw, ch, rad, 0x24000000)
	c.FillRoundRect(px, py+2.0, cw, ch, rad, 0x1C000000)

	// 深色毛玻璃卡片主体 + 微亮玻璃边
	c.FillRoundRect(px, py, cw, ch, rad, 0xEC101624)
	c.StrokeRoundRect(px+0.5, py+0.5, cw-1, ch-1, rad, 1.0, 0x2CFFFFFF, false)

	// 左侧语义状态图标徽章（26×26 柔和半透明圆底 + 矢量图标）
	tone := classifyToastTone(line1, line2)
	var iconBg, iconFg uint32
	switch tone {
	case toastToneSuccess:
		iconBg, iconFg = 0x2B22C55E, 0xFF4ADE80
	case toastToneWarn:
		iconBg, iconFg = 0x2BF59E0B, 0xFFFBBF24
	case toastToneError:
		iconBg, iconFg = 0x2BF43F5E, 0xFFFB7185
	default:
		iconBg, iconFg = 0x2B38BDF8, 0xFF38BDF8
	}
	icx := px + 14 + 13
	icy := py + ch/2
	c.FillCircle(icx, icy, 13, iconBg)
	switch tone {
	case toastToneSuccess:
		// 矢量对勾 ✓
		c.DrawLine(icx-5.0, icy+0.2, icx-1.4, icy+3.8, 2.0, iconFg)
		c.DrawLine(icx-1.4, icy+3.8, icx+5.2, icy-3.4, 2.0, iconFg)
	case toastToneWarn, toastToneError:
		// 矢量叹号 !
		c.DrawLine(icx, icy-4.8, icx, icy+1.0, 2.0, iconFg)
		c.FillCircle(icx, icy+4.4, 1.3, iconFg)
	default:
		// 矢量信息 i
		c.FillCircle(icx, icy-4.2, 1.3, iconFg)
		c.DrawLine(icx, icy-0.8, icx, icy+4.8, 2.0, iconFg)
	}

	// 右侧可选内联操作按钮
	textLeft := px + 14 + 26 + 10
	textRight := px + cw - 14
	if btnText != "" && btnW > 0 {
		btnH := int32(28)
		bx := toastShadowPad + cardW - btnW - 12
		by := toastShadowPad + (cardH-btnH)/2
		ui.toastBtnRect = sideRect{X: bx, Y: by, W: btnW, H: btnH}
		btnBg := uint32(0xFF1677FF)
		if ui.toastBtnHover {
			btnBg = 0xFF2563EB
		}
		c.FillRoundRect(float32(bx), float32(by), float32(btnW), float32(btnH), 8, btnBg)
		c.DrawText(btnText, float32(bx), float32(by), float32(btnW), float32(btnH), 11, true, false, 0xFFFFFFFF, gdipStringAlignCenter, gdipStringAlignCenter, true)
		textRight = float32(bx) - 10
	} else {
		ui.toastBtnRect = sideRect{}
	}

	// 文本排布（自动单行/双行垂直居中）
	textW := textRight - textLeft
	if textW > 20 {
		if line2 != "" {
			c.DrawText(line1, textLeft, py+9, textW, 19, 12.2, true, false, 0xFFF8FAFC, gdipStringAlignNear, gdipStringAlignCenter, true)
			c.DrawText(line2, textLeft, py+29, textW, 17, 10.8, false, false, 0xFF94A3B8, gdipStringAlignNear, gdipStringAlignCenter, true)
		} else {
			c.DrawText(line1, textLeft, py, textW, ch, 12.2, true, false, 0xFFF8FAFC, gdipStringAlignNear, gdipStringAlignCenter, true)
		}
	}
	c.Close()

	ui.toastSurf.commit(ui.hToast, x, y)
}

func (ui *WindowsUI) refreshToastVisual() {
	if ui.hToast == 0 {
		return
	}
	visRet, _, _ := procIsWindowVisible.Call(uintptr(ui.hToast))
	if int32(visRet&0xFFFF) == 0 {
		return
	}
	ui.mu.Lock()
	line1, line2, btnText := ui.toastLine1, ui.toastLine2, ui.toastBtnText
	ui.mu.Unlock()
	cx, cy, areaW, areaH := ui.sdlAreaBounds()
	cardW, cardH, btnW := ui.computeToastLayout(line1, line2, btnText, areaW)
	winW := cardW + toastShadowPad*2
	winH := cardH + toastShadowPad*2
	toastX := cx - winW/2
	toastY := cy + areaH/2 - winH - 12
	ui.renderToast(toastX, toastY, cardW, cardH, btnW, line1, line2, btnText)
}

// clarityLevelNames 档位名（与侧栏 side_body.html 的 data-clarity 标签一致）。
var clarityLevelNames = map[int]struct{ name, desc string }{
	1: {"高清", "1.5 Mbps"},
	2: {"标清", "1.0 Mbps"},
	3: {"流畅", "0.8 Mbps"},
	4: {"原画", "0.9 Mbps"},
}

// showClarityToast 清晰度切换成功提示（UI 线程，经 WM_APP_CLARITY_TOAST 转发）。
func (ui *WindowsUI) showClarityToast(level int) {
	info, ok := clarityLevelNames[level]
	if !ok {
		return
	}
	ui.showToast("清晰度已切换", info.name+" · "+info.desc, "", nil)
}

func (ui *WindowsUI) showToast(line1, line2, btnText string, btnClick func()) {
	if ui.hToast == 0 {
		return
	}
	ui.mu.Lock()
	ui.toastLine1, ui.toastLine2, ui.toastBtnText = line1, line2, btnText
	ui.toastBtnClick = btnClick
	ui.mu.Unlock()
	ui.toastBtnHover = false

	cx, cy, areaW, areaH := ui.sdlAreaBounds()
	cardW, cardH, btnW := ui.computeToastLayout(line1, line2, btnText, areaW)
	winW := cardW + toastShadowPad*2
	winH := cardH + toastShadowPad*2
	toastX := cx - winW/2
	toastY := cy + areaH/2 - winH - 12

	ui.renderToast(toastX, toastY, cardW, cardH, btnW, line1, line2, btnText)
	procKillTimer.Call(uintptr(ui.hToast), TIMER_TOAST_HIDE)
	zOrder := uintptr(HWND_TOP)
	if ui.app.Topmost.Load() {
		zOrder = uintptr(HWND_TOPMOST)
	}
	procSetWindowPos.Call(uintptr(ui.hToast), zOrder, uintptr(toastX), uintptr(toastY), uintptr(winW), uintptr(winH), SWP_SHOWWINDOW|SWP_NOACTIVATE)
	dur := uintptr(3200)
	if btnText != "" {
		dur = 4500
	}
	procSetTimer.Call(uintptr(ui.hToast), TIMER_TOAST_HIDE, dur, 0)
}

func (ui *WindowsUI) repositionToast() {
	if ui.hToast == 0 {
		return
	}
	visRet, _, _ := procIsWindowVisible.Call(uintptr(ui.hToast))
	if int32(visRet&0xFFFF) == 0 {
		return
	}
	cx, cy, areaW, areaH := ui.sdlAreaBounds()
	ui.mu.Lock()
	line1, line2, btnText := ui.toastLine1, ui.toastLine2, ui.toastBtnText
	ui.mu.Unlock()
	cardW, cardH, _ := ui.computeToastLayout(line1, line2, btnText, areaW)
	winW := cardW + toastShadowPad*2
	winH := cardH + toastShadowPad*2
	toastX := cx - winW/2
	toastY := cy + areaH/2 - winH - 12
	zOrder := uintptr(HWND_TOP)
	if ui.app.Topmost.Load() {
		zOrder = uintptr(HWND_TOPMOST)
	}
	procSetWindowPos.Call(uintptr(ui.hToast), zOrder, uintptr(toastX), uintptr(toastY), 0, 0, SWP_NOSIZE|SWP_NOACTIVATE)
}
