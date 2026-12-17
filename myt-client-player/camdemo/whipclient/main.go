// whipclient — WHIP 摄像头推流独立验证程序（第一步，不融入 CameraPusher）
//
// 用 pion/webrtc v4 作为 WHIP client，把本地 H264 Annex-B 文件按帧推到
// fkcam 虚拟摄像头的 WHIP ingest 端点（http://<ip>:9086/whip）。
// TrackLocalStaticSample.WriteSample 内部自带 H264 payloader，直接喂 Annex-B AU 即可。
//
// 前置：fkcam 需切到 WHIP ingest 模式 → 9086 HTTP 控制口
//
//	GET /setSource?url=whip://ingest （实测 {"ok":true}，自动切 mode 4 WHIP_INGEST）
//
// 用法：
//  1. 生成测试流（或复用 camdemo/test_encode.h264，仅 1 秒素材，循环发送）：
//     ffmpeg -f lavfi -i testsrc=size=640x360:rate=25 -t 10 \
//     -c:v libx264 -profile:v baseline -pix_fmt yuv420p -f h264 test.h264
//  2. 推流：go run ./camdemo/whipclient -target 10.6.157.12:9086 -file test.h264 -dur 20
//
// 网络注意：201 设备容器为 bridge 网络（10.6.157.x），PC 直连不可达；
// 本程序需交叉编译后在设备宿主机上运行（GOOS=linux GOARCH=arm64）。
package main

import (
	"bufio"
	"context"
	"flag"
	"fmt"
	"io"
	"net/http"
	"os"
	"strings"
	"time"

	"github.com/pion/webrtc/v4"
	"github.com/pion/webrtc/v4/pkg/media"
)

const defaultTarget = "10.6.157.12:9086"

// ---- fkcam HTTP 控制口（9086，与 WHIP 同端口）----

func httpGet(base, path string) (string, int) {
	resp, err := http.Get(base + path)
	if err != nil {
		return "GET error: " + err.Error(), 0
	}
	defer resp.Body.Close()
	b, _ := io.ReadAll(io.LimitReader(resp.Body, 4096))
	return strings.TrimSpace(string(b)), resp.StatusCode
}

// armWhipIngest 前置模式切换（失败不中止，原样打印供联调）
func armWhipIngest(base string) {
	st, code := httpGet(base, "/status")
	fmt.Printf("[setSource] before: /status(%d) %s\n", code, st)
	r, c2 := httpGet(base, "/setSource?url=whip://ingest")
	fmt.Printf("[setSource] -> (%d) %s\n", c2, r)
	m, c3 := httpGet(base, "/getSourceMode")
	fmt.Printf("[setSource] after: /getSourceMode(%d) %s\n", c3, m)
}

// ---- H264 Annex-B 按访问单元(AU)切分 ----

// readAnnexB 逐字节扫描起始码切 NAL，VCL NAL 出现即封口上一 AU，
// 返回 AU 列表（每个 AU 含 00 00 00 01 起始码，SPS/PPS/SEI 挂在所属 AU 头部）。
func readAnnexB(path string) ([][]byte, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()

	var aus [][]byte
	var cur, nal []byte // cur: 当前 AU 累积；nal: 当前 NAL 累积
	zeros := 0
	inNAL := false

	flushNAL := func() {
		if len(nal) > 0 {
			cur = append(cur, 0, 0, 0, 1)
			cur = append(cur, nal...)
			t := nal[0] & 0x1f
			if t >= 1 && t <= 5 { // VCL → AU 封口
				aus = append(aus, cur)
				cur = nil
			}
		}
		nal = nil
	}

	br := bufio.NewReaderSize(f, 1<<20)
	for {
		b, err := br.ReadByte()
		if err == io.EOF {
			flushNAL()
			if len(cur) > 0 {
				aus = append(aus, cur)
			}
			return aus, nil
		}
		if err != nil {
			return nil, err
		}
		if b == 0 {
			zeros++
			continue
		}
		if zeros >= 3 && b == 1 { // 起始码结束
			flushNAL()
			inNAL = true
		} else if inNAL {
			for i := 0; i < zeros; i++ {
				nal = append(nal, 0)
			}
			nal = append(nal, b)
		} else {
			inNAL = true // 容忍文件头无起始码的脏字节：丢弃
			nal = append(nal[:0], b)
		}
		zeros = 0
	}
}

// ---- WHIP 信令 ----

// whipPost POST application/sdp → 201 + answer SDP + Location
func whipPost(url, sdp string) (answer, location string, err error) {
	resp, err := http.Post(url, "application/sdp", strings.NewReader(sdp))
	if err != nil {
		return "", "", err
	}
	defer resp.Body.Close()
	body, _ := io.ReadAll(io.LimitReader(resp.Body, 64<<10))
	if resp.StatusCode != http.StatusCreated {
		return "", "", fmt.Errorf("HTTP %d body=%q", resp.StatusCode, clip(body))
	}
	loc := resp.Header.Get("Location")
	if loc != "" && !strings.HasPrefix(loc, "http") { // 相对路径 → 绝对化
		loc = strings.TrimSuffix(url, "/") + loc
	}
	return string(body), loc, nil
}

// whipDelete DELETE Location（fkcam 语义 204）
func whipDelete(loc string) int {
	if loc == "" {
		return 0
	}
	req, err := http.NewRequest(http.MethodDelete, loc, nil)
	if err != nil {
		return -1
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return -2
	}
	defer resp.Body.Close()
	io.Copy(io.Discard, io.LimitReader(resp.Body, 4096))
	return resp.StatusCode
}

// waitConnected 等 PC 进入 connected
func waitConnected(peer *webrtc.PeerConnection, timeout time.Duration) error {
	deadline := time.After(timeout)
	for {
		s := peer.ConnectionState()
		if s == webrtc.PeerConnectionStateConnected {
			return nil
		}
		if s == webrtc.PeerConnectionStateFailed || s == webrtc.PeerConnectionStateClosed {
			return fmt.Errorf("PC state %s (ICE=%s)", s, peer.ICEConnectionState())
		}
		select {
		case <-deadline:
			return fmt.Errorf("等待 connected 超时 %v（PC=%s ICE=%s）", timeout, s, peer.ICEConnectionState())
		case <-time.After(200 * time.Millisecond):
		}
	}
}

// ---- 输出辅助 ----

func printSdpSummary(kind, sdp string) {
	var m, codecs, setup, mid, cand []string
	for _, line := range strings.Split(sdp, "\n") {
		line = strings.TrimRight(line, "\r")
		switch {
		case strings.HasPrefix(line, "m=video"):
			m = append(m, line)
		case strings.HasPrefix(line, "a=rtpmap:"):
			codecs = append(codecs, line)
		case strings.HasPrefix(line, "a=setup:"):
			setup = append(setup, line)
		case strings.HasPrefix(line, "a=mid:"):
			mid = append(mid, line)
		case strings.HasPrefix(line, "a=candidate:"):
			cand = append(cand, line)
		}
	}
	fmt.Printf("[SDP %s] %v | %v | %v | %v | candidates=%d\n", kind, m, codecs, setup, mid, len(cand))
	for _, c := range cand {
		fmt.Println("  " + c)
	}
}

// clip 错误响应压一行，联调关键数据原样保留
func clip(b []byte) string {
	s := strings.TrimSpace(string(b))
	if len(s) > 800 {
		s = s[:800] + "..."
	}
	return strings.ReplaceAll(s, "\n", " | ")
}

func fatal(f string, a ...any) {
	fmt.Printf("[FATAL] "+f+"\n", a...)
	os.Exit(1)
}

// ---- 主流程 ----

func main() {
	target := flag.String("target", defaultTarget, "fkcam 地址 host:port")
	file := flag.String("file", "test.h264", "H264 Annex-B 测试源")
	fps := flag.Int("fps", 25, "发送帧率")
	dur := flag.Int("dur", 15, "推流持续秒数")
	flag.Parse()

	base := "http://" + *target
	armWhipIngest(base)

	aus, err := readAnnexB(*file)
	if err != nil || len(aus) == 0 {
		fatal("读取 H264 源 %q: %v（AU=%d）", *file, err, len(aus))
	}
	fmt.Printf("[SRC] %s: %d AU / %d bytes\n", *file, len(aus), totalLen(aus))

	peer, err := webrtc.NewPeerConnection(webrtc.Configuration{}) // 无 ICE Server：纯 host candidate
	if err != nil {
		fatal("PeerConnection: %v", err)
	}
	defer peer.Close()
	peer.OnICEConnectionStateChange(func(s webrtc.ICEConnectionState) { fmt.Printf("[ICE] %s\n", s) })
	peer.OnConnectionStateChange(func(s webrtc.PeerConnectionState) { fmt.Printf("[PC] %s\n", s) })

	track, err := webrtc.NewTrackLocalStaticSample(
		webrtc.RTPCodecCapability{MimeType: webrtc.MimeTypeH264, ClockRate: 90000}, "video", "myt-cam")
	if err != nil {
		fatal("TrackLocalStaticSample: %v", err)
	}
	if _, err = peer.AddTrack(track); err != nil {
		fatal("AddTrack: %v", err)
	}

	offer, err := peer.CreateOffer(nil)
	if err != nil {
		fatal("CreateOffer: %v", err)
	}
	if err = peer.SetLocalDescription(offer); err != nil {
		fatal("SetLocalDescription: %v", err)
	}
	printSdpSummary("offer", offer.SDP)

	answer, loc, err := whipPost(base+"/whip", offer.SDP)
	if err != nil {
		fatal("WHIP POST: %v", err)
	}
	fmt.Printf("[WHIP] Location: %s\n", loc)
	printSdpSummary("answer", answer)

	if err = peer.SetRemoteDescription(webrtc.SessionDescription{Type: webrtc.SDPTypeAnswer, SDP: answer}); err != nil {
		fatal("SetRemoteDescription: %v\nanswer SDP:\n%s", err, answer)
	}
	if err = waitConnected(peer, 20*time.Second); err != nil {
		fatal("%v\n[联调线索] offer:\n%s\nanswer:\n%s", err, offer.SDP, answer)
	}
	fmt.Println("[OK] connected，开始发流")

	defer func() { fmt.Printf("[WHIP] DELETE -> %d\n", whipDelete(loc)) }()

	sendLoop(time.Duration(*dur)*time.Second, time.Second/time.Duration(max(*fps, 1)), aus, track)
	select {
	case <-time.After(500 * time.Millisecond):
	}
	fmt.Println("[DONE]")
}

func sendLoop(dur, frameDur time.Duration, aus [][]byte, track *webrtc.TrackLocalStaticSample) {
	ctx, cancel := context.WithTimeout(context.Background(), dur)
	defer cancel()
	ticker := time.NewTicker(frameDur)
	defer ticker.Stop()

	frames, i := 0, 0
	start := time.Now()
	for {
		select {
		case <-ctx.Done():
			fmt.Printf("[TX] 结束: %d 帧 / %v\n", frames, time.Since(start))
			return
		case <-ticker.C:
			au := aus[i%len(aus)]
			i++
			err := track.WriteSample(media.Sample{Data: au, Duration: frameDur})
			if err != nil {
				fmt.Printf("[TX] WriteSample 错误(帧 %d): %v\n", frames, err)
				return
			}
			frames++
			if frames%25 == 0 {
				fmt.Printf("[TX] %d 帧 (循环 %d/%d AU), %v\n", frames, i, len(aus), time.Since(start).Round(time.Millisecond))
			}
		}
	}
}

func totalLen(aus [][]byte) int {
	n := 0
	for _, a := range aus {
		n += len(a)
	}
	return n
}
