//go:build windows

package main

import (
	"bufio"
	"fmt"
	"io"
	"net"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"time"
)

// camEncoder 结构体 → 已移至 camera_push_encoder_proto.go（平台共享）

// loadChromaMode 读色彩模式覆盖，优先级：
// %TEMP%/myt-cam/chroma_<ip>_<port>.txt（按坑位） > chroma_<ip>.txt > chroma.txt > 默认 tv。
// 默认 tv（Limited Range BT.601，Y 16-235 + UV 16-240）：匹配设备端 TLV 解码管线
// （无视 VUI、按 Android 默认 limited BT.601 解释），避免 legacy 全范围直通被按
// limited 解码导致暗部死黑发暗与色度过饱和发黄。
// 必须带端口：一台宿主机多个坑位共享同一 IP，仅按 IP 区分不了坑位。
func (e *camEncoder) loadChromaMode(deviceIP string, tcpPort int) {
	e.chromaMode = "tv"
	base := filepath.Join(os.TempDir(), "myt-cam")
	port := strconv.Itoa(tcpPort)
	for _, name := range []string{
		"chroma_" + deviceIP + "_" + port + ".txt",
		"chroma_" + deviceIP + ".txt",
		"chroma.txt",
	} {
		if b, err := os.ReadFile(filepath.Join(base, name)); err == nil {
			m := strings.TrimSpace(string(b))
			if m == "legacy" || m == "full" || m == "limited" || m == "tv" {
				e.chromaMode = m
				break
			}
		}
	}
	logf("[enc] chroma mode=%s (device %s:%s)", e.chromaMode, deviceIP, port)
}

// encoderFFmpegArgs 构造 dshow 采集 + libx264 编码参数。
// 编码参数对齐 WindowsPusher（baseline/ultrafast/zerolatency/ABR/LOW_DELAY），
// 差异：repeat-headers + slices=1 + 按 chromaMode 选择色彩模式
// （legacy=WP 复刻 full数值+无VUI 为默认；full/limited 见 loadChromaMode）。
// 固定请求 -video_size 1280x720（WP 时代即此分辨率，容器相机管线按 720p 配置）；
// 不能传 -framerate：720p MJPEG 档只有 25/30fps，传 10 会 I/O error 秒退
// （实测踩坑；WP 内嵌 ffmpeg 3.4 对帧率协商宽松所以当年没炸）。
// 真实分辨率从 stderr 解析后经 RPC100 回报设备（WP 同款行为）。
// chromaMode=limited 时经 lut 滤镜把色度压到 16-240（混合流）。
// dshowFFmpegArgs 构造 dshow 采集 + libx264 编码参数（chromaMode 由调用方传入：
// TLV 路经 camEncoder 的 loadChromaMode 解析覆盖默认 "tv"；WHIP 路统一 "tv"）。
// 其余参数语义见下方原注释（与 TLV 路逐字节同构）。
func dshowFFmpegArgs(camName string, bitrate int, chromaMode string) []string {
	in := "video=0"
	if camName != "" {
		in = "video=" + camName
	}
	args := []string{
		"-hide_banner", "-loglevel", "info", "-nostats",
		// rtbufsize: dshow 默认 100MB 缓冲，发送阻塞时可积 30s+ 延迟；
		// 2M≈0.7s 封顶，dshow 满时自动丢帧保实时；-fflags nobuffer 消除解复用输入缓冲
		"-fflags", "nobuffer",
		"-rtbufsize", "2M",
		"-f", "dshow",
		"-vcodec", "mjpeg",
		"-video_size", "1280x720",
		"-i", in,
		"-an",
		"-c:v", "libx264",
		"-profile:v", "baseline",
		// veryfast 保留去块滤波（deblock）与 AQ 自适应量化，画质显著优于 ultrafast，
		// 配合 tune=zerolatency + threads=2 + slices=1 仍保持 ~1 帧极低延迟。
		"-preset", "veryfast", "-tune", "zerolatency",
	}
	// 色彩模式（ffmpeg 7.1 的 colorspace 枚举名是 smpte170m，bt601 别名不被接受）：
	switch chromaMode {
	case "full":
		// full-range 直通 + full VUI
		args = append(args, "-pix_fmt", "yuv420p", "-color_range", "pc",
			"-colorspace", "smpte170m", "-color_primaries", "smpte170m", "-color_trc", "smpte170m")
	case "limited":
		// 混合流：亮度 full 直通 + 色度压到 16-240，标 full VUI
		args = append(args, "-pix_fmt", "yuv420p", "-color_range", "pc",
			"-colorspace", "smpte170m", "-color_primaries", "smpte170m", "-color_trc", "smpte170m")
	case "tv":
		// 真 limited（BT.601 Limited）：Y 16-235 + UV 16-240 全部压缩，匹配设备端 TLV
		// 解码管线（RenderNative 固定按 BT.601 Limited 解释），并显式写入标准 BT.601
		// Limited VUI（不再剥离），同时兼容读取 VUI 的镜像。
		args = append(args, "-vf", "scale=in_range=pc:out_range=tv:out_color_matrix=smpte170m,format=yuv420p",
			"-pix_fmt", "yuv420p", "-color_range", "tv",
			"-colorspace", "smpte170m", "-color_primaries", "smpte170m", "-color_trc", "smpte170m")
	default:
		// legacy（WP 复刻）：数值保持 full 直通——format 滤镜做同布局 yuvj420p→yuv420p
		// 转换不做 range 压缩（与 WP 的 sws_getContext(dst=yuv420p) 实测行为一致，
		// 高亮直铺到 255）；x264 写入的 full-range VUI 由 sendSPSPPS 在 Go 侧剥掉，
		// 最终流与 WP 逐字节同构
		args = append(args, "-vf", "format=yuv420p", "-pix_fmt", "yuv420p")
	}
	args = append(args,
		"-g", "30", // GOP≈1s（按 30fps 原生帧率；25/24fps 摄像头也适用）
		"-bf", "0",
		"-flags", "+low_delay",
		// repeat-headers: 每个 IDR 前重发 SPS/PPS（对齐原程序）
		// slices=1 + sliced_threads=0: 每帧仅 1 个 slice NAL（ultrafast 默认
		// sliced_threads=1 会把一帧切成 3 个 slice NAL 且覆盖 slices 值）
		// threads=1: 显式关闭 x264 帧级多线程流水线滞后（threads=N 会多积 N-1 帧缓冲，
		// threads=2 固定多 1 帧 ~35ms；实测 720p 单线程编码仅耗 0.23 核，吞吐余量充足）。
		"-x264-params", "repeat-headers=1:slices=1:sliced_threads=0:threads=1",
		"-b:v", fmt.Sprintf("%dk", bitrate),
		"-maxrate", fmt.Sprintf("%dk", bitrate+bitrate/8),
		"-bufsize", fmt.Sprintf("%dk", bitrate/4),
	)
	// 混合流（chromaMode=limited）：亮度保持 full 直通，色度压到 16-240。
	// -vf 是输出选项，须位于 "-f h264 pipe:1" 之前。
	if chromaMode == "limited" {
		lut := "lut=y='val':u='clip((val-128)*224/255+128,16,240)':v='clip((val-128)*224/255+128,16,240)'"
		args = append(args, "-vf", lut)
	}
	args = append(args, "-f", "h264", "pipe:1")
	return args
}

// serveDevice/handleRPC/writeRPCReply → 已拆至 camera_push_encoder_proto.go（平台共享，darwin 复用）

// videoLoopEncoderTLV TLV 传输路：支持非主动断连时按 1s→2s→4s 指数退避自动重连
// （连续失败 3 次退出并由 reapVideo 处理降级）；主动停推/切源立即退出不重连。
func (cp *CameraPusher) videoLoopEncoderTLV(h *runHandle, target camTarget, intentional *bool) {
	defer pushStats.EndSession()

	const maxConsecFails = 3
	backoff := time.Second
	consecFails := 0

	for {
		select {
		case <-h.stop:
			*intentional = true
			return
		default:
		}

		startAt := time.Now()
		cp.videoLoopEncoderTLVOnce(h, target)

		select {
		case <-h.stop:
			*intentional = true
			return
		default:
		}

		// 若已稳定推流超过 5s，视为偶发网络/设备瞬断，重置退避并快速重连
		if time.Since(startAt) >= 5*time.Second {
			consecFails = 0
			backoff = time.Second
		} else {
			consecFails++
			if consecFails >= maxConsecFails {
				logf("[enc] TLV reconnect failed %d times, stopping video loop", consecFails)
				return
			}
		}
		pushStats.Reconnects.Add(1)
		logf("[enc] TLV video loop reconnecting in %v (attempt %d/%d)", backoff, consecFails+1, maxConsecFails)
		t := time.NewTimer(backoff)
		select {
		case <-h.stop:
			t.Stop()
			*intentional = true
			return
		case <-t.C:
		}
		if backoff < 4*time.Second {
			backoff *= 2
		}
	}
}

// videoLoopEncoderTLVOnce 单次 TLV 推流会话：使用独立 subH 隔离本轮所有协程与子进程，
// 会话结束时 100% 收尾（视频 ffmpeg + 音频 ffmpeg + 帧泵 + RPC 读协程 + TCP 连接）。
func (cp *CameraPusher) videoLoopEncoderTLVOnce(parentH *runHandle, target camTarget) {
	addr := net.JoinHostPort(cp.deviceIP, strconv.Itoa(cp.tcpPort))
	logf("[enc] connecting to %s (src=%s cam=%s mic=%s)", addr, srcLabel(target.src), target.cam, target.mic)
	// TLV 推流前复位 fkcam 源模式（自愈 WHIP/媒体播放器残留）
	if sigHost, sigPort, _, _, ok := cp.whipAddrs(); ok {
		resetTcpPushSource(sigHost, sigPort)
	}
	conn, err := net.DialTimeout("tcp", addr, 5*time.Second)
	if err != nil {
		logf("[enc] device connect failed: %v", err)
		pushStats.VideoErrors.Add(1)
		pushStats.SetError("connect: " + err.Error())
		return
	}
	if tcp, ok := conn.(*net.TCPConn); ok {
		tcp.SetNoDelay(true)
	}

	subH := newRunHandle()
	defer func() {
		subH.requestStop()
		_ = conn.Close()
		if target.src == camSrcWindowRect || target.src == camSrcWindow {
			winRectStop()
		}
	}()
	// 父 handle 停止时立刻联动本轮 subH 与连接关闭，打断任何阻塞 I/O
	go func() {
		select {
		case <-parentH.stop:
			subH.requestStop()
			_ = conn.Close()
		case <-subH.stop:
		}
	}()

	e := &camEncoder{cp: cp, h: subH, conn: conn, seq: 1}
	e.helloCh = make(chan struct{})
	e.sizeCh = make(chan struct{})
	e.loadChromaMode(cp.deviceIP, cp.tcpPort)
	pushStats.BeginSession(srcLabel(target.src), e.chromaMode)
	go e.serveDevice(subH.stop)

	// hello（[1,1,seq=1,2] + "hello"）+ 等 ack（首字节 'f'）
	if err := cp.sendHandshake(conn); err != nil {
		logf("[enc] handshake failed: %v", err)
		pushStats.VideoErrors.Add(1)
		pushStats.SetError("handshake: " + err.Error())
		return
	}
	select {
	case <-e.helloCh:
	case <-subH.stop:
		return
	case <-time.After(5 * time.Second):
		logf("[enc] hello ack timeout")
		pushStats.VideoErrors.Add(1)
		pushStats.SetError("hello ack timeout")
		return
	}

	ffPath := cp.ffmpegExe()
	if _, err := os.Stat(ffPath); err != nil {
		logf("[enc] no ffmpeg for video: %v", err)
		pushStats.VideoErrors.Add(1)
		pushStats.SetError("no ffmpeg: " + err.Error())
		return
	}
	// 720p@30fps 实拍摄像头给 4000k（配合 veryfast + VBV），避免 2000k 压糊纹理与细节
	bitrate := 4000
	if target.src == camSrcWindowRect {
		if winRectStart(cp.app.PlayerHwnd(), cp.app.VideoHwnd()) == nil {
			logf("[enc] winrect session start failed")
			pushStats.VideoErrors.Add(1)
			pushStats.SetError("winrect start failed")
			return
		}
		var ww, wh int
		if s := wrSessionPtr.Load(); s != nil {
			ww, wh = int(s.outW), int(s.outH)
		}
		if ww <= 0 || wh <= 0 {
			ww, wh = rawPushW, rawPushH
		}
		e.mu.Lock()
		e.camW, e.camH = int32(ww), int32(wh)
		e.mu.Unlock()
		pushStats.CamW.Store(int32(ww))
		pushStats.CamH.Store(int32(wh))
		e.markSizeReady()
		bitrate = 5000 // 15fps 桌面/扫码文字高码率保锐度
		args := rawvideoFFmpegArgs(ww, wh, bitrate, e.chromaMode)
		if err := startRawvideoFFmpeg(cp, ffPath, args, subH); err != nil {
			logf("[enc] winrect ffmpeg start failed: %v", err)
			pushStats.VideoErrors.Add(1)
			pushStats.SetError("winrect ffmpeg start: " + err.Error())
			return
		}
		wrCh := make(chan struct{}, 1)
		go cp.winRectFramePump(subH.stop, subH.stdin, wrCh)
		go cp.watchWinRectResize(subH.stop, parentH, wrCh)
	} else if isPseudoSrc(target.src) {
		w, hh := screenPushSize(target.src)
		e.mu.Lock()
		e.camW, e.camH = int32(w), int32(hh)
		e.mu.Unlock()
		pushStats.CamW.Store(int32(w))
		pushStats.CamH.Store(int32(hh))
		e.markSizeReady()
		bitrate = 5000 // 15fps 桌面/窗口文字高码率保锐度
		args := rawvideoFFmpegArgs(w, hh, bitrate, e.chromaMode)
		if err := startRawvideoFFmpeg(cp, ffPath, args, subH); err != nil {
			logf("[enc] rawvideo ffmpeg start failed: %v", err)
			pushStats.VideoErrors.Add(1)
			pushStats.SetError("rawvideo ffmpeg start: " + err.Error())
			return
		}
		go cp.screenFramePump(subH.stop, subH.stdin, target.src, w, hh)
	} else if err := startDshowFFmpeg(cp, ffPath, dshowFFmpegArgs(target.cam, bitrate, e.chromaMode), e, subH); err != nil {
		pushStats.VideoErrors.Add(1)
		pushStats.SetError("dshow ffmpeg start: " + err.Error())
		return
	}
	logf("[enc] ffmpeg PID=%d src=%s bitrate=%dk", subH.cmd.Process.Pid, srcLabel(target.src), bitrate)

	audioDone := make(chan struct{})
	if target.mic != "" {
		go func() {
			defer close(audioDone)
			cp.injectAudio(conn, &e.writeMu, e.nextSeq, target.mic, subH.stop)
		}()
	} else {
		close(audioDone)
	}

	// 主循环：Annex-B → AU 拆分 → TLV 发送
	sp := &auSplitter{}
	buf := make([]byte, 1<<16)
	for {
		n, rerr := subH.stdout.Read(buf)
		if n > 0 {
			sp.feed(buf[:n], e.sendSPSPPS, e.sendFrame)
		}
		if rerr != nil {
			if rerr != io.EOF {
				select {
				case <-subH.stop:
				default:
					logf("[enc] ffmpeg stdout read: %v", rerr)
					pushStats.VideoErrors.Add(1)
					pushStats.SetError("stdout read: " + rerr.Error())
				}
			}
			sp.flush(e.sendSPSPPS, e.sendFrame) // EOF：发出残留的最后一个 NAL
			break
		}
	}
	subH.requestStop()
	_ = subH.cmd.Wait()
	_ = conn.Close()
	<-audioDone // 等待本轮音频 ffmpeg 彻底退出再允许重连或收尾
}

// watchWinRectResize screenWindowRect 的 resize 联动：帧泵向 wrCh 发请求时，
// 停掉本路并用两步 apply 重启（ffmpeg -s 启动定格，尺寸变化必须重启 ffmpeg）。
// 两步走是因为 apply 对「desired 未变」会早退——先 apply 空 src（仅停），
// 再 apply 完整目标（重起，videoLoopEncoder 入口会重新 winRectStart 定格新尺寸）。
func (cp *CameraPusher) watchWinRectResize(stop <-chan struct{}, h *runHandle, wrCh <-chan struct{}) {
	select {
	case <-stop:
		return
	case <-wrCh:
	}
	// 确认仍是 winrect 源在跑（防与停止/切源竞争）
	cp.mu.Lock()
	same := cp.video == h && cp.desired.src == camSrcWindowRect
	var target camTarget
	if same {
		target = cp.desired
	}
	cp.mu.Unlock()
	if !same {
		return
	}
	w, hh := 0, 0
	if s := wrSessionPtr.Load(); s != nil {
		w, hh = int(s.outW), int(s.outH)
	}
	logf("[enc] winrect resize detected (now %dx%d) — restarting video loop", w, hh)
	// 先停帧泵会话（旧输出尺寸已失效），再 intentional 停本路
	winRectStop()
	h.requestStop()
	go func() {
		waitDone(h.done, 3*time.Second)
		cp.apply(camTarget{mic: target.mic}) // 仅停（清 active，绕开早退）
		cp.apply(target)                     // 以新尺寸重起
	}()
}

// watchStderr 从 ffmpeg stderr 解析摄像头真实分辨率（Stream #0:0: Video: ..., 1280x720, ...），
// 供 RPC100 应答使用（原程序 w/h = codecpar 真实分辨率，非 --width）。
// 注意：不能用 [^0-9]*?——ffmpeg 7.1 输出含 yuvj420p/bt470bg 等带数字字段，会提前截断匹配，
// 导致 RPC100 每次白等 2s 超时；改为限定 Video 流并匹配逗号后的 WxH 分辨率段。
var streamSizeRe = regexp.MustCompile(`Stream #\d+:\d+.*Video:.*?,\s*(\d{3,4})x(\d{3,4})\b`)

func (e *camEncoder) watchStderr(r io.Reader) {
	sc := bufio.NewScanner(r)
	sc.Buffer(make([]byte, 1<<20), 1<<20)
	sizeFound := false
	for sc.Scan() {
		line := sc.Text()
		if !sizeFound {
			if m := streamSizeRe.FindStringSubmatch(line); m != nil {
				w, _ := strconv.Atoi(m[1])
				hh, _ := strconv.Atoi(m[2])
				e.mu.Lock()
				e.camW, e.camH = int32(w), int32(hh)
				e.mu.Unlock()
				pushStats.CamW.Store(int32(w))
				pushStats.CamH.Store(int32(hh))
				logf("[enc] camera real size %dx%d", w, hh)
				e.markSizeReady()
				sizeFound = true
			}
		}
		if strings.Contains(line, "Error") || strings.Contains(line, "error") {
			logf("[enc] ffmpeg stderr: %s", line)
		}
	}
}

// sendMessage/sendInner/sendSPSPPS/stripSpsVuiBlock/sendFrame → 已拆至 camera_push_encoder_proto.go（平台共享）
