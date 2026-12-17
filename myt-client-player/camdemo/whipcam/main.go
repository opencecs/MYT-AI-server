// whipcam — WHIP 摄像头推流独立工具（信令与媒体分离寻址 + 交互控制）
//
// 与 camdemo/whipclient 的差异：
//   - 信令（HTTP 9086）与媒体（UDP 10007）分离寻址：PC 经 SSH 隧道/端口转发访问
//     fkcam 的 9086 HTTP 控制口（-signal），而 ICE 媒体直发 docker 映射的 UDP 口
//     （-media，如 192.0.2.202:30006 → 容器 10007）。实现方式为 answer SDP munge：
//     SetRemoteDescription 前把 answer 里 a=candidate: / c= 行的地址端口统一替换成
//     -media 目标，pion 的 ICE 会直接往 media host:port 发 STUN —— 正是 WhipRelay
//     10007 期待的行为。直连 macvlan 场景用 -nomunge 关闭替换。
//   - 交互控制（推流中随时可用）：q 优雅退出、r 停止后立即重推（模拟重连）、
//     s 打印状态；Ctrl+C 同走优雅退出路径（DELETE session + peer.Close +
//     setSource 清源 + setSourceMode 归零复位）。
//   - 默认不限时持续推流（-dur 0），每秒打印一行帧计数/状态/码率估算。
//
// 前置：fkcam 需切到 WHIP ingest 模式 → 9086 HTTP 控制口
//
//	GET /setSource?url=whip://ingest （实测 {"ok":true}，自动切 mode 4 WHIP_INGEST）
//
// 用法：
//  1. 生成测试流：
//     ffmpeg -f lavfi -i testsrc=size=640x360:rate=25 -t 10 \
//     -c:v libx264 -profile:v baseline -pix_fmt yuv420p -f h264 test.h264
//  2. 推流（容器1，信令经 SSH 隧道/端口转发到本机 19086，媒体直发宿主映射 UDP 口）：
//     go run ./camdemo/whipcam -signal 127.0.0.1:19086 -media 192.0.2.202:30006 -file test.h264 -fps 25
//     容器2：媒体端口换成 192.0.2.202:30106；macvlan 直连（可直达 10.6.157.x:9086）时加 -nomunge。
//  3. 交互：推流中输入 q=优雅退出  r=重推(模拟重连)  s=状态；Ctrl+C 同走优雅退出。
//     -dur N 限单次推流 N 秒（默认 0=不限时持续推）。
package main

import (
	"bufio"
	"context"
	"flag"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"os/signal"
	"regexp"
	"strings"
	"sync/atomic"
	"syscall"
	"time"

	"github.com/pion/webrtc/v4"
	"github.com/pion/webrtc/v4/pkg/media"
)

const defaultSignal = "127.0.0.1:19086"

// fkTimeout 各类 fkcam 控制口请求统一超时
const fkTimeout = 5 * time.Second

// ---- fkcam HTTP 控制口（9086，与 WHIP 同端口）----

func fkcamGet(base, path string) (string, int) {
	client := &http.Client{Timeout: fkTimeout}
	resp, err := client.Get(base + path)
	if err != nil {
		return "GET error: " + err.Error(), 0
	}
	defer resp.Body.Close()
	b, _ := io.ReadAll(io.LimitReader(resp.Body, 4096))
	return strings.TrimSpace(string(b)), resp.StatusCode
}

// fkcamDel DELETE 请求（WHIP session 收尾用）
func fkcamDel(url string) (string, int) {
	client := &http.Client{Timeout: fkTimeout}
	req, err := http.NewRequest(http.MethodDelete, url, nil)
	if err != nil {
		return "DELETE error: " + err.Error(), 0
	}
	resp, err := client.Do(req)
	if err != nil {
		return "DELETE error: " + err.Error(), 0
	}
	defer resp.Body.Close()
	b, _ := io.ReadAll(io.LimitReader(resp.Body, 4096))
	return strings.TrimSpace(string(b)), resp.StatusCode
}

// whipPost POST application/sdp → 201 + answer SDP + Location
func whipPost(rawURL, sdp string) (answer, location string, err error) {
	client := &http.Client{Timeout: fkTimeout}
	resp, err := client.Post(rawURL, "application/sdp", strings.NewReader(sdp))
	if err != nil {
		return "", "", err
	}
	defer resp.Body.Close()
	body, _ := io.ReadAll(io.LimitReader(resp.Body, 64<<10))
	if resp.StatusCode != http.StatusCreated {
		return "", "", fmt.Errorf("HTTP %d body=%q", resp.StatusCode, clip(body))
	}
	loc := resp.Header.Get("Location")
	if loc != "" {
		if baseU, err1 := url.Parse(rawURL); err1 == nil {
			if locU, err2 := url.Parse(loc); err2 == nil {
				loc = baseU.ResolveReference(locU).String()
			}
		}
	}
	return string(body), loc, nil
}

// armWhipIngest 前置模式切换（失败不中止，原样打印供联调）
func armWhipIngest(base string) {
	st, code := fkcamGet(base, "/status")
	fmt.Printf("[setSource] before: /status(%d) %s\n", code, st)
	r, c2 := fkcamGet(base, "/setSource?url=whip://ingest")
	fmt.Printf("[setSource] -> (%d) %s\n", c2, r)
	m, c3 := fkcamGet(base, "/getSourceMode")
	fmt.Printf("[setSource] after: /getSourceMode(%d) %s\n", c3, m)
}

// ---- 复位语义（与 camera_push_whip.go WhipPusher.Stop 一致）----

// fkcamReset 收尾复位 fkcam：DELETE WHIP session + setSource 清源 + setSourceMode 归零。
// fkcam 恢复语义：setSource 切换是持久的，WHIP 停推必须清源归零，否则设备相机应用
// 停留在 WHIP_INGEST 模式无画面。复位方式 = setSource?url=（空 url 清源；注意 "0"
// 会被 fkcam 误识别为媒体文件路径，不能用）+ setSourceMode?value=0。
func fkcamReset(base, loc string) {
	if loc != "" {
		fmt.Printf("[复位] DELETE WHIP session -> HTTP %d\n", whipDelete(loc))
	}
	if body, code := fkcamGet(base, "/setSource?url="); code != 200 {
		fmt.Printf("[复位] setSource 清源失败 HTTP %d %s（下次推流前由复位逻辑自愈）\n", code, body)
	} else if _, code := fkcamGet(base, "/setSourceMode?value=0"); code != 200 {
		fmt.Printf("[复位] setSourceMode 归零失败 HTTP %d（下次推流前由复位逻辑自愈）\n", code)
	} else {
		fmt.Println("[复位] setSource 清源 + setSourceMode 归零 完成")
	}
}

// ---- H264 Annex-B 按访问单元(AU)切分（复刻 whipclient）----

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

// whipDelete DELETE Location（fkcam 语义 204）
func whipDelete(loc string) int {
	if loc == "" {
		return 0
	}
	_, code := fkcamDel(loc)
	return code
}

// ---- answer SDP munge：信令/媒体分离寻址的核心 ----

// candidate 行格式：a=candidate:<foundation> <component> <transport> <priority> <address> <port> typ <type>
// 第 5 字段 = address，第 6 字段 = port。munge 时仅保留并替换 UDP 候选为 media IP/port。
var reCandidate = regexp.MustCompile(`^(a=candidate:\S+ \d+ (?i:udp) \d+ )(\S+) (\d+)( typ .*)$`)

// mungeAnswer 把 answer SDP 里每个 m= section 首个 UDP candidate 行与 c= 行的地址
// 替换为 media 目标、端口替换为 media 端口，过滤冗余或 TCP/IPv6 候选。
func mungeAnswer(sdp, mediaHost, mediaPort string) string {
	ip := mediaHost
	// media 传域名时先解析成 IP（candidate 行 address 字段不允许域名）
	if net.ParseIP(ip) == nil {
		if addrs, err := net.LookupHost(ip); err == nil && len(addrs) > 0 {
			ip = addrs[0]
		}
	}

	var out []string
	keptCandInSection := false
	for _, line := range strings.Split(sdp, "\n") {
		line = strings.TrimRight(line, "\r")
		switch {
		case strings.HasPrefix(line, "m="):
			keptCandInSection = false
			f := strings.Fields(line)
			if len(f) >= 4 && f[1] != "0" && f[1] != "9" {
				f[1] = mediaPort
				line = strings.Join(f, " ")
			}
		case strings.HasPrefix(line, "a=candidate:"):
			if m := reCandidate.FindStringSubmatch(line); m != nil && !keptCandInSection {
				keptCandInSection = true
				out = append(out, m[1]+ip+" "+mediaPort+m[4])
			}
			continue
		case strings.HasPrefix(line, "c="):
			// c=IN IP4 <addr>：标准 3 字段（第 3 字段为 IP）
			if f := strings.Fields(line); len(f) >= 3 && f[1] == "IP4" {
				f[2] = ip
				out = append(out, strings.Join(f, " "))
				continue
			}
		}
		out = append(out, line)
	}
	return strings.Join(out, "\r\n")
}

// waitConnected 等 PC 进入 connected（复刻 whipclient）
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

// candidateLines 抽出 SDP 里的 candidate 行（打印 munge 前后对比用）
func candidateLines(sdp string) []string {
	var out []string
	for _, line := range strings.Split(sdp, "\n") {
		line = strings.TrimRight(line, "\r")
		if strings.HasPrefix(line, "a=candidate:") {
			out = append(out, line)
		}
	}
	return out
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

// ---- 会话：一次 WHIP 推流全生命周期 ----

type session struct {
	base   string
	loc    string
	peer   *webrtc.PeerConnection
	track  *webrtc.TrackLocalStaticSample
	frames atomic.Int64 // 已发送帧数（status 命令读取）
	done   chan struct{}
}

// ---- stdin 交互命令 ----

type command int

const (
	cmdNone command = iota
	cmdQuit
	cmdRestart
	cmdStatus
)

func parseCommand(line string) command {
	switch strings.ToLower(strings.TrimSpace(line)) {
	case "r", "restart":
		return cmdRestart
	case "s", "status":
		return cmdStatus
	case "":
		return cmdNone
	default: // q/quit/其他一律按退出
		return cmdQuit
	}
}

// stdinReader 把 stdin 逐行送入命令通道；EOF（Ctrl+Z / 管道关闭）按退出处理
func stdinReader(ch chan<- command) {
	sc := bufio.NewScanner(os.Stdin)
	for sc.Scan() {
		ch <- parseCommand(sc.Text())
	}
	ch <- cmdQuit
}

// ---- 主流程 ----

func main() {
	signal_ := flag.String("signal", defaultSignal, "WHIP 信令目标 host:port（9086，可为本机隧道端口）")
	media_ := flag.String("media", "", "UDP 媒体目标 host:port（docker 映射 10007 的端口，如 192.0.2.202:30006）；空=不做 munge")
	file := flag.String("file", "test.h264", "H264 Annex-B 测试源")
	fps := flag.Int("fps", 25, "发送帧率")
	dur := flag.Int("dur", 0, "单次推流秒数（0=不限时持续推）")
	nomunge := flag.Bool("nomunge", false, "关闭 answer munge（直连 macvlan 场景）")
	flag.Parse()

	base := "http://" + *signal_
	var mungeHost, mungePort string
	if *media_ != "" && !*nomunge {
		h, p, err := net.SplitHostPort(*media_)
		if err != nil {
			fatal("-media 须为 host:port 格式：%v", err)
		}
		mungeHost, mungePort = h, p
	}

	aus, err := readAnnexB(*file)
	if err != nil || len(aus) == 0 {
		fatal("读取 H264 源 %q: %v（AU=%d）", *file, err, len(aus))
	}
	fmt.Printf("[SRC] %s: %d AU / %d bytes\n", *file, len(aus), totalLen(aus))
	frameDur := time.Second / time.Duration(max(*fps, 1))
	durD := time.Duration(*dur) * time.Second

	// Ctrl+C 同走优雅退出路径
	rootCtx, rootCancel := context.WithCancel(context.Background())
	sigs := make(chan os.Signal, 1)
	signal.Notify(sigs, os.Interrupt, syscall.SIGTERM)
	defer signal.Stop(sigs)
	go func() {
		select {
		case <-sigs:
			fmt.Println("\n[INT] 收到 Ctrl+C，优雅退出…")
			rootCancel()
		case <-rootCtx.Done():
		}
	}()

	cmdCh := make(chan command, 8)
	go stdinReader(cmdCh)

	fmt.Println("[提示] 推流中可输入：q=退出  r=重推(模拟重连)  s=状态")
	for {
		s, reason, err := runSession(rootCtx, cmdCh, base, mungeHost, mungePort, durD, frameDur, aus)
		if err != nil {
			fmt.Printf("[ERR] 会话异常: %v\n", err)
		}
		switch reason {
		case sessionQuit: // q 或 Ctrl+C
			fmt.Println("[BYE]")
			return
		case sessionRestart: // r：立即重推
			fmt.Println("[RESTART] 重新推流…")
			continue
		}
		// sessionDone：dur 到点/发送错误结束，等用户命令决定下一步
		switch waitCommand(cmdCh, rootCtx.Done()) {
		case cmdQuit:
			fmt.Println("[BYE]")
			return
		case cmdStatus:
			fmt.Printf("[STATUS] 会话已结束（共 %d 帧）\n", s.frames.Load())
		}
		fmt.Println("[RESTART] 重新推流…")
	}
}

// waitCommand 阻塞等下一条命令或根上下文取消（会话已结束后用）
func waitCommand(cmdCh <-chan command, done <-chan struct{}) command {
	select {
	case c := <-cmdCh:
		return c
	case <-done:
		return cmdQuit
	}
}

// ---- 会话状态 ----

type sessionEnd int

const (
	sessionDone sessionEnd = iota
	sessionQuit
	sessionRestart
)

// runSession 跑一次完整推流：arm → offer/answer → munge → ICE → sendLoop → 复位。
// 推流中随时响应 stdin 命令（q/r/s）与根上下文取消（Ctrl+C）。
func runSession(rootCtx context.Context, cmdCh <-chan command, base, mungeHost, mungePort string,
	dur, frameDur time.Duration, aus [][]byte) (*session, sessionEnd, error) {

	armWhipIngest(base)

	s := &session{base: base, done: make(chan struct{})}
	ctx, cancel := context.WithCancel(rootCtx)
	defer cancel()

	peer, err := webrtc.NewPeerConnection(webrtc.Configuration{}) // 无 ICE Server：纯 host candidate
	if err != nil {
		return s, sessionDone, fmt.Errorf("PeerConnection: %w", err)
	}
	s.peer = peer
	peer.OnICEConnectionStateChange(func(st webrtc.ICEConnectionState) { fmt.Printf("[ICE] %s\n", st) })
	peer.OnConnectionStateChange(func(st webrtc.PeerConnectionState) {
		fmt.Printf("[PC] %s\n", st)
		if st == webrtc.PeerConnectionStateFailed || st == webrtc.PeerConnectionStateClosed {
			cancel()
		}
	})

	stop := func() { // 统一收尾：复位 fkcam + 关 PC
		fkcamReset(base, s.loc)
		peer.Close()
	}

	track, err := webrtc.NewTrackLocalStaticSample(
		webrtc.RTPCodecCapability{MimeType: webrtc.MimeTypeH264, ClockRate: 90000}, "video", "myt-cam")
	if err != nil {
		stop()
		return s, sessionDone, fmt.Errorf("TrackLocalStaticSample: %w", err)
	}
	s.track = track
	if _, err = peer.AddTrack(track); err != nil {
		stop()
		return s, sessionDone, fmt.Errorf("AddTrack: %w", err)
	}

	offer, err := peer.CreateOffer(nil)
	if err != nil {
		stop()
		return s, sessionDone, fmt.Errorf("CreateOffer: %w", err)
	}
	if err = peer.SetLocalDescription(offer); err != nil {
		stop()
		return s, sessionDone, fmt.Errorf("SetLocalDescription: %w", err)
	}
	printSdpSummary("offer", offer.SDP)

	answer, loc, err := whipPost(base+"/whip", offer.SDP)
	if err != nil {
		stop()
		return s, sessionDone, fmt.Errorf("WHIP POST: %w", err)
	}
	s.loc = loc
	fmt.Printf("[WHIP] Location: %s\n", loc)
	printSdpSummary("answer-raw", answer)

	if mungeHost != "" { // 信令/媒体分离：answer 候选统一替换成 media 目标
		answer = mungeAnswer(answer, mungeHost, mungePort)
		fmt.Println("[MUNGE] candidate 行替换后：")
		for _, c := range candidateLines(answer) {
			fmt.Println("  " + c)
		}
	}

	if err = peer.SetRemoteDescription(webrtc.SessionDescription{Type: webrtc.SDPTypeAnswer, SDP: answer}); err != nil {
		stop()
		return s, sessionDone, fmt.Errorf("SetRemoteDescription: %w\nanswer SDP:\n%s", err, answer)
	}
	if err = waitConnected(peer, 20*time.Second); err != nil {
		stop()
		return s, sessionDone, fmt.Errorf("%w\n[联调线索] answer(munged):\n%s", err, answer)
	}
	fmt.Println("[OK] connected，开始发流")

	go sendLoop(ctx, dur, frameDur, aus, s)

	// 主控循环：推流中随时响应命令
	for {
		select {
		case <-s.done: // dur 到点 / 发送错误
			fmt.Println("[SESSION] 发送结束")
			stop()
			return s, sessionDone, nil
		case <-rootCtx.Done(): // Ctrl+C
			cancel()
			<-s.done
			stop()
			return s, sessionQuit, nil
		case c := <-cmdCh:
			switch c {
			case cmdStatus:
				fmt.Printf("[STATUS] %d 帧 | ICE=%s PC=%s\n",
					s.frames.Load(), peer.ICEConnectionState(), peer.ConnectionState())
			case cmdQuit:
				cancel()
				<-s.done
				stop()
				return s, sessionQuit, nil
			case cmdRestart:
				cancel()
				<-s.done
				stop()
				return s, sessionRestart, nil
			}
		}
	}
}

// sendLoop 按帧率循环发 AU（复刻 whipclient，加 ctx 取消与每秒统计）
func sendLoop(ctx context.Context, dur, frameDur time.Duration, aus [][]byte, s *session) {
	defer close(s.done)

	if dur > 0 {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, dur)
		defer cancel()
	}
	ticker := time.NewTicker(frameDur)
	defer ticker.Stop()

	var i int
	start := time.Now()
	statAt := time.Now()
	statFrames := int64(0)
	for {
		select {
		case <-ctx.Done():
			fmt.Printf("[TX] 结束: %d 帧 / %v\n", s.frames.Load(), time.Since(start).Round(time.Millisecond))
			return
		case <-ticker.C:
			au := aus[i%len(aus)]
			i++
			if err := s.track.WriteSample(media.Sample{Data: au, Duration: frameDur}); err != nil {
				fmt.Printf("[TX] WriteSample 错误(帧 %d): %v\n", s.frames.Load(), err)
				return
			}
			n := s.frames.Add(1)

			// 每秒一行：帧计数 / ICE / PC / 码率估算
			if now := time.Now(); now.Sub(statAt) >= time.Second {
				elapsed := now.Sub(statAt).Seconds()
				bytes := 0
				for k := statFrames; k < n; k++ {
					bytes += len(aus[int(k)%len(aus)])
				}
				fmt.Printf("[STAT] %d 帧 | ICE=%s PC=%s | %s\n",
					n, s.peer.ICEConnectionState(), s.peer.ConnectionState(), humanBps(float64(bytes)*8/elapsed))
				statAt = now
				statFrames = n
			}
		}
	}
}

// humanBps 码率人话化输出
func humanBps(bps float64) string {
	switch {
	case bps >= 1e6:
		return fmt.Sprintf("%.2f Mbps", bps/1e6)
	case bps >= 1e3:
		return fmt.Sprintf("%.1f kbps", bps/1e3)
	default:
		return fmt.Sprintf("%.0f bps", bps)
	}
}

func totalLen(aus [][]byte) int {
	n := 0
	for _, a := range aus {
		n += len(a)
	}
	return n
}
