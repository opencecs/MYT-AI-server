//go:build windows

package main

// keymap_overlay_windows.go — 键位映射编辑覆盖层会话控制(进入/退出、添加、绑定、删除、FPS 锁鼠光标)。
// GDI+ 半透明绘制与鼠标交互在 keymap_overlay_paint.go。

import (
	"strconv"
	"unsafe"
)

// kmOverlayProcCB 覆盖层窗口过程回调(包一层变量避免闭包逃逸)。
var kmOverlayProcCB uintptr

const (
	// WM_APP_KM_TOGGLE F9 切换后经 PostMessage 转 UI 线程弹 toast
	WM_APP_KM_TOGGLE = WM_USER + 17
	// IDC_CROSS 十字光标(放置语义)
	IDC_CROSS = 32515

	kmMarkerR   = 18 // 标记基础可视半径(客户端像素)
	kmHitR      = 26 // 命中判定半径
	kmSwipeEndR = 14 // 滑动终点手柄命中半径
	kmHandleR   = 9  // 摇杆/技能环缩放手柄半径
	kmDelHitR   = 13 // × 删除钮命中半径
)

// keymapOvlWndProc 覆盖层窗口过程。
func (ui *WindowsUI) keymapOvlWndProc(hwnd, msg, wParam, lParam uintptr) uintptr {
	switch uint32(msg) {
	case WM_ERASEBKGND:
		return 1
	case WM_PAINT:
		// UpdateLayeredWindow 模式下不走 GDI BeginPaint，仅校验避免重复 WM_PAINT
		procValidateRect.Call(hwnd, 0)
		return 0
	case WM_SETCURSOR:
		ui.mu.Lock()
		editing := ui.kmEditing
		hovKind := ui.kmHoverKind
		ui.mu.Unlock()
		if !editing {
			hCursor, _, _ := procLoadCursorW.Call(0, IDC_ARROW)
			procSetCursor.Call(hCursor)
			return 1
		}
		var curID uintptr = IDC_CROSS
		switch hovKind {
		case kmHitMain, kmHitSwipeEnd:
			curID = IDC_SIZEALL
		case kmHitResize:
			curID = IDC_SIZENWSE
		case kmHitDelete:
			curID = 32649 // IDC_HAND
		}
		hCursor, _, _ := procLoadCursorW.Call(0, curID)
		procSetCursor.Call(hCursor)
		return 1
	case WM_LBUTTONDOWN:
		ui.kmOnLButtonDown(int32(int16(lParam&0xFFFF)), int32(int16((lParam>>16)&0xFFFF)))
		return 0
	case WM_MOUSEMOVE:
		ui.kmOnMouseMove(int32(int16(lParam&0xFFFF)), int32(int16((lParam>>16)&0xFFFF)), (wParam&0x0001) != 0)
		return 0
	case WM_LBUTTONUP:
		procReleaseCapture.Call()
		ui.mu.Lock()
		ui.kmDragIdx = -1
		ui.kmDragB = false
		ui.kmDragResize = false
		ui.mu.Unlock()
		return 0
	case WM_RBUTTONUP:
		ui.kmOnRButton(int32(int16(lParam&0xFFFF)), int32(int16((lParam>>16)&0xFFFF)))
		return 0
	}
	ret, _, _ := procDefWindowProcW.Call(hwnd, msg, wParam, lParam)
	return ret
}

// applyAimLockCursor UI 线程控制 FPS 准星锁鼠：ClipCursor + 居中 + 隐藏光标 + HUD 提示。
func (ui *WindowsUI) applyAimLockCursor(locked bool) {
	if locked && ui.hSdlArea != 0 {
		var rc struct{ Left, Top, Right, Bottom int32 }
		procGetClientRect.Call(uintptr(ui.hSdlArea), uintptr(unsafe.Pointer(&rc)))
		tl := struct{ X, Y int32 }{rc.Left, rc.Top}
		br := struct{ X, Y int32 }{rc.Right, rc.Bottom}
		procClientToScreen.Call(uintptr(ui.hSdlArea), uintptr(unsafe.Pointer(&tl)))
		procClientToScreen.Call(uintptr(ui.hSdlArea), uintptr(unsafe.Pointer(&br)))
		if br.X-tl.X > 16 && br.Y-tl.Y > 16 {
			clip := struct{ Left, Top, Right, Bottom int32 }{tl.X + 4, tl.Y + 4, br.X - 4, br.Y - 4}
			procClipCursor.Call(uintptr(unsafe.Pointer(&clip)))
			cx := (tl.X + br.X) / 2
			cy := (tl.Y + br.Y) / 2
			procSetCursorPos.Call(uintptr(cx), uintptr(cy))
		}
		if !ui.kmCursorHidden {
			procShowCursor.Call(0)
			ui.kmCursorHidden = true
		}
		ui.kmAimLocked = true
		procSetFocus.Call(uintptr(ui.hSdlArea))
		ui.syncKeymapOverlayVis()
		return
	}

	ui.kmAimLocked = false
	procClipCursor.Call(0)
	if ui.kmCursorHidden {
		procShowCursor.Call(1)
		ui.kmCursorHidden = false
	}
	ui.syncKeymapOverlayVis()
}

// ─── 编辑会话控制(经 dispatchMessage 类型断言调用) ──────────────────────────

// KeymapSetEditing 进入/退出编辑模式(覆盖层显隐 + 工作副本生命周期)。
func (ui *WindowsUI) KeymapSetEditing(on bool) {
	if on && ui.app.Keymap != nil && ui.app.Keymap.AimLocked() {
		ui.app.Keymap.SetAimLock(false)
	}
	ui.mu.Lock()
	if on {
		if ui.kmWork == nil {
			work := ui.app.Keymap.activeProfileCopy()
			if work == nil {
				work = &KeymapProfile{Name: "未命名方案"}
			}
			ui.kmWork = work
		}
		ui.kmCaptureID = ""
		ui.kmCaptureSlot = -1
		ui.kmDragIdx = -1
		ui.kmDragB = false
		ui.kmDragResize = false
		ui.kmHoverIdx = -1
		ui.kmHoverKind = kmHitNone
		ui.kmEditing = true
		ui.mu.Unlock()
		ui.installKmWheelHook()
		ui.showKeymapOverlay()
	} else {
		work := ui.kmWork
		ui.kmWork = nil
		ui.kmEditing = false
		ui.kmSelID = ""
		ui.kmCaptureID = ""
		ui.kmCaptureSlot = -1
		ui.kmDragIdx = -1
		ui.kmDragB = false
		ui.kmDragResize = false
		ui.kmHoverIdx = -1
		ui.kmHoverKind = kmHitNone
		ui.mu.Unlock()
		ui.removeKmWheelHook()
		if work != nil {
			ui.app.Keymap.saveProfile(work)
		}
		ui.syncKeymapOverlayVis()
	}
	ui.EvalKeymapUI()
	ui.syncStateToPanel()
}

// KeymapAddEntry 添加一条映射（按游戏常用位智能错开摆放，随后拖动微调）。
func (ui *WindowsUI) KeymapAddEntry(typ string) {
	ui.mu.Lock()
	work := ui.kmWork
	if work == nil {
		ui.mu.Unlock()
		return
	}
	// 轻量错位，避免连点添加时全部叠死在同一坐标
	stagger := float64((len(work.Entries) % 5) * 320)
	en := KeymapEntry{ID: newKeymapID(), Type: typ, Scale: 1.0}
	enterCapture := true
	switch typ {
	case kmTypeDpad:
		en.Keys = []string{"KeyW", "KeyA", "KeyS", "KeyD"}
		en.R = 1150
		en.X, en.Y = 1650, 7550
		enterCapture = false
	case kmTypeAim:
		en.Keys = []string{"Backquote"}
		en.Sens = 1.0
		en.X, en.Y = 6200, 4400
		enterCapture = false
	case kmTypeFire:
		en.X, en.Y = 8450, 7350
		enterCapture = false
	case kmTypeSkill:
		en.Keys = []string{""}
		en.R = 1150
		en.SkillMode = "aim"
		en.CancelX, en.CancelY = 8950, 1650
		en.X, en.Y = 7400+stagger/2, 7600-stagger/2
	case kmTypeSwipe:
		en.Keys = []string{""}
		en.X, en.Y = 4200, 5000+stagger/2
		en.X2, en.Y2 = 5800, 5000+stagger/2
	case kmTypeAndroid:
		en.Keys = []string{""}
		en.Android = "back"
		en.X, en.Y = 4600+stagger, 4600+stagger/2
	default:
		en.Type = kmTypeTap
		en.Keys = []string{""}
		en.TapMode = "hold"
		en.X, en.Y = 4600+stagger, 4600+stagger/2
	}
	clampPct(&en.X)
	clampPct(&en.Y)
	work.Entries = append(work.Entries, en)
	ui.kmSelID = en.ID
	if enterCapture {
		ui.kmCaptureID = en.ID
		ui.kmCaptureSlot = -1
	} else {
		ui.kmCaptureID = ""
		ui.kmCaptureSlot = -1
	}
	ui.mu.Unlock()
	if enterCapture && ui.hSdlArea != 0 {
		procSetFocus.Call(uintptr(ui.hSdlArea))
	}
	ui.repaintKeymapOverlay()
	ui.EvalKeymapUI()
}

// KeymapAddTapAt 编辑态点击画面空白处：原地放置新点击键并立即等待按键绑定（雷电/MuMu 同款直觉）。
func (ui *WindowsUI) KeymapAddTapAt(pctX, pctY float64) {
	ui.mu.Lock()
	work := ui.kmWork
	if work == nil || !ui.kmEditing {
		ui.mu.Unlock()
		return
	}
	clampPct(&pctX)
	clampPct(&pctY)
	en := KeymapEntry{
		ID:      newKeymapID(),
		Type:    kmTypeTap,
		Keys:    []string{""},
		X:       pctX,
		Y:       pctY,
		TapMode: "hold",
		Scale:   1.0,
	}
	work.Entries = append(work.Entries, en)
	ui.kmSelID = en.ID
	ui.kmCaptureID = en.ID
	ui.kmCaptureSlot = -1
	ui.mu.Unlock()
	if ui.hSdlArea != 0 {
		procSetFocus.Call(uintptr(ui.hSdlArea))
	}
	ui.repaintKeymapOverlay()
	ui.EvalKeymapUI()
}

// KeymapBindCode 把捕获到的按键绑到选中条目。
func (ui *WindowsUI) KeymapBindCode(code string, slot int) {
	if code == "" {
		return
	}
	ui.mu.Lock()
	work := ui.kmWork
	if work == nil || ui.kmSelID == "" {
		ui.mu.Unlock()
		return
	}
	idx := ui.kmFindEntryLocked(work, ui.kmSelID)
	if idx < 0 {
		ui.mu.Unlock()
		return
	}
	en := &work.Entries[idx]
	if en.Type == kmTypeFire {
		ui.kmCaptureID = ""
		ui.kmCaptureSlot = -1
		ui.mu.Unlock()
		return
	}
	if en.Type == kmTypeDpad {
		pos := slot
		if pos < 0 || pos > 3 {
			pos = -1
			for i := 0; i < 4; i++ {
				if i >= len(en.Keys) {
					break
				}
				if en.Keys[i] == "" {
					pos = i
					break
				}
			}
			if pos < 0 {
				pos = 3
			}
		}
		for len(en.Keys) < 4 {
			en.Keys = append(en.Keys, "")
		}
		for i := range en.Keys {
			if en.Keys[i] == code {
				en.Keys[i] = ""
			}
		}
		en.Keys[pos] = code
	} else {
		if len(en.Keys) == 0 {
			en.Keys = []string{code}
		} else {
			en.Keys[0] = code
		}
	}
	ui.kmCaptureID = ""
	ui.kmCaptureSlot = -1
	ui.mu.Unlock()
	ui.repaintKeymapOverlay()
	ui.EvalKeymapUI()
}

// KeymapSetProp 修改选中条目属性(tapMode / android / r / size / sens / skillmode)。
func (ui *WindowsUI) KeymapSetProp(id, prop, val string) {
	ui.mu.Lock()
	work := ui.kmWork
	ok := false
	if work != nil {
		if idx := ui.kmFindEntryLocked(work, id); idx >= 0 {
			en := &work.Entries[idx]
			switch prop {
			case "tapmode":
				if val == "click" || val == "hold" {
					en.TapMode = val
					ok = true
				}
			case "skillmode":
				if val == "aim" || val == "instant" {
					en.SkillMode = val
					ok = true
				}
			case "android":
				for _, a := range kmAndroidKeys {
					if a == val {
						en.Android = val
						ok = true
					}
				}
			case "r":
				if fv, err := strconv.ParseFloat(val, 64); err == nil && fv >= 30 && fv <= 300 {
					en.R = fv * 10 // 滑杆值 30~300 → 万分比 300~3000
					ok = true
				}
			case "sens":
				if fv, err := strconv.ParseFloat(val, 64); err == nil && fv >= 20 && fv <= 300 {
					en.Sens = fv / 100.0 // 滑杆值 20~300 → 0.2~3.0
					ok = true
				}
			case "size":
				if fv, err := strconv.ParseFloat(val, 64); err == nil && fv >= 60 && fv <= 300 {
					en.Scale = fv / 100
					ok = true
				}
			}
		}
	}
	ui.mu.Unlock()
	if ok {
		ui.repaintKeymapOverlay()
		procSetTimer.Call(uintptr(ui.hParent), TIMER_KM_EVAL, 120, 0)
	}
}

// KeymapSetOpacity 侧边栏调整运行态按键提醒不透明度(20~100)。
func (ui *WindowsUI) KeymapSetOpacity(pct int) {
	if ui.app.Keymap != nil {
		ui.app.Keymap.setOpacity(pct)
	}
	ui.repaintKeymapOverlay()
}

// KeymapDeleteEntry 删除选中条目。
func (ui *WindowsUI) KeymapDeleteEntry(id string) {
	ui.mu.Lock()
	work := ui.kmWork
	if work != nil {
		for i := range work.Entries {
			if work.Entries[i].ID == id {
				work.Entries = append(work.Entries[:i], work.Entries[i+1:]...)
				break
			}
		}
	}
	if ui.kmSelID == id {
		ui.kmSelID = ""
	}
	if ui.kmCaptureID == id {
		ui.kmCaptureID = ""
		ui.kmCaptureSlot = -1
	}
	ui.kmHoverIdx = -1
	ui.kmHoverKind = kmHitNone
	ui.mu.Unlock()
	ui.repaintKeymapOverlay()
	ui.EvalKeymapUI()
}

// KeymapCancelEdit 取消编辑:丢弃工作副本,不保存。
func (ui *WindowsUI) KeymapCancelEdit() {
	ui.mu.Lock()
	ui.kmWork = nil
	ui.kmEditing = false
	ui.kmSelID = ""
	ui.kmCaptureID = ""
	ui.kmCaptureSlot = -1
	ui.kmDragIdx = -1
	ui.kmDragB = false
	ui.kmDragResize = false
	ui.kmHoverIdx = -1
	ui.kmHoverKind = kmHitNone
	ui.mu.Unlock()
	ui.removeKmWheelHook()
	ui.syncKeymapOverlayVis()
	ui.EvalKeymapUI()
}

// KeymapSelect 侧边栏列表选中条目。
func (ui *WindowsUI) KeymapSelect(id string) {
	ui.mu.Lock()
	ui.kmSelID = id
	ui.mu.Unlock()
	ui.repaintKeymapOverlay()
	ui.EvalKeymapUI()
}

// KeymapExported 导出完成 toast。
func (ui *WindowsUI) KeymapExported(path string) {
	name := path
	if idx := len(path) - 1; idx > 0 {
		for i := len(path) - 1; i >= 0; i-- {
			if path[i] == '\\' || path[i] == '/' {
				name = path[i+1:]
				break
			}
		}
	}
	ui.showToast("键位方案已导出", name, "", nil)
}

// KeymapWorkRenamed 预设重命名同步到编辑中的工作副本。
func (ui *WindowsUI) KeymapWorkRenamed(id, name string) {
	ui.mu.Lock()
	if ui.kmWork != nil && ui.kmWork.ID == id {
		ui.kmWork.Name = name
	}
	ui.mu.Unlock()
}

// KeymapPresetDeleted 预设删除后清理指向它的编辑会话。
func (ui *WindowsUI) KeymapPresetDeleted(id string) {
	ui.mu.Lock()
	hit := ui.kmWork != nil && ui.kmWork.ID == id
	if hit {
		ui.kmWork = nil
		ui.kmEditing = false
		ui.kmSelID = ""
		ui.kmCaptureID = ""
		ui.kmCaptureSlot = -1
		ui.kmDragIdx = -1
		ui.kmDragB = false
		ui.kmDragResize = false
	}
	ui.mu.Unlock()
	if hit {
		ui.removeKmWheelHook()
		ui.syncKeymapOverlayVis()
		ui.syncStateToPanel()
	}
}

// kmFindEntryLocked 按 id 查条目下标(调用方须持锁)。
func (ui *WindowsUI) kmFindEntryLocked(work *KeymapProfile, id string) int {
	for i := range work.Entries {
		if work.Entries[i].ID == id {
			return i
		}
	}
	return -1
}
