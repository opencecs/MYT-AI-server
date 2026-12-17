//go:build windows

package main

// keymap_overlay_paint.go — GDI+ 逐像素透明（UpdateLayeredWindow）键位覆盖层渲染与交互。
//
// 彻底淘汰旧版 GDI 色键（LWA_COLORKEY）无抗锯齿锯齿块：
//   - 32-bit ARGB 预乘离屏 DIB + GDI+ 全路径抗锯齿；
//   - 毛玻璃暗色键帽 + 按类型语义色描边 + 运行态按键高亮反馈 + 可调透明度（20%~100%）；
//   - 编辑态支持「点击画面空白处直接放置按键」「拖动调位」「滚轮调大小」「环手柄调半径」「右键删除」；
//   - FPS 视角锁定时顶部轻盈悬浮解锁提醒胶囊。

import (
	"encoding/json"
	"fmt"
	"math"
	"unsafe"

	"golang.org/x/sys/windows"
)

// GDI+ 键位视觉色盘（ARGB 0xAARRGGBB）
const (
	kmOvlScrimEdit  uint32 = 0x240A0E18 // 编辑态轻暗遮罩（兼做点击命中背景）
	kmOvlBarBg      uint32 = 0xDE0F1522 // 顶部浮条深色玻璃底
	kmOvlBarBorder  uint32 = 0x38FFFFFF // 浮条微亮描边
	kmOvlBarCapBdr  uint32 = 0xE638BDF8 // 改键捕获态亮蓝描边
	kmOvlCapFill    uint32 = 0xCC111827 // 键帽深色毛玻璃底
	kmOvlCapFillHi  uint32 = 0xE81E293B // 选中/悬停底
	kmOvlCapPress   uint32 = 0xF00EA5E9 // 运行态按下高亮底
	kmOvlTextMain   uint32 = 0xFFF8FAFC // 主文字近白
	kmOvlTextMuted  uint32 = 0xFFD1D5DB // 辅文字浅灰
	kmOvlShadow     uint32 = 0x60000000 // 柔和投影
	kmOvlSelHalo    uint32 = 0xE8FFFFFF // 选中白环
	kmOvlDelBg      uint32 = 0xEEEF4444 // 删除圆徽章红底
	kmOvlDelBgHov   uint32 = 0xFFDC2626 // 删除悬停深红

	// 按键类型语义主色
	kmColTap     uint32 = 0xFF38BDF8 // Sky Blue：点击
	kmColDpad    uint32 = 0xFF60A5FA // Soft Blue：WASD 摇杆
	kmColAim     uint32 = 0xFFF59E0B // Tactical Amber：FPS 准星视角
	kmColFire    uint32 = 0xFFFB7185 // Coral Red：FPS 左键开火
	kmColSkill   uint32 = 0xFFA78BFA // Violet：MOBA 智能施法
	kmColSwipe   uint32 = 0xFF34D399 // Emerald：定向滑动
	kmColAndroid uint32 = 0xFF2DD4BF // Teal：系统键

	kmShowFlag = 4 // SW_SHOWNOACTIVATE
)

// kmScaleAlpha 按百分比（20~100）缩放 ARGB 颜色的 alpha 通道。
func kmScaleAlpha(argb uint32, pct int) uint32 {
	if pct >= 100 {
		return argb
	}
	if pct < 10 {
		pct = 10
	}
	a := (argb >> 24) & 0xFF
	na := a * uint32(pct) / 100
	return (na << 24) | (argb & 0x00FFFFFF)
}

func kmTypeAccent(typ string) uint32 {
	switch typ {
	case kmTypeDpad:
		return kmColDpad
	case kmTypeAim:
		return kmColAim
	case kmTypeFire:
		return kmColFire
	case kmTypeSkill:
		return kmColSkill
	case kmTypeSwipe:
		return kmColSwipe
	case kmTypeAndroid:
		return kmColAndroid
	default:
		return kmColTap
	}
}

// createKeymapOverlay 注册窗口类并创建隐藏逐像素透明覆盖窗(createWindows 调用,UI 线程)。
func (ui *WindowsUI) createKeymapOverlay(hInst, hCursor uintptr) {
	kmOverlayProcCB = windows.NewCallback(ui.keymapOvlWndProc)
	registerClass("LgPlayerKeymapOvl", kmOverlayProcCB, hInst, 0, 0, 0, 0)
	cls, _ := windows.UTF16PtrFromString("LgPlayerKeymapOvl")
	h, _, _ := procCreateWindowExW.Call(
		WS_EX_TOOLWINDOW|WS_EX_LAYERED|WS_EX_NOACTIVATE,
		uintptr(unsafe.Pointer(cls)), 0, WS_POPUP, 0, 0, 100, 100,
		uintptr(ui.hParent), 0, hInst, 0)
	ui.hKMOverlay = windows.HWND(h)
}

func (ui *WindowsUI) ensureKmOverlayBuf(w, h int32) bool {
	if w <= 0 || h <= 0 {
		return false
	}
	if ui.kmMemDC != 0 && ui.kmBufW == w && ui.kmBufH == h {
		return true
	}
	ui.freeKmOverlayBuf()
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
	bmi.Height = -h // top-down DIB
	bmi.Planes = 1
	bmi.BitCount = 32
	var bits unsafe.Pointer
	bmp, _, _ := procCreateDIBSection.Call(dc, uintptr(unsafe.Pointer(&bmi)), 0, uintptr(unsafe.Pointer(&bits)), 0, 0)
	if bmp == 0 || bits == nil {
		procDeleteDC.Call(dc)
		return false
	}
	old, _, _ := procSelectObject.Call(dc, bmp)
	ui.kmMemDC, ui.kmMemBmp, ui.kmOldBmp, ui.kmBits = dc, bmp, old, bits
	ui.kmBufW, ui.kmBufH = w, h
	return true
}

func (ui *WindowsUI) freeKmOverlayBuf() {
	if ui.kmMemDC != 0 {
		procSelectObject.Call(ui.kmMemDC, ui.kmOldBmp)
		procDeleteObject.Call(ui.kmMemBmp)
		procDeleteDC.Call(ui.kmMemDC)
		ui.kmMemDC, ui.kmMemBmp, ui.kmOldBmp, ui.kmBits = 0, 0, 0, nil
		ui.kmBufW, ui.kmBufH = 0, 0
	}
}

// showKeymapOverlay 定位到视频区屏幕矩形并显示。
func (ui *WindowsUI) showKeymapOverlay() {
	if ui.hKMOverlay == 0 {
		return
	}
	ui.setKeymapOverlayPassthrough(false)
	ui.kmOvlLastW = 0 // 强制刷新
	ui.syncKeymapOverlayGeom()
	procShowWindow.Call(uintptr(ui.hKMOverlay), kmShowFlag)
	ui.renderKeymapOverlay()
}

// syncKeymapOverlayGeom 覆盖窗贴齐 sdlArea 客户区(屏幕坐标)。
func (ui *WindowsUI) syncKeymapOverlayGeom() {
	if ui.hKMOverlay == 0 || ui.hSdlArea == 0 {
		return
	}
	var rc struct{ Left, Top, Right, Bottom int32 }
	procGetClientRect.Call(uintptr(ui.hSdlArea), uintptr(unsafe.Pointer(&rc)))
	var pt struct{ X, Y int32 }
	procClientToScreen.Call(uintptr(ui.hSdlArea), uintptr(unsafe.Pointer(&pt)))
	w := rc.Right - rc.Left
	h := rc.Bottom - rc.Top
	if w <= 0 || h <= 0 {
		return
	}
	x, y := pt.X, pt.Y
	if x == ui.kmOvlLastX && y == ui.kmOvlLastY && w == ui.kmOvlLastW && h == ui.kmOvlLastH {
		return
	}
	ui.kmOvlLastX, ui.kmOvlLastY, ui.kmOvlLastW, ui.kmOvlLastH = x, y, w, h
	procSetWindowPos.Call(uintptr(ui.hKMOverlay), uintptr(HWND_TOP),
		uintptr(x), uintptr(y), uintptr(w), uintptr(h),
		SWP_SHOWWINDOW|SWP_NOACTIVATE)
	ui.renderKeymapOverlay()
}

// repositionKeymapOverlay 窗口移动/缩放时跟随。
func (ui *WindowsUI) repositionKeymapOverlay() {
	ui.mu.Lock()
	editing := ui.kmEditing
	ui.mu.Unlock()
	if editing || ui.kmAimLocked || ui.app.Keymap.uiHintsLocked() {
		ui.syncKeymapOverlayGeom()
	}
}

// setKeymapOverlayPassthrough 切换覆盖窗点击穿透（WS_EX_TRANSPARENT）。
func (ui *WindowsUI) setKeymapOverlayPassthrough(passthrough bool) {
	if ui.hKMOverlay == 0 {
		return
	}
	exStyle, _, _ := procGetWindowLongW.Call(uintptr(ui.hKMOverlay), GWL_EXSTYLE)
	if exStyle == 0 {
		return
	}
	want := exStyle
	if passthrough {
		want = exStyle | uintptr(WS_EX_TRANSPARENT)
	} else {
		want = exStyle & ^uintptr(WS_EX_TRANSPARENT)
	}
	if want != exStyle {
		procSetWindowLongW.Call(uintptr(ui.hKMOverlay), GWL_EXSTYLE, want)
		procSetWindowPos.Call(uintptr(ui.hKMOverlay), 0, 0, 0, 0, 0,
			SWP_NOMOVE|SWP_NOSIZE|SWP_NOZORDER|SWP_FRAMECHANGED)
	}
}

// syncKeymapOverlayVis 覆盖层显隐总控：
//   - 编辑态：显示（编辑样式 + 空白点击放键），接收鼠标；
//   - 运行态：引擎启用且按键提醒开，或 FPS 准星锁鼠中（展示顶部解锁 HUD）→ 显示并点击穿透；
//   - 其余：隐藏。
func (ui *WindowsUI) syncKeymapOverlayVis() {
	if ui.hKMOverlay == 0 {
		return
	}
	ui.mu.Lock()
	editing := ui.kmEditing
	ui.mu.Unlock()
	hints := ui.app.Keymap.uiHintsLocked()
	aimHUD := ui.kmAimLocked
	if editing || hints || aimHUD {
		ui.setKeymapOverlayPassthrough(!editing)
		ui.syncKeymapOverlayGeom()
		procShowWindow.Call(uintptr(ui.hKMOverlay), kmShowFlag)
		ui.renderKeymapOverlay()
	} else {
		procShowWindow.Call(uintptr(ui.hKMOverlay), 0)
	}
}

// KeymapHintsToggle 侧边栏「运行时显示按键提示」开关。
func (ui *WindowsUI) KeymapHintsToggle(on bool) {
	ui.app.Keymap.setHints(on)
	ui.syncKeymapOverlayVis()
	ui.EvalKeymapUI()
}

func (ui *WindowsUI) repaintKeymapOverlay() {
	if ui.hKMOverlay == 0 {
		return
	}
	ui.mu.Lock()
	editing := ui.kmEditing
	ui.mu.Unlock()
	if editing || ui.kmAimLocked || ui.app.Keymap.uiHintsLocked() {
		ui.renderKeymapOverlay()
	}
}

// ─── 几何换算:源万分比 ↔ 覆盖窗客户端像素(含 letterbox/旋转) ────────────────

func (ui *WindowsUI) kmPctToClient(pctX, pctY float64) (int32, int32, float64, bool) {
	scaler := ui.app.activeScaler()
	if scaler == nil {
		return 0, 0, 0, false
	}
	sw, sh := scaler.SourceSize()
	g := scaler.LBGeo()
	if g == nil || sw <= 0 || sh <= 0 || g.drawW <= 0 || g.drawH <= 0 {
		return 0, 0, 0, false
	}
	fx := pctX / kmRuneScale * float64(sw)
	fy := pctY / kmRuneScale * float64(sh)
	var relX, relY int32
	var scale float64
	switch {
	case scaler.IsRotated() && scaler.IsRotPortrait():
		relX = int32(fx * float64(g.drawW) / float64(sh))
		relY = int32(float64(g.drawH) - fy*float64(g.drawH)/float64(sw))
		scale = float64(g.drawW) / float64(sh)
	case scaler.IsRotated():
		relY = int32(fx * float64(g.drawH) / float64(sw))
		relX = int32(float64(g.drawW) - fy*float64(g.drawW)/float64(sh))
		scale = float64(g.drawH) / float64(sw)
	default:
		relX = int32(fx * float64(g.drawW) / float64(sw))
		relY = int32(fy * float64(g.drawH) / float64(sh))
		scale = float64(g.drawW) / float64(sw)
	}
	return g.offX + relX, g.offY + relY, scale, true
}

func (ui *WindowsUI) kmClientToPct(cx, cy int32) (float64, float64, bool) {
	scaler := ui.app.activeScaler()
	if scaler == nil {
		return 0, 0, false
	}
	sx, sy, sw, sh, ok := scaler.ScaleMouseCoords(cx, cy)
	if !ok || sw <= 0 || sh <= 0 {
		return 0, 0, false
	}
	return float64(sx) / float64(sw) * kmRuneScale,
		float64(sy) / float64(sh) * kmRuneScale, true
}

// ─── 鼠标交互 ────────────────────────────────────────────────────────────────

type kmHitKind int

const (
	kmHitNone kmHitKind = iota
	kmHitMain           // 主标记(拖动)
	kmHitSwipeEnd       // 滑动终点手柄
	kmHitDelete         // × 删除钮
	kmHitResize         // 摇杆/技能环缩放手柄
)

func (ui *WindowsUI) kmRingClientR(en *KeymapEntry) int32 {
	scaler := ui.app.activeScaler()
	if scaler == nil {
		return 48
	}
	sw, sh := scaler.SourceSize()
	_, _, scale, ok := ui.kmPctToClient(en.X, en.Y)
	if !ok {
		return 48
	}
	r := en.R
	if r <= 0 {
		r = 1000
	}
	cr := int32(r / kmRuneScale * float64(min32(sw, sh)) * scale)
	if cr < 22 {
		cr = 22
	}
	return cr
}

// kmDeletePos 返回编辑态 × 删除钮客户端坐标。
func (ui *WindowsUI) kmDeletePos(en *KeymapEntry) (int32, int32, bool) {
	x, y, scale, ok := ui.kmPctToClient(en.X, en.Y)
	if !ok {
		return 0, 0, false
	}
	switch en.Type {
	case kmTypeDpad, kmTypeSkill:
		r := ui.kmRingClientR(en)
		off := int32(float64(r) * 0.72)
		if off < 22 {
			off = 22
		}
		return x + off, y - off, true
	case kmTypeAim, kmTypeFire:
		s := kmCapScale(scale) * kmEntryScale(en)
		rad := int32(24 * s)
		if rad < 18 {
			rad = 18
		}
		return x + rad, y - rad, true
	default:
		label := kmEntryLabel(en)
		s := kmCapScale(scale) * kmEntryScale(en)
		pw, ph := kmPillSize(label, s)
		return x + int32(pw/2) + 2, y - int32(ph/2) - 2, true
	}
}

func (ui *WindowsUI) kmHitTestLocked(cx, cy int32) (int, kmHitKind) {
	work := ui.kmWork
	if work == nil {
		return -1, kmHitNone
	}
	// 1) × 删除钮优先（仅对当前已绘制 × 徽章的选中/悬停条目开放，避免不可见热区误删）
	for i := len(work.Entries) - 1; i >= 0; i-- {
		en := &work.Entries[i]
		if en.ID != ui.kmSelID && i != ui.kmHoverIdx {
			continue
		}
		if dx, dy, ok := ui.kmDeletePos(en); ok && dist2(dx, dy, cx, cy) <= kmDelHitR*kmDelHitR {
			return i, kmHitDelete
		}
	}
	// 2) 摇杆/技能环缩放手柄（右下 45°）
	for i := len(work.Entries) - 1; i >= 0; i-- {
		en := &work.Entries[i]
		if en.Type != kmTypeDpad && en.Type != kmTypeSkill {
			continue
		}
		x, y, _, ok := ui.kmPctToClient(en.X, en.Y)
		if !ok {
			continue
		}
		r := ui.kmRingClientR(en)
		hx, hy := x+int32(float64(r)*0.7071), y+int32(float64(r)*0.7071)
		if dist2(hx, hy, cx, cy) <= (kmHandleR+6)*(kmHandleR+6) {
			return i, kmHitResize
		}
	}
	// 3) 滑动终点手柄
	for i := len(work.Entries) - 1; i >= 0; i-- {
		en := &work.Entries[i]
		if en.Type != kmTypeSwipe {
			continue
		}
		if ex, ey, _, ok := ui.kmPctToClient(en.X2, en.Y2); ok && dist2(ex, ey, cx, cy) <= kmHitR*kmHitR {
			return i, kmHitSwipeEnd
		}
	}
	// 4) 主标记
	for i := len(work.Entries) - 1; i >= 0; i-- {
		en := &work.Entries[i]
		x, y, scale, ok := ui.kmPctToClient(en.X, en.Y)
		if !ok {
			continue
		}
		hitR := int32(kmHitR)
		if en.Type == kmTypeDpad {
			if r := ui.kmRingClientR(en); r > hitR {
				hitR = r
			}
		} else {
			s := kmCapScale(scale) * kmEntryScale(en)
			if sr := int32(22 * s); sr > hitR {
				hitR = sr
			}
		}
		if dist2(x, y, cx, cy) <= hitR*hitR {
			return i, kmHitMain
		}
	}
	return -1, kmHitNone
}

func (ui *WindowsUI) kmOnLButtonDown(cx, cy int32) {
	// 顶部提示浮条区忽略点击放置
	if cy < 44 {
		return
	}
	ui.mu.Lock()
	idx, kind := ui.kmHitTestLocked(cx, cy)
	if idx < 0 {
		// 点击画面空白处：若正在捕获改键则先取消捕获；否则原地放一个新「点击」键并立即等待绑定！
		wasCapturing := ui.kmCaptureID != ""
		ui.kmCaptureID = ""
		ui.kmCaptureSlot = -1
		ui.mu.Unlock()
		if wasCapturing {
			ui.repaintKeymapOverlay()
			ui.EvalKeymapUI()
			return
		}
		if px, py, ok := ui.kmClientToPct(cx, cy); ok {
			ui.KeymapAddTapAt(px, py)
		}
		return
	}

	en := &ui.kmWork.Entries[idx]
	switch kind {
	case kmHitDelete:
		delID := en.ID
		ui.mu.Unlock()
		ui.KeymapDeleteEntry(delID)
		return
	case kmHitResize:
		ui.kmSelID = en.ID
		ui.kmDragIdx = idx
		ui.kmDragB = false
		ui.kmDragResize = true
		ui.kmCaptureID = ""
		ui.kmCaptureSlot = -1
		ui.mu.Unlock()
		procSetCapture.Call(uintptr(ui.hKMOverlay))
		ui.repaintKeymapOverlay()
		ui.EvalKeymapUI()
		return
	case kmHitSwipeEnd:
		ui.kmSelID = en.ID
		ui.kmDragIdx = idx
		ui.kmDragB = true
		ui.kmDragResize = false
		ui.kmCaptureID = ""
		ui.kmCaptureSlot = -1
		ui.mu.Unlock()
		procSetCapture.Call(uintptr(ui.hKMOverlay))
		ui.repaintKeymapOverlay()
		ui.EvalKeymapUI()
		return
	default: // kmHitMain
		ui.kmSelID = en.ID
		ui.kmDragIdx = idx
		ui.kmDragB = false
		ui.kmDragResize = false
		// fire 无按键，dpad 点中心拖动不自动改键（改方向键走侧边栏 4 槽）；其余点中立即进入改键捕获
		if en.Type != kmTypeFire && en.Type != kmTypeDpad {
			ui.kmCaptureID = en.ID
			ui.kmCaptureSlot = -1
		} else {
			ui.kmCaptureID = ""
			ui.kmCaptureSlot = -1
		}
		ui.mu.Unlock()
		if ui.hSdlArea != 0 {
			procSetFocus.Call(uintptr(ui.hSdlArea))
		}
		procSetCapture.Call(uintptr(ui.hKMOverlay))
		ui.repaintKeymapOverlay()
		ui.EvalKeymapUI()
	}
}

func (ui *WindowsUI) kmOnMouseMove(cx, cy int32, lBtnDown bool) {
	ui.mu.Lock()
	// 防御：鼠标左键未按下时强制结束拖动，彻底杜绝任何情况下标记粘在光标上
	if !lBtnDown && ui.kmDragIdx >= 0 {
		ui.kmDragIdx = -1
		ui.kmDragB = false
		ui.kmDragResize = false
	}
	idx := ui.kmDragIdx
	dragB := ui.kmDragB
	dragResize := ui.kmDragResize
	work := ui.kmWork
	if idx < 0 || work == nil || idx >= len(work.Entries) {
		// 非拖动：更新悬停态以即时切换光标与显示悬停高亮
		hIdx, hKind := ui.kmHitTestLocked(cx, cy)
		changed := hIdx != ui.kmHoverIdx || hKind != ui.kmHoverKind
		ui.kmHoverIdx, ui.kmHoverKind = hIdx, hKind
		ui.mu.Unlock()
		if changed {
			ui.repaintKeymapOverlay()
		}
		return
	}
	en := &work.Entries[idx]
	if dragResize {
		// 拖动环缩放手柄 → 按圆心到鼠标距离反算万分比半径
		ox, oy, scale, ok := ui.kmPctToClient(en.X, en.Y)
		scaler := ui.app.activeScaler()
		if ok && scaler != nil && scale > 0 {
			sw, sh := scaler.SourceSize()
			minSide := float64(min32(sw, sh))
			if minSide > 0 {
				dist := math.Hypot(float64(cx-ox), float64(cy-oy))
				rPct := dist / scale / minSide * kmRuneScale
				if rPct < 300 {
					rPct = 300
				}
				if rPct > 3000 {
					rPct = 3000
				}
				en.R = rPct
			}
		}
		ui.mu.Unlock()
		ui.repaintKeymapOverlay()
		procSetTimer.Call(uintptr(ui.hParent), TIMER_KM_EVAL, 120, 0)
		return
	}
	px, py, ok := ui.kmClientToPct(cx, cy)
	if ok {
		if dragB {
			en.X2, en.Y2 = px, py
		} else {
			en.X, en.Y = px, py
		}
	}
	ui.mu.Unlock()
	if ok {
		ui.repaintKeymapOverlay()
	}
}

// kmOnWheel 滚轮缩放键帽大小（全局鼠标钩子或主窗口转发调用；cx/cy 已为覆盖窗客户区坐标）。
func (ui *WindowsUI) kmOnWheel(cx, cy int32, delta int32) {
	if ui.hKMOverlay == 0 {
		return
	}
	ui.mu.Lock()
	if !ui.kmEditing || ui.kmWork == nil {
		ui.mu.Unlock()
		return
	}
	idx, _ := ui.kmHitTestLocked(cx, cy)
	if idx < 0 {
		ui.mu.Unlock()
		return
	}
	en := &ui.kmWork.Entries[idx]
	if en.Scale == 0 {
		en.Scale = 1
	}
	en.Scale += float64(delta) / 1200.0
	if en.Scale < 0.6 {
		en.Scale = 0.6
	}
	if en.Scale > 3.0 {
		en.Scale = 3.0
	}
	ui.kmSelID = en.ID
	ui.mu.Unlock()
	ui.repaintKeymapOverlay()
	procSetTimer.Call(uintptr(ui.hParent), TIMER_KM_EVAL, 120, 0)
}

func (ui *WindowsUI) kmOnRButton(cx, cy int32) {
	ui.mu.Lock()
	idx, _ := ui.kmHitTestLocked(cx, cy)
	var delID string
	if idx >= 0 && ui.kmWork != nil {
		delID = ui.kmWork.Entries[idx].ID
		ui.kmWork.Entries = append(ui.kmWork.Entries[:idx], ui.kmWork.Entries[idx+1:]...)
		if ui.kmSelID == delID {
			ui.kmSelID = ""
		}
		if ui.kmCaptureID == delID {
			ui.kmCaptureID = ""
			ui.kmCaptureSlot = -1
		}
		ui.kmHoverIdx = -1
		ui.kmHoverKind = kmHitNone
	}
	ui.mu.Unlock()
	if delID != "" {
		ui.repaintKeymapOverlay()
		ui.EvalKeymapUI()
	}
}

func dist2(ax, ay, bx, by int32) int32 {
	dx, dy := ax-bx, ay-by
	return dx*dx + dy*dy
}

// ─── GDI+ UpdateLayeredWindow 绘制 ───────────────────────────────────────────

func (ui *WindowsUI) renderKeymapOverlay() {
	if ui.hKMOverlay == 0 || ui.hSdlArea == 0 {
		return
	}
	var rc struct{ Left, Top, Right, Bottom int32 }
	procGetClientRect.Call(uintptr(ui.hSdlArea), uintptr(unsafe.Pointer(&rc)))
	var ptDst struct{ X, Y int32 }
	procClientToScreen.Call(uintptr(ui.hSdlArea), uintptr(unsafe.Pointer(&ptDst)))
	w := rc.Right - rc.Left
	h := rc.Bottom - rc.Top
	if w <= 0 || h <= 0 {
		return
	}
	if !ui.ensureKmOverlayBuf(w, h) {
		return
	}

	// 清空 32-bit ARGB 像素为全透明（0x00000000）
	byteCount := int(w) * int(h) * 4
	clear(unsafe.Slice((*byte)(ui.kmBits), byteCount))

	c := newGdipCanvas(ui.kmMemDC)
	if c == nil {
		return
	}
	c.SetTextAntiAlias()

	ui.mu.Lock()
	editing := ui.kmEditing
	work := ui.kmWork
	selID := ui.kmSelID
	capID := ui.kmCaptureID
	capSlot := ui.kmCaptureSlot
	hovIdx := ui.kmHoverIdx
	hovKind := ui.kmHoverKind
	ui.mu.Unlock()

	if editing {
		// 编辑态轻暗遮罩：让键帽清晰突出且确保空白像素可接收鼠标点击放键
		c.FillRect(0, 0, float32(w), float32(h), kmOvlScrimEdit)
		ui.kmPaintEditBar(c, w, capID != "", capSlot)
		if work != nil {
			for i := range work.Entries {
				en := &work.Entries[i]
				sel := en.ID == selID
				hov := i == hovIdx
				delHov := hov && hovKind == kmHitDelete
				ui.kmPaintEntryGdip(c, en, sel, hov, delHov, true, false, 100, nil)
			}
		}
	} else {
		hintsOn := ui.app.Keymap.uiHintsLocked()
		opacity := ui.app.Keymap.uiOpacityLocked()
		pressed := ui.app.Keymap.PressedCodesSnapshot()
		if hintsOn {
			if prof := ui.app.Keymap.activeProfileCopy(); prof != nil {
				for i := range prof.Entries {
					en := &prof.Entries[i]
					isDown := kmEntryPressed(en, pressed)
					ui.kmPaintEntryGdip(c, en, false, false, false, false, isDown, opacity, pressed)
				}
			}
		}
		// FPS 准星锁鼠 HUD 胶囊
		if ui.kmAimLocked {
			ui.kmPaintAimLockHUD(c, w)
		}
	}
	c.Close()

	// 提交到 Layered 窗口（ULW_ALPHA 逐像素预乘透明度）
	screenDC, _, _ := procGetDC.Call(0)
	if screenDC == 0 {
		return
	}
	defer procReleaseDC.Call(0, screenDC)
	sz := struct{ CX, CY int32 }{w, h}
	ptSrc := struct{ X, Y int32 }{0, 0}
	blend := struct {
		BlendOp             byte
		BlendFlags          byte
		SourceConstantAlpha byte
		AlphaFormat         byte
	}{AC_SRC_OVER, 0, 255, AC_SRC_ALPHA}
	procUpdateLayeredWindow.Call(
		uintptr(ui.hKMOverlay),
		screenDC,
		uintptr(unsafe.Pointer(&ptDst)),
		uintptr(unsafe.Pointer(&sz)),
		ui.kmMemDC,
		uintptr(unsafe.Pointer(&ptSrc)),
		0,
		uintptr(unsafe.Pointer(&blend)),
		ULW_ALPHA,
	)
}

func kmEntryPressed(en *KeymapEntry, pressed map[string]bool) bool {
	if len(pressed) == 0 {
		return false
	}
	if en.Type == kmTypeFire {
		return pressed[kmMouseLeft]
	}
	for _, k := range en.Keys {
		if k != "" && pressed[k] {
			return true
		}
	}
	return false
}

// kmPaintEditBar 编辑态顶部玻璃提示浮条。
func (ui *WindowsUI) kmPaintEditBar(c *gdipCanvas, w int32, capturing bool, capSlot int) {
	hintText := "编辑模式 · 点击画面空白处直接放键 · 拖动调位 · 滚轮调大小 · 右键删除"
	borderCol := kmOvlBarBorder
	dotCol := kmColTap
	if capturing {
		slotName := ""
		switch capSlot {
		case 0:
			slotName = "(上)"
		case 1:
			slotName = "(左)"
		case 2:
			slotName = "(下)"
		case 3:
			slotName = "(右)"
		}
		hintText = "等待按键" + slotName + " · 按键盘任意键完成绑定 · Esc 取消"
		borderCol = kmOvlBarCapBdr
		dotCol = kmColAim
	}
	barW := float32(w) - 24
	if barW > 520 {
		barW = 520
	}
	if barW < 180 {
		barW = float32(w) - 8
	}
	bx := (float32(w) - barW) / 2
	by := float32(10)
	bh := float32(30)
	c.FillRoundRect(bx+1, by+2, barW, bh, 15, kmOvlShadow)
	c.FillRoundRect(bx, by, barW, bh, 15, kmOvlBarBg)
	c.StrokeRoundRect(bx+0.5, by+0.5, barW-1, bh-1, 15, 1.2, borderCol, false)
	c.FillCircle(bx+14, by+bh/2, 4, dotCol)
	c.DrawText(hintText, bx+24, by, barW-34, bh, 11, false, false, kmOvlTextMain, gdipStringAlignNear, gdipStringAlignCenter, true)
}

// kmPaintAimLockHUD FPS 视角锁定顶部微胶囊。
func (ui *WindowsUI) kmPaintAimLockHUD(c *gdipCanvas, w int32) {
	keyLbl := ui.app.Keymap.AimToggleKeyLabel()
	text := fmt.Sprintf("视角已锁定 · 按 %s 或 Esc 解锁鼠标", keyLbl)
	barW := float32(236)
	if float32(w)-16 < barW {
		barW = float32(w) - 16
	}
	bx := (float32(w) - barW) / 2
	by := float32(10)
	bh := float32(26)
	c.FillRoundRect(bx, by, barW, bh, 13, 0xCC0F1522)
	c.StrokeRoundRect(bx+0.5, by+0.5, barW-1, bh-1, 13, 1, 0x99F59E0B, false)
	c.FillCircle(bx+13, by+bh/2, 3.5, kmColAim)
	c.DrawText(text, bx+22, by, barW-30, bh, 10.5, true, false, kmOvlTextMain, gdipStringAlignNear, gdipStringAlignCenter, true)
}

// kmPaintEntryGdip 用 GDI+ 绘制单个游戏键位标记。
func (ui *WindowsUI) kmPaintEntryGdip(c *gdipCanvas, en *KeymapEntry, sel, hov, delHov, editing, isDown bool, opacity int, pressed map[string]bool) {
	x, y, scale, ok := ui.kmPctToClient(en.X, en.Y)
	if !ok {
		return
	}
	fx, fy := float32(x), float32(y)
	accent := kmTypeAccent(en.Type)

	switch en.Type {
	case kmTypeDpad:
		ui.kmPaintDpadGdip(c, en, fx, fy, scale, sel, hov, delHov, editing, opacity, pressed)
	case kmTypeAim:
		ui.kmPaintAimGdip(c, en, fx, fy, scale, sel, hov, delHov, editing, ui.kmAimLocked, opacity)
	case kmTypeFire:
		ui.kmPaintFireGdip(c, en, fx, fy, scale, sel, hov, delHov, editing, isDown, opacity)
	case kmTypeSkill:
		ui.kmPaintSkillGdip(c, en, fx, fy, scale, sel, hov, delHov, editing, isDown, opacity)
	case kmTypeSwipe:
		ui.kmPaintSwipeGdip(c, en, fx, fy, scale, sel, hov, delHov, editing, isDown, opacity)
	default: // tap & android
		ui.kmPaintPillGdip(c, kmEntryLabel(en), fx, fy, kmCapScale(scale)*kmEntryScale(en), accent, sel, hov, editing, isDown, opacity)
		if editing && (sel || hov) {
			if dx, dy, ok := ui.kmDeletePos(en); ok {
				ui.kmPaintDeleteBadge(c, float32(dx), float32(dy), delHov)
			}
		}
	}
}

// kmPillSize 计算键帽胶囊宽高（绘制与删除钮/命中检测共用，保证像素对齐）。
func kmPillSize(label string, s float64) (float32, float32) {
	if s < 0.72 {
		s = 0.72
	}
	tw, _ := kmLabelSize(label)
	pw := float32(tw)*float32(s) + float32(20*s)
	ph := float32(32 * s)
	if ph < 26 {
		ph = 26
	}
	if pw < ph {
		pw = ph
	}
	return pw, ph
}

// kmPaintPillGdip 绘制高质感毛玻璃圆角键帽（支持高亮与阴影）。
func (ui *WindowsUI) kmPaintPillGdip(c *gdipCanvas, label string, cx, cy float32, s float64, accent uint32, sel, hov, editing, isDown bool, opacity int) {
	if s < 0.72 {
		s = 0.72
	}
	fs := float32(13.5 * s)
	if fs < 11 {
		fs = 11
	}
	if fs > 26 {
		fs = 26
	}
	pw, ph := kmPillSize(label, s)
	rad := ph / 2
	lx, ty := cx-pw/2, cy-ph/2

	// 柔和投影
	c.FillRoundRect(lx, ty+1.8, pw, ph, rad, kmScaleAlpha(kmOvlShadow, opacity))

	// 选中外白环
	if sel {
		c.StrokeRoundRect(lx-2.5, ty-2.5, pw+5, ph+5, rad+2.5, 2.0, kmOvlSelHalo, false)
	}

	fill := kmOvlCapFill
	border := accent
	strokeW := float32(1.8)
	if isDown {
		fill = kmOvlCapPress
		border = 0xFFFFFFFF
		strokeW = 2.2
	} else if sel || hov {
		fill = kmOvlCapFillHi
		strokeW = 2.2
	}
	c.FillRoundRect(lx, ty, pw, ph, rad, kmScaleAlpha(fill, opacity))
	c.StrokeRoundRect(lx+0.5, ty+0.5, pw-1, ph-1, rad, strokeW, kmScaleAlpha(border, opacity), false)
	c.DrawText(label, lx, ty, pw, ph, fs, true, false, kmScaleAlpha(kmOvlTextMain, opacity), gdipStringAlignCenter, gdipStringAlignCenter, true)
}

// kmPaintDpadGdip 绘制精致的八方向虚拟摇杆（透亮轮盘 + 四向键帽 + 右下角缩放手柄）。
func (ui *WindowsUI) kmPaintDpadGdip(c *gdipCanvas, en *KeymapEntry, cx, cy float32, scale float64, sel, hov, delHov, editing bool, opacity int, pressed map[string]bool) {
	r := float32(ui.kmRingClientR(en))
	ringFill := kmScaleAlpha(0x28111827, opacity)
	ringBdr := kmScaleAlpha(0xB860A5FA, opacity)
	if sel {
		ringBdr = kmOvlSelHalo
		ringFill = 0x3A1E3A8A
	}
	// 外轮盘底 + 边环 + 内辅助十字
	c.FillCircle(cx, cy, r, ringFill)
	c.StrokeCircle(cx, cy, r, 2.0, ringBdr)
	c.StrokeCircleDashed(cx, cy, r*0.58, 1.1, kmScaleAlpha(0x4C93C5FD, opacity))
	c.DrawLine(cx-r*0.24, cy, cx+r*0.24, cy, 1.3, kmScaleAlpha(0x55FFFFFF, opacity))
	c.DrawLine(cx, cy-r*0.24, cx, cy+r*0.24, 1.3, kmScaleAlpha(0x55FFFFFF, opacity))
	c.FillCircle(cx, cy, 5.0, kmScaleAlpha(kmColDpad, opacity))

	// 四向键帽（W 上 / A 左 / S 下 / D 右）
	dirs := [4][2]float32{{0, -1}, {-1, 0}, {0, 1}, {1, 0}}
	dist := r * 0.66
	capScale := kmCapScale(scale) * kmEntryScale(en) * 0.84
	for i, d := range dirs {
		kx := cx + d[0]*dist
		ky := cy + d[1]*dist
		label := "·"
		keyDown := false
		if i < len(en.Keys) && en.Keys[i] != "" {
			label = keyDisplayName(en.Keys[i])
			keyDown = !editing && pressed[en.Keys[i]]
		}
		ui.kmPaintPillGdip(c, label, kx, ky, capScale, kmColDpad, false, false, false, keyDown, opacity)
	}

	if editing {
		// 右下 45° 缩放手柄
		hx, hy := cx+r*0.7071, cy+r*0.7071
		c.FillCircle(hx, hy, 8.0, 0xEEFFFFFF)
		c.FillCircle(hx, hy, 5.5, kmColDpad)
		if sel || hov {
			if dx, dy, ok := ui.kmDeletePos(en); ok {
				ui.kmPaintDeleteBadge(c, float32(dx), float32(dy), delHov)
			}
		}
	}
}

// kmPaintAimGdip 绘制 FPS 准星视角标记（吃鸡战术十字瞄准镜 + 切换键胶囊）。
func (ui *WindowsUI) kmPaintAimGdip(c *gdipCanvas, en *KeymapEntry, cx, cy float32, scale float64, sel, hov, delHov, editing, locked bool, opacity int) {
	s := float32(kmCapScale(scale) * kmEntryScale(en))
	if s < 0.85 {
		s = 0.85
	}
	rad := 23 * s
	col := kmColAim
	if locked {
		col = 0xFFFBBF24
	}
	if sel {
		c.StrokeCircle(cx, cy, rad+4, 2.2, kmOvlSelHalo)
	}
	c.FillCircle(cx, cy, rad, kmScaleAlpha(0xB4111827, opacity))
	c.StrokeCircle(cx, cy, rad, 2.2, kmScaleAlpha(col, opacity))
	// 战术十字刻度线
	tickIn := rad * 0.48
	tickOut := rad * 1.28
	tCol := kmScaleAlpha(col, opacity)
	c.DrawLine(cx, cy-tickOut, cx, cy-tickIn, 2.2, tCol)
	c.DrawLine(cx, cy+tickIn, cx, cy+tickOut, 2.2, tCol)
	c.DrawLine(cx-tickOut, cy, cx-tickIn, cy, 2.2, tCol)
	c.DrawLine(cx+tickIn, cy, cx+tickOut, cy, 2.2, tCol)
	c.FillCircle(cx, cy, 3.0*s, kmScaleAlpha(0xFFFFFFFF, opacity))

	// 下方切换键胶囊（如 ~）
	lbl := "~"
	if len(en.Keys) > 0 && en.Keys[0] != "" {
		lbl = keyDisplayName(en.Keys[0])
	}
	pw := float32(38 * s)
	if len(lbl) > 2 {
		pw = float32(54 * s)
	}
	ph := float32(21 * s)
	if ph < 19 {
		ph = 19
	}
	py := cy + rad + 5
	c.FillRoundRect(cx-pw/2, py, pw, ph, ph/2, kmScaleAlpha(kmOvlCapFill, opacity))
	c.StrokeRoundRect(cx-pw/2+0.5, py+0.5, pw-1, ph-1, ph/2, 1.4, tCol, false)
	c.DrawText(lbl, cx-pw/2, py, pw, ph, 11.5*s, true, false, kmScaleAlpha(kmOvlTextMain, opacity), gdipStringAlignCenter, gdipStringAlignCenter, true)

	if editing && (sel || hov) {
		if dx, dy, ok := ui.kmDeletePos(en); ok {
			ui.kmPaintDeleteBadge(c, float32(dx), float32(dy), delHov)
		}
	}
}

// kmPaintFireGdip 绘制 FPS 左键开火标记（珊瑚红靶心 + 左键字样）。
func (ui *WindowsUI) kmPaintFireGdip(c *gdipCanvas, en *KeymapEntry, cx, cy float32, scale float64, sel, hov, delHov, editing, isDown bool, opacity int) {
	s := float32(kmCapScale(scale) * kmEntryScale(en))
	if s < 0.85 {
		s = 0.85
	}
	rad := 23 * s
	if sel {
		c.StrokeCircle(cx, cy, rad+4, 2.2, kmOvlSelHalo)
	}
	fill := uint32(0xD41F1218)
	if isDown {
		fill = 0xEEE11D48
	}
	c.FillCircle(cx, cy, rad, kmScaleAlpha(fill, opacity))
	c.StrokeCircle(cx, cy, rad, 2.2, kmScaleAlpha(kmColFire, opacity))
	c.StrokeCircle(cx, cy, rad*0.72, 1.1, kmScaleAlpha(0x78FB7185, opacity))
	c.DrawText("左键", cx-rad, cy-rad, rad*2, rad*2, 12*s, true, false, kmScaleAlpha(kmOvlTextMain, opacity), gdipStringAlignCenter, gdipStringAlignCenter, true)

	if editing && (sel || hov) {
		if dx, dy, ok := ui.kmDeletePos(en); ok {
			ui.kmPaintDeleteBadge(c, float32(dx), float32(dy), delHov)
		}
	}
}

// kmPaintSkillGdip 绘制 MOBA 指向施法技能标记（施法轮盘 + 指向箭头 + 中心键帽 + 缩放手柄）。
func (ui *WindowsUI) kmPaintSkillGdip(c *gdipCanvas, en *KeymapEntry, cx, cy float32, scale float64, sel, hov, delHov, editing, isDown bool, opacity int) {
	r := float32(ui.kmRingClientR(en))
	if editing || sel || isDown {
		ringAlpha := opacity
		if !editing && !isDown {
			ringAlpha = opacity * 60 / 100
		}
		c.FillCircle(cx, cy, r, kmScaleAlpha(0x1E7C3AED, ringAlpha))
		ringBdr := kmScaleAlpha(0xA8A78BFA, ringAlpha)
		if sel {
			ringBdr = kmOvlSelHalo
		}
		c.StrokeCircleDashed(cx, cy, r, 1.6, ringBdr)
		ax := cx + r*0.58
		ay := cy - r*0.58
		c.DrawLine(cx, cy, ax, ay, 1.8, kmScaleAlpha(kmColSkill, ringAlpha))
	}
	ui.kmPaintPillGdip(c, kmEntryLabel(en), cx, cy, kmCapScale(scale)*kmEntryScale(en), kmColSkill, sel, hov, editing, isDown, opacity)

	if editing {
		hx, hy := cx+r*0.7071, cy+r*0.7071
		c.FillCircle(hx, hy, 7.5, 0xEEFFFFFF)
		c.FillCircle(hx, hy, 5.0, kmColSkill)
		if sel || hov {
			if dx, dy, ok := ui.kmDeletePos(en); ok {
				ui.kmPaintDeleteBadge(c, float32(dx), float32(dy), delHov)
			}
		}
	}
}

// kmPaintSwipeGdip 绘制定向滑动标记（起终点胶囊 + 虚线轨迹 + 箭头）。
func (ui *WindowsUI) kmPaintSwipeGdip(c *gdipCanvas, en *KeymapEntry, cx, cy float32, scale float64, sel, hov, delHov, editing, isDown bool, opacity int) {
	if ex, ey, _, ok := ui.kmPctToClient(en.X2, en.Y2); ok {
		fex, fey := float32(ex), float32(ey)
		lineCol := kmScaleAlpha(kmColSwipe, opacity)
		c.DrawLineDashed(cx, cy, fex, fey, 2.2, lineCol)
		c.FillCircle(fex, fey, 8.5, kmScaleAlpha(kmOvlCapFill, opacity))
		c.StrokeCircle(fex, fey, 8.5, 2.0, lineCol)
		c.FillCircle(fex, fey, 3.2, lineCol)
	}
	ui.kmPaintPillGdip(c, kmEntryLabel(en), cx, cy, kmCapScale(scale)*kmEntryScale(en), kmColSwipe, sel, hov, editing, isDown, opacity)
	if editing && (sel || hov) {
		if dx, dy, ok := ui.kmDeletePos(en); ok {
			ui.kmPaintDeleteBadge(c, float32(dx), float32(dy), delHov)
		}
	}
}

// kmPaintDeleteBadge 精致圆形红底 × 删除徽章。
func (ui *WindowsUI) kmPaintDeleteBadge(c *gdipCanvas, cx, cy float32, hovered bool) {
	bg := kmOvlDelBg
	if hovered {
		bg = kmOvlDelBgHov
	}
	c.FillCircle(cx, cy, 9.5, 0xCC0F172A)
	c.FillCircle(cx, cy, 8.2, bg)
	c.DrawLine(cx-3.2, cy-3.2, cx+3.2, cy+3.2, 1.7, 0xFFFFFFFF)
	c.DrawLine(cx+3.2, cy-3.2, cx-3.2, cy+3.2, 1.7, 0xFFFFFFFF)
}

func kmEntryScale(en *KeymapEntry) float64 {
	if en.Scale <= 0 {
		return 1.0
	}
	return en.Scale
}

// kmCapScale 键帽显示倍率：以桌面常规缩放（0.65）为 1.0 视觉基准，钳制在 [0.92, 1.65]，
// 确保 720p/1080p 画面缩到桌面投屏窗时键帽依然清晰饱满，全屏时适度放大。
func kmCapScale(scale float64) float64 {
	s := scale / 0.65
	if s < 0.92 {
		s = 0.92
	}
	if s > 1.65 {
		s = 1.65
	}
	return s
}

func kmEntryLabel(en *KeymapEntry) string {
	switch en.Type {
	case kmTypeAndroid:
		return androidKeyLabel(en.Android)
	case kmTypeFire:
		return "左键"
	case kmTypeAim:
		if len(en.Keys) > 0 && en.Keys[0] != "" {
			return keyDisplayName(en.Keys[0])
		}
		return "~"
	default:
		if len(en.Keys) > 0 && en.Keys[0] != "" {
			return keyDisplayName(en.Keys[0])
		}
		return "?"
	}
}

func kmLabelSize(label string) (int32, int32) {
	w := 0
	for _, r := range label {
		if r < 128 {
			w += 8
		} else {
			w += 13
		}
	}
	if w < 14 {
		w = 14
	}
	return int32(w), 16
}

// ─── 状态推送 ────────────────────────────────────────────────────────────────

type keymapEvalPayload struct {
	Enabled bool           `json:"enabled"`
	Opacity int            `json:"opacity"`
	Active  string         `json:"activeId"`
	Presets []presetMeta   `json:"presets"`
	Profile *KeymapProfile `json:"profile"`
	Editing bool           `json:"editing"`
	SelID   string         `json:"selId"`
	Work    *KeymapProfile `json:"work"`
}

func (ui *WindowsUI) EvalKeymapUI() {
	if ui.nativeSide == nil && ui.chromium == nil {
		return
	}
	ui.mu.Lock()
	editing, work, selID := ui.kmEditing, ui.kmWork, ui.kmSelID
	ui.mu.Unlock()
	st := ui.app.Keymap.uiState()
	payload := keymapEvalPayload{
		Enabled: st.Enabled,
		Opacity: st.Opacity,
		Active:  st.Active,
		Presets: st.Presets,
		Profile: st.Profile,
		Editing: editing,
		SelID:   selID,
		Work:    work,
	}
	if ui.nativeSide != nil {
		ui.nativeSide.SetKeymapUI(payload)
		return
	}
	b, err := json.Marshal(payload)
	if err != nil {
		return
	}
	ui.chromium.Eval(fmt.Sprintf(`if(window.updateKeymapUI)updateKeymapUI(%s)`, b))
}

func (ui *WindowsUI) onKeymapToggled(enabled bool) {
	ui.mu.Lock()
	editing := ui.kmEditing
	ui.mu.Unlock()
	if enabled && editing {
		ui.KeymapSetEditing(false)
		ui.showToast("键盘映射已启用", "已退出编辑模式", "", nil)
		return
	}
	if enabled {
		ui.showToast("键盘映射已启用", "按 F9 可随时关闭", "", nil)
	} else {
		ui.showToast("键盘映射已关闭", "按 F9 重新启用", "", nil)
	}
	ui.syncStateToPanel()
	ui.syncKeymapOverlayVis()
}
