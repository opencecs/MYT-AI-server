package main

// letterbox.go — letterbox 几何计算与鼠标坐标映射的共享实现。
//
// GDI Renderer 和 D3D11Renderer 各自维护缓存（lbGeo/lbStale），
// 但核心计算逻辑完全相同，提取到此处消除冗余。

// letterboxSnapPx 允许消除整数截断残余黑边的像素阈值（每侧 ≤2px）。
// 与 C 侧 d3d11render.cpp / metalrender.m 保持一致：彻底取消历史 10% 拉伸容差
// （c3ee5e6c 导致 720x1280 在 480x798 窗内被非等比拉宽 ~6.9%，双线性采样发虚），
// 仅吸收等比缩放时的 1~2px 舍入误差，窗口黑边由窗口层贴合比例负责。
const letterboxSnapPx = 2

// dispRotated 该帧是否按 90° 旋转显示（与 C 侧 D3D11 三态 RotMode 同语义，
// 各渲染器帧守卫/letterbox/鼠标映射共用此判定）：
//   - portrait=true（mode 2，tebox 竖帧转正模式）：竖帧（宽<高）旋转显示，
//     横帧直通——C 侧 updateVertices/computeLetterbox 的 `rotated==2 && srcW<srcH`
//     守卫，覆盖「强制横屏但流本身已是横屏分辨率」场景（不二次旋转）；
//   - portrait=false（mode 1，V3 布尔语义）：横帧（宽>=高）旋转显示。
//
// RTSP/V3 路径 portrait 恒 false → 退化为旧判定 rotated && srcW>=srcH，逐位一致。
func dispRotated(rotated, portrait bool, srcW, srcH int32) bool {
	if portrait {
		return srcW < srcH
	}
	return rotated && srcW >= srcH
}

// decideThresholdFill 判断窗口与视频有效比例是否已在像素取整贴边范围内（无黑边、无明显拉伸）。
// 仅当严格等比 letterbox 算出的每侧黑边 ≤ letterboxSnapPx（2px）时返回 true；
// 不再对 7%~10% 比例失配做非等比拉伸。
func decideThresholdFill(winW, winH, srcW, srcH int32, rotated bool) bool {
	if winW <= 0 || winH <= 0 || srcW <= 0 || srcH <= 0 {
		return false
	}
	effW, effH := srcW, srcH
	if rotated {
		effW, effH = srcH, srcW
	}
	if winW*effH > winH*effW {
		drawW := (winH*effW + effH/2) / effH
		return winW-drawW <= letterboxSnapPx*2
	}
	drawH := (winW*effH + effW/2) / effW
	return winH-drawH <= letterboxSnapPx*2
}

// computeLetterbox 根据窗口尺寸和视频源尺寸计算严格等比 letterbox 几何。
// rotated=true（显示旋转生效，见 dispRotated）时有效尺寸宽高互换——
// 屏幕内容是旋转后的帧（srcH x srcW），letterbox 必须按转置后的比例算。
//
// 仅 fill=true（显式强制填满，如 tebox 强制旋转覆盖 forceFill）才跳过等比；
// 常规路径始终严格等比缩放（仅吸收 ≤2px 整数取整黑边），与 C 侧
// d3d11render.cpp / metalrender.m 的 computeLetterbox 逐像素一致。
func computeLetterbox(winW, winH, srcW, srcH int32, rotated, fill bool) letterboxGeo {
	if fill {
		return letterboxGeo{drawW: winW, drawH: winH, winW: winW, winH: winH}
	}

	effW, effH := srcW, srcH
	if rotated && srcW > 0 && srcH > 0 {
		effW, effH = srcH, srcW
	}

	var drawW, drawH, offX, offY int32
	if effW > 0 && effH > 0 {
		if winW*effH > winH*effW {
			drawH = winH
			drawW = (winH*effW + effH/2) / effH
			offX = (winW - drawW) / 2
		} else {
			drawW = winW
			drawH = (winW*effH + effW/2) / effW
			offY = (winH - drawH) / 2
		}
		// 总黑边 ≤4 像素（每侧 ≤2px，含奇数差 1px）时直接填满，消除整数截断残余黑边。
		if gapX := winW - drawW; gapX > 0 && gapX <= letterboxSnapPx*2 {
			drawW = winW
			offX = 0
		}
		if gapY := winH - drawH; gapY > 0 && gapY <= letterboxSnapPx*2 {
			drawH = winH
			offY = 0
		}
	}
	return letterboxGeo{drawW: drawW, drawH: drawH, offX: offX, offY: offY, winW: winW, winH: winH}
}

// scaleMouseCoords 将窗口坐标 (mx,my) 映射到视频源坐标。
// rotated=true 时坐标轴互换（窗口 Y→设备 X，窗口 X→设备 Y 翻转）。
// relInBounds=false 表示点击落在 letterbox 黑边区域外。
//
// portrait 为 tebox 强横覆盖的竖帧转正开关（tebox 专属，RTSP/V3 恒 false）：
// true 时竖帧按 RotMode 2 渲染（90° CCW，2026-11-14 方向翻转），映射走 CCW
// 逆变换分支（rot && portrait）；RotMode 1（横帧转 CW）映射公式不变。
func scaleMouseCoords(mx, my int32, g *letterboxGeo, srcW, srcH int32, rotated, portrait bool) (sx, sy uint16, ok bool) {
	if g == nil || g.drawW <= 0 || g.drawH <= 0 || srcW <= 0 || srcH <= 0 {
		return 0, 0, false
	}
	rot := dispRotated(rotated, portrait, srcW, srcH)
	relX := int32(mx) - g.offX
	relY := int32(my) - g.offY
	if relX < 0 {
		relX = 0
	} else if relX > g.drawW {
		relX = g.drawW
	}
	if relY < 0 {
		relY = 0
	} else if relY > g.drawH {
		relY = g.drawH
	}
	var x, y int32
	switch {
	case rot && portrait:
		// RotMode 2（tebox 竖帧转正，CCW 渲染）的逆变换：显示 Y→源 X 反向
		//（显示上缘=源右缘），显示 X→源 Y 正向（显示左缘=源顶缘）。与渲染
		// 侧 mode2 分支互逆（GDI rotateBGRA90CCW / D3D/Metal mode2 顶点表）。
		x = (g.drawH - relY) * srcW / g.drawH
		y = relX * srcH / g.drawW
	case rot:
		// RotMode 1（V3 横帧转正，CW 渲染）：窗口 Y→设备 X，窗口 X→设备 Y 翻转。
		x = relY * srcW / g.drawH
		y = (g.drawW - relX) * srcH / g.drawW
	default:
		x = relX * srcW / g.drawW
		y = relY * srcH / g.drawH
	}
	if x < 0 {
		x = 0
	} else if x > srcW {
		x = srcW
	}
	if y < 0 {
		y = 0
	} else if y > srcH {
		y = srcH
	}
	return uint16(x), uint16(y), true
}
