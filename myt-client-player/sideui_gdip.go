//go:build windows

package main

import (
	"math"
	"sync"
	"syscall"
	"unsafe"

	"golang.org/x/sys/windows"
)

// sideui_gdip.go — GDI+ Flat API 抗锯齿绘图层 + 14 个轨图标矢量渲染。
// 所有 GDI+ 调用均通过延迟加载 gdiplus.dll；若系统缺失或初始化失败，
// ensureGdip() 返回 false，侧边栏自动回退原有 WebView2 路径。

// ─── 视觉 Token（严格对齐 ui/side.css 浅色主题）────────────────────────────────
const (
	colBgRail       uint32 = 0xFFF5F5F5
	colBgPanel      uint32 = 0xFFFFFFFF
	colSurface      uint32 = 0xFFF5F5F5
	colSurfaceHi    uint32 = 0xFFECECF0
	colSurfacePress uint32 = 0xFFE2E2E8
	colLine         uint32 = 0x14000000 // rgba(0,0,0,0.08)
	colLineHi       uint32 = 0x29000000 // rgba(0,0,0,0.16)
	colText1        uint32 = 0xFF1E1E2E
	colText2        uint32 = 0xFF4A4A5A
	colText3        uint32 = 0xFF808090
	colAccent       uint32 = 0xFF4A90D9
	colAccentHov    uint32 = 0xFF3E82C8
	colAccentGlow   uint32 = 0x2E4A90D9 // rgba(74,144,217,0.18)
	colAccentTint   uint32 = 0x1F4A90D9 // rgba(74,144,217,0.12)
	colOnAccent     uint32 = 0xFFFFFFFF
	colOk           uint32 = 0xFF2EAA4A
	colOkHov        uint32 = 0xFF25923E
	colOkTint       uint32 = 0x1F2EAA4A
	colErr          uint32 = 0xFFD94060
	colErrHov       uint32 = 0xFFC43452
	colErrTint      uint32 = 0x1AD94060
	colSwitchOff    uint32 = 0xFFD4D4DC
	colScrollThumb  uint32 = 0x38000000
	colTooltipBg    uint32 = 0xE81E1E2E
	colShadow1      uint32 = 0x1A000000
	colShadow2      uint32 = 0x0C000000

	// 键位徽章色（对齐 side.css .kmbadge.*）
	colBadgeTapBg     uint32 = 0x244A90D9
	colBadgeTapFg     uint32 = 0xFF3D7AB8
	colBadgeDpadBg    uint32 = 0x1F7C5CBF
	colBadgeDpadFg    uint32 = 0xFF6D55C8
	colBadgeSwipeBg   uint32 = 0x1FE08040
	colBadgeSwipeFg   uint32 = 0xFFC26A1E
	colBadgeAndroidBg uint32 = 0x1F2EAA4A
	colBadgeAndroidFg uint32 = 0xFF1E8A3C
	colBadgeAimBg     uint32 = 0x24F59E0B
	colBadgeAimFg     uint32 = 0xFFD97706
	colBadgeFireBg    uint32 = 0x24F43F5E
	colBadgeFireFg    uint32 = 0xFFE11D48
	colBadgeSkillBg   uint32 = 0x248B5CF6
	colBadgeSkillFg   uint32 = 0xFF7C3AED
)

// GDI+ 枚举常量
const (
	gdipSmoothingAntiAlias   = 4
	gdipPixelOffsetHalf      = 4
	gdipTextHintAntiAlias    = 4
	gdipTextHintClearType    = 5
	gdipUnitPixel            = 2
	gdipFontStyleRegular     = 0
	gdipFontStyleBold        = 1
	gdipLineCapRound         = 2
	gdipLineJoinRound        = 2
	gdipDashStyleSolid       = 0
	gdipDashStyleDash        = 1
	gdipStringAlignNear      = 0
	gdipStringAlignCenter    = 1
	gdipStringAlignFar       = 2
	gdipTrimEllipsisChar     = 3
	gdipFormatNoWrap         = 0x00001000
	gdipCombineModeReplace   = 0
	gdipCombineModeIntersect = 1
)

var (
	gdipMu       sync.Mutex
	gdipInited   bool
	gdipOK       bool
	gdipToken    uintptr
	gdipRefCount int

	gdiplusDLL *windows.LazyDLL

	pGdiplusStartup             *windows.LazyProc
	pGdiplusShutdown            *windows.LazyProc
	pGdipCreateFromHDC          *windows.LazyProc
	pGdipDeleteGraphics         *windows.LazyProc
	pGdipSetSmoothingMode       *windows.LazyProc
	pGdipSetTextRenderingHint   *windows.LazyProc
	pGdipSetPixelOffsetMode     *windows.LazyProc
	pGdipSetClipRectI           *windows.LazyProc
	pGdipResetClip              *windows.LazyProc
	pGdipCreateSolidFill        *windows.LazyProc
	pGdipDeleteBrush            *windows.LazyProc
	pGdipCreatePen1             *windows.LazyProc
	pGdipDeletePen              *windows.LazyProc
	pGdipSetPenLineCap197819    *windows.LazyProc
	pGdipSetPenLineJoin         *windows.LazyProc
	pGdipSetPenDashStyle        *windows.LazyProc
	pGdipCreatePath             *windows.LazyProc
	pGdipDeletePath             *windows.LazyProc
	pGdipAddPathArc             *windows.LazyProc
	pGdipAddPathLine            *windows.LazyProc
	pGdipClosePathFigure        *windows.LazyProc
	pGdipFillPath               *windows.LazyProc
	pGdipDrawPath               *windows.LazyProc
	pGdipFillRectangle          *windows.LazyProc
	pGdipDrawRectangle          *windows.LazyProc
	pGdipDrawLine               *windows.LazyProc
	pGdipFillEllipse            *windows.LazyProc
	pGdipDrawEllipse            *windows.LazyProc
	pGdipDrawArc                *windows.LazyProc
	pGdipDrawLines              *windows.LazyProc
	pGdipFillPolygon            *windows.LazyProc
	pGdipCreateFontFamilyName   *windows.LazyProc
	pGdipDeleteFontFamily       *windows.LazyProc
	pGdipCreateFont             *windows.LazyProc
	pGdipDeleteFont             *windows.LazyProc
	pGdipCreateStringFormat     *windows.LazyProc
	pGdipDeleteStringFormat     *windows.LazyProc
	pGdipSetStringFormatAlign   *windows.LazyProc
	pGdipSetStringFormatLineAlg *windows.LazyProc
	pGdipSetStringFormatTrim    *windows.LazyProc
	pGdipSetStringFormatFlags   *windows.LazyProc
	pGdipDrawString             *windows.LazyProc
	pGdipMeasureString          *windows.LazyProc

	gdipFamilyUI   uintptr
	gdipFamilyMono uintptr
)

type gdipStartupInput struct {
	GdiplusVersion           uint32
	DebugEventCallback       uintptr
	SuppressBackgroundThread int32
	SuppressExternalCodecs   int32
}

type gdipRectF struct {
	X, Y, W, H float32
}

type gdipPointF struct {
	X, Y float32
}

func f32u(v float32) uintptr {
	return uintptr(math.Float32bits(v))
}

// acquireGdip 启动或复用全局 GDI+ 运行时；返回 false 时调用方应回退 WebView2。
func acquireGdip() bool {
	gdipMu.Lock()
	defer gdipMu.Unlock()
	if gdipInited {
		if gdipOK {
			gdipRefCount++
		}
		return gdipOK
	}
	gdipInited = true

	gdiplusDLL = windows.NewLazyDLL("gdiplus.dll")
	if err := gdiplusDLL.Load(); err != nil {
		logf("[sideui] gdiplus.dll unavailable: %v\n", err)
		return false
	}
	bind := func(name string) *windows.LazyProc {
		p := gdiplusDLL.NewProc(name)
		return p
	}
	pGdiplusStartup = bind("GdiplusStartup")
	pGdiplusShutdown = bind("GdiplusShutdown")
	pGdipCreateFromHDC = bind("GdipCreateFromHDC")
	pGdipDeleteGraphics = bind("GdipDeleteGraphics")
	pGdipSetSmoothingMode = bind("GdipSetSmoothingMode")
	pGdipSetTextRenderingHint = bind("GdipSetTextRenderingHint")
	pGdipSetPixelOffsetMode = bind("GdipSetPixelOffsetMode")
	pGdipSetClipRectI = bind("GdipSetClipRectI")
	pGdipResetClip = bind("GdipResetClip")
	pGdipCreateSolidFill = bind("GdipCreateSolidFill")
	pGdipDeleteBrush = bind("GdipDeleteBrush")
	pGdipCreatePen1 = bind("GdipCreatePen1")
	pGdipDeletePen = bind("GdipDeletePen")
	pGdipSetPenLineCap197819 = bind("GdipSetPenLineCap197819")
	pGdipSetPenLineJoin = bind("GdipSetPenLineJoin")
	pGdipSetPenDashStyle = bind("GdipSetPenDashStyle")
	pGdipCreatePath = bind("GdipCreatePath")
	pGdipDeletePath = bind("GdipDeletePath")
	pGdipAddPathArc = bind("GdipAddPathArc")
	pGdipAddPathLine = bind("GdipAddPathLine")
	pGdipClosePathFigure = bind("GdipClosePathFigure")
	pGdipFillPath = bind("GdipFillPath")
	pGdipDrawPath = bind("GdipDrawPath")
	pGdipFillRectangle = bind("GdipFillRectangle")
	pGdipDrawRectangle = bind("GdipDrawRectangle")
	pGdipDrawLine = bind("GdipDrawLine")
	pGdipFillEllipse = bind("GdipFillEllipse")
	pGdipDrawEllipse = bind("GdipDrawEllipse")
	pGdipDrawArc = bind("GdipDrawArc")
	pGdipDrawLines = bind("GdipDrawLines")
	pGdipFillPolygon = bind("GdipFillPolygon")
	pGdipCreateFontFamilyName = bind("GdipCreateFontFamilyFromName")
	pGdipDeleteFontFamily = bind("GdipDeleteFontFamily")
	pGdipCreateFont = bind("GdipCreateFont")
	pGdipDeleteFont = bind("GdipDeleteFont")
	pGdipCreateStringFormat = bind("GdipCreateStringFormat")
	pGdipDeleteStringFormat = bind("GdipDeleteStringFormat")
	pGdipSetStringFormatAlign = bind("GdipSetStringFormatAlign")
	pGdipSetStringFormatLineAlg = bind("GdipSetStringFormatLineAlign")
	pGdipSetStringFormatTrim = bind("GdipSetStringFormatTrimming")
	pGdipSetStringFormatFlags = bind("GdipSetStringFormatFlags")
	pGdipDrawString = bind("GdipDrawString")
	pGdipMeasureString = bind("GdipMeasureString")

	if err := pGdiplusStartup.Find(); err != nil {
		logf("[sideui] GdiplusStartup missing: %v\n", err)
		return false
	}

	in := gdipStartupInput{GdiplusVersion: 1}
	st, _, _ := pGdiplusStartup.Call(uintptr(unsafe.Pointer(&gdipToken)), uintptr(unsafe.Pointer(&in)), 0)
	if st != 0 {
		logf("[sideui] GdiplusStartup failed: status=%d\n", st)
		return false
	}

	gdipFamilyUI = createFontFamilyFallback("Microsoft YaHei UI", "Microsoft YaHei", "Segoe UI", "Arial")
	gdipFamilyMono = createFontFamilyFallback("Consolas", "Courier New", "Microsoft YaHei UI")
	if gdipFamilyUI == 0 {
		pGdiplusShutdown.Call(gdipToken)
		gdipToken = 0
		return false
	}
	if gdipFamilyMono == 0 {
		gdipFamilyMono = gdipFamilyUI
	}

	gdipOK = true
	gdipRefCount = 1
	return true
}

func releaseGdip() {
	gdipMu.Lock()
	defer gdipMu.Unlock()
	if !gdipOK {
		return
	}
	gdipRefCount--
	if gdipRefCount > 0 {
		return
	}
	if gdipFamilyMono != 0 && gdipFamilyMono != gdipFamilyUI {
		pGdipDeleteFontFamily.Call(gdipFamilyMono)
	}
	if gdipFamilyUI != 0 {
		pGdipDeleteFontFamily.Call(gdipFamilyUI)
	}
	gdipFamilyUI = 0
	gdipFamilyMono = 0
	if gdipToken != 0 {
		pGdiplusShutdown.Call(gdipToken)
		gdipToken = 0
	}
	gdipOK = false
	gdipInited = false
}

func createFontFamilyFallback(names ...string) uintptr {
	for _, name := range names {
		ptr, _ := syscall.UTF16PtrFromString(name)
		var fam uintptr
		st, _, _ := pGdipCreateFontFamilyName.Call(uintptr(unsafe.Pointer(ptr)), 0, uintptr(unsafe.Pointer(&fam)))
		if st == 0 && fam != 0 {
			return fam
		}
	}
	return 0
}

// ─── gdipCanvas 单帧绘图句柄 ──────────────────────────────────────────────────

type gdipCanvas struct {
	g uintptr
}

func newGdipCanvas(hdc uintptr) *gdipCanvas {
	if !gdipOK || pGdipCreateFromHDC == nil {
		return nil
	}
	var g uintptr
	st, _, _ := pGdipCreateFromHDC.Call(hdc, uintptr(unsafe.Pointer(&g)))
	if st != 0 || g == 0 {
		return nil
	}
	pGdipSetSmoothingMode.Call(g, gdipSmoothingAntiAlias)
	pGdipSetPixelOffsetMode.Call(g, gdipPixelOffsetHalf)
	pGdipSetTextRenderingHint.Call(g, gdipTextHintClearType)
	return &gdipCanvas{g: g}
}

func (c *gdipCanvas) Close() {
	if c != nil && c.g != 0 {
		pGdipDeleteGraphics.Call(c.g)
		c.g = 0
	}
}

func (c *gdipCanvas) SetClip(x, y, w, h int32) {
	pGdipSetClipRectI.Call(c.g, uintptr(x), uintptr(y), uintptr(w), uintptr(h), gdipCombineModeReplace)
}

func (c *gdipCanvas) ResetClip() {
	pGdipResetClip.Call(c.g)
}

func makeRoundRectPath(x, y, w, h, r float32) uintptr {
	var path uintptr
	st, _, _ := pGdipCreatePath.Call(0, uintptr(unsafe.Pointer(&path)))
	if st != 0 || path == 0 {
		return 0
	}
	if r < 0 {
		r = 0
	}
	if maxR := min32f(w, h) / 2; r > maxR {
		r = maxR
	}
	d := r * 2
	if d < 0.5 {
		pGdipAddPathLine.Call(path, f32u(x), f32u(y), f32u(x+w), f32u(y))
		pGdipAddPathLine.Call(path, f32u(x+w), f32u(y), f32u(x+w), f32u(y+h))
		pGdipAddPathLine.Call(path, f32u(x+w), f32u(y+h), f32u(x), f32u(y+h))
		pGdipClosePathFigure.Call(path)
		return path
	}
	pGdipAddPathArc.Call(path, f32u(x), f32u(y), f32u(d), f32u(d), f32u(180), f32u(90))
	pGdipAddPathArc.Call(path, f32u(x+w-d), f32u(y), f32u(d), f32u(d), f32u(270), f32u(90))
	pGdipAddPathArc.Call(path, f32u(x+w-d), f32u(y+h-d), f32u(d), f32u(d), f32u(0), f32u(90))
	pGdipAddPathArc.Call(path, f32u(x), f32u(y+h-d), f32u(d), f32u(d), f32u(90), f32u(90))
	pGdipClosePathFigure.Call(path)
	return path
}

func min32f(a, b float32) float32 {
	if a < b {
		return a
	}
	return b
}

func (c *gdipCanvas) FillRect(x, y, w, h float32, argb uint32) {
	if w <= 0 || h <= 0 {
		return
	}
	var br uintptr
	if st, _, _ := pGdipCreateSolidFill.Call(uintptr(argb), uintptr(unsafe.Pointer(&br))); st != 0 || br == 0 {
		return
	}
	defer pGdipDeleteBrush.Call(br)
	pGdipFillRectangle.Call(c.g, br, f32u(x), f32u(y), f32u(w), f32u(h))
}

func (c *gdipCanvas) FillRoundRect(x, y, w, h, r float32, argb uint32) {
	if w <= 0 || h <= 0 {
		return
	}
	path := makeRoundRectPath(x, y, w, h, r)
	if path == 0 {
		return
	}
	defer pGdipDeletePath.Call(path)
	var br uintptr
	if st, _, _ := pGdipCreateSolidFill.Call(uintptr(argb), uintptr(unsafe.Pointer(&br))); st != 0 || br == 0 {
		return
	}
	defer pGdipDeleteBrush.Call(br)
	pGdipFillPath.Call(c.g, br, path)
}

func (c *gdipCanvas) StrokeRoundRect(x, y, w, h, r, strokeW float32, argb uint32, dashed bool) {
	if w <= 0 || h <= 0 {
		return
	}
	path := makeRoundRectPath(x, y, w, h, r)
	if path == 0 {
		return
	}
	defer pGdipDeletePath.Call(path)
	var pen uintptr
	if st, _, _ := pGdipCreatePen1.Call(uintptr(argb), f32u(strokeW), gdipUnitPixel, uintptr(unsafe.Pointer(&pen))); st != 0 || pen == 0 {
		return
	}
	defer pGdipDeletePen.Call(pen)
	if dashed {
		pGdipSetPenDashStyle.Call(pen, gdipDashStyleDash)
	}
	pGdipDrawPath.Call(c.g, pen, path)
}

func (c *gdipCanvas) SetTextAntiAlias() {
	if c != nil && c.g != 0 {
		pGdipSetTextRenderingHint.Call(c.g, gdipTextHintAntiAlias)
	}
}

func (c *gdipCanvas) DrawLine(x1, y1, x2, y2, strokeW float32, argb uint32) {
	var pen uintptr
	if st, _, _ := pGdipCreatePen1.Call(uintptr(argb), f32u(strokeW), gdipUnitPixel, uintptr(unsafe.Pointer(&pen))); st != 0 || pen == 0 {
		return
	}
	defer pGdipDeletePen.Call(pen)
	pGdipSetPenLineCap197819.Call(pen, gdipLineCapRound, gdipLineCapRound, 0)
	pGdipDrawLine.Call(c.g, pen, f32u(x1), f32u(y1), f32u(x2), f32u(y2))
}

func (c *gdipCanvas) DrawLineDashed(x1, y1, x2, y2, strokeW float32, argb uint32) {
	var pen uintptr
	if st, _, _ := pGdipCreatePen1.Call(uintptr(argb), f32u(strokeW), gdipUnitPixel, uintptr(unsafe.Pointer(&pen))); st != 0 || pen == 0 {
		return
	}
	defer pGdipDeletePen.Call(pen)
	pGdipSetPenDashStyle.Call(pen, gdipDashStyleDash)
	pGdipSetPenLineCap197819.Call(pen, gdipLineCapRound, gdipLineCapRound, 0)
	pGdipDrawLine.Call(c.g, pen, f32u(x1), f32u(y1), f32u(x2), f32u(y2))
}

func (c *gdipCanvas) FillCircle(cx, cy, r float32, argb uint32) {
	var br uintptr
	if st, _, _ := pGdipCreateSolidFill.Call(uintptr(argb), uintptr(unsafe.Pointer(&br))); st != 0 || br == 0 {
		return
	}
	defer pGdipDeleteBrush.Call(br)
	pGdipFillEllipse.Call(c.g, br, f32u(cx-r), f32u(cy-r), f32u(r*2), f32u(r*2))
}

func (c *gdipCanvas) StrokeCircle(cx, cy, r, strokeW float32, argb uint32) {
	var pen uintptr
	if st, _, _ := pGdipCreatePen1.Call(uintptr(argb), f32u(strokeW), gdipUnitPixel, uintptr(unsafe.Pointer(&pen))); st != 0 || pen == 0 {
		return
	}
	defer pGdipDeletePen.Call(pen)
	pGdipDrawEllipse.Call(c.g, pen, f32u(cx-r), f32u(cy-r), f32u(r*2), f32u(r*2))
}

func (c *gdipCanvas) StrokeCircleDashed(cx, cy, r, strokeW float32, argb uint32) {
	var pen uintptr
	if st, _, _ := pGdipCreatePen1.Call(uintptr(argb), f32u(strokeW), gdipUnitPixel, uintptr(unsafe.Pointer(&pen))); st != 0 || pen == 0 {
		return
	}
	defer pGdipDeletePen.Call(pen)
	pGdipSetPenDashStyle.Call(pen, gdipDashStyleDash)
	pGdipDrawEllipse.Call(c.g, pen, f32u(cx-r), f32u(cy-r), f32u(r*2), f32u(r*2))
}

func (c *gdipCanvas) FillPolygon(pts []gdipPointF, argb uint32) {
	if len(pts) < 3 {
		return
	}
	var br uintptr
	if st, _, _ := pGdipCreateSolidFill.Call(uintptr(argb), uintptr(unsafe.Pointer(&br))); st != 0 || br == 0 {
		return
	}
	defer pGdipDeleteBrush.Call(br)
	pGdipFillPolygon.Call(c.g, br, uintptr(unsafe.Pointer(&pts[0])), uintptr(len(pts)), 0)
}

func (c *gdipCanvas) DrawText(text string, x, y, w, h, fontSize float32, bold, mono bool, argb uint32, hAlign, vAlign int, singleLine bool) {
	if text == "" || w <= 0 || h <= 0 {
		return
	}
	fam := gdipFamilyUI
	if mono {
		fam = gdipFamilyMono
	}
	style := uintptr(gdipFontStyleRegular)
	if bold {
		style = gdipFontStyleBold
	}
	var font uintptr
	if st, _, _ := pGdipCreateFont.Call(fam, f32u(fontSize), style, gdipUnitPixel, uintptr(unsafe.Pointer(&font))); st != 0 || font == 0 {
		return
	}
	defer pGdipDeleteFont.Call(font)

	var sf uintptr
	if st, _, _ := pGdipCreateStringFormat.Call(0, 0, uintptr(unsafe.Pointer(&sf))); st != 0 || sf == 0 {
		return
	}
	defer pGdipDeleteStringFormat.Call(sf)
	pGdipSetStringFormatAlign.Call(sf, uintptr(hAlign))
	pGdipSetStringFormatLineAlg.Call(sf, uintptr(vAlign))
	if singleLine {
		pGdipSetStringFormatFlags.Call(sf, gdipFormatNoWrap)
		pGdipSetStringFormatTrim.Call(sf, gdipTrimEllipsisChar)
	}

	var br uintptr
	if st, _, _ := pGdipCreateSolidFill.Call(uintptr(argb), uintptr(unsafe.Pointer(&br))); st != 0 || br == 0 {
		return
	}
	defer pGdipDeleteBrush.Call(br)

	u16, _ := syscall.UTF16FromString(text)
	if len(u16) <= 1 {
		return
	}
	rc := gdipRectF{X: x, Y: y, W: w, H: h}
	pGdipDrawString.Call(c.g, uintptr(unsafe.Pointer(&u16[0])), uintptr(len(u16)-1),
		font, uintptr(unsafe.Pointer(&rc)), sf, br)
}

func (c *gdipCanvas) MeasureText(text string, maxW, fontSize float32, bold, mono bool, singleLine bool) (float32, float32) {
	if text == "" {
		return 0, fontSize + 4
	}
	fam := gdipFamilyUI
	if mono {
		fam = gdipFamilyMono
	}
	style := uintptr(gdipFontStyleRegular)
	if bold {
		style = gdipFontStyleBold
	}
	var font uintptr
	if st, _, _ := pGdipCreateFont.Call(fam, f32u(fontSize), style, gdipUnitPixel, uintptr(unsafe.Pointer(&font))); st != 0 || font == 0 {
		return 0, fontSize + 4
	}
	defer pGdipDeleteFont.Call(font)

	var sf uintptr
	if st, _, _ := pGdipCreateStringFormat.Call(0, 0, uintptr(unsafe.Pointer(&sf))); st != 0 || sf == 0 {
		return 0, fontSize + 4
	}
	defer pGdipDeleteStringFormat.Call(sf)
	if singleLine {
		pGdipSetStringFormatFlags.Call(sf, gdipFormatNoWrap)
	}

	u16, _ := syscall.UTF16FromString(text)
	if len(u16) <= 1 {
		return 0, fontSize + 4
	}
	layout := gdipRectF{X: 0, Y: 0, W: maxW, H: 2000}
	var bound gdipRectF
	pGdipMeasureString.Call(c.g, uintptr(unsafe.Pointer(&u16[0])), uintptr(len(u16)-1),
		font, uintptr(unsafe.Pointer(&layout)), sf, uintptr(unsafe.Pointer(&bound)), 0, 0)
	return bound.W, bound.H
}

// ─── 14 个轨图标 + 4 个键位图标（1:1 复刻 side_body.html viewBox 24×24）─────────

type iconPen struct {
	g   uintptr
	pen uintptr
	ox  float32
	oy  float32
	s   float32
}

func newIconPen(c *gdipCanvas, cx, cy, size float32, argb uint32, strokeW float32) *iconPen {
	var pen uintptr
	s := size / 24.0
	if st, _, _ := pGdipCreatePen1.Call(uintptr(argb), f32u(strokeW*s), gdipUnitPixel, uintptr(unsafe.Pointer(&pen))); st != 0 || pen == 0 {
		return nil
	}
	pGdipSetPenLineCap197819.Call(pen, gdipLineCapRound, gdipLineCapRound, 0)
	pGdipSetPenLineJoin.Call(pen, gdipLineJoinRound)
	return &iconPen{g: c.g, pen: pen, ox: cx - size/2, oy: cy - size/2, s: s}
}

func (p *iconPen) Close() {
	if p != nil && p.pen != 0 {
		pGdipDeletePen.Call(p.pen)
		p.pen = 0
	}
}

func (p *iconPen) px(x float32) float32 { return p.ox + x*p.s }
func (p *iconPen) py(y float32) float32 { return p.oy + y*p.s }

func (p *iconPen) line(x1, y1, x2, y2 float32) {
	pGdipDrawLine.Call(p.g, p.pen, f32u(p.px(x1)), f32u(p.py(y1)), f32u(p.px(x2)), f32u(p.py(y2)))
}

func (p *iconPen) poly(coords ...float32) {
	n := len(coords) / 2
	if n < 2 {
		return
	}
	pts := make([]gdipPointF, n)
	for i := 0; i < n; i++ {
		pts[i] = gdipPointF{X: p.px(coords[i*2]), Y: p.py(coords[i*2+1])}
	}
	pGdipDrawLines.Call(p.g, p.pen, uintptr(unsafe.Pointer(&pts[0])), uintptr(n))
}

func (p *iconPen) circle(cx, cy, r float32) {
	pGdipDrawEllipse.Call(p.g, p.pen, f32u(p.px(cx-r)), f32u(p.py(cy-r)), f32u(r*2*p.s), f32u(r*2*p.s))
}

func (p *iconPen) rect(x, y, w, h, r float32) {
	path := makeRoundRectPath(p.px(x), p.py(y), w*p.s, h*p.s, r*p.s)
	if path == 0 {
		return
	}
	defer pGdipDeletePath.Call(path)
	pGdipDrawPath.Call(p.g, p.pen, path)
}

func (p *iconPen) arc(cx, cy, r, startDeg, sweepDeg float32) {
	pGdipDrawArc.Call(p.g, p.pen, f32u(p.px(cx-r)), f32u(p.py(cy-r)), f32u(r*2*p.s), f32u(r*2*p.s), f32u(startDeg), f32u(sweepDeg))
}

// drawRailIcon 绘制指定 id 的 16×16 矢量图标。
func drawRailIcon(c *gdipCanvas, id string, cx, cy, size float32, argb uint32) {
	p := newIconPen(c, cx, cy, size, argb, 1.8)
	if p == nil {
		return
	}
	defer p.Close()

	switch id {
	case "clarity": // 画质：显示器 + 底座
		p.rect(2, 4, 20, 14, 2)
		p.line(8, 21, 16, 21)
		p.line(12, 18, 12, 21)

	case "iploc": // IP定位：定位水滴 + 内圆
		p.arc(12, 10, 7, 150, 240)
		p.poly(5.9, 13.5, 12, 22, 18.1, 13.5)
		p.circle(12, 10, 2.8)

	case "sms": // 接收短信：信封
		p.rect(2, 4, 20, 16, 2)
		p.poly(22, 7, 12, 13, 2, 7)

	case "contact": // 添加联系人：人物 + 加号
		p.circle(9, 7, 4)
		p.arc(9, 21, 7, 180, 180)
		p.line(19, 8, 19, 14)
		p.line(16, 11, 22, 11)

	case "upload": // 文件上传：向上箭头 + 托盘
		p.poly(21, 15, 21, 19, 19.5, 20.5, 4.5, 20.5, 3, 19, 3, 15)
		p.poly(17, 8, 12, 3, 7, 8)
		p.line(12, 3, 12, 15)

	case "ctrl": // 批量控制：双显示器
		p.rect(2, 3, 12, 9, 1.5)
		p.rect(10, 12, 12, 9, 1.5)

	case "cam": // 音视频推流：摄像机
		p.rect(2, 5, 14, 14, 2)
		p.poly(22, 7.5, 16, 12, 22, 16.5, 22, 7.5)

	case "keymap": // 键盘映射：键盘 + 键帽
		p.rect(2, 4, 20, 16, 2)
		p.line(6, 9, 6.2, 9)
		p.line(10, 9, 10.2, 9)
		p.line(14, 9, 14.2, 9)
		p.line(18, 9, 18.2, 9)
		p.line(6, 13, 6.2, 13)
		p.line(18, 13, 18.2, 13)
		p.line(9, 16, 15, 16)

	case "topmost": // 窗口置顶：图钉
		p.line(12, 17, 12, 22)
		p.poly(5, 17, 19, 17, 16.5, 12, 16, 5, 18, 3, 6, 3, 8, 5, 7.5, 12, 5, 17)

	case "rotate": // 旋转：清爽弧形刷新箭头
		p.arc(12, 12, 8.2, -35, 290)
		p.poly(20.5, 4.5, 20.5, 9.5, 15.5, 9.5)

	case "fullscreen": // 全屏：四角扩展
		p.poly(8, 3, 3, 3, 3, 8)
		p.poly(21, 8, 21, 3, 16, 3)
		p.poly(3, 16, 3, 21, 8, 21)
		p.poly(16, 21, 21, 21, 21, 16)

	case "screenshot": // 截图：相机 + 镜头
		p.poly(2, 8, 6.5, 8, 8.5, 5, 15.5, 5, 17.5, 8, 22, 8, 22, 19, 2, 19, 2, 8)
		p.circle(12, 13.5, 3.5)

	case "volup": // 音量+：喇叭 + 加号
		p.poly(11, 5, 6, 9, 2, 9, 2, 15, 6, 15, 11, 19, 11, 5)
		p.line(15.5, 12, 21.5, 12)
		p.line(18.5, 9, 18.5, 15)

	case "voldown": // 音量-：喇叭 + 减号
		p.poly(11, 5, 6, 9, 2, 9, 2, 15, 6, 15, 11, 19, 11, 5)
		p.line(15.5, 12, 21.5, 12)

	case "arrange": // 排列窗口：四宫格
		p.rect(3, 3, 7, 7, 1)
		p.rect(14, 3, 7, 7, 1)
		p.rect(3, 14, 7, 7, 1)
		p.rect(14, 14, 7, 7, 1)

	case "km_tap": // 点击按钮
		p.circle(12, 12, 7.5)
		p.circle(12, 12, 2.2)

	case "km_dpad": // 摇杆十字
		p.circle(12, 12, 8.5)
		p.line(12, 7.5, 12, 16.5)
		p.line(7.5, 12, 16.5, 12)

	case "km_aim": // 准星视角（十字靶心）
		p.circle(12, 12, 6.2)
		p.line(12, 2.5, 12, 6.5)
		p.line(12, 17.5, 12, 21.5)
		p.line(2.5, 12, 6.5, 12)
		p.line(17.5, 12, 21.5, 12)

	case "km_fire": // 左键开火（双环靶心）
		p.circle(12, 12, 8.2)
		p.circle(12, 12, 3.8)
		p.line(12, 2, 12, 5)
		p.line(12, 19, 12, 22)

	case "km_skill": // MOBA 智能施法（轮盘 + 指向箭头）
		p.circle(11, 13, 6.5)
		p.line(11, 13, 19.5, 4.5)
		p.poly(14.5, 4.5, 19.5, 4.5, 19.5, 9.5)

	case "km_swipe": // 滑动曲线箭头
		p.line(5, 18, 19, 6)
		p.poly(13, 6, 19, 6, 19, 12)

	case "km_android": // 手机
		p.rect(6, 2.5, 12, 19, 2)
		p.line(10.5, 18, 13.5, 18)

	case "close": // × 关闭图标
		p.line(6, 6, 18, 18)
		p.line(18, 6, 6, 18)
	}
}
