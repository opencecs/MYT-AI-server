//go:build darwin

package main

import (
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"sync"
	"sync/atomic"
	"time"
	"unsafe"

	"github.com/ebitengine/purego"
)

var (
	ffInitOnce  sync.Once
	ffLoadError error

	ffProcInit              uintptr
	ffProcCreateDecoder     uintptr
	ffProcDestroyDecoder    uintptr
	ffProcDecode            uintptr
	ffProcFlush             uintptr
	ffProcGetDecoderInfo    uintptr
	ffProcCreateAACDecoder  uintptr
	ffProcDecodeAAC         uintptr
	ffProcDestroyAACDecoder uintptr
	ffProcGetD3D11Device    uintptr
	ffProcDecodeTexture     uintptr
	ffProcSetD3D11Device    uintptr
	ffProcNeedPLI           uintptr
	ffProcReceiveBGRA       uintptr
	ffProcReceiveTexture    uintptr
	ffProcUnrefFrame        uintptr
	ffProcSetHWAccel        uintptr
	ffProcSetTextureOutput  uintptr
	ffProcReopenSoftware    uintptr
	ffProcIsSoftware        uintptr
)

func loadFFDecode() error {
	ffInitOnce.Do(func() {
		dylibName := "ffdecode.dylib"
		// Universal 化后理论上不会架构不匹配，但 dylib 若走外置分发（如用户
		// 手动放置旧的单架构文件），dlopen 会报 fat/incompatible 架构错误——
		// 日志带上进程架构与提取路径，便于定位错架构的 dylib 文件。
		fmt.Printf("[ffdecode] dylib load: GOARCH=%s dylib=%s\n", runtime.GOARCH, dylibName)

		exePath, _ := os.Executable()
		candidates := []string{
			filepath.Dir(exePath),
			os.TempDir(),
		}

		var lastErr error
		for _, dir := range candidates {
			dylibPath := filepath.Join(dir, dylibName)

			extract := true
			if info, err := os.Stat(dylibPath); err == nil && info.Size() == int64(len(ffdecodeDLL)) {
				extract = false
			}
			if extract {
				if err := os.WriteFile(dylibPath, ffdecodeDLL, 0o644); err != nil {
					lastErr = fmt.Errorf("ffdecode: write %s: %w", dylibPath, err)
					continue
				}
			}

			handle, err := purego.Dlopen(dylibPath, purego.RTLD_NOW|purego.RTLD_GLOBAL)
			if err != nil {
				lastErr = fmt.Errorf("ffdecode: load %s (GOARCH=%s, 可能是 dylib 架构与进程不匹配): %w", dylibPath, runtime.GOARCH, err)
				continue
			}
			lastErr = nil
			if err := resolveFFProcs(handle); err != nil {
				lastErr = err
				continue
			}
			return
		}

		ffLoadError = lastErr
	})
	return ffLoadError
}

func resolveFFProcs(handle uintptr) error {
	requiredProcs := []struct {
		name string
		dst  *uintptr
	}{
		{"FF_Init", &ffProcInit},
		{"FF_CreateDecoder", &ffProcCreateDecoder},
		{"FF_DestroyDecoder", &ffProcDestroyDecoder},
		{"FF_Decode", &ffProcDecode},
		{"FF_Flush", &ffProcFlush},
		{"FF_CreateAACDecoder", &ffProcCreateAACDecoder},
		{"FF_DecodeAAC", &ffProcDecodeAAC},
		{"FF_DestroyAACDecoder", &ffProcDestroyAACDecoder},
	}
	for _, p := range requiredProcs {
		addr, err := purego.Dlsym(handle, p.name)
		if err != nil {
			return fmt.Errorf("ffdecode: %s not found: %w", p.name, err)
		}
		*p.dst = addr
	}

	optionalProcs := []struct {
		name string
		dst  *uintptr
	}{
		{"FF_GetDecoderInfo", &ffProcGetDecoderInfo},
		{"FF_GetD3D11Device", &ffProcGetD3D11Device},
		{"FF_DecodeTexture", &ffProcDecodeTexture},
		{"FF_SetD3D11Device", &ffProcSetD3D11Device},
		{"FF_NeedPLI", &ffProcNeedPLI},
		{"FF_ReceiveBGRA", &ffProcReceiveBGRA},
		{"FF_ReceiveTexture", &ffProcReceiveTexture},
		{"FF_UnrefFrame", &ffProcUnrefFrame},
		{"FF_SetHWAccel", &ffProcSetHWAccel},
		{"FF_SetTextureOutput", &ffProcSetTextureOutput},
		{"FF_ReopenSoftware", &ffProcReopenSoftware},
		{"FF_IsSoftware", &ffProcIsSoftware},
	}
	for _, p := range optionalProcs {
		addr, err := purego.Dlsym(handle, p.name)
		if err == nil {
			*p.dst = addr
		}
	}
	return nil
}

// H264Decoder wraps FFmpeg for H.264 decoding via ffdecode.dylib.
type H264Decoder struct {
	handle  uintptr
	lastW   int32
	lastH   int32

	// hwAccel 是否启用硬件解码（VideoToolbox）。true=允许硬解，false=纯 CPU 软解。
	// 由启动参数 -hwaccel 决定，MYT_NO_HWACCEL 环境变量可强制覆盖关闭（调试用）。
	hwAccel    bool
	isSoftware atomic.Bool

	cmdCh  chan *decodeReq
	doneCh chan struct{}
	closed chan struct{}
}

func NewH264Decoder(hwAccel bool) *H264Decoder {
	d := &H264Decoder{
		hwAccel: hwAccel,
		cmdCh:   make(chan *decodeReq, 8),
		doneCh:  make(chan struct{}),
		closed:  make(chan struct{}),
	}
	d.isSoftware.Store(!hwAccel)
	return d
}

func queryDecoderInfo(handle uintptr) string {
	if ffProcGetDecoderInfo == 0 {
		return "info=N/A"
	}
	infoPtr, _, _ := purego.SyscallN(ffProcGetDecoderInfo, handle)
	if infoPtr == 0 {
		return "info=null"
	}
	n := 0
	for n < 255 {
		b := *(*byte)(unsafe.Pointer(uintptr(infoPtr) + uintptr(n)))
		if b == 0 {
			break
		}
		n++
	}
	return string(unsafe.Slice((*byte)(unsafe.Pointer(infoPtr)), n))
}

func (d *H264Decoder) Initialize() error {
	if err := loadFFDecode(); err != nil {
		return err
	}

	purego.SyscallN(ffProcInit)

	handle, _, _ := purego.SyscallN(ffProcCreateDecoder)
	if handle == 0 {
		return fmt.Errorf("FF_CreateDecoder failed")
	}

	d.handle = handle

	// 硬件解码开关：默认按启动参数 -hwaccel（d.hwAccel）。
	// MYT_NO_HWACCEL=1 环境变量可强制关闭（调试覆盖，优先级最高）。
	if ffProcSetHWAccel != 0 {
		disableHw := false
		if v, ok := os.LookupEnv("MYT_NO_HWACCEL"); ok && (v == "1" || v == "true") {
			disableHw = true
			logf("[decode] MYT_NO_HWACCEL=1, 强制关闭硬件加速（环境变量覆盖）")
		} else if !d.hwAccel {
			disableHw = true
			logf("[decode] -hwaccel=false，使用软件解码")
		} else {
			logf("[decode] GPU 加速已开启 (VideoToolbox)")
		}
		if disableHw {
			purego.SyscallN(ffProcSetHWAccel, handle, 0)
			d.isSoftware.Store(true)
			videoStats.IsSoftware.Store(true)
		}
	}

	go d.runLoop()

	infoStr := queryDecoderInfo(d.handle)
	logf("[decode] H264 decoder created (FFmpeg/VideoToolbox, %s)\n", infoStr)
	return nil
}

func (d *H264Decoder) runLoop() {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	defer close(d.closed)

	for {
		select {
		case <-d.doneCh:
			d.drainPendingCmds()
			d.destroyOnThread()
			return
		default:
		}

		select {
		case <-d.doneCh:
			d.drainPendingCmds()
			d.destroyOnThread()
			return
		case req := <-d.cmdCh:
			d.handleReqOnThread(req)
		}
	}
}

func (d *H264Decoder) drainPendingCmds() {
	for {
		select {
		case req := <-d.cmdCh:
			if req != nil && req.kind == cmdDecode && req.data != nil {
				putAnnexB(req.data)
				req.data = nil
			}
		default:
			return
		}
	}
}

func (d *H264Decoder) handleReqOnThread(req *decodeReq) {
	if req == nil {
		return
	}
	switch req.kind {
	case cmdDecode:
		defer func() {
			if req.data != nil {
				putAnnexB(req.data)
				req.data = nil
			}
		}()
		if req.abandoned.Load() {
			return
		}
		t0 := time.Now()
		res := d.decodeOnThread(req.data)
		videoStats.ObserveDecodeUs(time.Since(t0).Microseconds())
		d.refreshSoftwareFlagOnThread()
		if !req.abandoned.Load() {
			req.reply <- decodeReply{res: res, ok: true}
		}
	case cmdFlush:
		ok := false
		if ffProcFlush != 0 && d.handle != 0 {
			ret, _, _ := purego.SyscallN(ffProcFlush, d.handle, 0, 0, 0)
			ok = ret >= 0
		}
		resetErrorFrameFilter()
		if !req.abandoned.Load() {
			req.reply <- decodeReply{ok: ok}
		}
	case cmdReopenSoftware:
		ok := false
		if ffProcReopenSoftware != 0 && d.handle != 0 {
			ret, _, _ := purego.SyscallN(ffProcReopenSoftware, d.handle)
			if ret != 0 {
				logf("[fallback] FF_ReopenSoftware failed: ret=%d\n", ret)
			} else {
				logf("[fallback] reopened as software decoder (GPU decode stalled)\n")
				ok = true
			}
		}
		resetErrorFrameFilter()
		d.refreshSoftwareFlagOnThread()
		if !req.abandoned.Load() {
			req.reply <- decodeReply{ok: ok}
		}
	}
}

func (d *H264Decoder) refreshSoftwareFlagOnThread() {
	if ffProcIsSoftware == 0 || d.handle == 0 {
		d.isSoftware.Store(true)
		videoStats.IsSoftware.Store(true)
		return
	}
	ret, _, _ := purego.SyscallN(ffProcIsSoftware, d.handle)
	sw := ret != 0
	d.isSoftware.Store(sw)
	videoStats.IsSoftware.Store(sw)
}

func (d *H264Decoder) decodeOnThread(data []byte) DecodeResult {
	if len(data) == 0 {
		return DecodeResult{}
	}

	// 非平台纹理路径（FF_DecodeTexture 在 darwin 无纹理管线，C 侧走 CPU BGRA）
	var outBGRA uintptr
	var outWidth, outHeight int32

	ret, _, _ := purego.SyscallN(ffProcDecode,
		d.handle,
		uintptr(unsafe.Pointer(&data[0])),
		uintptr(len(data)),
		uintptr(unsafe.Pointer(&outBGRA)),
		uintptr(unsafe.Pointer(&outWidth)),
		uintptr(unsafe.Pointer(&outHeight)),
	)

	if ret != 1 {
		return DecodeResult{}
	}

	if outWidth <= 0 || outHeight <= 0 || outBGRA == 0 {
		return DecodeResult{}
	}

	if !decodeLogOnce.Swap(true) {
		infoStr := queryDecoderInfo(d.handle)
		logf("[decode] first frame decoded (%dx%d), %s\n", outWidth, outHeight, infoStr)
	}

	needFlush := d.lastW != 0 && d.lastH != 0 && (outWidth != d.lastW || outHeight != d.lastH)
	if needFlush {
		purego.SyscallN(ffProcFlush, d.handle, 0, 0, 0)
	}
	d.lastW = outWidth
	d.lastH = outHeight

	size := int(outWidth) * int(outHeight) * 4
	return DecodeResult{Width: outWidth, Height: outHeight, BGRA: outBGRA, Size: size}
}

// DecodeAnnexB 将已拼装好的 Annex-B 数据发给解码线程同步执行，并接管 buf 池化内存所有权。
func (d *H264Decoder) DecodeAnnexB(buf []byte) (DecodeResult, bool) {
	if len(buf) == 0 || len(buf) > annexBMaxFrameSize {
		putAnnexB(buf)
		return DecodeResult{}, false
	}
	req := &decodeReq{
		kind:  cmdDecode,
		data:  buf,
		reply: make(chan decodeReply, 1),
	}
	select {
	case <-d.doneCh:
		putAnnexB(buf)
		return DecodeResult{}, false
	case d.cmdCh <- req:
	default:
		putAnnexB(buf)
		return DecodeResult{}, false
	}

	timer := time.NewTimer(2 * time.Second)
	defer timer.Stop()
	select {
	case r := <-req.reply:
		return r.res, r.ok
	case <-d.doneCh:
		req.abandoned.Store(true)
		return DecodeResult{}, false
	case <-timer.C:
		logf("[decode] timeout waiting for result\n")
		req.abandoned.Store(true)
		return DecodeResult{}, false
	}
}

// Decode 将 NALU 发给解码线程（buf 所有权移交 DecodeAnnexB 归还）。
func (d *H264Decoder) Decode(nalus [][]byte) (DecodeResult, bool) {
	buf := packAnnexB(nalus)
	if buf == nil {
		return DecodeResult{}, false
	}
	return d.DecodeAnnexB(buf)
}

func (d *H264Decoder) sendControlCmd(kind decodeCmdKind) bool {
	if d.handle == 0 {
		return false
	}
	req := &decodeReq{
		kind:  kind,
		reply: make(chan decodeReply, 1),
	}
	timer := time.NewTimer(2 * time.Second)
	defer timer.Stop()
	select {
	case <-d.doneCh:
		return false
	case d.cmdCh <- req:
	case <-timer.C:
		return false
	}
	select {
	case r := <-req.reply:
		return r.ok
	case <-d.doneCh:
		req.abandoned.Store(true)
		return false
	case <-timer.C:
		req.abandoned.Store(true)
		return false
	}
}

// Flush 清空解码器内部参考帧缓冲（DPB）与错帧计数。
func (d *H264Decoder) Flush() bool {
	return d.sendControlCmd(cmdFlush)
}

func (d *H264Decoder) destroyOnThread() {
	if d.handle != 0 {
		purego.SyscallN(ffProcDestroyDecoder, d.handle)
		d.handle = 0
	}
}

func (d *H264Decoder) GetD3D11Device() uintptr { return 0 }

// SetD3D11Device/SetTextureOutput 为 windows 专属 GPU 管线配置，darwin 下
// C 侧本就是 no-op/return -1（ffdecode.c 非 Windows 分支），空实现语义一致。
func (d *H264Decoder) SetD3D11Device(device uintptr)         {}
func (d *H264Decoder) SetTextureOutput(enable bool)          {}

// UnrefFrame 释放独立 frame 句柄（零拷贝路径）。darwin 无纹理输出路径，句柄恒 0。
func (d *H264Decoder) UnrefFrame(frame uintptr) {
	if ffProcUnrefFrame != 0 && frame != 0 {
		purego.SyscallN(ffProcUnrefFrame, frame)
	}
}

// NeedPLI 查询绿帧/黑帧补帧需求（查询后清除），返回 true 时需发 PLI 补帧。
func (d *H264Decoder) NeedPLI() bool {
	if ffProcNeedPLI != 0 && d.handle != 0 {
		ret, _, _ := purego.SyscallN(ffProcNeedPLI, d.handle)
		return ret != 0
	}
	return false
}

// IsSoftware 返回当前是否已切软解（VideoToolbox 会话未建立/已回退）。
func (d *H264Decoder) IsSoftware() bool {
	if d.handle == 0 {
		return true
	}
	return d.isSoftware.Load()
}

// ReopenSoftware 硬解卡死回退软解（在解码线程串行执行）。返回 true=成功切软解。
func (d *H264Decoder) ReopenSoftware() bool {
	if ffProcReopenSoftware == 0 || d.handle == 0 {
		return false
	}
	return d.sendControlCmd(cmdReopenSoftware)
}

func (d *H264Decoder) Close() {
	select {
	case <-d.doneCh:
		return
	default:
	}
	close(d.doneCh)
	select {
	case <-d.closed:
	case <-time.After(2 * time.Second):
		logf("[decode] Close: runLoop did not exit in 2s\n")
	}
}
