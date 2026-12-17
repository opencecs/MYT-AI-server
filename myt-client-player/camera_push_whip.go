//go:build windows

package main

// camera_push_whip.go — WHIP 传输层（Windows 默认内置）。
//
// WhipPusher 把 auSplitter 拆出的 H264 Annex-B AU（SPS/PPS/帧）经
// pion/webrtc TrackLocalStaticSample 推到 fkcam 虚拟摄像头的 WHIP ingest
// 端点（http://<容器可达地址>:9086/whip），替代/回退 TLV over TCP 直连。
//
// 前置：fkcam 切 WHIP ingest 模式 → 9086 HTTP 控制口
//
//	GET /setSource?url=whip://ingest （实测 {"ok":true}，自动切 mode 4 WHIP_INGEST，
//	模式切换是持久的）
//
// 时序（camdemo/whipclient 真机验证流程的直接复刻）：
//
//	setSource(whip://ingest) → POST /whip(offer) → 201 + answer SDP + Location →
//	ICE connected → AU→WriteSample（TrackLocalStaticSample 内部自带 H264 payloader，
//	直接喂 Annex-B AU）→ Stop 时 DELETE Location（fkcam 语义 204）+ setSource 切回。
//
// 音频路：PC 麦克风 → ffmpeg dshow(44.1k mono s16le) → 8k 重采样 + μ-law →
// WriteAudio（camera_push_whip_audio.go），经 PCMU 轨推给 fkcam 虚拟麦克风。

import (
	"context"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"time"

	"github.com/pion/webrtc/v4"
	"github.com/pion/webrtc/v4/pkg/media"
)

// whipEnabled WHIP 传输层已编译进当前构建。
func whipEnabled() bool { return true }

const (
	whipArmTimeout    = 5 * time.Second  // setSource 前置 HTTP 超时
	whipSignalTimeout = 10 * time.Second // POST /whip 信令超时
	whipConnTimeout   = 15 * time.Second // ICE connected 等待上限
)

// WhipPusher 一路 WHIP 推流会话。非并发安全（约定单 goroutine：videoLoopEncoder）。
// 生命周期：NewWhipPusher → Start（前置 + 信令 + 等 ICE）→ WriteAU 循环 → Stop。
type WhipPusher struct {
	base       string // "http://host:port"（9086 信令）
	mediaHost  string // 媒体目标（bridge 场景=宿主映射口 host；空=不 munge，macvlan 直连口径）
	mediaPort  int    // 媒体目标 UDP 端口（容器 10007 的映射口；0=不 munge）
	peer       atomic.Pointer[webrtc.PeerConnection]
	track      *webrtc.TrackLocalStaticSample
	audioTrack *webrtc.TrackLocalStaticSample
	sessionURL string // WHIP Location（DELETE 用）

	frames      atomic.Uint64 // WriteSample 成功计数（日志/验收用）
	audioActive atomic.Bool   // 音频路活着（Start 成功置 true；Stop/音频循环退出清零）
	armed       bool          // setSource(whip://ingest) 已成功（Stop 时才需要恢复源）
	lastVideoAt time.Time     // 上一帧视频发送时间（用于计算真实帧间隔，避免写死 33ms 导致时钟漂移）

	connDead   chan struct{} // PeerConnection failed/closed/断连超时时关闭，终止 WriteAU 空推
	deadOnce   sync.Once
	deadReason atomic.Value // string
}

func (w *WhipPusher) markDead(reason string) {
	if w == nil || w.connDead == nil {
		return
	}
	w.deadOnce.Do(func() {
		w.deadReason.Store(reason)
		close(w.connDead)
	})
}

// Dead 返回在 WHIP PeerConnection 失败/关闭/持续断连时关闭的通道。
func (w *WhipPusher) Dead() <-chan struct{} {
	if w == nil {
		return nil
	}
	return w.connDead
}

func (w *WhipPusher) deadError() string {
	if v := w.deadReason.Load(); v != nil {
		if s, ok := v.(string); ok && s != "" {
			return s
		}
	}
	return "connection closed"
}

// NewWhipPusher 构造（仅保存端点，网络动作在 Start）。
// 信令与媒体同址（旧口径，macvlan 直连场景：answer 候选即容器可达地址，不 munge）。
func NewWhipPusher(host string, port int) *WhipPusher {
	return NewWhipPusherWithMedia(host, port, "", 0)
}

// NewWhipPusherWithMedia 构造（信令/媒体分离寻址，bridge 容器场景）。
// mediaHost/mediaPort 非空时，Start 对 answer 做候选 munge：把 fkcam 返回的
// 容器内网候选地址替换为宿主可达的 host:port（如 192.0.2.202:30006），pion 的
// ICE 直接往该地址发 STUN——正是 WhipRelay 10007 期待的入包行为。空=不 munge。
func NewWhipPusherWithMedia(host string, signalPort int, mediaHost string, mediaPort int) *WhipPusher {
	return &WhipPusher{
		base:      fmt.Sprintf("http://%s:%d", host, signalPort),
		mediaHost: mediaHost,
		mediaPort: mediaPort,
		connDead:  make(chan struct{}),
	}
}

// stopContext 把可选 stop 通道封装成可取消 Context；stop==nil 时返回 Background。
func stopContext(stop <-chan struct{}) (context.Context, context.CancelFunc) {
	ctx, cancel := context.WithCancel(context.Background())
	if stop != nil {
		go func() {
			select {
			case <-stop:
				cancel()
			case <-ctx.Done():
			}
		}()
	}
	return ctx, cancel
}

// fkcamGetCtx 9086 HTTP 控制口 GET（支持 ctx 取消 + timeout），返回 body 与状态码。
func fkcamGetCtx(ctx context.Context, base, path string, timeout time.Duration) (string, int) {
	if ctx == nil {
		ctx = context.Background()
	}
	reqCtx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	req, err := http.NewRequestWithContext(reqCtx, http.MethodGet, base+path, nil)
	if err != nil {
		return "GET error: " + err.Error(), 0
	}
	resp, err := (&http.Client{}).Do(req)
	if err != nil {
		return "GET error: " + err.Error(), 0
	}
	defer resp.Body.Close()
	b, _ := io.ReadAll(io.LimitReader(resp.Body, 4096))
	return strings.TrimSpace(string(b)), resp.StatusCode
}

// fkcamGet 9086 HTTP 控制口 GET，返回 body 与状态码（连接错误 body 带 error）。
func fkcamGet(base, path string, timeout time.Duration) (string, int) {
	return fkcamGetCtx(context.Background(), base, path, timeout)
}

// fkcamSetSourceCtx 切换 fkcam 源（url 如 whip://ingest，感知 ctx 取消）。
func fkcamSetSourceCtx(ctx context.Context, base, rawURL string, timeout time.Duration) (string, int) {
	return fkcamGetCtx(ctx, base, "/setSource?url="+rawURL, timeout)
}

// whipPostCtx POST application/sdp → 201 + answer SDP + Location（按 RFC 3986 ResolveReference 绝对化，感知 ctx 取消）。
func whipPostCtx(ctx context.Context, rawURL, sdp string) (answer, location string, err error) {
	if ctx == nil {
		ctx = context.Background()
	}
	reqCtx, cancel := context.WithTimeout(ctx, whipSignalTimeout)
	defer cancel()
	req, err := http.NewRequestWithContext(reqCtx, http.MethodPost, rawURL, strings.NewReader(sdp))
	if err != nil {
		return "", "", err
	}
	req.Header.Set("Content-Type", "application/sdp")
	resp, err := (&http.Client{}).Do(req)
	if err != nil {
		return "", "", err
	}
	defer resp.Body.Close()
	body, _ := io.ReadAll(io.LimitReader(resp.Body, 64<<10))
	if resp.StatusCode != http.StatusCreated {
		return "", "", fmt.Errorf("HTTP %d body=%q", resp.StatusCode, clipForLog(body))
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

// whipDelete DELETE Location（fkcam 语义 204）。
func whipDelete(loc string) int {
	if loc == "" {
		return 0
	}
	req, err := http.NewRequest(http.MethodDelete, loc, nil)
	if err != nil {
		return -1
	}
	client := &http.Client{Timeout: whipSignalTimeout}
	resp, err := client.Do(req)
	if err != nil {
		return -2
	}
	defer resp.Body.Close()
	io.Copy(io.Discard, io.LimitReader(resp.Body, 4096))
	return resp.StatusCode
}

// ─── answer SDP munge：信令/媒体分离寻址（bridge 容器场景） ──────────────────

// candidate 行格式：a=candidate:<foundation> <component> <transport> <priority> <address> <port> typ <type>
// 第 5 字段=address、第 6 字段=port；仅匹配 UDP 候选并统一替换为媒体目标 IP/port。
var reCandidate = regexp.MustCompile(`^(a=candidate:\S+ \d+ (?i:udp) \d+ )(\S+) (\d+)( typ .*)$`)

// mungeAnswer 把 answer SDP 里每个 m= section 首个 UDP candidate 行（第 5/6 字段）
// 与 c= 行（c=IN IP4 <addr>，共 3 字段）替换为媒体目标，并丢弃同 section 冗余或 TCP/IPv6 候选。
// 媒体目标是域名时先解析为 IPv4（candidate/c=IN IP4 不允许域名或 IPv6）。
func mungeAnswer(sdp, mediaHost, mediaPort string) string {
	ip := mediaHost
	if net.ParseIP(ip) == nil {
		if ips, err := net.LookupIP(ip); err == nil {
			for _, cand := range ips {
				if v4 := cand.To4(); v4 != nil {
					ip = v4.String()
					break
				}
			}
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
			// c=IN IP4 <addr>：标准 3 字段（原 len(f)==4 永远不命中）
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

// clipForLog 错误响应压一行（联调关键数据原样保留）。
func clipForLog(b []byte) string {
	s := strings.TrimSpace(string(b))
	if len(s) > 800 {
		s = s[:800] + "..."
	}
	return strings.ReplaceAll(s, "\n", " | ")
}

// waitConnected 等 PC 进入 connected（failed/closed/ctx 取消即退出）。
func waitConnected(ctx context.Context, peer *webrtc.PeerConnection, timeout time.Duration) error {
	if ctx == nil {
		ctx = context.Background()
	}
	timer := time.NewTimer(timeout)
	defer timer.Stop()
	ticker := time.NewTicker(100 * time.Millisecond)
	defer ticker.Stop()
	for {
		s := peer.ConnectionState()
		if s == webrtc.PeerConnectionStateConnected {
			return nil
		}
		if s == webrtc.PeerConnectionStateFailed || s == webrtc.PeerConnectionStateClosed {
			return fmt.Errorf("PC state %s (ICE=%s)", s, peer.ICEConnectionState())
		}
		select {
		case <-ctx.Done():
			return fmt.Errorf("取消等待 connected (%v, PC=%s ICE=%s)", ctx.Err(), s, peer.ICEConnectionState())
		case <-timer.C:
			return fmt.Errorf("等待 connected 超时 %v（PC=%s ICE=%s）", timeout, s, peer.ICEConnectionState())
		case <-ticker.C:
		}
	}
}

// Start 前置 setSource(whip://ingest) → WHIP 信令 → 等 ICE connected。
// 感知 stop 取消信号：停止推流或关窗时立即退出，不阻塞等待 15~30s。
// 任何一步失败返回 error（调用方据此回退 TLV）；setSource 已发的场景由 Stop 兜底恢复。
// offer 同时含 video（默认编码表）+ audio（仅 PCMU——fkcam 是 answerer，offer 带
// opus 它会优先选造成错配，见 whip_video_codecs.go）。
func (w *WhipPusher) Start(stop <-chan struct{}) error {
	ctx, cancel := stopContext(stop)
	defer cancel()
	if err := ctx.Err(); err != nil {
		return fmt.Errorf("whip start cancelled: %w", err)
	}
	if _, code := fkcamSetSourceCtx(ctx, w.base, "whip://ingest", whipArmTimeout); code != 200 {
		if err := ctx.Err(); err != nil {
			return fmt.Errorf("setSource whip://ingest cancelled: %w", err)
		}
		return fmt.Errorf("setSource whip://ingest: HTTP %d（9086 不可达或 fkcam 版本过旧）", code)
	}
	w.armed = true

	// 自定义 MediaEngine（视频默认表 + 音频仅 PCMU）；interceptor 保持默认注册，
	// 与 NewAPI 默认路径一致。
	me, err := buildWhipMediaEngine()
	if err != nil {
		return fmt.Errorf("MediaEngine: %w", err)
	}
	peer, err := webrtc.NewAPI(webrtc.WithMediaEngine(me)).NewPeerConnection(webrtc.Configuration{}) // 无 ICE Server：纯 host candidate
	if err != nil {
		return fmt.Errorf("PeerConnection: %w", err)
	}
	peer.OnICEConnectionStateChange(func(s webrtc.ICEConnectionState) {
		logf("[whip] ICE %s", s)
	})
	peer.OnConnectionStateChange(func(s webrtc.PeerConnectionState) {
		logf("[whip] PC %s", s)
		switch s {
		case webrtc.PeerConnectionStateFailed, webrtc.PeerConnectionStateClosed:
			w.markDead("PC " + s.String())
		case webrtc.PeerConnectionStateDisconnected:
			go func(p *webrtc.PeerConnection) {
				t := time.NewTimer(5 * time.Second)
				defer t.Stop()
				select {
				case <-w.connDead:
					return
				case <-t.C:
				}
				if w.peer.Load() != p {
					return
				}
				cur := p.ConnectionState()
				if cur == webrtc.PeerConnectionStateDisconnected ||
					cur == webrtc.PeerConnectionStateFailed ||
					cur == webrtc.PeerConnectionStateClosed {
					w.markDead("PC disconnected >5s")
				}
			}(peer)
		}
	})
	w.peer.Store(peer)

	track, err := webrtc.NewTrackLocalStaticSample(
		webrtc.RTPCodecCapability{MimeType: webrtc.MimeTypeH264, ClockRate: 90000}, "video", "myt-cam")
	if err != nil {
		peer.Close()
		return fmt.Errorf("TrackLocalStaticSample: %w", err)
	}
	if _, err = peer.AddTrack(track); err != nil {
		peer.Close()
		return fmt.Errorf("AddTrack: %w", err)
	}
	w.track = track

	atrack, err := webrtc.NewTrackLocalStaticSample(
		webrtc.RTPCodecCapability{MimeType: webrtc.MimeTypePCMU, ClockRate: 8000}, "audio", "myt-cam")
	if err != nil {
		peer.Close()
		return fmt.Errorf("audio TrackLocalStaticSample: %w", err)
	}
	if _, err = peer.AddTrack(atrack); err != nil {
		peer.Close()
		return fmt.Errorf("AddTrack(audio): %w", err)
	}
	w.audioTrack = atrack

	offer, err := peer.CreateOffer(nil)
	if err != nil {
		peer.Close()
		return fmt.Errorf("CreateOffer: %w", err)
	}
	if err = peer.SetLocalDescription(offer); err != nil {
		peer.Close()
		return fmt.Errorf("SetLocalDescription: %w", err)
	}

	answer, loc, err := whipPostCtx(ctx, w.base+"/whip", offer.SDP)
	if err != nil {
		peer.Close()
		return fmt.Errorf("WHIP POST: %w", err)
	}
	w.sessionURL = loc
	logf("[whip] 201 Location=%s answer_len=%d", loc, len(answer))

	// bridge 容器场景：answer 候选是容器内网地址（PC 无路由，ICE 必超时），
	// SetRemoteDescription 前 munge 成宿主可达的媒体目标（见 NewWhipPusherWithMedia）。
	if w.mediaPort > 0 && w.mediaHost != "" {
		answer = mungeAnswer(answer, w.mediaHost, fmt.Sprintf("%d", w.mediaPort))
		logf("[whip] answer munged to media %s:%d", w.mediaHost, w.mediaPort)
	}

	if err = peer.SetRemoteDescription(webrtc.SessionDescription{Type: webrtc.SDPTypeAnswer, SDP: answer}); err != nil {
		w.Stop()
		return fmt.Errorf("SetRemoteDescription: %w", err)
	}
	if err = waitConnected(ctx, peer, whipConnTimeout); err != nil {
		w.Stop()
		return fmt.Errorf("ICE: %w", err)
	}
	w.audioActive.Store(true) // 音频路就绪（offer 已含 PCMU m-line），允许 WriteAudio
	logf("[whip] connected，开始发流")
	return nil
}

const (
	whipDefaultFrameDur = 33 * time.Millisecond
	whipMinFrameDur     = 5 * time.Millisecond
	whipMaxFrameDur     = 100 * time.Millisecond
)

// whipFrameDuration 根据相邻视频帧的真实到达间隔计算 RTP Sample.Duration，
// 消除 25~29fps 摄像头 / 15fps 伪源与固定 33ms 之间的时钟漂移，防止撑大 libwebrtc 抖动缓冲。
func whipFrameDuration(now, last time.Time) time.Duration {
	if last.IsZero() {
		return whipDefaultFrameDur
	}
	d := now.Sub(last)
	if d < whipMinFrameDur {
		return whipMinFrameDur
	}
	if d > whipMaxFrameDur {
		return whipMaxFrameDur
	}
	return d
}

// WriteAU 写一个 H264 Annex-B 帧 AU（可带前缀 SPS/PPS，同帧共享同一 RTP 时间戳）。
func (w *WhipPusher) WriteAU(au []byte) error {
	if w.connDead != nil {
		select {
		case <-w.connDead:
			return fmt.Errorf("whip peer dead: %s", w.deadError())
		default:
		}
	}
	now := time.Now()
	dur := whipFrameDuration(now, w.lastVideoAt)
	w.lastVideoAt = now
	err := w.track.WriteSample(media.Sample{Data: au, Duration: dur})
	if err != nil {
		return err
	}
	n := w.frames.Add(1)
	if n%150 == 1 { // ~5s 一条进度（15fps 伪源下 ~10s），防刷屏
		logf("[whip] tx %d AU", n)
	}
	return nil
}

// WriteAudio 写一段 8kHz μ-law 音频（音频采集 goroutine 调用，与视频 AU 互不阻塞）。
// 会话未就绪/已停（audioActive=false）时静默丢弃——与音频循环退出的竞态窗口安全，
// 且 peer.Close 后 WriteSample 的 RTP 写入会报连接已关，不应让它终止视频路。
func (w *WhipPusher) WriteAudio(mulaw []byte, dur time.Duration) error {
	if !w.audioActive.Load() {
		return nil
	}
	if err := w.audioTrack.WriteSample(media.Sample{Data: mulaw, Duration: dur}); err != nil {
		if w.peer.Load() == nil { // Stop 已清场：静默丢弃
			return nil
		}
		return err
	}
	return nil
}

// Stop 收尾：DELETE WHIP session + 关 PC + setSource 切回 TLV 对应源。
// 幂等（重复调用安全）。sessionURL 为空（信令未完成）时只关 PC 不发 DELETE。
//
// fkcam 恢复语义：setSource 切换是持久的，WHIP 停推必须清源归零，否则设备
// 相机应用停留在 WHIP_INGEST 模式无画面。复位方式 = setSource?url=（空 url 清源；
// 注意 "0" 会被 fkcam 误识别为媒体文件路径，不能用）+ setSourceMode?value=0，
// 与 TLV 路推流前自愈复位（camera_push_source_reset.go）语义统一。
func (w *WhipPusher) Stop() {
	w.markDead("stopped")
	w.audioActive.Store(false) // 音频 WriteAudio 转静默丢弃（音频循环由 h.stop 收）
	if w.sessionURL != "" {
		code := whipDelete(w.sessionURL)
		logf("[whip] DELETE -> %d (frames=%d)", code, w.frames.Load())
		w.sessionURL = ""
	}
	if p := w.peer.Swap(nil); p != nil {
		p.Close()
	}
	// 恢复 fkcam 源：仅 Start 走到过 setSource（armed）才有恢复语义——
	// Start 早期失败（setSource 本身不通）时无源可恢复，避免对不可达目标空转。
	if w.armed {
		// 空 url 清源（"0" 是文件路径语义，不能用）+ 模式归零，见上方注释。
		if _, code := fkcamGet(w.base, "/setSource?url=", whipArmTimeout); code != 200 {
			logf("[whip] setSource 清源失败 HTTP %d（fkcam 可能停留在 WHIP 模式，下次 TLV 推流前由复位逻辑自愈）", code)
		} else if _, code := fkcamGet(w.base, "/setSourceMode?value=0", whipArmTimeout); code != 200 {
			logf("[whip] setSourceMode 归零失败 HTTP %d（下次 TLV 推流前由复位逻辑自愈）", code)
		}
		w.armed = false
	}
}

// videoLoopEncoder 自研 ffmpeg 推流路：传输层按 target.transport 分流——
// "whip" 且 WHIP 已启用（-cam-whip-signal/-cam-whip-media 或旧 -cam-whip-port）
// 走 WHIP，否则 TLV TCP 直连。首次 WHIP 建连失败（信令不可达/UDP 媒体路由不通）
// 自动回退 TLV（回退语义必须保留）；首次成功后运行期意外断连按 1s→2s→4s 重连 WHIP。
// 编码源（ffmpeg dshow/rawvideo 管线）与传输层无关，两路共用。
func (cp *CameraPusher) videoLoopEncoder(h *runHandle, target camTarget, intentional *bool) {
	if target.transport == camTransportWhip {
		if sigHost, sigPort, mediaHost, mediaPort, ok := cp.whipAddrs(); ok {
			w := NewWhipPusherWithMedia(sigHost, sigPort, mediaHost, mediaPort)
			if err := w.Start(h.stop); err != nil {
				w.Stop() // 幂等清场
				select {
				case <-h.stop:
					*intentional = true
					return
				default:
				}
				if cp.tcpPort <= 0 {
					logf("[enc] WHIP start failed and tcpPort<=0, skipping TLV fallback: %v", err)
					pushStats.VideoErrors.Add(1)
					pushStats.SetError("whip start: " + err.Error())
					return
				}
				logf("[enc] WHIP start failed, falling back to TLV: %v", err)
			} else {
				cp.videoLoopEncoderWHIP(h, target, intentional, sigHost, sigPort, mediaHost, mediaPort, w)
				return
			}
		}
	}
	if cp.tcpPort <= 0 {
		logf("[enc] tcpPort<=0, skipping TLV video loop")
		return
	}
	cp.videoLoopEncoderTLV(h, target, intentional)
}

// videoLoopEncoderWHIP WHIP 传输路：首次握手已成功后的推流与退避重连循环
// （1s→2s→4s，短会话连续失败上限 3 次；单轮稳定 >=5s 清零）。
func (cp *CameraPusher) videoLoopEncoderWHIP(parentH *runHandle, target camTarget, intentional *bool,
	sigHost string, sigPort int, mediaHost string, mediaPort int, firstWhip *WhipPusher) {
	defer pushStats.EndSession()

	const maxConsecFails = 3
	backoff := time.Second
	consecFails := 0
	w := firstWhip

	for {
		select {
		case <-parentH.stop:
			if w != nil {
				w.Stop()
			}
			*intentional = true
			return
		default:
		}

		if w == nil {
			w = NewWhipPusherWithMedia(sigHost, sigPort, mediaHost, mediaPort)
			if err := w.Start(parentH.stop); err != nil {
				w.Stop()
				w = nil
				select {
				case <-parentH.stop:
					*intentional = true
					return
				default:
				}
				pushStats.VideoErrors.Add(1)
				pushStats.SetError("whip reconnect: " + err.Error())
				consecFails++
				if consecFails >= maxConsecFails {
					logf("[enc] WHIP reconnect failed %d times, stopping video loop", consecFails)
					return
				}
				pushStats.Reconnects.Add(1)
				logf("[enc] WHIP reconnecting in %v (attempt %d/%d)", backoff, consecFails+1, maxConsecFails)
				t := time.NewTimer(backoff)
				select {
				case <-parentH.stop:
					t.Stop()
					*intentional = true
					return
				case <-t.C:
				}
				if backoff < 4*time.Second {
					backoff *= 2
				}
				continue
			}
		}

		logf("[enc] transport=WHIP signal=%s:%d media=%s:%d (src=%s cam=%s mic=%s)",
			sigHost, sigPort, mediaHost, mediaPort, srcLabel(target.src), target.cam, target.mic)
		startAt := time.Now()
		cp.videoLoopEncoderWHIPOnce(parentH, target, w)
		w = nil

		select {
		case <-parentH.stop:
			*intentional = true
			return
		default:
		}

		if time.Since(startAt) >= 5*time.Second {
			consecFails = 0
			backoff = time.Second
		} else {
			consecFails++
			if consecFails >= maxConsecFails {
				logf("[enc] WHIP session failed %d times, stopping video loop", consecFails)
				return
			}
		}
		pushStats.Reconnects.Add(1)
		logf("[enc] WHIP restarting in %v (attempt %d/%d)", backoff, consecFails+1, maxConsecFails)
		t := time.NewTimer(backoff)
		select {
		case <-parentH.stop:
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

// videoLoopEncoderWHIPOnce 单次 WHIP 推流会话：使用独立 subH 隔离本轮视频/音频 ffmpeg，
// 当 parentH.stop 关闭或 whip.Dead() 触发时立即收尾并等待音频协程退出。
func (cp *CameraPusher) videoLoopEncoderWHIPOnce(parentH *runHandle, target camTarget, whip *WhipPusher) {
	subH := newRunHandle()
	defer whip.Stop()
	defer subH.requestStop()

	pushStats.BeginSession(srcLabel(target.src), "whip")

	// 联动停止：父 handle 请求退出或对端 PeerConnection 死亡时，立刻停 subH 打断 ffmpeg
	go func() {
		select {
		case <-parentH.stop:
			subH.requestStop()
		case <-whip.Dead():
			logf("[enc] WHIP peer dead (%s), aborting capture", whip.deadError())
			subH.requestStop()
		case <-subH.stop:
		}
	}()

	// auSplitter 回调签名是 func([]byte)，WriteAU 返回 error——用闭包适配，
	// 发送失败立即结束推流路并停 subH（打断 ffmpeg stdout 读阻塞）。
	// 重要：SPS/PPS 不能单独调 WriteAU（pion H264Payloader 收到纯 SPS/PPS 会暂存不发包，
	// 但 packetizer 仍会把 RTP 时间戳推进一帧，每秒制造一次 33ms 时间戳跳变撑大 Jitter Buffer）。
	// 因此在 emitSps 剥完 VUI 后暂存，拼到紧随其后的 IDR 帧 AU 头部，一次 WriteAU 同时间戳发出。
	txErr := error(nil)
	var pendingSps []byte
	emitSps := func(au []byte) {
		if txErr != nil {
			return
		}
		// 剥掉 SPS 的 full-range VUI（复用 TLV 路同一包级函数，与 sendSPSPPS 的
		// legacy 分支同语义）：ffmpeg dshow/MJPEG 编码出的 SPS 带 color_range=pc
		// VUI，经 fkcam 容器侧 MediaCodec 传播为 dataspace 257，mali EGLImage
		// 创建失败 → decoder-texture-thread 崩溃 → fakecam 进程被杀 → ICE 断连
		// （720p 带 VUI 必崩 2/2，无 VUI 全稳，见账本 whip.rootcause.vui）。
		// auSplitter 把流内所有 SPS/PPS（含 ffmpeg 原生参数集）都汇到本回调。
		pendingSps = append(pendingSps[:0], stripSpsVuiBlock(au)...)
	}
	emitFrame := func(au []byte) {
		if txErr != nil {
			return
		}
		payload := au
		if len(pendingSps) > 0 {
			merged := make([]byte, len(pendingSps)+len(au))
			copy(merged, pendingSps)
			copy(merged[len(pendingSps):], au)
			pendingSps = pendingSps[:0]
			payload = merged
		}
		if err := whip.WriteAU(payload); err != nil {
			txErr = err
			subH.requestStop()
		}
	}

	audioDone := make(chan struct{})
	if target.mic != "" {
		// 音频路：失败/退出都不影响视频（runWhipAudioLoop 内部只打日志）。
		go func() {
			defer close(audioDone)
			runWhipAudioLoop(cp, whip, target.mic, subH.stop)
		}()
	} else {
		close(audioDone)
	}

	ffPath := cp.ffmpegExe()
	if _, err := os.Stat(ffPath); err != nil {
		logf("[enc] no ffmpeg for video: %v", err)
		pushStats.VideoErrors.Add(1)
		pushStats.SetError("whip no ffmpeg: " + err.Error())
		subH.requestStop()
		<-audioDone
		return
	}
	bitrate := 4000
	if target.src == camSrcWindowRect {
		// screenWindowRect：按投屏画布矩形裁剪桌面后归一化到目标分辨率推流
		// （横窗 1280x720 / 竖窗 720x1280，与 TLV 路 camera_push_encoder.go 同口径；
		// 真机实证 2026-12-03 T0001 设备端接受竖屏流，见该文件注释）。
		// ffmpeg rawvideo 的 -s 按会话定格尺寸；窗口 resize/方向变化仍走 restartVideo。
		if winRectStart(cp.app.PlayerHwnd(), cp.app.VideoHwnd()) == nil {
			logf("[enc] winrect session start failed")
			pushStats.VideoErrors.Add(1)
			subH.requestStop()
			<-audioDone
			return
		}
		defer winRectStop()
		var ww, wh int
		if s := wrSessionPtr.Load(); s != nil {
			ww, wh = int(s.outW), int(s.outH)
		}
		if ww <= 0 || wh <= 0 {
			ww, wh = rawPushW, rawPushH
		}
		bitrate = 5000 // 15fps 桌面/扫码文字高码率保锐度
		args := rawvideoFFmpegArgs(ww, wh, bitrate, "tv")
		if err := startRawvideoFFmpeg(cp, ffPath, args, subH); err != nil {
			logf("[enc] winrect ffmpeg start failed: %v", err)
			pushStats.VideoErrors.Add(1)
			subH.requestStop()
			<-audioDone
			return
		}
		wrCh := make(chan struct{}, 1)
		go cp.winRectFramePump(subH.stop, subH.stdin, wrCh)
		go cp.watchWinRectResize(subH.stop, parentH, wrCh)
	} else if isPseudoSrc(target.src) {
		// 伪源：rawvideo 管线。尺寸已知（1280x720 固定口径，帧泵归一化补边）。
		bitrate = 5000 // 15fps 桌面/窗口文字高码率保锐度
		args := rawvideoFFmpegArgs(rawPushW, rawPushH, bitrate, "tv")
		if err := startRawvideoFFmpeg(cp, ffPath, args, subH); err != nil {
			logf("[enc] rawvideo ffmpeg start failed: %v", err)
			pushStats.VideoErrors.Add(1)
			subH.requestStop()
			<-audioDone
			return
		}
		// 直接传 stdin 管道：不读 cp.video（stop 通道由 runHandle 统一管理），
		// 帧泵不再无锁读共享字段，消除竞态。
		go cp.screenFramePump(subH.stop, subH.stdin, target.src, rawPushW, rawPushH)
	} else if err := startDshowFFmpegWHIP(cp, ffPath, target.cam, bitrate, subH); err != nil {
		pushStats.VideoErrors.Add(1)
		pushStats.SetError("whip dshow start: " + err.Error())
		subH.requestStop()
		<-audioDone
		return
	}
	logf("[enc] ffmpeg PID=%d src=%s bitrate=%dk", subH.cmd.Process.Pid, srcLabel(target.src), bitrate)

	// 主循环：Annex-B → AU 拆分 → WHIP WriteSample
	sp := &auSplitter{}
	buf := make([]byte, 1<<16)
	for txErr == nil {
		n, rerr := subH.stdout.Read(buf)
		if n > 0 {
			sp.feed(buf[:n], emitSps, emitFrame)
		}
		if rerr != nil {
			if rerr != io.EOF {
				select {
				case <-subH.stop:
				default:
					logf("[enc] ffmpeg stdout read: %v", rerr)
					pushStats.VideoErrors.Add(1)
					pushStats.SetError("whip stdout read: " + rerr.Error())
				}
			}
			sp.flush(emitSps, emitFrame) // EOF：发出残留的最后一个 NAL
			break
		}
	}
	subH.requestStop()
	_ = subH.cmd.Wait()
	<-audioDone
	if txErr != nil {
		logf("[enc] WHIP send stopped: %v", txErr)
		pushStats.VideoErrors.Add(1)
		pushStats.SetError("whip write: " + txErr.Error())
	}
}

// startDshowFFmpegWHIP WHIP 路 dshow 启动（与 TLV 路同走 "tv" Limited BT.601 压缩，
// 配合 emitSps 的 stripSpsVuiBlock 既规避 Mali dataspace 257 崩溃，又避免 Full Range
// 当 Limited 解码导致高光死白与偏黄；无 RPC100 无需解析 stderr 分辨率）。
func startDshowFFmpegWHIP(cp *CameraPusher, ffPath, camName string, bitrate int, h *runHandle) error {
	args := dshowFFmpegArgs(camName, bitrate, "tv")
	return startDshowFFmpegRaw(cp, ffPath, args, h)
}

// startDshowFFmpegRaw 采集启动裸工具（WHIP 路用；startDshowFFmpeg 在此之上挂 camEncoder）。
// stdin/stderr 管道不挂：WHIP 路无分辨率解析与帧泵输入需求，仅 stdout 供主循环。
// 使用 exec.CommandContext 联动 h.stop，彻底消除匿名 goroutine Kill() 与主线程 Wait() 的并发竞态。
func startDshowFFmpegRaw(cp *CameraPusher, ffPath string, args []string, h *runHandle) error {
	ctx, cancel := stopContext(h.stop)
	cmd := exec.CommandContext(ctx, ffPath, args...)
	cmd.Dir = filepath.Dir(ffPath)
	cmd.SysProcAttr = &syscall.SysProcAttr{HideWindow: true}
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		cancel()
		return err
	}
	if err := cmd.Start(); err != nil {
		cancel()
		logf("[enc] ffmpeg start failed: %v", err)
		return err
	}
	h.cmd = cmd
	h.stdout = stdout
	return nil
}
