//go:build darwin

package screencast

import (
	"log"
)

// ComputeSinglePortraitLayout 单台竖屏投屏窗口尺寸（默认 9:16 VideoAspect）。
func ComputeSinglePortraitLayout(sideW int, scale float64) WindowPos {
	return ComputeSinglePortraitLayoutForAspect(sideW, scale, VideoAspect)
}

// ComputeSinglePortraitLayoutForAspect 按目标竖屏比例（w/h，缺省 9:16）计算单台竖屏窗口尺寸。
func ComputeSinglePortraitLayoutForAspect(sideW int, scale float64, aspect float64) WindowPos {
	cx, cy := darwinScreenSize()
	if cx <= 0 || cy <= 0 {
		cx, cy = 1440, 900
	}

	aspect = normalizeSinglePortraitAspect(aspect)
	extraH := 28 // macOS 窗口 chrome（与 ComputeSingleLandscapeLayout 同款估算）
	picH := singlePortraitPicH * scale
	picW := picH * aspect
	winW := picW + float64(sideW)
	winH := picH + float64(NavBarHeight) + float64(extraH)

	if float64(cx) > 0 && float64(cy) > 0 {
		maxW, maxH := float64(cx), float64(cy)
		if winW > maxW || winH > maxH {
			maxPicW := maxW - float64(sideW)
			maxPicH := maxH - float64(NavBarHeight) - float64(extraH)
			if maxPicW > 0 && maxPicH > 0 {
				s := maxPicW / picW
				if h := maxPicH / picH; h < s {
					s = h
				}
				if s > 0 && s < 1 {
					picW *= s
					picH *= s
					winW = picW + float64(sideW)
					winH = picH + float64(NavBarHeight) + float64(extraH)
				}
			}
		}
	}

	log.Printf("[layout] single portrait: win=%dx%d pic=%.0fx%.0f aspect=%.4f sideW=%d scale=%.2f screen=%dx%d",
		int(winW+0.5), int(winH+0.5), picW, picH, aspect, sideW, scale, cx, cy)
	return WindowPos{X: WinPosUnset, Y: WinPosUnset, W: int(winW + 0.5), H: int(winH + 0.5)}
}
