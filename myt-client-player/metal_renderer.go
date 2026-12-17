//go:build darwin

package main

import (
	"fmt"
	"os"
	"path/filepath"
	"sync"
	"sync/atomic"
	"time"
	"unsafe"

	"github.com/ebitengine/purego"
)

// MetalRenderer renders video via Metal GPU path.
type MetalRenderer struct {
	mu      sync.Mutex
	nsView  uintptr
	handle  uintptr // opaque MetalRenderer* from metalrender.dylib
	width   int32
	height  int32
	rotated atomic.Bool
	// rotPortrait tebox 元数据形态竖帧转正开关（tebox 专属，RTSP 恒 false）。
	rotPortrait atomic.Bool
	fill        atomic.Bool
	// forceFill tebox 强制覆盖专属：覆盖生效时拉伸填满窗口（SetForceFill）。
	forceFill   atomic.Bool
	srcW        atomic.Int32
	srcH    atomic.Int32
	input   InputHandler
	lbGeo   atomic.Pointer[letterboxGeo]
	lbStale atomic.Bool

	pendingW    atomic.Int32
	pendingH    atomic.Int32
	hasPending  atomic.Bool
	hasNewFrame atomic.Bool

	screenshotReq atomic.Bool
	lastFrame     []byte
	lastFrameW    int32
	lastFrameH    int32
	lastFrameRot  bool
}

var (
	metalDLLOnce sync.Once
	metalDLLLoad error

	metalProcCreate   uintptr
	metalProcDestroy  uintptr
	metalProcRender   uintptr
	metalProcPresent  uintptr
	metalProcIdle     uintptr
	metalProcResize   uintptr
	metalProcRotate   uintptr
	metalProcLB       uintptr
)

func loadMetalRender() error {
	metalDLLOnce.Do(func() {
		dylibName := "metalrender.dylib"

		exePath, _ := os.Executable()
		candidates := []string{filepath.Dir(exePath), os.TempDir()}

		var lastErr error
		for _, dir := range candidates {
			dylibPath := filepath.Join(dir, dylibName)

			extract := true
			if info, err := os.Stat(dylibPath); err == nil && info.Size() == int64(len(metalrenderDLL)) {
				extract = false
			}
			if extract {
				if err := os.WriteFile(dylibPath, metalrenderDLL, 0o644); err != nil {
					lastErr = fmt.Errorf("metalrender: write %s: %w", dylibPath, err)
					continue
				}
			}

			handle, err := purego.Dlopen(dylibPath, purego.RTLD_NOW|purego.RTLD_GLOBAL)
			if err != nil {
				lastErr = fmt.Errorf("metalrender: load %s: %w", dylibPath, err)
				continue
			}
			lastErr = nil

			procs := []struct {
				name string
				dst  *uintptr
			}{
				{"MetalR_Create", &metalProcCreate},
				{"MetalR_Destroy", &metalProcDestroy},
				{"MetalR_RenderBGRA", &metalProcRender},
				{"MetalR_Present", &metalProcPresent},
				{"MetalR_RenderIdle", &metalProcIdle},
				{"MetalR_Resize", &metalProcResize},
				{"MetalR_SetRotation", &metalProcRotate},
				{"MetalR_GetLetterbox", &metalProcLB},
			}
			procErr := false
			for _, p := range procs {
				addr, symErr := purego.Dlsym(handle, p.name)
				if symErr != nil {
					lastErr = fmt.Errorf("metalrender: %s not found: %w", p.name, symErr)
					procErr = true
					break
				}
				*p.dst = addr
			}
			if !procErr {
				metalDLLLoad = nil
				return
			}
		}
		metalDLLLoad = lastErr
	})
	return metalDLLLoad
}

// NewMetalRenderer creates a Metal GPU renderer for the given NSView.
func NewMetalRenderer(nsView uintptr, width, height int, rotated, fill bool) (*MetalRenderer, error) {
	if err := loadMetalRender(); err != nil {
		return nil, err
	}

	handle, _, _ := purego.SyscallN(metalProcCreate, nsView)
	if handle == 0 {
		return nil, fmt.Errorf("MetalR_Create failed")
	}

	r := &MetalRenderer{
		nsView: nsView,
		handle: handle,
		width:  int32(width),
		height: int32(height),
	}
	r.SetRotation(rotated)
	r.fill.Store(fill)
	return r, nil
}

func (r *MetalRenderer) SetInputHandler(h InputHandler) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.input = h
}

func (r *MetalRenderer) SetSourceSize(w, h int32) {
	if r.srcW.Load() == w && r.srcH.Load() == h {
		return
	}
	r.srcW.Store(w)
	r.srcH.Store(h)
	r.lbStale.Store(true)
	r.recomputeLetterbox()
}

func (r *MetalRenderer) SourceSize() (int32, int32) {
	return r.srcW.Load(), r.srcH.Load()
}

func (r *MetalRenderer) recomputeLetterbox() {
	if !r.lbStale.Load() {
		return
	}
	r.mu.Lock()
	defer r.mu.Unlock()

	// 单一事实源：letterbox.go computeLetterbox（与 d3d11_renderer.go 同模式），
	// 含 fill 短路、decideThresholdFill ≤10% 受限填满与 ≤2px 黑边吸收。
	// dylib 侧（metalrender.m computeLetterbox）已移植同一阈值算法，两侧几何一致。
	// rotated 参数传 dispRotated 结论（竖帧转正按转置比例算）；forceFill 纳入
	// fill 短路（tebox 强制覆盖时拉伸填满）。
	rot := dispRotated(r.rotated.Load(), r.rotPortrait.Load(), r.srcW.Load(), r.srcH.Load())
	geo := computeLetterbox(r.width, r.height, r.srcW.Load(), r.srcH.Load(), rot, r.fill.Load() || r.forceFill.Load())
	r.lbGeo.Store(&geo)
	r.lbStale.Store(false)

	// 不再调 MetalR_GetLetterbox 同步到 dylib：该导出是纯 getter（dylib 从自身的
	// srcW/srcH/videoW/videoH 现算 lbDrawW/... 并写回指针，语义是「Go 侧取值」而非
	// 「Go 侧推值」，见 metalrender.m:406-413）。旧代码传零值局部变量地址调用后
	// 丢弃结果——既不影响 dylib 的渲染几何（RenderBGRA/Resize/SetRotation 内部
	// 各自 computeLetterbox），也对 Go 侧无意义，纯属死调用，删除。
}

func (r *MetalRenderer) SendFrame(frame *VideoFrame) {
	if frame == nil || frame.BGRA.BGRA == 0 {
		return
	}
	if r.screenshotReq.Load() && !frame.BGRA.IsTexture {
		size := int(frame.Width) * int(frame.Height) * 4
		if size > 0 {
			buf := make([]byte, size)
			src := unsafe.Slice((*byte)(unsafe.Pointer(frame.BGRA.BGRA)), size)
			copy(buf, src)
			r.mu.Lock()
			r.lastFrame = buf
			r.lastFrameW = frame.Width
			r.lastFrameH = frame.Height
			r.lastFrameRot = r.rotated.Load()
			r.mu.Unlock()
			r.screenshotReq.Store(false)
		}
	}

	stride := int32(frame.Width) * 4
	r.SetSourceSize(frame.Width, frame.Height)

	r.mu.Lock()
	handle := r.handle
	if handle != 0 {
		purego.SyscallN(metalProcRender, handle, frame.BGRA.BGRA,
			uintptr(frame.Width), uintptr(frame.Height), uintptr(stride))
		r.hasNewFrame.Store(true)
	}
	r.mu.Unlock()
}

func (r *MetalRenderer) Present() bool {
	if r.hasPending.Swap(false) {
		w := r.pendingW.Load()
		h := r.pendingH.Load()
		r.mu.Lock()
		handle := r.handle
		if handle != 0 && metalProcResize != 0 {
			purego.SyscallN(metalProcResize, handle, uintptr(w), uintptr(h))
		}
		r.mu.Unlock()
	}

	r.mu.Lock()
	handle := r.handle
	if handle != 0 && metalProcPresent != 0 {
		purego.SyscallN(metalProcPresent, handle)
	}
	r.mu.Unlock()
	return r.hasNewFrame.Swap(false)
}

func (r *MetalRenderer) RenderIdle() {
	r.mu.Lock()
	handle := r.handle
	if handle != 0 {
		purego.SyscallN(metalProcIdle, handle)
	}
	r.mu.Unlock()
}

func (r *MetalRenderer) UpdateSize(w, h int32) {
	r.mu.Lock()
	r.width = w
	r.height = h
	r.mu.Unlock()
	r.pendingW.Store(w)
	r.pendingH.Store(h)
	r.hasPending.Store(true)
	r.lbStale.Store(true)
	r.recomputeLetterbox()
}

func (r *MetalRenderer) SetRotation(rotated bool) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.rotated.Load() != rotated {
		r.rotated.Store(rotated)
		r.lbStale.Store(true)
		if r.handle != 0 && metalProcRotate != 0 {
			rot := uintptr(0)
			if rotated {
				rot = 1
			}
			purego.SyscallN(metalProcRotate, r.handle, rot)
		}
	}
}

// SetRotationPortrait tebox 元数据形态专属：竖帧转正开关（true=宽<高的帧
// 旋转显示）。C 侧 metalrender.m 的 rotated 字段存三态（0/1/2），RTSP 路径
// 恒 false → 恒传 0/1，退化为旧布尔行为，逐位一致。渲染器重建时从
// App.teboxPortrait 恢复。
func (r *MetalRenderer) SetRotationPortrait(portrait bool) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.rotPortrait.Swap(portrait) == portrait {
		return
	}
	r.lbStale.Store(true)
	if r.handle != 0 && metalProcRotate != 0 {
		mode := uintptr(0)
		if portrait {
			mode = 2
		} else if r.rotated.Load() {
			mode = 1
		}
		purego.SyscallN(metalProcRotate, r.handle, mode)
	}
}

// SetForceFill tebox 强制覆盖专属：覆盖生效时拉伸填满窗口，解除覆盖恢复
// 阈值 letterbox（recomputeLetterbox 计算纳入 forceFill）。
func (r *MetalRenderer) SetForceFill(fill bool) {
	if r.forceFill.Swap(fill) == fill {
		return
	}
	r.lbStale.Store(true)
	r.recomputeLetterbox()
}

func (r *MetalRenderer) SetOverlay(text string) {}

func (r *MetalRenderer) Close() {
	r.mu.Lock()
	handle := r.handle
	r.handle = 0
	if handle != 0 {
		purego.SyscallN(metalProcDestroy, handle)
	}
	r.mu.Unlock()
}

func (r *MetalRenderer) Size() (int32, int32) {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.width, r.height
}

func (r *MetalRenderer) CaptureFrame() ([]byte, int32, int32, bool) {
	r.screenshotReq.Store(true)
	deadline := time.Now().Add(200 * time.Millisecond)
	for time.Now().Before(deadline) {
		r.mu.Lock()
		data := r.lastFrame
		w, h, rot := r.lastFrameW, r.lastFrameH, r.lastFrameRot
		r.lastFrame = nil
		r.mu.Unlock()
		if data != nil {
			return data, w, h, rot
		}
		time.Sleep(10 * time.Millisecond)
	}
	return nil, 0, 0, false
}

func (r *MetalRenderer) ScaleMouseCoords(mx, my int32) (sx, sy uint16, srcW, srcH int32, ok bool) {
	srcW, srcH = r.srcW.Load(), r.srcH.Load()
	rotated := dispRotated(r.rotated.Load(), r.rotPortrait.Load(), srcW, srcH)
	g := r.lbGeo.Load()
	if g == nil {
		return 0, 0, 0, 0, false
	}
	drawW, drawH, offX, offY := g.drawW, g.drawH, g.offX, g.offY
	if drawW <= 0 || drawH <= 0 || srcW <= 0 || srcH <= 0 {
		return 0, 0, 0, 0, false
	}
	relX := int32(mx) - offX
	relY := int32(my) - offY
	if relX < 0 {
		relX = 0
	} else if relX > drawW {
		relX = drawW
	}
	if relY < 0 {
		relY = 0
	} else if relY > drawH {
		relY = drawH
	}
	var x, y int32
	switch {
	case rotated && r.rotPortrait.Load():
		// RotMode 2（tebox 竖帧转正，CCW 渲染）的逆变换（与 letterbox.go 同公式）。
		x = (drawH - relY) * srcW / drawH
		y = relX * srcH / drawW
	case rotated:
		// RotMode 1（V3 横帧转正，CW 渲染）。
		x = relY * srcW / drawH
		y = (drawW - relX) * srcH / drawW
	default:
		x = relX * srcW / drawW
		y = relY * srcH / drawH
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
	return uint16(x), uint16(y), srcW, srcH, true
}

func (r *MetalRenderer) LBGeo() *letterboxGeo { return r.lbGeo.Load() }
func (r *MetalRenderer) IsRotated() bool       { return r.rotated.Load() }
func (r *MetalRenderer) IsRotPortrait() bool { return r.rotPortrait.Load() }
