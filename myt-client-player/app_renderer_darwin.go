//go:build darwin

package main

import "sync/atomic"

// rendererFields is embedded in App on macOS.
type rendererFields struct {
	MetalRen atomic.Pointer[MetalRenderer]
	D3D11Ren atomic.Pointer[D3D11Renderer] // darwin 无实现，恒为 nil（与 windows 侧共享代码引用）
}

// closeRenderer closes the Metal renderer.
func (a *App) closeRenderer() {
	if m := a.MetalRen.Swap(nil); m != nil {
		m.Close()
	}
}

// setRendererRotation updates rotation on the Metal renderer.
func (a *App) setRendererRotation(rotated bool) {
	if m := a.MetalRen.Load(); m != nil {
		m.SetRotation(rotated)
	}
}

// setRendererRotationPortrait tebox 专属：切到元数据形态的竖帧转正（true=竖帧
// 旋转为横屏显示）。RTSP/V3 路径从不调用（rotPortrait 恒 false，与旧版逐位
// 一致）；渲染器未建时暂存，建连时机见各渲染器 SetRotationPortrait。
func (a *App) setRendererRotationPortrait(portrait bool) {
	a.teboxPortrait.Store(portrait)
	if m := a.MetalRen.Load(); m != nil {
		m.SetRotationPortrait(portrait)
	}
}

// setRendererForceFill tebox 强制覆盖专属（见 app_renderer_windows.go）。
func (a *App) setRendererForceFill(fill bool) {
	if m := a.MetalRen.Load(); m != nil {
		m.SetForceFill(fill)
	}
}

// captureRendererFrame captures a frame from the Metal renderer.
func (a *App) captureRendererFrame() (data []byte, w, h int32, rotated bool) {
	if m := a.MetalRen.Load(); m != nil {
		return m.CaptureFrame()
	}
	return nil, 0, 0, false
}
func (a *App) resetRendererProbeWindow() {}

func (a *App) activeRenderer() frameRenderer {
	if m := a.MetalRen.Load(); m != nil {
		return m
	}
	return nil
}

func (a *App) activeScaler() inputScaler {
	if m := a.MetalRen.Load(); m != nil {
		return m
	}
	return nil
}
