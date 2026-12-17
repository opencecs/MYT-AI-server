//go:build windows

package main

import (
	"time"
	"unsafe"

	"github.com/ebitengine/purego"
)

// decode_ffdll_api.go — H264Decoder 的 GPU/软解配置与帧管理 API。
// 从 decode_ffdll.go 拆出，保持解码核心逻辑与 API 接口分离。

// GetD3D11Device 返回 FFmpeg 内部创建的 D3D11 device（若有）。
func (d *H264Decoder) GetD3D11Device() uintptr {
	if ffProcGetD3D11Device == 0 || d.handle == 0 {
		return 0
	}
	var dev uintptr
	ret, _, _ := purego.SyscallN(ffProcGetD3D11Device, d.handle, uintptr(unsafe.Pointer(&dev)))
	if ret == 0 {
		return dev
	}
	return 0
}

// SetD3D11Device 设外部 D3D11 device（渲染器 device），须在 Initialize 前调用。
// FFmpeg 解码将复用此 device，实现解码与渲染同设备（根治跨设备拷贝问题）。
// 实际传入 C 的时机在 Initialize 创建 handle 后（handle 创建前无法调用）。
func (d *H264Decoder) SetD3D11Device(device uintptr) {
	d.extDev = device
}

// sendControlCmd 向解码 OS 线程投递控制指令并等待完成（带 2s 超时），
// 确保 Flush / ReopenSoftware / SetTextureOutput 与帧解码严格串行执行，无跨线程竞态。
func (d *H264Decoder) sendControlCmd(kind decodeCmdKind, flag bool) bool {
	if d.handle == 0 {
		return false
	}
	req := &decodeReq{
		kind:  kind,
		flag:  flag,
		reply: make(chan decodeReply, 1),
	}
	timer := time.NewTimer(2 * time.Second)
	defer timer.Stop()

	select {
	case <-d.doneCh:
		return false
	case d.cmdCh <- req:
	case <-timer.C:
		logf("[decode] control cmd=%d enqueue timeout\n", kind)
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
		logf("[decode] control cmd=%d wait timeout\n", kind)
		return false
	}
}

// Flush 清空解码器内部参考帧缓冲（DPB）与错帧计数（重连/清晰度切换时调用）。
// 通过解码 OS 线程串行执行，避免与 decodeOnThread 并发竞争。
func (d *H264Decoder) Flush() bool {
	return d.sendControlCmd(cmdFlush, false)
}

// SetTextureOutput 开关纹理输出路径（默认开）。渲染器无 NV12 SRV 能力（无 D3D11.3）
// 或纹理拷贝失败时关闭：硬解帧也走 FF_ReceiveBGRA（transfer_data+sws_scale）输出 BGRA。
// 通过解码 OS 线程串行执行。
func (d *H264Decoder) SetTextureOutput(enable bool) {
	if ffProcSetTextureOutput == 0 || d.handle == 0 {
		return
	}
	d.sendControlCmd(cmdSetTextureOutput, enable)
}

// ReopenSoftware 硬解卡死回退软解（mpv force_fallback 等价物）。
// 投递到解码 OS 线程串行执行（同线程销毁 D3D11VA 资源，不与 decodeOnThread 竞态）。
func (d *H264Decoder) ReopenSoftware() bool {
	if ffProcReopenSoftware == 0 || d.handle == 0 {
		return false
	}
	return d.sendControlCmd(cmdReopenSoftware, false)
}

// IsSoftware 返回当前是否已切软解（无锁读取解码线程维护的原子状态，不跨线程调 C 函数）。
func (d *H264Decoder) IsSoftware() bool {
	if d.handle == 0 {
		return true
	}
	return d.isSoftware.Load()
}

// ReceiveBGRA 对 FF_DecodeTexture 返回 4（软解帧已 receive）的帧转 BGRA，避免重复 send_packet。
func (d *H264Decoder) ReceiveBGRA() (bgra uintptr, w, h int32, ok bool) {
	if ffProcReceiveBGRA == 0 || d.handle == 0 {
		return 0, 0, 0, false
	}
	var outBGRA uintptr
	var ow, oh int32
	ret, _, _ := purego.SyscallN(ffProcReceiveBGRA, d.handle,
		uintptr(unsafe.Pointer(&outBGRA)),
		uintptr(unsafe.Pointer(&ow)),
		uintptr(unsafe.Pointer(&oh)))
	if ret == 1 && outBGRA != 0 && ow > 0 && oh > 0 {
		return outBGRA, ow, oh, true
	}
	return 0, 0, 0, false
}

// UnrefFrame 释放独立 frame 句柄（零拷贝路径：渲染器同设备拷贝后调用，让 hwframe 回池复用）
func (d *H264Decoder) UnrefFrame(frame uintptr) {
	if ffProcUnrefFrame != 0 && frame != 0 {
		purego.SyscallN(ffProcUnrefFrame, frame)
	}
}

// frameErrorFlags 返回解码器最近 receive 帧的 decode_error_flags
// （FF_DECODE_ERROR_*：1=INVALID_BITSTREAM 2=MISSING_REFERENCE 4=CONCEALMENT）。
// dll 无该导出（旧版）时返回 0 = 不做过滤，保持兼容。
func (d *H264Decoder) frameErrorFlags() int {
	if ffProcFrameErrFlags == 0 || d.handle == 0 {
		return 0
	}
	ret, _, _ := purego.SyscallN(ffProcFrameErrFlags, d.handle)
	return int(int32(ret))
}

// frameColorspace 返回解码器最近 receive 帧的 AVColorSpace 枚举值（1=BT.709，2=UNSPECIFIED）。
// 旧版 dll 无该导出时返回 2（未指定，渲染侧回退 BT.601）。
func (d *H264Decoder) frameColorspace() int {
	if ffProcFrameColorspace == 0 || d.handle == 0 {
		return 2
	}
	ret, _, _ := purego.SyscallN(ffProcFrameColorspace, d.handle)
	return int(int32(ret))
}
