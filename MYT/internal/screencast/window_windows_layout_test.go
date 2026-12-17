//go:build windows

package screencast

import (
	"math"
	"testing"
)

// TestComputeGridLayoutAspect 验证网格格子的视频区比例与投屏方向匹配：
// 竖屏投屏（横屏源转竖显示）→ sdlArea ≈ 720:1280；
// 横屏投屏（-landscape 视频不旋转）→ sdlArea ≈ 1280:720。
// 比例错配 = 视频 letterbox 大黑边（横屏视频塞竖屏格子只占窗口高 ~32%）。
func TestComputeGridLayoutAspect(t *testing.T) {
	for _, tc := range []struct {
		name      string
		landscape bool
		want      float64
	}{
		{"portrait", false, VideoAspect},
		{"landscape", true, LandscapeAspect},
	} {
		t.Run(tc.name, func(t *testing.T) {
			g := ComputeGridLayout(8, 1.0, 0, SideCollapsedW, tc.landscape)

			if g.Cols < 1 || g.Rows < 1 {
				t.Fatalf("invalid grid: cols=%d rows=%d", g.Cols, g.Rows)
			}
			if g.BaseW <= 0 || g.BaseH <= 0 {
				t.Fatalf("invalid base size: %v x %v", g.BaseW, g.BaseH)
			}

			// 按播放器真实 updateMatrixUIScale（方向无关短/长边）反推 sdlArea 宽高比，
			// 验证与目标比例偏差 < 1.5%（零黑边、不拉伸）。
			frameW, frameH := computeWindowMetrics(0)
			clientW := g.CellW - float64(frameW)
			clientH := g.CellH - float64(frameH)
			shortSide, longSide := clientW, clientH
			if shortSide > longSide {
				shortSide, longSide = longSide, shortSide
			}
			uiScale := math.Max(0.3, math.Min(1.0, math.Min(shortSide/BaseClientW, longSide/BaseClientH)))
			scaledSideW := math.Max(SideCollapsedMin, float64(int(float64(SideCollapsedW)*uiScale)))
			navBarH := math.Max(NavBarMinHeight, float64(int(float64(NavBarHeight)*uiScale)))
			sdlW := clientW - scaledSideW
			sdlH := clientH - navBarH
			if sdlW <= 0 || sdlH <= 0 {
				t.Fatalf("non-positive sdl size: %.1fx%.1f", sdlW, sdlH)
			}
			got := sdlW / sdlH

			if math.Abs(got/tc.want-1) > 0.015 {
				t.Errorf("sdl area aspect = %.4f, want ≈%.4f (client=%.1fx%.1f side=%.1f nav=%.1f cell=%.1fx%.1f)",
					got, tc.want, clientW, clientH, scaledSideW, navBarH, g.CellW, g.CellH)
			}

			// 粗粒度方向断言（不依赖精确数值）：竖屏格子必须高>宽，横屏格子宽>高。
			if !tc.landscape && g.CellH <= g.CellW {
				t.Errorf("portrait cell should be taller than wide: %vx%v", g.CellW, g.CellH)
			}
			if tc.landscape && g.CellW <= g.CellH {
				t.Errorf("landscape cell should be wider than tall: %vx%v", g.CellW, g.CellH)
			}
		})
	}
}
