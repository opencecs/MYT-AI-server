//go:build windows

package main

// camera_push_screen.go — 伪源推流（扫码功能）：
// screenDevice = 播放器解码帧（完整设备画面，不受窗口遮挡/最小化影响，captureRendererFrame 抓取）；
// screenDesktop = 电脑桌面（GDI BitBlt 抓屏）。
//
// 一条管线：帧泵以 15fps 把 BGRA 帧写进 ffmpeg stdin（-f rawvideo），
// 编码输出/握手/RPC 与摄像头路完全共用（见 camera_push_encoder.go）。
// 帧尺寸归一化在 Go 侧完成（缩放 + 非比例补黑边居中），内置 ffmpeg 无 pad 滤镜负担；
// QR 对旋转免疫，旋转帧不做转正。

import (
	"bufio"
	"fmt"
	"io"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"syscall"
	"time"
	"unsafe"
)

// rawPushW/rawPushH 横向推流目标尺寸：与 dshow 路的 1280x720 一致
// （容器相机管线按 720p 配置，RPC100 也按此口径回报）。
// rawPushPortraitW/H 竖向目标尺寸：winrect 竖长窗口用。真机实证设备端相机
// 队列两种方向都接受（2026-12-03 T0001 实测 720x1280：RPC100 回报 720/1280、
// H264Decoder 持续解码、CAMPROXY 按 src=720x1280 缩放、画面占满无黑边）。
const (
	rawPushW         = 1280
	rawPushH         = 720
	rawPushPortraitW = 720
	rawPushPortraitH = 1280
)

// screenPushSize 返回伪源的推流尺寸（编码参数与帧泵共同约定）。
func screenPushSize(src string) (int, int) {
	return rawPushW, rawPushH
}

// srcLabel → 平台共享（camera_push_state.go；app_dispatch.go 跨平台调用）

// rawvideoFFmpegArgs 构造 rawvideo 管线输入 + 编码参数。
// 与 dshow 路共用编码段（baseline/ultrafast/zerolatency/色彩模式/GOP），
// 差异：输入为 BGRA 管线、15fps 固定帧率、尺寸已知（stderr 只做错误日志）。
func rawvideoFFmpegArgs(w, h, bitrate int, chromaMode string) []string {
	args := []string{
		"-hide_banner", "-loglevel", "info", "-nostats",
		"-f", "rawvideo",
		"-pixel_format", "bgra",
		"-video_size", fmt.Sprintf("%dx%d", w, h),
		"-framerate", "15",
		"-i", "pipe:0",
		"-an",
		"-c:v", "libx264",
		"-profile:v", "baseline",
		"-preset", "veryfast", "-tune", "zerolatency",
	}
	// 统一拼装单条 -vf 滤镜链（避免多次传 -vf 后者覆盖前者），并补齐 tv 模式分支。
	var vfParts []string
	switch chromaMode {
	case "full":
		args = append(args, "-pix_fmt", "yuv420p", "-color_range", "pc",
			"-colorspace", "smpte170m", "-color_primaries", "smpte170m", "-color_trc", "smpte170m")
	case "limited":
		vfParts = append(vfParts,
			"format=yuv420p",
			"lut=y='val':u='clip((val-128)*224/255+128,16,240)':v='clip((val-128)*224/255+128,16,240)'")
		args = append(args, "-pix_fmt", "yuv420p", "-color_range", "pc",
			"-colorspace", "smpte170m", "-color_primaries", "smpte170m", "-color_trc", "smpte170m")
	case "tv":
		vfParts = append(vfParts, "scale=in_range=pc:out_range=tv:out_color_matrix=smpte170m:flags=lanczos", "format=yuv420p")
		args = append(args, "-pix_fmt", "yuv420p", "-color_range", "tv",
			"-colorspace", "smpte170m", "-color_primaries", "smpte170m", "-color_trc", "smpte170m")
	default:
		vfParts = append(vfParts, "format=yuv420p")
		args = append(args, "-pix_fmt", "yuv420p")
	}
	if len(vfParts) > 0 {
		args = append(args, "-vf", strings.Join(vfParts, ","))
	}
	args = append(args,
		"-g", "30",
		"-bf", "0",
		"-flags", "+low_delay",
		"-x264-params", "repeat-headers=1:slices=1:sliced_threads=0:threads=1",
		"-b:v", fmt.Sprintf("%dk", bitrate),
		"-maxrate", fmt.Sprintf("%dk", bitrate+bitrate/8),
		"-bufsize", fmt.Sprintf("%dk", bitrate/4),
		"-f", "h264", "pipe:1",
	)
	return args
}

// startRawvideoFFmpeg 启动 rawvideo ffmpeg：stdin 供帧泵写 BGRA，stdout 由
// videoLoopEncoder 读（Annex-B），stderr 仅记错误（尺寸已知不解析分辨率）。
func startRawvideoFFmpeg(cp *CameraPusher, ffPath string, args []string, h *runHandle) error {
	cmd := exec.Command(ffPath, args...)
	cmd.Dir = filepath.Dir(ffPath)
	cmd.SysProcAttr = &syscall.SysProcAttr{HideWindow: true}
	stdin, err := cmd.StdinPipe()
	if err != nil {
		return err
	}
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		return err
	}
	stderr, err := cmd.StderrPipe()
	if err != nil {
		return err
	}
	if err := cmd.Start(); err != nil {
		return err
	}
	h.cmd = cmd
	h.stdout = stdout
	h.stdin = stdin
	go cp.watchRawStderr(stderr)
	go func() { <-h.stop; cmd.Process.Kill() }()
	return nil
}

// startDshowFFmpeg dshow 路（现状行为抽平）：stdout 给主循环、stderr 解析分辨率。
func startDshowFFmpeg(cp *CameraPusher, ffPath string, args []string, e *camEncoder, h *runHandle) error {
	cmd := exec.Command(ffPath, args...)
	cmd.SysProcAttr = &syscall.SysProcAttr{HideWindow: true}
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		return err
	}
	stderr, err := cmd.StderrPipe()
	if err != nil {
		return err
	}
	if err := cmd.Start(); err != nil {
		logf("[enc] ffmpeg start failed: %v", err)
		return err
	}
	h.cmd = cmd
	h.stdout = stdout
	go e.watchStderr(stderr)
	go func() { <-h.stop; cmd.Process.Kill() }()
	return nil
}

// watchRawStderr rawvideo 路 stderr 消费：只记错误行。必须持续读到 EOF
// （Windows 管道缓冲 ~64KB，不消费会卡死 ffmpeg，见 watchStderr 注释）。
func (cp *CameraPusher) watchRawStderr(r io.Reader) {
	sc := bufio.NewScanner(r)
	sc.Buffer(make([]byte, 1<<20), 1<<20)
	for sc.Scan() {
		line := sc.Text()
		if strings.Contains(line, "Error") || strings.Contains(line, "error") {
			logf("[enc] rawvideo stderr: %s", line)
		}
	}
}

// screenFramePump 伪源帧泵：15fps 抓帧 → 归一化 → BGRA 写 ffmpeg stdin。
// 写入随管道自然背压（rawvideo 消费速度远快于 15fps 输入，正常不积压）；
// 停止信号到达即退出，ffmpeg 由 runHandle 的 stop goroutine Kill。
func (cp *CameraPusher) screenFramePump(stop <-chan struct{}, stdin io.Writer, src string, w, h int) {
	logf("[cam] screen pump started src=%s %dx%d", srcLabel(src), w, h)
	ticker := time.NewTicker(time.Second / 15)
	defer ticker.Stop()
	if src == camSrcDesktop {
		defer releaseDesktopCaptureCache()
	}
	if stdin == nil {
		logf("[cam] screen pump: no stdin")
		return
	}
	dstBuf := make([]byte, w*h*4)
	for {
		select {
		case <-stop:
			return
		case <-ticker.C:
		}
		bgra, fw, fh, _ := cp.grabScreenFrame(src)
		if bgra == nil || fw <= 0 || fh <= 0 {
			continue
		}
		out := normalizeBGRATo(dstBuf, bgra, int(fw), int(fh), w, h)
		if out == nil {
			continue
		}
		if _, err := stdin.Write(out); err != nil {
			logf("[cam] stdin write: %v", err)
			return
		}
	}
}

// grabScreenFrame 按源抓一帧 BGRA。
// screenDevice：captureRendererFrame（软解 BGRA 帧或硬解纹理回读，d3d11_frame.go）。
// screenDesktop：GDI BitBlt 抓桌面。
// screenWindow：WGC CreateForWindow 抓被遮挡窗口（camera_push_wgc.go；自动选
// 桌面 z 序中盖住播放器的最近窗口，找不到返回 0 → 停帧）。
func (cp *CameraPusher) grabScreenFrame(src string) (bgra []byte, w, h int32, rotated bool) {
	if src == camSrcDevice {
		return cp.app.captureRendererFrame()
	}
	if src == camSrcWindow {
		hwnd := cp.app.PlayerHwnd()
		if hwnd == 0 {
			return nil, 0, 0, false
		}
		target := findOccludedWindow(hwnd)
		if target == 0 {
			return nil, 0, 0, false
		}
		b, bw, bh := wgcGrabFrame(target)
		return b, bw, bh, false
	}
	b, bw, bh := captureDesktopBGRA()
	return b, bw, bh, false
}

// normalizeBGRA 把任意尺寸 BGRA 帧缩放 + 非比例补黑边居中到 dstW x dstH。
func normalizeBGRA(src []byte, sw, sh, dstW, dstH int) []byte {
	if sw <= 0 || sh <= 0 || dstW <= 0 || dstH <= 0 || len(src) < sw*sh*4 {
		return nil
	}
	dst := make([]byte, dstW*dstH*4)
	out := normalizeBGRATo(dst, src, sw, sh, dstW, dstH)
	if out == nil {
		return nil
	}
	if len(out) == len(dst) && &out[0] != &dst[0] {
		copy(dst, out)
		return dst
	}
	return out
}

// normalizeBGRATo 零分配版本：复用调用方 dst（容量须 ≥ dstW*dstH*4）。
// 当源尺寸与目标尺寸完全一致时零拷贝直返 src；
// 缩小时采用二维面积平均（Area/Box Filter）保小字笔画不断，放大时采用双线性插值消锯齿。
func normalizeBGRATo(dst, src []byte, sw, sh, dstW, dstH int) []byte {
	needSrc := sw * sh * 4
	needDst := dstW * dstH * 4
	if sw <= 0 || sh <= 0 || dstW <= 0 || dstH <= 0 || len(src) < needSrc {
		return nil
	}
	if sw == dstW && sh == dstH {
		return src[:needSrc]
	}
	if len(dst) < needDst {
		return nil
	}
	dst = dst[:needDst]
	clear(dst)

	// 等比缩放尺寸计算（全整数）
	var dw, dh int
	if dstW*sh <= dstH*sw {
		dw = dstW
		dh = (dstW * sh) / sw
	} else {
		dh = dstH
		dw = (dstH * sw) / sh
	}
	if dw <= 0 {
		dw = 1
	}
	if dh <= 0 {
		dh = 1
	}
	if dw > dstW {
		dw = dstW
	}
	if dh > dstH {
		dh = dstH
	}
	offX := (dstW - dw) / 2
	offY := (dstH - dh) / 2

	if dw < sw || dh < sh {
		// 缩小：二维面积平均（Area/Box Filter），避免桌面小字丢列断笔
		scaleX := float64(sw) / float64(dw)
		scaleY := float64(sh) / float64(dh)
		for dy := 0; dy < dh; dy++ {
			fy0 := float64(dy) * scaleY
			fy1 := float64(dy+1) * scaleY
			iy0 := int(fy0)
			iy1 := int(fy1)
			if iy1 >= sh {
				iy1 = sh - 1
			}
			dstRow := dst[(dy+offY)*dstW*4:]
			for dx := 0; dx < dw; dx++ {
				fx0 := float64(dx) * scaleX
				fx1 := float64(dx+1) * scaleX
				ix0 := int(fx0)
				ix1 := int(fx1)
				if ix1 >= sw {
					ix1 = sw - 1
				}
				var sumB, sumG, sumR, sumW float64
				for sy := iy0; sy <= iy1; sy++ {
					wy := 1.0
					if float64(sy) < fy0 {
						wy -= fy0 - float64(sy)
					}
					if float64(sy+1) > fy1 {
						wy -= float64(sy+1) - fy1
					}
					if wy <= 0 {
						continue
					}
					srcRow := src[sy*sw*4:]
					for sx := ix0; sx <= ix1; sx++ {
						wx := 1.0
						if float64(sx) < fx0 {
							wx -= fx0 - float64(sx)
						}
						if float64(sx+1) > fx1 {
							wx -= float64(sx+1) - fx1
						}
						if wx <= 0 {
							continue
						}
						w := wx * wy
						so := sx * 4
						sumB += float64(srcRow[so]) * w
						sumG += float64(srcRow[so+1]) * w
						sumR += float64(srcRow[so+2]) * w
						sumW += w
					}
				}
				do := (offX + dx) * 4
				if sumW > 0 {
					dstRow[do] = uint8(min(255, max(0, int(sumB/sumW+0.5))))
					dstRow[do+1] = uint8(min(255, max(0, int(sumG/sumW+0.5))))
					dstRow[do+2] = uint8(min(255, max(0, int(sumR/sumW+0.5))))
					dstRow[do+3] = 255
				}
			}
		}
		return dst
	}

	// 放大：像素中心对齐双线性插值（8-bit 定点权重）
	for dy := 0; dy < dh; dy++ {
		fy := (float64(dy)+0.5)*float64(sh)/float64(dh) - 0.5
		if fy < 0 {
			fy = 0
		}
		if fy > float64(sh-1) {
			fy = float64(sh - 1)
		}
		sy0 := int(fy)
		sy1 := sy0 + 1
		if sy1 >= sh {
			sy1 = sh - 1
		}
		wy1 := int((fy-float64(sy0))*256.0 + 0.5)
		wy0 := 256 - wy1
		srcRow0 := src[sy0*sw*4:]
		srcRow1 := src[sy1*sw*4:]
		dstRow := dst[(dy+offY)*dstW*4:]
		for dx := 0; dx < dw; dx++ {
			fx := (float64(dx)+0.5)*float64(sw)/float64(dw) - 0.5
			if fx < 0 {
				fx = 0
			}
			if fx > float64(sw-1) {
				fx = float64(sw - 1)
			}
			sx0 := int(fx)
			sx1 := sx0 + 1
			if sx1 >= sw {
				sx1 = sw - 1
			}
			wx1 := int((fx-float64(sx0))*256.0 + 0.5)
			wx0 := 256 - wx1
			w00 := wx0 * wy0
			w10 := wx1 * wy0
			w01 := wx0 * wy1
			w11 := wx1 * wy1
			o0 := sx0 * 4
			o1 := sx1 * 4
			do := (offX + dx) * 4
			dstRow[do] = uint8((int(srcRow0[o0])*w00 + int(srcRow0[o1])*w10 + int(srcRow1[o0])*w01 + int(srcRow1[o1])*w11 + 32768) >> 16)
			dstRow[do+1] = uint8((int(srcRow0[o0+1])*w00 + int(srcRow0[o1+1])*w10 + int(srcRow1[o0+1])*w01 + int(srcRow1[o1+1])*w11 + 32768) >> 16)
			dstRow[do+2] = uint8((int(srcRow0[o0+2])*w00 + int(srcRow0[o1+2])*w10 + int(srcRow1[o0+2])*w01 + int(srcRow1[o1+2])*w11 + 32768) >> 16)
			dstRow[do+3] = 255
		}
	}
	return dst
}

// desktopCaptureCache 复用 GDI 抓屏资源（memDC / DIBSection / BGRA 缓冲），
// 消除 15fps 推流每帧创建销毁 DIBSection 及分配 8~33MB 切片造成的 GC 风暴。
var desktopCap struct {
	mu     sync.Mutex
	w, h   int32
	memDC  uintptr
	hBmp   uintptr
	oldObj uintptr
	pBits  unsafe.Pointer
	buf    []byte
}

func releaseDesktopCaptureCache() {
	desktopCap.mu.Lock()
	defer desktopCap.mu.Unlock()
	if desktopCap.memDC != 0 {
		if desktopCap.oldObj != 0 {
			procSelectObject.Call(desktopCap.memDC, desktopCap.oldObj)
			desktopCap.oldObj = 0
		}
		if desktopCap.hBmp != 0 {
			procDeleteObject.Call(desktopCap.hBmp)
			desktopCap.hBmp = 0
		}
		procDeleteDC.Call(desktopCap.memDC)
		desktopCap.memDC = 0
	}
	desktopCap.pBits = nil
	desktopCap.w = 0
	desktopCap.h = 0
	desktopCap.buf = nil
}

// captureDesktopBGRA GDI 抓整个虚拟桌面首屏（复用 DIB section，BGRA 顶行在前）。
func captureDesktopBGRA() ([]byte, int32, int32) {
	hdc, _, _ := procGetDC.Call(0)
	if hdc == 0 {
		return nil, 0, 0
	}
	defer procReleaseDC.Call(0, hdc)
	w, _, _ := procGetSystemMetrics.Call(SM_CXSCREEN)
	h, _, _ := procGetSystemMetrics.Call(SM_CYSCREEN)
	if w == 0 || h == 0 {
		return nil, 0, 0
	}
	w32, h32 := int32(w), int32(h)
	size := int(w32) * int(h32) * 4

	desktopCap.mu.Lock()
	defer desktopCap.mu.Unlock()

	if desktopCap.w != w32 || desktopCap.h != h32 || desktopCap.memDC == 0 || desktopCap.hBmp == 0 || desktopCap.pBits == nil {
		if desktopCap.memDC != 0 {
			if desktopCap.oldObj != 0 {
				procSelectObject.Call(desktopCap.memDC, desktopCap.oldObj)
				desktopCap.oldObj = 0
			}
			if desktopCap.hBmp != 0 {
				procDeleteObject.Call(desktopCap.hBmp)
				desktopCap.hBmp = 0
			}
			procDeleteDC.Call(desktopCap.memDC)
			desktopCap.memDC = 0
		}
		memDC, _, _ := procCreateCompatibleDC.Call(hdc)
		if memDC == 0 {
			return nil, 0, 0
		}
		bmi := bitmapInfoHeader{
			Size:        uint32(unsafe.Sizeof(bitmapInfoHeader{})),
			Width:       w32,
			Height:      -h32, // top-down
			Planes:      1,
			BitCount:    32,
			Compression: 0,
			SizeImage:   uint32(size),
		}
		var pBits unsafe.Pointer
		hBmp, _, _ := procCreateDIBSection.Call(hdc, uintptr(unsafe.Pointer(&bmi)), 0,
			uintptr(unsafe.Pointer(&pBits)), 0, 0)
		if hBmp == 0 || pBits == nil {
			procDeleteDC.Call(memDC)
			return nil, 0, 0
		}
		old, _, _ := procSelectObject.Call(memDC, hBmp)
		desktopCap.memDC = memDC
		desktopCap.hBmp = hBmp
		desktopCap.oldObj = old
		desktopCap.pBits = pBits
		desktopCap.w = w32
		desktopCap.h = h32
		desktopCap.buf = make([]byte, size)
	}

	// SRCCOPY=0x00CC0020；不带 CAPTUREBLT（避免光标层闪烁，对扫码无影响）
	ret, _, _ := procBitBlt.Call(desktopCap.memDC, 0, 0, uintptr(w32), uintptr(h32), hdc, 0, 0, 0x00CC0020)
	if ret == 0 {
		return nil, 0, 0
	}
	copy(desktopCap.buf, unsafe.Slice((*byte)(desktopCap.pBits), size))
	return desktopCap.buf, w32, h32
}
