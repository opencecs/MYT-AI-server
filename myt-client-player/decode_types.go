package main

import (
	"fmt"
	"os"
	"sync"
	"sync/atomic"
	"time"
	"unsafe"
)

const (
	PixelFormatBGRA = 1
)

// DecodeResult holds the decoded frame dimensions.
type DecodeResult struct {
	Width       int32
	Height      int32
	BGRA        uintptr
	Size        int
	IsTexture   bool    // true = GPU texture path, false = BGRA CPU buffer
	SubIdx      int     // D3D11VA texture array index (valid when IsTexture=true; macOS always 0)
	FrameHandle uintptr // 零拷贝路径：独立 AVFrame 句柄，UnrefFrame 按此释放
	Colorspace  int     // AVColorSpace（1=BT.709，其余按 BT.601），供 GPU NV12 shader 动态选矩阵
}

// VideoFrame represents one decoded video frame.
type VideoFrame struct {
	Width      int32
	Height     int32
	Format     uint32 // PixelFormatBGRA = 1
	BGRA       DecodeResult
	Data       []byte
	PTS        time.Duration
	releaseRef func() // called after the frame is consumed by the renderer
}

// InputHandler forwards input events to the App.
type InputHandler interface {
	OnMouseEvent(msg []byte)
	OnKeyboardEvent(msg []byte)
}

// inputScaler translates mouse coordinates from window space to source space.
type inputScaler interface {
	ScaleMouseCoords(mx, my int32) (sx, sy uint16, srcW, srcH int32, ok bool)
	SourceSize() (int32, int32)
	LBGeo() *letterboxGeo
	IsRotated() bool
	// IsRotPortrait RotMode 2（tebox 竖帧转正）开关：mode2 与 mode1 渲染方向
	// 相反（CCW vs CW），正向换算/兜底映射需据此区分公式。
	IsRotPortrait() bool
}

// frameRenderer receives decoded video frames and renders them.
type frameRenderer interface {
	SendFrame(frame *VideoFrame)
	SetOverlay(text string)
}

// letterboxGeo holds the letterbox geometry for aspect-ratio preservation.
type letterboxGeo struct {
	drawW int32
	drawH int32
	offX  int32
	offY  int32
	winW  int32
	winH  int32
}

var framePool = sync.Pool{New: func() any { return new(VideoFrame) }}

// CopyBGRA copies decoded BGRA data from the C buffer into dst.
func CopyBGRA(dst []byte, res DecodeResult) {
	if res.BGRA == 0 || res.Size == 0 {
		return
	}
	n := min(len(dst), res.Size)
	src := unsafe.Slice((*byte)(unsafe.Pointer(res.BGRA)), n)
	copy(dst, src)
}

// greenDiagCount 限制绿闪诊断日志只打印前 5 帧
var greenDiagCount atomic.Int32

// renderTexLogCount 限制 RenderSlot 调用日志只打印前 5 次
var renderTexLogCount atomic.Int32


// badFrameLogCount 限制 UV=0 坏帧日志只打印前 5 次（+每 100 次）
var badFrameLogCount atomic.Int32

// greenDiagWrite 绿闪诊断独立日志（prod 版 logf 为空，此函数直接写文件，用于线上定位绿闪）
func greenDiagWrite(format string, args ...any) {
	msg := fmt.Sprintf(format, args...)
	os.MkdirAll("logs", 0o755)
	f, err := os.OpenFile("logs/green_diag.log", os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o644)
	if err != nil {
		return
	}
	defer f.Close()
	f.WriteString(msg + "\n")
}

// decodeCmdKind 解码线程串行指令类型（帧解码与控制命令统一在同一 OS 线程执行，
// 杜绝跨线程并发操作 AVCodecContext / D3D11VA 资源）。
type decodeCmdKind int

const (
	cmdDecode decodeCmdKind = iota
	cmdFlush
	cmdReopenSoftware
	cmdSetTextureOutput
)

// decodeReply 解码线程单次请求的独立应答（每请求独占 1 缓冲 channel，消除超时后结果错位）。
type decodeReply struct {
	res DecodeResult
	ok  bool
}

// decodeReq 投递到解码 OS 线程的请求。
type decodeReq struct {
	kind      decodeCmdKind
	data      []byte
	flag      bool
	reply     chan decodeReply
	abandoned atomic.Bool // 调用方已超时/放弃：解码线程若晚到产出纹理帧则负责立即 UnrefFrame
}

// 错帧过滤连续计数兜底：丢包/重同步前解码器参考链断裂，连续错帧若被全丢，
// 等不到 IDR 会永久冻结（GOP 内大部分帧 flags!=0）。同一解码会话连续 ≥N 帧
// 错帧被丢后停止过滤（放行显示错帧），直到下一个 flags==0 好帧或 Flush 重置计数。
const errFrameFilterMaxConsecutive = 6

var (
	frameErrDropCount atomic.Int32
	frameErrConsec    atomic.Int32 // 连续被丢的错帧计数（flags==0 好帧或 Flush 重置）
	frameErrFilterOff atomic.Bool  // 兜底触发后本轮过滤已停（好帧或 Flush 重置）
)

// resetErrorFrameFilter 重置错帧过滤状态（重连/清晰度切换/Flush/软解回退时调用）。
func resetErrorFrameFilter() {
	frameErrConsec.Store(0)
	frameErrFilterOff.Store(false)
}

// shouldDropErrorFrame 错帧过滤决策：返回 true=丢弃本帧。
// 连续 ≥errFrameFilterMaxConsecutive 帧被丢后兜底放行（日志记录降级事件）。
func shouldDropErrorFrame(flags int) bool {
	if flags == 0 {
		// 好帧：重置计数，恢复过滤
		if frameErrFilterOff.Swap(false) {
			logf("[decode] good frame received, error-frame filter re-enabled\n")
		}
		frameErrConsec.Store(0)
		return false
	}
	if frameErrFilterOff.Load() {
		videoStats.DecodeErrBypassed.Add(1)
		return false // 兜底已触发：放行显示
	}
	n := frameErrConsec.Add(1)
	if n >= errFrameFilterMaxConsecutive {
		frameErrFilterOff.Store(true)
		videoStats.DecodeErrBypassed.Add(1)
		c := frameErrDropCount.Load()
		logf("[decode] error-frame filter disabled after %d consecutive dropped (total dropped=%d), showing error frames\n",
			n, c)
		return false
	}
	return true
}

// errFrameFiltered 错帧丢弃诊断日志（首 5 条 + 每 100 条一条）。
func errFrameFiltered(flags int) {
	videoStats.DecodeErrDropped.Add(1)
	c := frameErrDropCount.Add(1)
	if c <= 5 || c%100 == 0 {
		logf("[decode] decode_error frame #%d dropped (hold last frame, flags=%d missing_ref=%v conceal=%v)\n",
			c, flags, flags&2 != 0, flags&4 != 0)
	}
}

// decodeLogOnce ensures first-frame log prints only once.
var decodeLogOnce atomic.Bool
