//go:build windows

package main

import (
	"fmt"
	"math"
	"strings"
)

// sideui_widgets.go — 可复用原生 Win32/GDI+ UI 组件库。
//
// 采用「单遍布局+收集命中区域+绘制」的轻量架构：
// 每次 WM_PAINT 时由 sideCtx 顺序绘制控件并登记 sideHit（点击/拖拽/悬停），
// 保证视觉与点击区域 100% 同步，无需维护复杂的控件树。

type sideRect struct {
	X, Y, W, H int32
}

func (r sideRect) Contains(x, y int32) bool {
	return x >= r.X && x < r.X+r.W && y >= r.Y && y < r.Y+r.H
}

type sideHit struct {
	ID       string
	Rect     sideRect
	Tooltip  string
	Hand     bool
	Disabled bool
	OnClick  func()
	// OnDrag 若非 nil，表示支持鼠标按下拖动（如 Slider）；参数为鼠标 X 坐标
	OnDrag func(x int32, final bool)
}

type sideBtnVariant int

const (
	btnPrimary        sideBtnVariant = iota // 蓝色主按钮 .accent-btn
	btnOutline                              // 次级描边按钮 .mini-btn
	btnDanger                               // 实心红危险态（备用）
	btnCamStop                              // 浅红底红字 .accent-btn.cam-stop
	btnCamSwitch                            // 浅灰底蓝字 .accent-btn.cam-switch
	btnDangerOutline                        // 描边红字 .mini-btn.danger（删除确认态）
	btnPrimaryOutline                       // 描边蓝字 .primary-btn（设为主控）
	btnGhost                                // 透明微按钮
)

type sideCtx struct {
	c       *gdipCanvas
	hoverID string
	pressID string
	hits    *[]sideHit
	clip    sideRect // 当前内容区裁剪边界（命中测试同时受此边界裁剪）
}

func (ctx *sideCtx) addHit(h sideHit) {
	if h.Disabled {
		return
	}
	// 与裁剪区域求交，防止滚出视口的按钮被点到
	if ctx.clip.W > 0 && ctx.clip.H > 0 {
		l := sideMax32(h.Rect.X, ctx.clip.X)
		t := sideMax32(h.Rect.Y, ctx.clip.Y)
		r := sideMin32(h.Rect.X+h.Rect.W, ctx.clip.X+ctx.clip.W)
		b := sideMin32(h.Rect.Y+h.Rect.H, ctx.clip.Y+ctx.clip.H)
		if r <= l || b <= t {
			return
		}
		h.Rect = sideRect{X: l, Y: t, W: r - l, H: b - t}
	}
	*ctx.hits = append(*ctx.hits, h)
}

func (ctx *sideCtx) isHover(id string) bool { return id != "" && ctx.hoverID == id }
func (ctx *sideCtx) isPress(id string) bool { return id != "" && ctx.pressID == id }

// ─── 组件 1：Button ──────────────────────────────────────────────────────────

func (ctx *sideCtx) DrawButton(id, label string, r sideRect, variant sideBtnVariant, disabled bool, fontSize float32, onClick func()) {
	hov := !disabled && ctx.isHover(id)
	prs := !disabled && ctx.isPress(id)
	if fontSize <= 0 {
		fontSize = 11.5
	}
	var bg, border, fg uint32
	switch variant {
	case btnPrimary:
		bg, fg = colAccent, colOnAccent
		if hov {
			bg = colAccentHov
		}
		if prs {
			bg = 0xFF3474B6
		}
		if disabled {
			bg = 0x734A90D9
		}
	case btnDanger:
		bg, fg = colErr, colOnAccent
		if hov {
			bg = colErrHov
		}
		if disabled {
			bg = 0x73D94060
		}
	case btnCamStop:
		// 对齐 side.css .accent-btn.cam-stop: background:rgba(217,64,96,.1); color:var(--err)
		bg, fg = colErrTint, colErr
		if hov {
			bg = 0x29D94060
		}
		if disabled {
			fg = 0x73D94060
		}
	case btnCamSwitch:
		// 对齐 side.css .accent-btn.cam-switch: background:var(--surface); color:var(--accent)
		bg, fg = colSurface, colAccent
		if hov {
			bg = colSurfaceHi
		}
		if disabled {
			fg = 0x734A90D9
		}
	case btnOutline:
		// 对齐 side.css .mini-btn: border:1px solid var(--line-hi); background:var(--surface); color:var(--text-2)
		bg, border, fg = colSurface, colLineHi, colText2
		if hov {
			border, fg = colAccent, colAccent
		}
		if prs {
			bg = colSurfaceHi
		}
		if disabled {
			fg = 0x664A4A5A
			border = colLine
		}
	case btnDangerOutline:
		// 对齐 side.css .mini-btn.danger
		bg, border, fg = colSurface, colErr, colErr
		if hov {
			bg = colErrTint
		}
		if disabled {
			fg = 0x66D94060
		}
	case btnPrimaryOutline:
		// 对齐 side.css .primary-btn
		bg, border, fg = colSurface, colLineHi, colAccent
		if hov {
			border, bg = colAccent, colSurfaceHi
		}
		if disabled {
			fg = 0x664A90D9
		}
	case btnGhost:
		bg, fg = 0, colText3
		if hov {
			bg, fg = colSurfaceHi, colText1
		}
		if prs {
			bg = colSurfacePress
		}
	}
	rad := float32(8)
	if bg != 0 {
		ctx.c.FillRoundRect(float32(r.X), float32(r.Y), float32(r.W), float32(r.H), rad, bg)
	}
	if border != 0 {
		ctx.c.StrokeRoundRect(float32(r.X)+0.5, float32(r.Y)+0.5, float32(r.W)-1, float32(r.H)-1, rad, 1, border, false)
	}
	bold := variant == btnPrimary || variant == btnDanger || variant == btnCamStop || variant == btnCamSwitch
	ctx.c.DrawText(label, float32(r.X+4), float32(r.Y), float32(r.W-8), float32(r.H), fontSize, bold, false, fg, gdipStringAlignCenter, gdipStringAlignCenter, true)
	ctx.addHit(sideHit{ID: id, Rect: r, Hand: true, Disabled: disabled, OnClick: onClick})
}

// DrawOptGrid 严格对齐 side.css .opt-grid / .opt-item：等宽独立圆角方块（gap=5px）。
func (ctx *sideCtx) DrawOptGrid(idPrefix string, items []segItem, selected string, r sideRect, onSelect func(val string)) {
	n := int32(len(items))
	if n == 0 {
		return
	}
	const gap = int32(5)
	cellW := (r.W - gap*(n-1)) / n
	for i, it := range items {
		ix := r.X + int32(i)*(cellW+gap)
		iw := cellW
		if i == len(items)-1 {
			iw = (r.X + r.W) - ix
		}
		ir := sideRect{X: ix, Y: r.Y, W: iw, H: r.H}
		itemID := fmt.Sprintf("%s:%s", idPrefix, it.Value)
		sel := it.Value == selected
		hov := ctx.isHover(itemID)
		bg := colSurface
		fg := colText3
		var bdr uint32
		if sel {
			bg = colAccent
			fg = colOnAccent
		} else if hov {
			fg = colText2
			bdr = colLineHi
		}
		ctx.c.FillRoundRect(float32(ir.X), float32(ir.Y), float32(ir.W), float32(ir.H), 8, bg)
		if bdr != 0 {
			ctx.c.StrokeRoundRect(float32(ir.X)+0.5, float32(ir.Y)+0.5, float32(ir.W)-1, float32(ir.H)-1, 8, 1, bdr, false)
		}
		ctx.c.DrawText(it.Label, float32(ir.X), float32(ir.Y), float32(ir.W), float32(ir.H), 11, sel, false, fg, gdipStringAlignCenter, gdipStringAlignCenter, true)
		val := it.Value
		ctx.addHit(sideHit{ID: itemID, Rect: ir, Hand: true, OnClick: func() { onSelect(val) }})
	}
}

// ─── 组件 2：Segmented 分段单选 ──────────────────────────────────────────────

type segItem struct {
	Value string
	Label string
}

func (ctx *sideCtx) DrawSegmented(idPrefix string, items []segItem, selected string, r sideRect, onSelect func(val string)) {
	if len(items) == 0 {
		return
	}
	ctx.c.FillRoundRect(float32(r.X), float32(r.Y), float32(r.W), float32(r.H), 8, colSurface)
	ctx.c.StrokeRoundRect(float32(r.X)+0.5, float32(r.Y)+0.5, float32(r.W)-1, float32(r.H)-1, 8, 1, colLine, false)

	n := int32(len(items))
	cellW := float32(r.W) / float32(n)
	for i, it := range items {
		x0 := float32(r.X) + float32(i)*cellW
		w := cellW
		if i == len(items)-1 {
			w = float32(r.X+r.W) - x0
		}
		itemID := fmt.Sprintf("%s:%s", idPrefix, it.Value)
		itemRect := sideRect{X: int32(x0), Y: r.Y, W: int32(math.Round(float64(w))), H: r.H}
		active := it.Value == selected
		hov := ctx.isHover(itemID)
		fg := colText3
		if active {
			ctx.c.FillRoundRect(x0+1, float32(r.Y)+1, w-2, float32(r.H)-2, 7, colAccent)
			fg = colOnAccent
		} else if hov {
			ctx.c.FillRoundRect(x0+1, float32(r.Y)+1, w-2, float32(r.H)-2, 7, colSurfaceHi)
			fg = colText2
		}
		ctx.c.DrawText(it.Label, x0, float32(r.Y), w, float32(r.H), 11, active, false, fg, gdipStringAlignCenter, gdipStringAlignCenter, true)
		val := it.Value
		ctx.addHit(sideHit{ID: itemID, Rect: itemRect, Hand: true, OnClick: func() { onSelect(val) }})
	}
}

// ─── 组件 3：Toggle 圆角滑块开关（对齐 side.css .kswitch/.tgl: 30x17, knob 13x13）

func (ctx *sideCtx) DrawToggle(id string, on bool, x, y int32, onToggle func()) {
	const w, h int32 = 30, 17
	r := sideRect{X: x, Y: y, W: w, H: h}
	bg := colLineHi
	if on {
		bg = colAccent
	}
	ctx.c.FillRoundRect(float32(x), float32(y), float32(w), float32(h), 8.5, bg)
	knobX := float32(x) + 2 + 6.5
	if on {
		knobX = float32(x) + 15 + 6.5
	}
	knobY := float32(y) + 8.5
	ctx.c.FillCircle(knobX, knobY+0.8, 6.5, 0x33000000)
	ctx.c.FillCircle(knobX, knobY, 6.5, 0xFFFFFFFF)
	ctx.addHit(sideHit{ID: id, Rect: r, Hand: true, OnClick: onToggle})
}

// ─── 组件 4：Checkbox 复选框（支持禁用置灰态，对齐 side_body.html #upload-autogrant）

func (ctx *sideCtx) DrawCheckbox(id, label string, checked, disabled bool, r sideRect, onToggle func()) {
	const boxSz int32 = 12
	by := r.Y + (r.H-boxSz)/2
	if checked && !disabled {
		ctx.c.FillRoundRect(float32(r.X), float32(by), float32(boxSz), float32(boxSz), 3, colAccent)
		ctx.c.DrawLine(float32(r.X)+2.6, float32(by)+6.2, float32(r.X)+5.0, float32(by)+8.6, 1.6, colOnAccent)
		ctx.c.DrawLine(float32(r.X)+5.0, float32(by)+8.6, float32(r.X)+9.4, float32(by)+3.6, 1.6, colOnAccent)
	} else {
		bg := colBgPanel
		bdr := colLineHi
		if disabled {
			bg = colSurface
			bdr = colLine
		} else if ctx.isHover(id) {
			bdr = colAccent
		}
		ctx.c.FillRoundRect(float32(r.X), float32(by), float32(boxSz), float32(boxSz), 3, bg)
		ctx.c.StrokeRoundRect(float32(r.X)+0.5, float32(by)+0.5, float32(boxSz)-1, float32(boxSz)-1, 3, 1, bdr, false)
	}
	fg := colText2
	if disabled {
		fg = 0x734A4A5A
	}
	ctx.c.DrawText(label, float32(r.X+boxSz+5), float32(r.Y), float32(r.W-boxSz-5), float32(r.H), 10.5, false, false, fg, gdipStringAlignNear, gdipStringAlignCenter, true)
	ctx.addHit(sideHit{ID: id, Rect: r, Hand: true, Disabled: disabled, OnClick: onToggle})
}

// ─── 组件 5：Slider 圆角轨道滑块 ─────────────────────────────────────────────

func (ctx *sideCtx) DrawSlider(id string, minVal, maxVal, curVal int, r sideRect, onChange func(val int, final bool)) {
	if maxVal <= minVal {
		return
	}
	if curVal < minVal {
		curVal = minVal
	}
	if curVal > maxVal {
		curVal = maxVal
	}
	const pad = float32(7)
	trackX := float32(r.X) + pad
	trackW := float32(r.W) - pad*2
	if trackW < 10 {
		return
	}
	cy := float32(r.Y) + float32(r.H)/2
	ratio := float32(curVal-minVal) / float32(maxVal-minVal)
	knobX := trackX + ratio*trackW

	ctx.c.FillRoundRect(trackX, cy-2, trackW, 4, 2, colSwitchOff)
	if ratio > 0 {
		ctx.c.FillRoundRect(trackX, cy-2, ratio*trackW, 4, 2, colAccent)
	}
	ctx.c.FillCircle(knobX, cy+0.8, 6.5, 0x26000000)
	ctx.c.FillCircle(knobX, cy, 6.5, colAccent)
	ctx.c.FillCircle(knobX, cy, 3, colOnAccent)

	compute := func(mx int32) int {
		t := (float32(mx) - trackX) / trackW
		if t < 0 {
			t = 0
		}
		if t > 1 {
			t = 1
		}
		return minVal + int(math.Round(float64(t)*float64(maxVal-minVal)))
	}
	ctx.addHit(sideHit{
		ID:   id,
		Rect: r,
		Hand: true,
		OnDrag: func(mx int32, final bool) {
			onChange(compute(mx), final)
		},
	})
}

// ─── 组件 6：Dropdown 触发按钮 ───────────────────────────────────────────────

func (ctx *sideCtx) DrawDropdownTrigger(id, label, placeholder string, r sideRect, open, disabled, borderless bool, onClick func()) {
	hov := !disabled && ctx.isHover(id)
	bg := colSurface
	if borderless {
		bg = 0
		if hov || open {
			bg = colSurfaceHi
		}
	}
	if bg != 0 {
		ctx.c.FillRoundRect(float32(r.X), float32(r.Y), float32(r.W), float32(r.H), 8, bg)
	}
	if !borderless {
		if open {
			ctx.c.StrokeRoundRect(float32(r.X)-1, float32(r.Y)-1, float32(r.W)+2, float32(r.H)+2, 9, 2, colAccentGlow, false)
			ctx.c.StrokeRoundRect(float32(r.X)+0.5, float32(r.Y)+0.5, float32(r.W)-1, float32(r.H)-1, 8, 1, colAccent, false)
		} else if hov {
			ctx.c.StrokeRoundRect(float32(r.X)+0.5, float32(r.Y)+0.5, float32(r.W)-1, float32(r.H)-1, 8, 1, colLineHi, false)
		}
	}
	txt := label
	fg := colText1
	if txt == "" {
		txt = placeholder
		fg = colText3
	}
	if disabled {
		fg = colText3
	}
	ctx.c.DrawText(txt, float32(r.X+9), float32(r.Y), float32(r.W-26), float32(r.H), 11.5, false, false, fg, gdipStringAlignNear, gdipStringAlignCenter, true)
	// 右侧下拉三角
	ax := float32(r.X + r.W - 14)
	ay := float32(r.Y) + float32(r.H)/2
	if open {
		ctx.c.DrawLine(ax-3, ay+1.5, ax, ay-2, 1.4, colText3)
		ctx.c.DrawLine(ax, ay-2, ax+3, ay+1.5, 1.4, colText3)
	} else {
		ctx.c.DrawLine(ax-3, ay-1.5, ax, ay+2, 1.4, colText3)
		ctx.c.DrawLine(ax, ay+2, ax+3, ay-1.5, 1.4, colText3)
	}
	ctx.addHit(sideHit{ID: id, Rect: r, Hand: true, Disabled: disabled, OnClick: onClick})
}

// ─── 组件 7：Dropzone + ProgressBar（严格对齐 side.css .upload-dropzone）──────

func (ctx *sideCtx) DrawDropzone(id, title, sub string, r sideRect, onClick func()) {
	hov := ctx.isHover(id)
	border := colLineHi
	if hov {
		border = colAccent
		ctx.c.FillRoundRect(float32(r.X), float32(r.Y), float32(r.W), float32(r.H), 10, 0x0F4A90D9) // rgba(74,144,217,0.06)
	}
	ctx.c.StrokeRoundRect(float32(r.X)+0.8, float32(r.Y)+0.8, float32(r.W)-1.6, float32(r.H)-1.6, 10, 1.5, border, true)

	// 原版无大图标，仅居中两行简洁文字
	ctx.c.DrawText(title, float32(r.X+8), float32(r.Y+18), float32(r.W-16), 17, 11, false, false, colText2, gdipStringAlignCenter, gdipStringAlignCenter, true)
	ctx.c.DrawText(sub, float32(r.X+8), float32(r.Y+36), float32(r.W-16), 15, 10, false, false, 0x994A4A5A, gdipStringAlignCenter, gdipStringAlignCenter, true)
	ctx.addHit(sideHit{ID: id, Rect: r, Hand: true, OnClick: onClick})
}

func (ctx *sideCtx) DrawProgressBar(pct int, r sideRect) {
	if pct < 0 {
		pct = 0
	}
	if pct > 100 {
		pct = 100
	}
	rad := float32(r.H) / 2
	ctx.c.FillRoundRect(float32(r.X), float32(r.Y), float32(r.W), float32(r.H), rad, colLineHi)
	if pct > 0 {
		fw := float32(r.W) * float32(pct) / 100.0
		if fw < float32(r.H) {
			fw = float32(r.H)
		}
		ctx.c.FillRoundRect(float32(r.X), float32(r.Y), fw, float32(r.H), rad, colAccent)
	}
}

// ─── 组件 8：Card / InputBox / FieldRow / Keycap / Status / Scrollbar ────────

func (ctx *sideCtx) DrawCard(r sideRect) {
	ctx.c.FillRoundRect(float32(r.X), float32(r.Y), float32(r.W), float32(r.H), 10, colSurface)
	ctx.c.StrokeRoundRect(float32(r.X)+0.5, float32(r.Y)+0.5, float32(r.W)-1, float32(r.H)-1, 10, 1, colLine, false)
}

func (ctx *sideCtx) DrawEditFrame(r sideRect, focused bool) {
	// 对齐 side.css .text-input：未聚焦纯 surface 灰底无边框，聚焦显蓝框 + 2px 浅蓝光晕
	ctx.c.FillRoundRect(float32(r.X), float32(r.Y), float32(r.W), float32(r.H), 8, colSurface)
	if focused {
		ctx.c.StrokeRoundRect(float32(r.X)-1, float32(r.Y)-1, float32(r.W)+2, float32(r.H)+2, 9, 2, colAccentGlow, false)
		ctx.c.StrokeRoundRect(float32(r.X)+0.5, float32(r.Y)+0.5, float32(r.W)-1, float32(r.H)-1, 8, 1, colAccent, false)
	}
}

// DrawFieldRowLabel 绘制原版横排 .field-row 左侧 60px 标签与可选底部分割线，返回右侧控件矩形。
func (ctx *sideCtx) DrawFieldRowLabel(label string, x, y, w, rowH int32, bottomLine bool) sideRect {
	const labelW = int32(60)
	const gap = int32(9)
	ctx.c.DrawText(label, float32(x), float32(y), float32(labelW), float32(rowH), 10.5, false, false, colText3, gdipStringAlignNear, gdipStringAlignCenter, true)
	if bottomLine {
		ctx.c.DrawLine(float32(x), float32(y+rowH)-0.5, float32(x+w), float32(y+rowH)-0.5, 1, colLine)
	}
	ctrlH := int32(28)
	if ctrlH > rowH-4 {
		ctrlH = rowH - 4
	}
	return sideRect{
		X: x + labelW + gap,
		Y: y + (rowH-ctrlH)/2,
		W: w - labelW - gap,
		H: ctrlH,
	}
}

// DrawKeycap 绘制原版 .keycap 小键帽，返回占用宽度。
func (ctx *sideCtx) DrawKeycap(label string, empty bool, x, y int32) int32 {
	txt := label
	if empty || txt == "" {
		txt = "···"
		empty = true
	}
	tw, _ := ctx.c.MeasureText(txt, 100, 10, true, true, true)
	kw := int32(math.Ceil(float64(tw))) + 10
	if kw < 20 {
		kw = 20
	}
	const kh = int32(20)
	if empty {
		ctx.c.StrokeRoundRect(float32(x)+0.5, float32(y)+0.5, float32(kw)-1, float32(kh)-1, 5, 1, colLineHi, true)
		ctx.c.DrawText(txt, float32(x), float32(y), float32(kw), float32(kh), 10, true, true, colText3, gdipStringAlignCenter, gdipStringAlignCenter, true)
	} else {
		// 底部立体阴影 + 灰底细边
		ctx.c.FillRoundRect(float32(x), float32(y)+1.5, float32(kw), float32(kh), 5, colLineHi)
		ctx.c.FillRoundRect(float32(x), float32(y), float32(kw), float32(kh), 5, colSurfaceHi)
		ctx.c.StrokeRoundRect(float32(x)+0.5, float32(y)+0.5, float32(kw)-1, float32(kh)-1, 5, 1, colLineHi, false)
		ctx.c.DrawText(txt, float32(x), float32(y), float32(kw), float32(kh), 10, true, true, colText1, gdipStringAlignCenter, gdipStringAlignCenter, true)
	}
	return kw
}

func isAPKFileName(name string) bool {
	return strings.HasSuffix(strings.ToLower(strings.TrimSpace(name)), ".apk")
}

func (ctx *sideCtx) DrawFieldLabel(text string, x, y, w int32) int32 {
	ctx.c.DrawText(text, float32(x), float32(y), float32(w), 16, 10.5, false, false, colText3, gdipStringAlignNear, gdipStringAlignCenter, true)
	return y + 18
}

func (ctx *sideCtx) DrawSectionTitle(text string, x, y, w int32) int32 {
	ctx.c.DrawText(text, float32(x), float32(y), float32(w), 14, 10, true, false, colText3, gdipStringAlignNear, gdipStringAlignCenter, true)
	return y + 18
}

func (ctx *sideCtx) DrawStatusMsg(text string, kind int, x, y, w int32) int32 {
	if text == "" {
		return y
	}
	fg := colText3
	if kind > 0 {
		fg = colOk
	} else if kind < 0 {
		fg = colErr
	}
	_, h := ctx.c.MeasureText(text, float32(w), 11, false, false, false)
	if h < 16 {
		h = 16
	}
	ctx.c.DrawText(text, float32(x), float32(y), float32(w), h+2, 11, false, false, fg, gdipStringAlignNear, gdipStringAlignNear, false)
	return y + int32(math.Ceil(float64(h))) + 6
}

func (ctx *sideCtx) DrawScrollbar(viewRect sideRect, contentH, scrollY int32) {
	if contentH <= viewRect.H || viewRect.H <= 0 {
		return
	}
	barH := float32(viewRect.H) * float32(viewRect.H) / float32(contentH)
	if barH < 24 {
		barH = 24
	}
	maxScroll := contentH - viewRect.H
	ratio := float32(scrollY) / float32(maxScroll)
	if ratio < 0 {
		ratio = 0
	}
	if ratio > 1 {
		ratio = 1
	}
	barY := float32(viewRect.Y) + 2 + ratio*(float32(viewRect.H)-4-barH)
	barX := float32(viewRect.X+viewRect.W) - 5
	ctx.c.FillRoundRect(barX, barY, 3.5, barH, 2, colScrollThumb)
}

func sideMin32(a, b int32) int32 {
	if a < b {
		return a
	}
	return b
}

func sideMax32(a, b int32) int32 {
	if a > b {
		return a
	}
	return b
}
