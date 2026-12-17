//go:build windows

package main

import "sync/atomic"

// rotPortraitAtBuild tebox 竖帧转正的包级快照：UI 线程建/重建 D3D11 渲染器时
// 从这里恢复（渲染器构造函数拿不到 App 指针）。RTSP/V3 路径恒 false。
var rotPortraitAtBuild bool

// rendererFields is embedded in App on Windows.
type rendererFields struct {
	Renderer atomic.Pointer[Renderer]
	D3D11Ren atomic.Pointer[D3D11Renderer]
}

// closeRenderer closes the Windows renderers.
func (a *App) closeRenderer() {
	if d3d := a.D3D11Ren.Swap(nil); d3d != nil {
		d3d.Close()
	}
	if ren := a.Renderer.Swap(nil); ren != nil {
		ren.Close()
	}
}

// setRendererRotation updates rotation on the active renderer.
func (a *App) setRendererRotation(rotated bool) {
	if d3d := a.D3D11Ren.Load(); d3d != nil {
		d3d.SetRotation(rotated)
	}
	if ren := a.Renderer.Load(); ren != nil {
		ren.SetRotation(rotated)
	}
}

// setRendererRotationPortrait tebox 专属：切到元数据形态的竖帧转正（true=竖帧
// 旋转为横屏显示）。RTSP/V3 路径从不调用（rotPortrait 恒 false，与旧版逐位
// 一致）；渲染器未建时暂存，建连时机见各渲染器 SetRotationPortrait。
func (a *App) setRendererRotationPortrait(portrait bool) {
	a.teboxPortrait.Store(portrait)
	rotPortraitAtBuild = portrait // 供渲染器重建时恢复（d3d11_renderer.go）
	if d3d := a.D3D11Ren.Load(); d3d != nil {
		d3d.SetRotationPortrait(portrait)
	}
	if ren := a.Renderer.Load(); ren != nil {
		ren.SetRotationPortrait(portrait)
	}
}

// setRendererForceFill tebox 强制覆盖专属：覆盖生效时画面拉伸填满窗口
//（跳过 letterbox 比例与阈值判定），解除覆盖恢复阈值 letterbox。渲染器
// 未建时无状态可存——恢复路径见 applyTeboxRotated（每次覆盖变化都会调）。
func (a *App) setRendererForceFill(fill bool) {
	if d3d := a.D3D11Ren.Load(); d3d != nil {
		d3d.SetForceFill(fill)
	}
	if ren := a.Renderer.Load(); ren != nil {
		ren.SetForceFill(fill)
	}
}

// captureRendererFrame captures a frame from the active renderer.
func (a *App) captureRendererFrame() (data []byte, w, h int32, rotated bool) {
	if d3d := a.D3D11Ren.Load(); d3d != nil {
		return d3d.CaptureFrame()
	}
	if ren := a.Renderer.Load(); ren != nil {
		return ren.CaptureFrame()
	}
	return nil, 0, 0, false
}


// resetRendererProbeWindow 续期 D3D11 渲染器 3 秒逐帧探针窗口（重连/切清晰度/门控恢复用）。
func (a *App) resetRendererProbeWindow() {
	if d3d := a.D3D11Ren.Load(); d3d != nil {
		d3d.ResetProbeWindow()
	}
}

func (a *App) activeRenderer() frameRenderer {
	if d3d := a.D3D11Ren.Load(); d3d != nil {
		return d3d
	}
	if ren := a.Renderer.Load(); ren != nil {
		return ren
	}
	return nil
}

func (a *App) activeScaler() inputScaler {
	if d3d := a.D3D11Ren.Load(); d3d != nil {
		return d3d
	}
	if ren := a.Renderer.Load(); ren != nil {
		return ren
	}
	return nil
}
