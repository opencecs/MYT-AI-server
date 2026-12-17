//go:build windows

package main

import (
	"time"
	"unsafe"
)

// sdlAreaWndProc handles mouse events in the video rendering area.
func (ui *WindowsUI) sdlAreaWndProc(hwnd, msg, wParam, lParam uintptr) uintptr {
	if uint32(msg) == WM_ERASEBKGND {
		return 1
	}

	// WebView2 模式：resize player WebView
	if uint32(msg) == WM_SIZE {
		if ui.webChromium != nil {
			ui.webChromium.Resize()
		}
		return 0
	}

	if uint32(msg) == WM_DROPFILES {
		ui.handleDropFiles(wParam)
		return 0
	}

	switch uint32(msg) {
	case WM_PAINT:
		if d3d := ui.app.D3D11Ren.Load(); d3d != nil {
			// D3D11 owns this window — do NOT paint with GDI (causes green flash).
			// Just validate the rect so WM_PAINT stops firing.
			procValidateRect.Call(hwnd, 0)
		} else if ren := ui.app.Renderer.Load(); ren != nil {
			ui.renderGDI(ren)
			procValidateRect.Call(hwnd, 0)
		} else {
			// No renderer yet — paint background on SDL area. 本地模式等视频前用浅色底；
			// 公网 Web 模式没有本地 renderer，WebView 子窗口就位前这块会亮一下浅灰(≈白)，
			// 直接铺黑底，与加载动画深色背景无缝衔接，消除"先白"闪烁。
			bg := ui.hBrushLight
			if ui.app.WebURL != "" {
				bg = ui.hBrushBlack
			}
			type psStruct struct {
				Hdc uintptr; Erase int32; RcPaint struct{ Left, Top, Right, Bottom int32 }
				Restored int32; IncUpdate int32; RgbReserved [32]byte
			}
			var ps psStruct
			procBeginPaint.Call(hwnd, uintptr(unsafe.Pointer(&ps)))
			hdc := ps.Hdc
			if hdc != 0 {
				var rc struct{ Left, Top, Right, Bottom int32 }
				procGetClientRect.Call(hwnd, uintptr(unsafe.Pointer(&rc)))
				procFillRect.Call(hdc, uintptr(unsafe.Pointer(&rc)), bg)
				procEndPaint.Call(hwnd, uintptr(unsafe.Pointer(&ps)))
			} else {
				procValidateRect.Call(hwnd, 0)
			}
		}
		return 0
	}

	app := ui.app
	if uint32(msg) == WM_KILLFOCUS {
		if app.Keymap != nil {
			app.Keymap.releaseAllPublic()
		}
		if ui.kmAimLocked {
			ui.applyAimLockCursor(false)
		}
		return 0
	}
	if !app.CanControlInput() {
		if ui.kmAimLocked || (app.Keymap != nil && app.Keymap.AimLocked()) {
			if app.Keymap != nil {
				app.Keymap.SetAimLock(false)
			}
			ui.applyAimLockCursor(false)
		}
		switch uint32(msg) {
		case WM_LBUTTONDOWN, WM_MBUTTONDOWN, WM_RBUTTONDOWN, WM_LBUTTONDBLCLK:
			procSetFocus.Call(hwnd)
			return 0
		case WM_KEYDOWN, WM_SYSKEYDOWN:
			vk := int(wParam & 0xFFFF)
			if uint32(msg) == WM_SYSKEYDOWN && (vk == 0x73 || vk == 0x09) {
				break
			}
			// 不可控状态下仍允许 Esc / ~ / F9 脱困，绝不把鼠标困死在 ClipCursor 内
			if vk == 0x1B || vk == 0xC0 || vk == kmToggleVK {
				if app.Keymap != nil {
					app.Keymap.SetAimLock(false)
					if vk == kmToggleVK {
						app.Keymap.HandleVK(vk, true, getWin32Mods())
					}
				}
				ui.applyAimLockCursor(false)
			}
			return 0
		case WM_KEYUP, WM_SYSKEYUP:
			vk := int(wParam & 0xFFFF)
			if uint32(msg) == WM_SYSKEYUP && (vk == 0x73 || vk == 0x09) {
				break
			}
			return 0
		case WM_LBUTTONUP, WM_MBUTTONUP, WM_RBUTTONUP, WM_MOUSEMOVE, WM_MOUSELEAVE,
			WM_MOUSEWHEEL, WM_CHAR:
			return 0
		}
	}
	scaler := ui.activeScaler()
	if scaler == nil {
		ret, _, _ := procDefWindowProcW.Call(hwnd, msg, wParam, lParam)
		return ret
	}

	switch uint32(msg) {
	case WM_LBUTTONDOWN:
		if app.Keymap != nil && app.Keymap.HandleMouseButton(kmMouseLeft, true) {
			procSetFocus.Call(hwnd)
			return 0
		}
		if ctrl := app.Ctrl.Load(); ctrl != nil {
			x := int32(int16(lParam & 0xFFFF))
			y := int32(int16((lParam >> 16) & 0xFFFF))
			sx, sy, srcW, srcH, ok := scaler.ScaleMouseCoords(x, y)
			if ok {
				ui.sdlDragging = true
				ui.lastMoveX, ui.lastMoveY = sx, sy
				ui.hasLastMove = true
				ui.lastMoveAt = time.Now()
				if app.Keymap == nil || !app.Keymap.RouteRawMouseTouch("down", sx, sy, uint16(srcW), uint16(srcH)) {
					(*ctrl).Send(BuildMouseKey(true, MouseLeft, sx, sy, uint16(srcW), uint16(srcH)))
				}
			}
		}
		procSetFocus.Call(hwnd)
		return 0

	case WM_MBUTTONDOWN:
		if app.Keymap != nil && app.Keymap.HandleMouseButton(kmMouseMiddle, true) {
			procSetFocus.Call(hwnd)
			return 0
		}
		// 采集端 eventctrl.cpp 对 button==2(中键) 为空实现，跳过无效发包，仅置焦点
		procSetFocus.Call(hwnd)
		return 0

	case WM_LBUTTONUP:
		if app.Keymap != nil && app.Keymap.HandleMouseButton(kmMouseLeft, false) {
			return 0
		}
		ui.sdlDragging = false
		ui.hasLastMove = false
		if ctrl := app.Ctrl.Load(); ctrl != nil {
			x := int32(int16(lParam & 0xFFFF))
			y := int32(int16((lParam >> 16) & 0xFFFF))
			sx, sy, srcW, srcH, ok := scaler.ScaleMouseCoords(x, y)
			// Always send mouse-up, even if outside video area.
			if !ok && srcW > 0 && srcH > 0 {
				g := scaler.LBGeo()
				if g != nil {
					sx, sy, _ = scaleMouseCoords(x, y, g, srcW, srcH, scaler.IsRotated(), scaler.IsRotPortrait())
				}
				ok = srcW > 0 && srcH > 0
			}
			if ok {
				if app.Keymap == nil || !app.Keymap.RouteRawMouseTouch("up", sx, sy, uint16(srcW), uint16(srcH)) {
					(*ctrl).Send(BuildMouseKey(false, MouseLeft, sx, sy, uint16(srcW), uint16(srcH)))
				}
			}
		}
		return 0

	case WM_MBUTTONUP:
		if app.Keymap != nil && app.Keymap.HandleMouseButton(kmMouseMiddle, false) {
			return 0
		}
		return 0

	case WM_RBUTTONDOWN:
		if app.Keymap != nil && app.Keymap.HandleMouseButton(kmMouseRight, true) {
			procSetFocus.Call(hwnd)
			return 0
		}
		procSetFocus.Call(hwnd)
		return 0

	case WM_RBUTTONUP:
		if app.Keymap != nil && app.Keymap.HandleMouseButton(kmMouseRight, false) {
			return 0
		}
		// Right-click = Android Back
		if ctrl := app.Ctrl.Load(); ctrl != nil {
			(*ctrl).Send(BuildKeyCmd(CmdAndroidKey, KeyBack))
		}
		return 0

	case WM_XBUTTONDOWN:
		btn := kmMouseX1
		if (wParam>>16)&0xFFFF == 2 {
			btn = kmMouseX2
		}
		if app.Keymap != nil && app.Keymap.HandleMouseButton(btn, true) {
			procSetFocus.Call(hwnd)
			return 1
		}
		return 0

	case WM_XBUTTONUP:
		btn := kmMouseX1
		if (wParam>>16)&0xFFFF == 2 {
			btn = kmMouseX2
		}
		if app.Keymap != nil && app.Keymap.HandleMouseButton(btn, false) {
			return 1
		}
		return 0

	case WM_LBUTTONDBLCLK:
		if app.Keymap != nil && app.Keymap.HandleMouseButton(kmMouseLeft, true) {
			procSetFocus.Call(hwnd)
			return 0
		}
		if ctrl := app.Ctrl.Load(); ctrl != nil {
			x := int32(int16(lParam & 0xFFFF))
			y := int32(int16((lParam >> 16) & 0xFFFF))
			sx, sy, srcW, srcH, ok := scaler.ScaleMouseCoords(x, y)
			if ok {
				sw, sh := uint16(srcW), uint16(srcH)
				(*ctrl).Send(BuildMouseKey(true, MouseLeft, sx, sy, sw, sh))
				(*ctrl).Send(BuildMouseKey(false, MouseLeft, sx, sy, sw, sh))
				(*ctrl).Send(BuildMouseKey(true, MouseLeft, sx, sy, sw, sh))
				(*ctrl).Send(BuildMouseKey(false, MouseLeft, sx, sy, sw, sh))
			}
		}
		procSetFocus.Call(hwnd)
		return 0

	case WM_MOUSELEAVE:
		ui.sdlMouseTracking = false
		wasDragging := ui.sdlDragging
		ui.sdlDragging = false
		ui.hasLastMove = false
		// 仅在按下拖拽状态下移出窗口才补发抬起，避免每次鼠标划出画面都发冗余 LeftUp
		if wasDragging {
			if ctrl := app.Ctrl.Load(); ctrl != nil {
				srcW, srcH := scaler.SourceSize()
				if srcW > 0 && srcH > 0 {
					if app.Keymap == nil || !app.Keymap.RouteRawMouseTouch("up", 0, 0, uint16(srcW), uint16(srcH)) {
						(*ctrl).Send(BuildMouseKey(false, MouseLeft, 0, 0, uint16(srcW), uint16(srcH)))
					}
				}
			}
		}
		return 0

	case WM_MOUSEMOVE:
		// FPS 准星锁鼠态：以视频区中心计算增量驱动视角滑动并立即回中光标
		if ui.kmAimLocked && app.Keymap != nil {
			var rc struct{ Left, Top, Right, Bottom int32 }
			procGetClientRect.Call(hwnd, uintptr(unsafe.Pointer(&rc)))
			cx := (rc.Right - rc.Left) / 2
			cy := (rc.Bottom - rc.Top) / 2
			x := int32(int16(lParam & 0xFFFF))
			y := int32(int16((lParam >> 16) & 0xFFFF))
			dx := x - cx
			dy := y - cy
			if dx != 0 || dy != 0 {
				app.Keymap.HandleAimDelta(dx, dy)
				pt := struct{ X, Y int32 }{cx, cy}
				procClientToScreen.Call(hwnd, uintptr(unsafe.Pointer(&pt)))
				procSetCursorPos.Call(uintptr(pt.X), uintptr(pt.Y))
			}
			return 0
		}

		// MOBA 智能施法实时追踪鼠标在源画面上的万分比位置（零网络开销）
		if app.Keymap != nil {
			x := int32(int16(lParam & 0xFFFF))
			y := int32(int16((lParam >> 16) & 0xFFFF))
			if sx, sy, srcW, srcH, ok := scaler.ScaleMouseCoords(x, y); ok && srcW > 0 && srcH > 0 {
				app.Keymap.HandleMouseHoverPct(
					float64(sx)/float64(srcW)*kmRuneScale,
					float64(sy)/float64(srcH)*kmRuneScale,
				)
			}
		}

		if !ui.sdlMouseTracking {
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
			ui.sdlMouseTracking = true
		}
		// 采集端 evimp.cpp::mouseMove 会无条件向 Android 注入触摸移动事件，不检查按下态。
		// 非按下态悬停（MK_LBUTTON==0）直接过滤，彻底避免 500~1000Hz 鼠标晃动刷爆控制队列。
		const mkLButton = 0x0001
		if (wParam&mkLButton) == 0 && !ui.sdlDragging {
			return 0
		}
		if (wParam & mkLButton) == 0 {
			ui.sdlDragging = false
			ui.hasLastMove = false
			return 0
		}
		if ctrl := app.Ctrl.Load(); ctrl != nil {
			x := int32(int16(lParam & 0xFFFF))
			y := int32(int16((lParam >> 16) & 0xFFFF))
			sx, sy, srcW, srcH, ok := scaler.ScaleMouseCoords(x, y)
			if !ok {
				return 0
			}
			// 同坐标去重 + 8ms（120Hz）节流
			if ui.hasLastMove && sx == ui.lastMoveX && sy == ui.lastMoveY {
				return 0
			}
			now := time.Now()
			if ui.hasLastMove && now.Sub(ui.lastMoveAt) < 8*time.Millisecond {
				return 0
			}
			ui.lastMoveX, ui.lastMoveY = sx, sy
			ui.hasLastMove = true
			ui.lastMoveAt = now
			if app.Keymap == nil || !app.Keymap.RouteRawMouseTouch("move", sx, sy, uint16(srcW), uint16(srcH)) {
				state := uint8(wParam & 0xFF)
				(*ctrl).Send(BuildMouseMotion(state, 0, sx, sy, 0, 0, uint16(srcW), uint16(srcH)))
			}
		}
		return 0

	case WM_MOUSEWHEEL:
		ui.handleMouseWheel(wParam, lParam)
		return 0

	case WM_KEYDOWN, WM_KEYUP, WM_SYSKEYDOWN, WM_SYSKEYUP:
		vk := int(wParam & 0xFFFF)
		if (uint32(msg) == WM_SYSKEYDOWN || uint32(msg) == WM_SYSKEYUP) && (vk == 0x73 || vk == 0x09) {
			break
		}
		ui.handleWin32Keyboard(uint32(msg), wParam, lParam)
		return 0

	case WM_CHAR:
		ui.handleWin32Char(wParam)
		return 0

	case WM_SETCURSOR:
		if ui.kmAimLocked {
			procSetCursor.Call(0)
			return 1
		}
		hCursor, _, _ := procLoadCursorW.Call(0, IDC_ARROW)
		procSetCursor.Call(hCursor)
		return 1
	}

	ret, _, _ := procDefWindowProcW.Call(hwnd, msg, wParam, lParam)
	return ret
}

// wndClassExW/registerClass/createWnd/createWindows/initGDICache/sideWndProc
// 已拆分到 ui_windows_create.go
