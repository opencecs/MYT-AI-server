//go:build windows

package main

import (
	"sync"
	"syscall"
	"unsafe"

	"golang.org/x/sys/windows"
)

// sideui_edit.go — Win32 原生 EDIT 子控件包装（完整支持中文 IME / Ctrl+A/C/V / 单行与多行）。

const (
	ES_LEFT        = 0x0000
	ES_MULTILINE   = 0x0004
	ES_AUTOVSCROLL = 0x0040
	ES_AUTOHSCROLL = 0x0080
	ES_WANTRETURN  = 0x1000
	WS_VSCROLL     = 0x00200000

	WM_SETFONT       = 0x0030
	WM_GETTEXT       = 0x000D
	WM_GETTEXTLENGTH = 0x000E
	WM_SETTEXT       = 0x000C
	WM_CTLCOLOREDIT  = 0x0133
	WM_SETFOCUS      = 0x0007
	WM_KILLFOCUS     = 0x0008

	EN_SETFOCUS  = 0x0100
	EN_KILLFOCUS = 0x0200
	EN_CHANGE    = 0x0300

	EM_SETSEL       = 0x00B1
	EM_SETCUEBANNER = 0x1501

	GWLP_WNDPROC = ^uintptr(3) // -4 符号扩展
)

var (
	procSetWindowLongPtrW = user32.NewProc("SetWindowLongPtrW")
	procCallWindowProcW   = user32.NewProc("CallWindowProcW")
	procSetBkColor        = gdi32.NewProc("SetBkColor")

	editSubclassMu  sync.Mutex
	editSubclassMap = map[uintptr]*sideEdit{}
	editSubclassCB  uintptr
)

type sideEdit struct {
	id          int
	hwnd        windows.HWND
	origProc    uintptr
	multiline   bool
	placeholder string
	focused     bool
	visible     bool
	lastRect    sideRect
	suppressChg bool

	onChange func(text string)
	onFocus  func(focused bool)
	onEnter  func()
	onEsc    func()
}

func editSubclassProc(hwnd, msg, wParam, lParam uintptr) uintptr {
	editSubclassMu.Lock()
	ed := editSubclassMap[hwnd]
	editSubclassMu.Unlock()
	if ed == nil {
		ret, _, _ := procDefWindowProcW.Call(hwnd, msg, wParam, lParam)
		return ret
	}
	if uint32(msg) == WM_KEYDOWN {
		vk := int(wParam & 0xFFFF)
		mod := getWin32Mods()
		if mod&ModCtrl != 0 && (vk == 'A' || vk == 'a') {
			procSendMessageW.Call(hwnd, EM_SETSEL, 0, ^uintptr(0))
			return 0
		}
		if vk == 0x0D && !ed.multiline && ed.onEnter != nil {
			ed.onEnter()
			return 0
		}
		if vk == 0x1B && ed.onEsc != nil {
			ed.onEsc()
			return 0
		}
	}
	if uint32(msg) == WM_CHAR && !ed.multiline && (wParam == 0x0D || wParam == 0x1B) {
		return 0 // 屏蔽单行 Enter/Esc 的系统提示音
	}
	ret, _, _ := procCallWindowProcW.Call(ed.origProc, hwnd, msg, wParam, lParam)
	return ret
}

func newSideEdit(parent windows.HWND, hInst, hFont uintptr, id int, multiline bool, placeholder string) *sideEdit {
	cls, _ := windows.UTF16PtrFromString("EDIT")
	style := uintptr(WS_CHILD | ES_LEFT)
	if multiline {
		style |= ES_MULTILINE | ES_AUTOVSCROLL | ES_WANTRETURN
	} else {
		style |= ES_AUTOHSCROLL
	}
	h, _, _ := procCreateWindowExW.Call(0,
		uintptr(unsafe.Pointer(cls)), 0, style,
		0, 0, 10, 10, uintptr(parent), uintptr(id), hInst, 0)
	if h == 0 {
		return nil
	}
	if hFont != 0 {
		procSendMessageW.Call(h, WM_SETFONT, hFont, 1)
	}
	ed := &sideEdit{
		id:          id,
		hwnd:        windows.HWND(h),
		multiline:   multiline,
		placeholder: placeholder,
	}
	if !multiline && placeholder != "" {
		u16, _ := syscall.UTF16PtrFromString(placeholder)
		procSendMessageW.Call(h, EM_SETCUEBANNER, 1, uintptr(unsafe.Pointer(u16)))
	}

	editSubclassMu.Lock()
	if editSubclassCB == 0 {
		editSubclassCB = windows.NewCallback(editSubclassProc)
	}
	orig, _, _ := procSetWindowLongPtrW.Call(h, GWLP_WNDPROC, editSubclassCB)
	ed.origProc = orig
	editSubclassMap[h] = ed
	editSubclassMu.Unlock()

	return ed
}

func (e *sideEdit) Destroy() {
	if e == nil || e.hwnd == 0 {
		return
	}
	h := uintptr(e.hwnd)
	if e.origProc != 0 {
		procSetWindowLongPtrW.Call(h, GWLP_WNDPROC, e.origProc)
		e.origProc = 0
	}
	editSubclassMu.Lock()
	delete(editSubclassMap, h)
	editSubclassMu.Unlock()
	procDestroyWindow.Call(h)
	e.hwnd = 0
}

func (e *sideEdit) Text() string {
	if e == nil || e.hwnd == 0 {
		return ""
	}
	n, _, _ := procSendMessageW.Call(uintptr(e.hwnd), WM_GETTEXTLENGTH, 0, 0)
	if n == 0 {
		return ""
	}
	buf := make([]uint16, n+1)
	procSendMessageW.Call(uintptr(e.hwnd), WM_GETTEXT, uintptr(len(buf)), uintptr(unsafe.Pointer(&buf[0])))
	return syscall.UTF16ToString(buf)
}

func (e *sideEdit) SetText(s string) {
	if e == nil || e.hwnd == 0 {
		return
	}
	if e.Text() == s {
		return
	}
	e.suppressChg = true
	u16, _ := syscall.UTF16PtrFromString(s)
	procSendMessageW.Call(uintptr(e.hwnd), WM_SETTEXT, 0, uintptr(unsafe.Pointer(u16)))
	e.suppressChg = false
}

func (e *sideEdit) Focus() {
	if e == nil || e.hwnd == 0 {
		return
	}
	procSetFocus.Call(uintptr(e.hwnd))
}

func (e *sideEdit) SelectAll() {
	if e == nil || e.hwnd == 0 {
		return
	}
	procSendMessageW.Call(uintptr(e.hwnd), EM_SETSEL, 0, ^uintptr(0))
}

func (e *sideEdit) Hide() {
	if e == nil || e.hwnd == 0 {
		return
	}
	if e.visible {
		procShowWindow.Call(uintptr(e.hwnd), 0)
		e.visible = false
	}
}

// Place 将 EDIT 精准放置在目标圆角外框内部；若滚出 clipRect 则自动隐藏。
func (e *sideEdit) Place(outer, clip sideRect) {
	if e == nil || e.hwnd == 0 {
		return
	}
	if outer.Y < clip.Y || outer.Y+outer.H > clip.Y+clip.H || outer.W <= 16 || outer.H <= 10 {
		e.Hide()
		return
	}
	// 未聚焦且为空时隐藏原生 EDIT，露出 GDI+ 绘制的柔和 placeholder（不依赖 ComCtl32 v6 manifest），
	// 点击圆角框任意区域立刻显示并聚焦 EDIT。
	if !e.focused && e.Text() == "" {
		e.Hide()
		return
	}
	padX := int32(9)
	padY := int32(6)
	if !e.multiline {
		// 单行垂直居中（字体高 ~14px）
		padY = (outer.H - 14) / 2
		if padY < 3 {
			padY = 3
		}
	}
	in := sideRect{
		X: outer.X + padX,
		Y: outer.Y + padY,
		W: outer.W - padX*2,
		H: outer.H - padY*2,
	}
	if in.W < 4 {
		in.W = 4
	}
	if in.H < 12 {
		in.H = 12
	}
	if !e.visible || in != e.lastRect {
		procSetWindowPos.Call(uintptr(e.hwnd), 0,
			uintptr(in.X), uintptr(in.Y), uintptr(in.W), uintptr(in.H),
			SWP_NOZORDER|SWP_NOACTIVATE|SWP_SHOWWINDOW)
		e.lastRect = in
		e.visible = true
	}
}
