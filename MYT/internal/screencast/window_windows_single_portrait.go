//go:build windows

package screencast

import (
	"log"
	"unsafe"

	"golang.org/x/sys/windows"
)

// ComputeSinglePortraitLayout 单台竖屏投屏窗口尺寸（默认 9:16 VideoAspect）。
func ComputeSinglePortraitLayout(sideW int, scale float64) WindowPos {
	return ComputeSinglePortraitLayoutForAspect(sideW, scale, VideoAspect)
}

// ComputeSinglePortraitLayoutForAspect 按目标竖屏比例（w/h，缺省 9:16）计算单台竖屏窗口尺寸：
// 画面高基准 1140 × 用户倍率（默认 0.7 → 798px），画面宽 = 画面高 × aspect
// （默认 9:16 → 449x798；720x1600 全面屏 → 359x798；480x800 老竖屏 → 479x798），
// 再加侧栏/导航栏/边框得整窗外框——启动即匹配流比例，零黑边、零拉伸、零首帧跳变。
// 小屏放不下时按视频区等比内接到工作区（保持 picW:picH 不变）。
func ComputeSinglePortraitLayoutForAspect(sideW int, scale float64, aspect float64) WindowPos {
	u32 := windows.NewLazyDLL("user32.dll")
	pSystemParametersInfoW := u32.NewProc("SystemParametersInfoW")
	const SPI_GETWORKAREA = 0x0030
	var workArea struct{ Left, Top, Right, Bottom int32 }
	cx, cy := 0, 0
	if ret, _, _ := pSystemParametersInfoW.Call(SPI_GETWORKAREA, 0, uintptr(unsafe.Pointer(&workArea)), 0); ret != 0 {
		cx = int(workArea.Right - workArea.Left)
		cy = int(workArea.Bottom - workArea.Top)
	}

	aspect = normalizeSinglePortraitAspect(aspect)
	frameW, frameH := computeWindowMetrics(0)
	picH := singlePortraitPicH * scale
	picW := picH * aspect

	// navBar 按 matrixUIScale 缩放（与 player updateMatrixUIScale 同式）：
	// uiScale = min(clientW/BaseClientW, clientH/BaseClientH)，clamp[0.3,1.0]
	calcNavBarH := func(pw, ph float64) float64 {
		clientW := pw + float64(sideW)
		clientH := ph + float64(NavBarHeight)
		uiScale := clientW / BaseClientW
		if h := clientH / BaseClientH; h < uiScale {
			uiScale = h
		}
		if uiScale > 1.0 {
			uiScale = 1.0
		}
		if uiScale < 0.3 {
			uiScale = 0.3
		}
		navH := float64(NavBarHeight) * uiScale
		if navH < NavBarMinHeight {
			navH = NavBarMinHeight
		}
		return navH
	}

	navBarH := calcNavBarH(picW, picH)
	winW := picW + float64(sideW) + float64(frameW)
	winH := picH + navBarH + float64(frameH)

	// 小屏放不下时按视频区等比内接到工作区（仅缩 picW/picH，不破坏画面比例）
	if cx > 0 && cy > 0 {
		maxW, maxH := float64(cx), float64(cy)
		if winW > maxW || winH > maxH {
			maxPicW := maxW - float64(sideW) - float64(frameW)
			maxPicH := maxH - navBarH - float64(frameH)
			if maxPicW > 0 && maxPicH > 0 {
				s := minFloat(maxPicW/picW, maxPicH/picH)
				if s > 0 && s < 1 {
					picW *= s
					picH *= s
					navBarH = calcNavBarH(picW, picH)
					winW = picW + float64(sideW) + float64(frameW)
					winH = picH + navBarH + float64(frameH)
				}
			}
		}
	}

	log.Printf("[layout] single portrait: win=%dx%d pic=%.0fx%.0f aspect=%.4f sideW=%d frame=%dx%d scale=%.2f work=%dx%d",
		int(winW+0.5), int(winH+0.5), picW, picH, aspect, sideW, frameW, frameH, scale, cx, cy)
	return WindowPos{X: WinPosUnset, Y: WinPosUnset, W: int(winW + 0.5), H: int(winH + 0.5)}
}
