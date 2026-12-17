package main

import "testing"

// letterbox_test.go — 严格等比 letterbox（仅吸收 ≤2px 整数取整黑边，不再对 7%~10% 偏差拉伸）。

func TestDecideThresholdFill(t *testing.T) {
	cases := []struct {
		name       string
		winW, winH int32
		srcW, srcH int32
		rotated    bool
		want       bool
	}{
		// 9:16 精确窗口装 720x1280 流（449x798）：每侧取整误差 ≤2px → 无黑边贴满。
		{"single-portrait-9x16", 449, 798, 720, 1280, false, true},
		// 旧壳子 480:798（0.6015）装 720:1280（0.5625）流：偏差 ~6.9%（单侧 ~15px > 2px）→ 严禁非等比拉伸！
		{"old-shell-480x798-must-not-stretch", 480, 798, 720, 1280, false, false},
		// 最大化 16:9 窗口放竖屏流 → letterbox 黑边。
		{"maximized-16x9-vs-portrait", 1600, 900, 720, 1280, false, false},
		// 拖成宽扁：横屏流放 16:9 之外的宽扁窗。
		{"wide-flat-vs-landscape", 2000, 600, 1280, 720, false, false},
		// 恰好同比例（整数取整 ≤2px）→ 填满。
		{"same-aspect", 640, 1138, 720, 1280, false, true},
		// 旋转：横屏源旋转进竖窗（有效比例宽高互换后同比例）→ 填满。
		{"rotated-landscape-in-portrait", 720, 1280, 1280, 720, true, true},
		// 源尺寸未知 → 不填满（等源元数据就绪重算）。
		{"unknown-source", 480, 798, 0, 0, false, false},
	}
	for _, tc := range cases {
		if got := decideThresholdFill(tc.winW, tc.winH, tc.srcW, tc.srcH, tc.rotated); got != tc.want {
			t.Errorf("%s: decideThresholdFill(%d,%d,%d,%d,rot=%v)=%v, want %v",
				tc.name, tc.winW, tc.winH, tc.srcW, tc.srcH, tc.rotated, got, tc.want)
		}
	}
}

// 同比例窗口填满：1280x720 源放 1280x720 窗。
func TestDecideThresholdFillSameAspect(t *testing.T) {
	if !decideThresholdFill(1280, 720, 1280, 720, false) {
		t.Error("same aspect should fill")
	}
}

// 严格等比往返：9:16 窗口无黑边填满；失配比例（旧壳子 480x798 / 最大化 16:9）均严格等比 letterbox 不拉伸。
func TestComputeLetterboxRoundTrip(t *testing.T) {
	exact := computeLetterbox(449, 798, 720, 1280, false, false)
	if exact.drawW != 449 || exact.drawH != 798 || exact.offX != 0 || exact.offY != 0 {
		t.Errorf("9:16 window should fill without black bars: geo=%+v", exact)
	}
	shell := computeLetterbox(480, 798, 720, 1280, false, false)
	if shell.drawW != 449 || shell.drawH != 798 || shell.offX <= 10 {
		t.Errorf("480x798 window must letterbox 720x1280 without stretching: geo=%+v", shell)
	}
	maxed := computeLetterbox(1600, 900, 720, 1280, false, false)
	if maxed.drawW == 1600 || maxed.offX == 0 {
		t.Errorf("16:9 window should letterbox (horizontal bars): geo=%+v", maxed)
	}
	back := computeLetterbox(449, 798, 720, 1280, false, false)
	if back.drawW != 449 || back.drawH != 798 {
		t.Errorf("restored 9:16 window should fill again: geo=%+v", back)
	}
}

// 鼠标映射：9:16 贴满时角点映射到源角点；letterbox 时黑边区域 clamp 到边缘（不越界）。
func TestScaleMouseCoordsBothModes(t *testing.T) {
	// 精确 9:16（449x798 装 720x1280）：无黑边，角点精确映射。
	g := computeLetterbox(449, 798, 720, 1280, false, false)
	sx, sy, ok := scaleMouseCoords(448, 797, &g, 720, 1280, false, false)
	if !ok || sx != 718 || sy != 1278 {
		t.Errorf("exact 9:16 bottom-right: got (%d,%d,%v), want (718,1278,true)", sx, sy, ok)
	}
	sx, sy, ok = scaleMouseCoords(0, 0, &g, 720, 1280, false, false)
	if !ok || sx != 0 || sy != 0 {
		t.Errorf("exact 9:16 top-left: got (%d,%d,%v), want (0,0,true)", sx, sy, ok)
	}
	// letterbox：1600x900 窗装 720x1280 流，offX 居中；黑边点击 clamp 到源边缘。
	g = computeLetterbox(1600, 900, 720, 1280, false, false)
	if g.offX <= 0 {
		t.Fatalf("expect horizontal bars, geo=%+v", g)
	}
	sx, sy, ok = scaleMouseCoords(10, 450, &g, 720, 1280, false, false) // 左黑边
	if !ok || sx != 0 {
		t.Errorf("letterbox left bar: got (%d,%d,%v), want (0,*,true)", sx, sy, ok)
	}
	sx, _, _ = scaleMouseCoords(1590, 450, &g, 720, 1280, false, false) // 右黑边
	if sx != 720 {
		t.Errorf("letterbox right bar: got sx=%d, want 720", sx)
	}
}

// 2026-11-12 强制旋转修复：dispRotated 判定 + 竖帧转正时 letterbox 按转置比例算。
func TestDispRotated(t *testing.T) {
	cases := []struct {
		name              string
		rotated, portrait bool
		srcW, srcH        int32
		want              bool
	}{
		// mode 2（portrait）：竖帧转、横帧直通。
		{"portrait-mode-rotates-portrait-frame", true, true, 720, 1600, true},
		{"portrait-mode-passthrough-landscape", true, true, 1600, 720, false},
		// mode 1（布尔语义）：横帧转、竖帧不转（V3 惯例不变）。
		{"bool-mode-rotates-landscape", true, false, 1280, 720, true},
		{"bool-mode-skips-portrait", true, false, 720, 1600, false},
		{"no-rotation", false, false, 720, 1600, false},
	}
	for _, tc := range cases {
		if got := dispRotated(tc.rotated, tc.portrait, tc.srcW, tc.srcH); got != tc.want {
			t.Errorf("%s: dispRotated=%v, want %v", tc.name, got, tc.want)
		}
	}
}

// 竖屏帧强制横屏显示（RotMode 2）：横窗按转置比例（1600x720）letterbox →
// 填满或横向居中，不再算出「居中小竖条 + 大黑边」。
func TestComputeLetterboxPortraitFrameForcedLandscape(t *testing.T) {
	// 旧 bug 复现几何：win 832x374（rotate swap 后的横窗），源 720x1600。
	// 旧实现 eff 未转置 → drawW=168（竖条）+ 两侧大黑边；新实现 eff=1600x720。
	g := computeLetterbox(832, 374, 720, 1600, true, false)
	if g.drawW != 832 || g.offY != 0 {
		t.Errorf("forced landscape should fill width: geo=%+v", g)
	}
	if g.drawH < 374-40 {
		t.Errorf("drawH should be near window height (aspect-corrected), got %d", g.drawH)
	}
	// 鼠标映射一致性：mode2（CCW 渲染）转置几何下窗口角点映射到源角点。
	// CCW 渲染：源顶边→显示左缘、源右缘→显示上缘 →
	// 窗口右上角 → 源右下角 (720,1600)，窗口左下角 → 源左上角 (0,0)。
	sx, sy, ok := scaleMouseCoords(832, 0, &g, 720, 1600, true, true)
	if !ok || sx != 720 || sy != 1600 {
		t.Errorf("mode2 top-right corner: got (%d,%d,%v), want (720,1600,true)", sx, sy, ok)
	}
	sx, sy, ok = scaleMouseCoords(0, 374, &g, 720, 1600, true, true)
	if !ok || sx != 0 || sy != 0 {
		t.Errorf("mode2 bottom-left corner: got (%d,%d,%v), want (0,0,true)", sx, sy, ok)
	}
	// mode1（CW）对照：公式不变——窗口右上角 → 源 (0,0)（CW 渲染源顶边
	// 落到显示区右边），窗口左下角 → 源右下角 (1600,720)。
	g1 := computeLetterbox(832, 374, 1600, 720, true, false)
	sx, sy, ok = scaleMouseCoords(832, 0, &g1, 1600, 720, true, false)
	if !ok || sx != 0 || sy != 0 {
		t.Errorf("mode1 top-right corner: got (%d,%d,%v), want (0,0,true)", sx, sy, ok)
	}
	sx, sy, ok = scaleMouseCoords(0, 374, &g1, 1600, 720, true, false)
	if !ok || sx != 1600 || sy != 720 {
		t.Errorf("mode1 bottom-left corner: got (%d,%d,%v), want (1600,720,true)", sx, sy, ok)
	}
}

// 强制覆盖 forceFill：填满语义覆盖阈值 letterbox（窗口横竖比例与流差异大也填满）。
func TestComputeLetterboxForceFill(t *testing.T) {
	g := computeLetterbox(1600, 900, 720, 1280, false, true) // fill=true 短路
	if g.drawW != 1600 || g.drawH != 900 {
		t.Errorf("force fill should fill window: geo=%+v", g)
	}
}
