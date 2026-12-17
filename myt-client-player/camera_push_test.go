//go:build windows

package main

import (
	"bufio"
	"bytes"
	"encoding/binary"
	"io"
	"net"
	"strings"
	"sync"
	"testing"
	"time"
)

func TestComputeTransitionsPseudoSrcAndMicHotSwitch(t *testing.T) {
	// 伪源开麦：必须触发 restartVideo（旧版 audioViaVideo 只看 cam != "" 导致静默无操作）
	p := computeTransitions(
		camTarget{src: camSrcDesktop},
		camTarget{src: camSrcDesktop, mic: "MicA"},
	)
	if !p.restartVideo || p.startAudioOnly {
		t.Fatalf("pseudo-src enable mic: got %+v, want restartVideo=true", p)
	}

	// 伪源换麦：必须触发 restartVideo
	p = computeTransitions(
		camTarget{src: camSrcDesktop, mic: "MicA"},
		camTarget{src: camSrcDesktop, mic: "MicB"},
	)
	if !p.restartVideo {
		t.Fatalf("pseudo-src switch mic: got %+v, want restartVideo=true", p)
	}

	// 伪源关麦：必须触发 restartVideo
	p = computeTransitions(
		camTarget{src: camSrcDesktop, mic: "MicB"},
		camTarget{src: camSrcDesktop},
	)
	if !p.restartVideo {
		t.Fatalf("pseudo-src disable mic: got %+v, want restartVideo=true", p)
	}

	// 真实摄像头换麦：必须触发 restartVideo
	p = computeTransitions(
		camTarget{cam: "Cam1", mic: "MicA"},
		camTarget{cam: "Cam1", mic: "MicB"},
	)
	if !p.restartVideo {
		t.Fatalf("real cam switch mic: got %+v, want restartVideo=true", p)
	}

	// 纯音频换麦：必须触发 restartAudioOnly
	p = computeTransitions(
		camTarget{mic: "MicA"},
		camTarget{mic: "MicB"},
	)
	if !p.restartAudioOnly || p.startAudioOnly || p.stopAudioOnly {
		t.Fatalf("audio-only switch mic: got %+v, want restartAudioOnly=true", p)
	}
}

func TestBuildVideoAndAudioTLVByteExact(t *testing.T) {
	block := []byte{0x00, 0x00, 0x00, 0x01, 0x65, 0x88, 0x84, 0x11}
	gotV := buildVideoTLVInto(nil, 0, 7, 1, 0, block)

	// 用旧的两段拼接法构造基准字节比对
	inner := make([]byte, 0, 24+len(block))
	inner = append(inner, camMagic...)
	inner = appendTLVInt(inner, 1)
	inner = appendTLVInt(inner, 0)
	var bl [4]byte
	binary.LittleEndian.PutUint32(bl[:], uint32(len(block)))
	inner = append(inner, bl[:]...)
	inner = append(inner, block...)
	payload := make([]byte, 0, 44+len(inner))
	payload = append(payload, camMagic...)
	payload = appendTLVInt(payload, 1)
	payload = appendTLVInt(payload, 0)
	payload = appendTLVInt(payload, 7)
	payload = appendTLVInt(payload, 1)
	payload = appendTLVData(payload, inner)
	wantV := make([]byte, 4+len(payload))
	binary.BigEndian.PutUint32(wantV[:4], uint32(len(payload)))
	copy(wantV[4:], payload)

	if !bytes.Equal(gotV, wantV) {
		t.Fatalf("video TLV mismatch:\n got=%x\nwant=%x", gotV, wantV)
	}
	f1, seq, f4, ok := parseTLVFields(gotV[4:])
	if !ok || f1 != 1 || seq != 7 || f4 != 1 {
		t.Fatalf("parseTLVFields(video) = (%d,%d,%d,%v), want (1,7,1,true)", f1, seq, f4, ok)
	}

	pcm := []byte{0x01, 0x02, 0x03, 0x04, 0x05, 0x06}
	gotA := buildAudioTLVInto(nil, pcm, 9)
	aIn := append(append(append([]byte(nil), camMagic...), appendTLVInt(nil, 2)...), appendTLVInt(nil, 0)...)
	aIn = appendTLVData(aIn, pcm)
	aOut := append([]byte(nil), camMagic...)
	aOut = appendTLVInt(aOut, 1)
	aOut = appendTLVInt(aOut, 0)
	aOut = appendTLVInt(aOut, 9)
	aOut = appendTLVInt(aOut, 1)
	aOut = appendTLVData(aOut, aIn)
	wantA := make([]byte, 4+len(aOut))
	binary.BigEndian.PutUint32(wantA[:4], uint32(len(aOut)))
	copy(wantA[4:], aOut)
	if !bytes.Equal(gotA, wantA) {
		t.Fatalf("audio TLV mismatch:\n got=%x\nwant=%x", gotA, wantA)
	}
}

func makeDeviceTLVFrame(field1, seq, method uint32, body string) []byte {
	payload := make([]byte, 0, 64+len(body))
	payload = append(payload, camMagic...)
	payload = appendTLVInt(payload, field1)
	payload = appendTLVInt(payload, 1)
	payload = appendTLVInt(payload, seq)
	payload = appendTLVInt(payload, method)
	payload = appendTLVData(payload, []byte(body))
	out := make([]byte, 4+len(payload))
	binary.BigEndian.PutUint32(out[:4], uint32(len(payload)))
	copy(out[4:], payload)
	return out
}

func TestServeDeviceDuplicateHelloAckNoPanic(t *testing.T) {
	c1, c2 := net.Pipe()
	defer c1.Close()
	defer c2.Close()

	h := newRunHandle()
	e := &camEncoder{h: h, conn: c1, helloCh: make(chan struct{}), sizeCh: make(chan struct{})}
	done := make(chan struct{})
	go func() {
		defer close(done)
		e.serveDevice(h.stop)
	}()

	ack := makeDeviceTLVFrame(2, 1, 2, "fine")
	// 连续发两次 hello ack：不能 panic
	_, _ = c2.Write(ack)
	_, _ = c2.Write(ack)
	select {
	case <-e.helloCh:
	case <-time.After(time.Second):
		t.Fatalf("helloCh was not closed")
	}
	h.requestStop()
	c2.Close()
	select {
	case <-done:
	case <-time.After(time.Second):
		t.Fatalf("serveDevice did not exit")
	}
}

func TestServeDeviceRPCIgnoresZeroHeartbeat(t *testing.T) {
	c1, c2 := net.Pipe()
	defer c1.Close()
	defer c2.Close()

	cp := &CameraPusher{}
	var writeMu sync.Mutex
	stop := make(chan struct{})
	defer close(stop)
	helloCh := make(chan struct{})
	var helloOnce sync.Once

	go cp.serveDeviceRPC(bufio.NewReader(c1), c1, &writeMu, stop,
		func() { helloOnce.Do(func() { close(helloCh) }) }, nil)

	// 1. 先发空心跳（len=0）→ 旧代码会直接 abort 读协程
	_, _ = c2.Write([]byte{0, 0, 0, 0})
	// 2. 发 hello ack
	_, _ = c2.Write(makeDeviceTLVFrame(2, 1, 2, "fine"))
	select {
	case <-helloCh:
	case <-time.After(time.Second):
		t.Fatalf("hello ack not processed after zero heartbeat")
	}
	// 3. 再发 RPC 103 请求 → 应收到 {"code":200} 应答
	_, _ = c2.Write(makeDeviceTLVFrame(1, 42, 103, "{}"))
	c2.SetReadDeadline(time.Now().Add(time.Second))
	var hdr [4]byte
	if _, err := io.ReadFull(c2, hdr[:]); err != nil {
		t.Fatalf("expected RPC 103 reply after zero heartbeat, got err: %v", err)
	}
	n := binary.BigEndian.Uint32(hdr[:])
	resp := make([]byte, n)
	if _, err := io.ReadFull(c2, resp); err != nil {
		t.Fatalf("read reply body: %v", err)
	}
	f1, seq, method, ok := parseTLVFields(resp)
	if !ok || f1 != 2 || seq != 42 || method != 103 || !strings.Contains(extractJSON(resp), "200") {
		t.Fatalf("unexpected RPC reply: f1=%d seq=%d method=%d json=%q", f1, seq, method, extractJSON(resp))
	}
}

func TestRectsIntersectOccludedWindow(t *testing.T) {
	player := tagRECT{Left: 200, Top: 100, Right: 600, Bottom: 800}
	// 典型大窗口（底边低于播放器）：旧代码 rc.Bottom >= playerRect.Bottom 会误判不相交
	browser := tagRECT{Left: 0, Top: 0, Right: 1920, Bottom: 1040}
	if !rectsIntersect(browser, player) {
		t.Fatalf("large window behind player must intersect")
	}
	// 完全在播放器下方不相交
	below := tagRECT{Left: 200, Top: 800, Right: 600, Bottom: 1000}
	if rectsIntersect(below, player) {
		t.Fatalf("window strictly below player must not intersect")
	}
	// 完全在左侧不相交
	left := tagRECT{Left: 0, Top: 100, Right: 200, Bottom: 500}
	if rectsIntersect(left, player) {
		t.Fatalf("window strictly left of player must not intersect")
	}
}

func TestRawvideoFFmpegArgsSingleVFAndTV(t *testing.T) {
	for _, mode := range []string{"legacy", "full", "limited", "tv"} {
		args := rawvideoFFmpegArgs(1280, 720, 3500, mode)
		vfCount := 0
		vfVal := ""
		for i := 0; i < len(args); i++ {
			if args[i] == "-vf" {
				vfCount++
				if i+1 < len(args) {
					vfVal = args[i+1]
				}
			}
		}
		if vfCount > 1 {
			t.Fatalf("mode=%s emitted %d -vf flags (later overrides earlier): %v", mode, vfCount, args)
		}
		if mode == "limited" && (!strings.Contains(vfVal, "format=yuv420p") || !strings.Contains(vfVal, "lut=")) {
			t.Fatalf("mode=limited expected merged format+lut vf, got %q", vfVal)
		}
		if mode == "tv" && !strings.Contains(vfVal, "out_range=tv") {
			t.Fatalf("mode=tv expected out_range=tv, got %q", vfVal)
		}
	}
}

func TestNormalizeBGRAToZeroCopyAndFixedPoint(t *testing.T) {
	// 同尺寸零拷贝直返
	src := make([]byte, 4*4*4)
	src[0] = 0xAA
	dst := make([]byte, 4*4*4)
	out := normalizeBGRATo(dst, src, 4, 4, 4, 4)
	if &out[0] != &src[0] {
		t.Fatalf("same-size normalizeBGRATo should return src directly without copy")
	}

	// 1) 2x1 红色块放大到 4x4（等比 4x2，上下各补 1 行黑边）
	src2 := []byte{
		0, 0, 255, 255, 0, 0, 255, 255,
	}
	out2 := normalizeBGRATo(dst, src2, 2, 1, 4, 4)
	// 第 0 行应为黑边
	if out2[2] != 0 {
		t.Fatalf("top letterbox row should be black, got R=%d", out2[2])
	}
	// 第 1 行应为红
	row1 := out2[4*4:]
	if row1[2] != 255 || row1[0] != 0 || row1[1] != 0 {
		t.Fatalf("scaled center row should be red, got BGRA(%d,%d,%d,%d)", row1[0], row1[1], row1[2], row1[3])
	}

	// 2) 4x4 竖直黑白 1px 细条纹缩放到 2x2：面积平均必须保留灰阶 (~128)，不能像最近邻那样整列丢光变成全黑或全白
	stripes := make([]byte, 4*4*4)
	for y := 0; y < 4; y++ {
		for x := 0; x < 4; x++ {
			v := byte(0)
			if x%2 == 1 {
				v = 255
			}
			o := (y*4 + x) * 4
			stripes[o], stripes[o+1], stripes[o+2], stripes[o+3] = v, v, v, 255
		}
	}
	dst2 := make([]byte, 2*2*4)
	out3 := normalizeBGRATo(dst2, stripes, 4, 4, 2, 2)
	if out3[0] < 120 || out3[0] > 136 {
		t.Fatalf("area downscale should preserve 1px stripe average (~128), got %d", out3[0])
	}
}

func TestAuSplitterBufferReclaim(t *testing.T) {
	var sp auSplitter
	spsCount, frameCount := 0, 0
	sps := []byte{0, 0, 0, 1, 0x67, 0x42, 0x00, 0x1E}
	pps := []byte{0, 0, 0, 1, 0x68, 0xCE, 0x3C, 0x80}
	idr := []byte{0, 0, 0, 1, 0x65, 0x88, 0x84, 0x01, 0x02}
	pfr := []byte{0, 0, 0, 1, 0x41, 0x9A, 0x22, 0x01, 0x02}

	stream := append(append(append(append([]byte(nil), sps...), pps...), idr...), pfr...)
	for i := 0; i < 20; i++ {
		sp.feed(stream, func([]byte) { spsCount++ }, func([]byte) { frameCount++ })
	}
	sp.flush(func([]byte) { spsCount++ }, func([]byte) { frameCount++ })
	if spsCount != 20 || frameCount != 40 {
		t.Fatalf("got sps=%d frames=%d, want 20/40", spsCount, frameCount)
	}
	if len(sp.buf) != 0 {
		t.Fatalf("expected empty buf after flush, got len=%d", len(sp.buf))
	}
}

func TestDefaultChromaModeIsTVAndDshowQualityArgs(t *testing.T) {
	e := &camEncoder{}
	// 使用不存在覆盖文件的虚拟 IP/端口验证默认值
	e.loadChromaMode("192.0.2.254", 59999)
	if e.chromaMode != "tv" {
		t.Fatalf("default chromaMode = %q, want %q", e.chromaMode, "tv")
	}

	args := dshowFFmpegArgs("TestCam", 4000, e.chromaMode)
	joined := strings.Join(args, " ")
	for _, want := range []string{
		"-preset veryfast",
		"-tune zerolatency",
		"scale=in_range=pc:out_range=tv:out_color_matrix=smpte170m,format=yuv420p",
		"-color_range tv",
		"-colorspace smpte170m",
		"-color_primaries smpte170m",
		"-color_trc smpte170m",
		"-b:v 4000k",
		"-maxrate 4500k",
		"-bufsize 1000k",
	} {
		if !strings.Contains(joined, want) {
			t.Fatalf("dshowFFmpegArgs missing %q in %q", want, joined)
		}
	}

	rawArgs := strings.Join(rawvideoFFmpegArgs(1280, 720, 5000, "tv"), " ")
	for _, want := range []string{"-color_range tv", "-colorspace smpte170m", "flags=lanczos", "-b:v 5000k"} {
		if !strings.Contains(rawArgs, want) {
			t.Fatalf("rawvideoFFmpegArgs(tv) missing %q in %q", want, rawArgs)
		}
	}
}

func TestStreamSizeReMatchesFFmpeg71VideoLine(t *testing.T) {
	line := "  Stream #0:0: Video: mjpeg (Baseline), yuvj420p(pc, bt470bg/unknown/unknown), 1280x720, 30 fps, 30 tbr, 10000k tbn"
	m := streamSizeRe.FindStringSubmatch(line)
	if len(m) != 3 || m[1] != "1280" || m[2] != "720" {
		t.Fatalf("streamSizeRe failed on ffmpeg 7.1 line: got %v", m)
	}
	audioLine := "  Stream #0:1: Audio: pcm_s16le, 44100 Hz, mono, s16, 705 kb/s"
	if streamSizeRe.FindStringSubmatch(audioLine) != nil {
		t.Fatalf("streamSizeRe must not match audio stream line")
	}
}
