//go:build darwin

package main

// D3D11Renderer is a stub on macOS; the type assertion in app_connect_cb.go
// will simply not match, falling through to the CPU BGRA path.
type D3D11Renderer struct{}

func (r *D3D11Renderer) SendFrame(frame *VideoFrame) {}
func (r *D3D11Renderer) SetOverlay(text string)      {}

// 以下为 windows 侧共享代码引用的能力查询方法，darwin stub 恒返回零值
// （app.go initDecoder / app_connect_cb.go 纹理回退 / control_server.go 截图提示）。
func (r *D3D11Renderer) TexBroken() bool     { return false }        // 无纹理管线，不触发回退
func (r *D3D11Renderer) IsWarp() bool        { return false }        // 无 WARP 判定
func (r *D3D11Renderer) DeviceHandle() uintptr { return 0 }          // 无 device 句柄
func (r *D3D11Renderer) CanRenderNV12() bool     { return false } // 触发解码器输出 BGRA
func (r *D3D11Renderer) SetColorMatrix(bt709 bool) {}
