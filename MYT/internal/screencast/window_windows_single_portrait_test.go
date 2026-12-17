//go:build windows

package screencast

import (
	"testing"
)

// TestComputeSinglePortraitLayout 验证单台竖屏窗口尺寸：
// 默认 9:16（720:1280）在 scale=0.7 时画面精确为 ~449x798（零黑边、零拉伸）；
// 传入异形容器比例（如 720x1600 9:20、480x800 3:5）时按真实比例计算宽度，避免首帧跳变。
func TestComputeSinglePortraitLayout(t *testing.T) {
	frameW, frameH := computeWindowMetrics(0)
	navBarH := float64(NavBarHeight)

	// 1. 默认 9:16（720x1280）→ ~449x798
	pos := ComputeSinglePortraitLayout(SideCollapsedW, 0.7)
	picW := float64(pos.W) - float64(SideCollapsedW) - float64(frameW)
	picH := float64(pos.H) - navBarH - float64(frameH)
	if diff := int(picW) - 449; diff < -3 || diff > 3 {
		t.Errorf("default 9:16 picW = %.0f, want ~449 (±3)", picW)
	}
	if diff := int(picH) - 798; diff < -3 || diff > 3 {
		t.Errorf("default 9:16 picH = %.0f, want ~798 (±3)", picH)
	}
	// 居中哨兵：不传 -winx/-winy
	if pos.X != WinPosUnset || pos.Y != WinPosUnset {
		t.Errorf("X/Y = %d/%d, want WinPosUnset", pos.X, pos.Y)
	}

	// 2. 全面屏 720x1600（aspect=0.45）→ ~359x798
	tall := ComputeSinglePortraitLayoutForAspect(SideCollapsedW, 0.7, 720.0/1600.0)
	tallW := float64(tall.W) - float64(SideCollapsedW) - float64(frameW)
	if diff := int(tallW) - 359; diff < -5 || diff > 5 {
		t.Errorf("9:20 picW = %.0f, want ~359 (±5)", tallW)
	}

	// 3. 老竖屏 480x800（aspect=0.60）→ ~479x798
	wide := ComputeSinglePortraitLayoutForAspect(SideCollapsedW, 0.7, 480.0/800.0)
	wideW := float64(wide.W) - float64(SideCollapsedW) - float64(frameW)
	if diff := int(wideW) - 479; diff < -5 || diff > 5 {
		t.Errorf("3:5 picW = %.0f, want ~479 (±5)", wideW)
	}
}
