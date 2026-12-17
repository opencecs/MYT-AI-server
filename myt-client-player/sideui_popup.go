//go:build windows

package main

import (
	"sync"
	"unsafe"

	"golang.org/x/sys/windows"
)

// sideui_popup.go — 抗锯齿圆角下拉浮层（WS_POPUP）+ 轨图标 Tooltip 浮层。
// 浮层均为无激活（WS_EX_NOACTIVATE），绝不抢夺父窗口焦点，不会让主窗标题栏失焦闪烁。

const (
	sidePopupClass   = "LgPlayerSidePopup"
	sideTooltipClass = "LgPlayerSideTooltip"
	popupRowH        = int32(28)
	popupGroupH      = int32(22)
	popupMaxH        = int32(220)
	popupPad         = int32(4)
)

var (
	sidePopupClassOnce   sync.Once
	sidePopupWndProcCB   uintptr
	sideTooltipWndProcCB uintptr

	sidePopupMu  sync.Mutex
	sidePopupMap = map[uintptr]*sidePopup{}
	sideTipMap   = map[uintptr]*sideTooltip{}
)

type popupItemLayout struct {
	isGroup  bool
	optIdx   int
	label    string
	y, h     int32
	disabled bool
	selected bool
}

type sidePopup struct {
	hwnd     windows.HWND
	owner    windows.HWND
	visible  bool
	key      string
	options  []sideOption
	selected string
	items    []popupItemLayout
	contentH int32
	scrollY  int32
	hoverIdx int
	width    int32
	height   int32
	tracking bool

	memDC  uintptr
	memBmp uintptr
	oldBmp uintptr
	bufW   int32
	bufH   int32

	onSelect func(opt sideOption)
	onClose  func()
}

func ensurePopupClasses(hInst uintptr) {
	sidePopupClassOnce.Do(func() {
		hCursor, _, _ := procLoadCursorW.Call(0, IDC_ARROW)
		sidePopupWndProcCB = windows.NewCallback(sidePopupWndProc)
		registerClass(sidePopupClass, sidePopupWndProcCB, hInst, hCursor, 0, 0x00020000, 0) // CS_DROPSHADOW

		sideTooltipWndProcCB = windows.NewCallback(sideTooltipWndProc)
		registerClass(sideTooltipClass, sideTooltipWndProcCB, hInst, hCursor, 0, 0, 0)
	})
}

func newSidePopup(owner windows.HWND, hInst uintptr) *sidePopup {
	ensurePopupClasses(hInst)
	cls, _ := windows.UTF16PtrFromString(sidePopupClass)
	h, _, _ := procCreateWindowExW.Call(
		WS_EX_TOOLWINDOW|WS_EX_TOPMOST|WS_EX_NOACTIVATE,
		uintptr(unsafe.Pointer(cls)), 0,
		WS_POPUP,
		0, 0, 100, 100,
		uintptr(owner), 0, hInst, 0)
	if h == 0 {
		return nil
	}
	p := &sidePopup{
		hwnd:     windows.HWND(h),
		owner:    owner,
		hoverIdx: -1,
	}
	sidePopupMu.Lock()
	sidePopupMap[h] = p
	sidePopupMu.Unlock()
	return p
}

func (p *sidePopup) Destroy() {
	if p == nil || p.hwnd == 0 {
		return
	}
	p.freeBuf()
	h := uintptr(p.hwnd)
	sidePopupMu.Lock()
	delete(sidePopupMap, h)
	sidePopupMu.Unlock()
	procDestroyWindow.Call(h)
	p.hwnd = 0
}

func (p *sidePopup) freeBuf() {
	if p.memDC != 0 {
		procSelectObject.Call(p.memDC, p.oldBmp)
		procDeleteObject.Call(p.memBmp)
		procDeleteDC.Call(p.memDC)
		p.memDC, p.memBmp, p.oldBmp = 0, 0, 0
		p.bufW, p.bufH = 0, 0
	}
}

func (p *sidePopup) IsOpen(key string) bool {
	return p != nil && p.visible && (key == "" || p.key == key)
}

func (p *sidePopup) Hide() {
	if p == nil || !p.visible {
		return
	}
	p.visible = false
	p.key = ""
	p.hoverIdx = -1
	procShowWindow.Call(uintptr(p.hwnd), 0)
	if p.onClose != nil {
		cb := p.onClose
		p.onClose = nil
		cb()
	}
}

// Show 在 anchorScreenRect（屏幕坐标）正下方（空间不足时上方）弹出下拉列表。
func (p *sidePopup) Show(key string, anchorScreen sideRect, opts []sideOption, selected string, onSelect func(sideOption), onClose func()) {
	if p == nil || p.hwnd == 0 {
		return
	}
	p.key = key
	p.options = opts
	p.selected = selected
	p.onSelect = onSelect
	p.onClose = onClose
	p.hoverIdx = -1
	p.scrollY = 0
	p.rebuildLayout()

	w := anchorScreen.W
	if w < 140 {
		w = 140
	}
	h := p.contentH + popupPad*2 + 2
	if h > popupMaxH {
		h = popupMaxH
	}
	if h < 34 {
		h = 34
	}
	p.width = w
	p.height = h

	// 确保选中项在可视区
	for _, it := range p.items {
		if !it.isGroup && it.selected {
			if it.y+it.h > h-popupPad*2 {
				p.scrollY = it.y - (h-popupPad*2)/2
				p.clampScroll()
			}
			break
		}
	}

	// 计算屏幕位置（防越界）
	sx := anchorScreen.X
	sy := anchorScreen.Y + anchorScreen.H + 3
	var wa [4]int32
	if r, _, _ := procSystemParametersInfoW.Call(SPI_GETWORKAREA, 0, uintptr(unsafe.Pointer(&wa)), 0); r != 0 {
		if sy+h > wa[3] && anchorScreen.Y-h-3 >= wa[1] {
			sy = anchorScreen.Y - h - 3
		}
		if sx+w > wa[2] {
			sx = wa[2] - w - 4
		}
		if sx < wa[0] {
			sx = wa[0] + 4
		}
	}

	// 圆角窗口区域（消除直角白边）；SetWindowRgn 失败时须手动 DeleteObject 防 GDI 句柄泄漏
	rgn, _, _ := procCreateRoundRectRgn.Call(0, 0, uintptr(w+1), uintptr(h+1), 16, 16)
	if rgn != 0 {
		if ret, _, _ := procSetWindowRgn.Call(uintptr(p.hwnd), rgn, 1); ret == 0 {
			procDeleteObject.Call(rgn)
		}
	}
	procSetWindowPos.Call(uintptr(p.hwnd), uintptr(HWND_TOPMOST),
		uintptr(sx), uintptr(sy), uintptr(w), uintptr(h),
		SWP_NOACTIVATE|SWP_SHOWWINDOW)
	p.visible = true
	procInvalidateRect.Call(uintptr(p.hwnd), 0, 0)
	procUpdateWindow.Call(uintptr(p.hwnd))
}

// UpdateOptions 实时刷新搜索下拉的选项列表（不闪烁、保持打开）。
func (p *sidePopup) UpdateOptions(anchorScreen sideRect, opts []sideOption, selected string) {
	if p == nil || !p.visible {
		return
	}
	p.options = opts
	p.selected = selected
	p.scrollY = 0
	p.hoverIdx = -1
	p.rebuildLayout()

	w := anchorScreen.W
	if w < 140 {
		w = 140
	}
	h := p.contentH + popupPad*2 + 2
	if h > popupMaxH {
		h = popupMaxH
	}
	if h < 34 {
		h = 34
	}
	if w != p.width || h != p.height {
		p.width = w
		p.height = h
		sx := anchorScreen.X
		sy := anchorScreen.Y + anchorScreen.H + 3
		var wa [4]int32
		if r, _, _ := procSystemParametersInfoW.Call(SPI_GETWORKAREA, 0, uintptr(unsafe.Pointer(&wa)), 0); r != 0 {
			if sy+h > wa[3] && anchorScreen.Y-h-3 >= wa[1] {
				sy = anchorScreen.Y - h - 3
			}
			if sx+w > wa[2] {
				sx = wa[2] - w - 4
			}
		}
		rgn, _, _ := procCreateRoundRectRgn.Call(0, 0, uintptr(w+1), uintptr(h+1), 16, 16)
		if rgn != 0 {
			if ret, _, _ := procSetWindowRgn.Call(uintptr(p.hwnd), rgn, 1); ret == 0 {
				procDeleteObject.Call(rgn)
			}
		}
		procSetWindowPos.Call(uintptr(p.hwnd), uintptr(HWND_TOPMOST),
			uintptr(sx), uintptr(sy), uintptr(w), uintptr(h),
			SWP_NOACTIVATE|SWP_SHOWWINDOW)
	}
	procInvalidateRect.Call(uintptr(p.hwnd), 0, 0)
}

func (p *sidePopup) rebuildLayout() {
	p.items = p.items[:0]
	var y int32
	lastGroup := ""
	for i, o := range p.options {
		if o.Group != "" && o.Group != lastGroup {
			lastGroup = o.Group
			p.items = append(p.items, popupItemLayout{
				isGroup: true,
				optIdx:  -1,
				label:   o.Group,
				y:       y,
				h:       popupGroupH,
			})
			y += popupGroupH
		}
		p.items = append(p.items, popupItemLayout{
			isGroup:  false,
			optIdx:   i,
			label:    o.Label,
			y:        y,
			h:        popupRowH,
			disabled: o.Disabled,
			selected: o.Value == p.selected,
		})
		y += popupRowH
	}
	if len(p.items) == 0 {
		p.items = append(p.items, popupItemLayout{
			isGroup:  false,
			optIdx:   -1,
			label:    "无匹配项",
			y:        0,
			h:        popupRowH,
			disabled: true,
		})
		y = popupRowH
	}
	p.contentH = y
}

func (p *sidePopup) clampScroll() {
	viewH := p.height - popupPad*2 - 2
	maxS := p.contentH - viewH
	if maxS < 0 {
		maxS = 0
	}
	if p.scrollY < 0 {
		p.scrollY = 0
	}
	if p.scrollY > maxS {
		p.scrollY = maxS
	}
}

func (p *sidePopup) ScrollBy(delta int32) {
	if p == nil || !p.visible {
		return
	}
	p.scrollY -= delta
	p.clampScroll()
	procInvalidateRect.Call(uintptr(p.hwnd), 0, 0)
}

func (p *sidePopup) hitIndex(my int32) int {
	cy := my - popupPad - 1 + p.scrollY
	for i, it := range p.items {
		if cy >= it.y && cy < it.y+it.h {
			if it.isGroup || it.disabled || it.optIdx < 0 {
				return -1
			}
			return i
		}
	}
	return -1
}

func (p *sidePopup) ensureBuf(hdc uintptr, w, h int32) bool {
	if w <= 0 || h <= 0 {
		return false
	}
	if p.memDC != 0 && p.bufW == w && p.bufH == h {
		return true
	}
	p.freeBuf()
	dc, _, _ := procCreateCompatibleDC.Call(hdc)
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
	if bmp == 0 {
		procDeleteDC.Call(dc)
		return false
	}
	old, _, _ := procSelectObject.Call(dc, bmp)
	p.memDC, p.memBmp, p.oldBmp = dc, bmp, old
	p.bufW, p.bufH = w, h
	return true
}

func (p *sidePopup) paint(hwnd uintptr) {
	var ps struct {
		Hdc         uintptr
		Erase       int32
		RcPaint     struct{ Left, Top, Right, Bottom int32 }
		Restored    int32
		IncUpdate   int32
		RgbReserved [32]byte
	}
	procBeginPaint.Call(hwnd, uintptr(unsafe.Pointer(&ps)))
	defer procEndPaint.Call(hwnd, uintptr(unsafe.Pointer(&ps)))
	if ps.Hdc == 0 {
		return
	}
	w, h := p.width, p.height
	if !p.ensureBuf(ps.Hdc, w, h) {
		return
	}
	c := newGdipCanvas(p.memDC)
	if c == nil {
		return
	}
	defer c.Close()

	c.FillRect(0, 0, float32(w), float32(h), colBgPanel)

	view := sideRect{X: 1, Y: popupPad + 1, W: w - 2, H: h - popupPad*2 - 2}
	c.SetClip(view.X, view.Y, view.W, view.H)
	for i, it := range p.items {
		y := view.Y + it.y - p.scrollY
		if y+it.h < view.Y || y > view.Y+view.H {
			continue
		}
		if it.isGroup {
			c.FillRect(float32(view.X), float32(y), float32(view.W), float32(it.h), colSurface)
			c.DrawText(it.label, float32(view.X+10), float32(y), float32(view.W-20), float32(it.h), 9.5, true, false, colText3, gdipStringAlignNear, gdipStringAlignCenter, true)
			continue
		}
		if i == p.hoverIdx || it.selected {
			c.FillRoundRect(float32(view.X+4), float32(y+1), float32(view.W-10), float32(it.h-2), 6, colSurfaceHi)
		}
		fg := colText1
		if it.selected {
			fg = colAccent
		} else if it.disabled {
			fg = colText3
		}
		c.DrawText(it.label, float32(view.X+10), float32(y), float32(view.W-20), float32(it.h), 11, it.selected, false, fg, gdipStringAlignNear, gdipStringAlignCenter, true)
	}
	c.ResetClip()

	// 细滚动条
	ctx := &sideCtx{c: c}
	ctx.DrawScrollbar(view, p.contentH, p.scrollY)

	// 外框描边
	c.StrokeRoundRect(0.5, 0.5, float32(w)-1, float32(h)-1, 8, 1, colLineHi, false)

	procBitBlt.Call(ps.Hdc, 0, 0, uintptr(w), uintptr(h), p.memDC, 0, 0, 0x00CC0020)
}

func sidePopupWndProc(hwnd, msg, wParam, lParam uintptr) uintptr {
	sidePopupMu.Lock()
	p := sidePopupMap[hwnd]
	sidePopupMu.Unlock()
	if p == nil {
		ret, _, _ := procDefWindowProcW.Call(hwnd, msg, wParam, lParam)
		return ret
	}
	switch uint32(msg) {
	case WM_ERASEBKGND:
		return 1
	case WM_PAINT:
		p.paint(hwnd)
		return 0
	case 0x0021: // WM_MOUSEACTIVATE
		return 3 // MA_NOACTIVATE
	case WM_MOUSEMOVE:
		if !p.tracking {
			p.tracking = true
			var tme struct {
				CbSize    uint32
				DwFlags   uint32
				HwndTrack uintptr
				HoverTime uint32
			}
			tme.CbSize = uint32(unsafe.Sizeof(tme))
			tme.DwFlags = 0x00000002 // TME_LEAVE
			tme.HwndTrack = hwnd
			procTrackMouseEvent.Call(uintptr(unsafe.Pointer(&tme)))
		}
		my := int32(int16((lParam >> 16) & 0xFFFF))
		idx := p.hitIndex(my)
		if idx != p.hoverIdx {
			p.hoverIdx = idx
			procInvalidateRect.Call(hwnd, 0, 0)
		}
		return 0
	case WM_MOUSELEAVE:
		p.tracking = false
		if p.hoverIdx != -1 {
			p.hoverIdx = -1
			procInvalidateRect.Call(hwnd, 0, 0)
		}
		return 0
	case WM_MOUSEWHEEL:
		delta := int32(int16((wParam >> 16) & 0xFFFF))
		p.ScrollBy(delta / 3)
		return 0
	case WM_LBUTTONUP:
		my := int32(int16((lParam >> 16) & 0xFFFF))
		idx := p.hitIndex(my)
		if idx >= 0 && idx < len(p.items) {
			optIdx := p.items[idx].optIdx
			if optIdx >= 0 && optIdx < len(p.options) {
				opt := p.options[optIdx]
				cb := p.onSelect
				p.Hide()
				if cb != nil {
					cb(opt)
				}
				return 0
			}
		}
		return 0
	case WM_SETCURSOR:
		curID := uintptr(IDC_ARROW)
		if p.hoverIdx >= 0 {
			curID = 32649 // IDC_HAND
		}
		hc, _, _ := procLoadCursorW.Call(0, curID)
		procSetCursor.Call(hc)
		return 1
	}
	ret, _, _ := procDefWindowProcW.Call(hwnd, msg, wParam, lParam)
	return ret
}

// ─── 轻量自绘 Tooltip 浮层（用于轨图标悬停中文提示）──────────────────────────

type sideTooltip struct {
	hwnd    windows.HWND
	visible bool
	text    string
	w, h    int32
}

func newSideTooltip(owner windows.HWND, hInst uintptr) *sideTooltip {
	ensurePopupClasses(hInst)
	cls, _ := windows.UTF16PtrFromString(sideTooltipClass)
	h, _, _ := procCreateWindowExW.Call(
		WS_EX_TOOLWINDOW|WS_EX_TOPMOST|WS_EX_NOACTIVATE|WS_EX_TRANSPARENT|WS_EX_LAYERED,
		uintptr(unsafe.Pointer(cls)), 0,
		WS_POPUP,
		0, 0, 80, 26,
		uintptr(owner), 0, hInst, 0)
	if h == 0 {
		return nil
	}
	procSetLayeredWindowAttributes.Call(h, 0, 235, LWA_ALPHA)
	t := &sideTooltip{hwnd: windows.HWND(h)}
	sidePopupMu.Lock()
	sideTipMap[h] = t
	sidePopupMu.Unlock()
	return t
}

func (t *sideTooltip) Destroy() {
	if t == nil || t.hwnd == 0 {
		return
	}
	h := uintptr(t.hwnd)
	sidePopupMu.Lock()
	delete(sideTipMap, h)
	sidePopupMu.Unlock()
	procDestroyWindow.Call(h)
	t.hwnd = 0
}

func (t *sideTooltip) Hide() {
	if t == nil || !t.visible {
		return
	}
	t.visible = false
	t.text = ""
	procShowWindow.Call(uintptr(t.hwnd), 0)
}

// ShowLeft 在目标屏幕矩形左侧居中弹出文字提示。
func (t *sideTooltip) ShowLeft(text string, anchorScreen sideRect) {
	if t == nil || t.hwnd == 0 || text == "" {
		return
	}
	t.text = text
	// 估算宽度
	hdc, _, _ := procGetDC.Call(uintptr(t.hwnd))
	w := int32(72)
	if hdc != 0 {
		if c := newGdipCanvas(hdc); c != nil {
			tw, _ := c.MeasureText(text, 240, 11, false, false, true)
			c.Close()
			w = int32(tw) + 18
		}
		procReleaseDC.Call(uintptr(t.hwnd), hdc)
	}
	h := int32(25)
	if w < 44 {
		w = 44
	}
	t.w, t.h = w, h

	x := anchorScreen.X - w - 6
	y := anchorScreen.Y + (anchorScreen.H-h)/2
	if x < 4 {
		x = anchorScreen.X + anchorScreen.W + 6
	}
	rgn, _, _ := procCreateRoundRectRgn.Call(0, 0, uintptr(w+1), uintptr(h+1), 12, 12)
	if rgn != 0 {
		if ret, _, _ := procSetWindowRgn.Call(uintptr(t.hwnd), rgn, 1); ret == 0 {
			procDeleteObject.Call(rgn)
		}
	}
	procSetWindowPos.Call(uintptr(t.hwnd), uintptr(HWND_TOPMOST),
		uintptr(x), uintptr(y), uintptr(w), uintptr(h),
		SWP_NOACTIVATE|SWP_SHOWWINDOW)
	t.visible = true
	procInvalidateRect.Call(uintptr(t.hwnd), 0, 0)
	procUpdateWindow.Call(uintptr(t.hwnd))
}

func sideTooltipWndProc(hwnd, msg, wParam, lParam uintptr) uintptr {
	sidePopupMu.Lock()
	t := sideTipMap[hwnd]
	sidePopupMu.Unlock()
	if t == nil {
		ret, _, _ := procDefWindowProcW.Call(hwnd, msg, wParam, lParam)
		return ret
	}
	switch uint32(msg) {
	case WM_ERASEBKGND:
		return 1
	case WM_PAINT:
		var ps struct {
			Hdc         uintptr
			Erase       int32
			RcPaint     struct{ Left, Top, Right, Bottom int32 }
			Restored    int32
			IncUpdate   int32
			RgbReserved [32]byte
		}
		procBeginPaint.Call(hwnd, uintptr(unsafe.Pointer(&ps)))
		if ps.Hdc != 0 {
			if c := newGdipCanvas(ps.Hdc); c != nil {
				c.FillRect(0, 0, float32(t.w), float32(t.h), colTooltipBg)
				c.DrawText(t.text, 0, 0, float32(t.w), float32(t.h), 11, false, false, 0xFFFFFFFF, gdipStringAlignCenter, gdipStringAlignCenter, true)
				c.Close()
			}
		}
		procEndPaint.Call(hwnd, uintptr(unsafe.Pointer(&ps)))
		return 0
	}
	ret, _, _ := procDefWindowProcW.Call(hwnd, msg, wParam, lParam)
	return ret
}
