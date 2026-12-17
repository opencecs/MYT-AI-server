//go:build windows

package main

import (
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"
)

func TestMungeAnswerCandidateAndCLine(t *testing.T) {
	answer := strings.Join([]string{
		"v=0",
		"o=- 1 2 IN IP4 127.0.0.1",
		"m=video 47157 UDP/TLS/RTP/SAVPF 106",
		"c=IN IP4 10.6.157.2",
		"a=candidate:1 1 tcp 1518280447 10.6.157.2 9 typ host tcptype active",
		"a=candidate:2 1 UDP 2122260223 10.6.157.2 47157 typ host generation 0",
		"a=candidate:3 1 udp 2122194687 192.168.56.1 47158 typ host generation 0",
		"m=audio 49999 UDP/TLS/RTP/SAVPF 0",
		"c=IN IP4 10.6.157.2",
		"a=candidate:4 1 udp 2122260223 10.6.157.2 49999 typ host generation 0",
		"",
	}, "\n")

	munged := mungeAnswer(answer, "192.0.2.202", "30006")
	if !strings.Contains(munged, "\r\n") {
		t.Fatalf("expected CRLF line endings, got: %q", munged)
	}
	if strings.Contains(munged, "10.6.157.2") || strings.Contains(munged, "192.168.56.1") {
		t.Fatalf("expected all private/redundant candidates replaced or dropped, got:\n%s", munged)
	}
	if !strings.Contains(munged, "c=IN IP4 192.0.2.202\r\n") {
		t.Fatalf("expected c=IN IP4 192.0.2.202, got:\n%s", munged)
	}
	if !strings.Contains(munged, "m=video 30006 UDP/TLS/RTP/SAVPF 106\r\n") {
		t.Fatalf("expected m=video port replaced with 30006, got:\n%s", munged)
	}
	if !strings.Contains(munged, "a=candidate:2 1 UDP 2122260223 192.0.2.202 30006 typ host generation 0\r\n") {
		t.Fatalf("expected video candidate replaced with 192.0.2.202:30006, got:\n%s", munged)
	}
	if !strings.Contains(munged, "a=candidate:4 1 udp 2122260223 192.0.2.202 30006 typ host generation 0\r\n") {
		t.Fatalf("expected audio candidate replaced with 192.0.2.202:30006, got:\n%s", munged)
	}
	if strings.Contains(munged, "1 tcp ") {
		t.Fatalf("expected TCP candidate filtered out, got:\n%s", munged)
	}
}

func TestWhipAddrsPriorityAndValidation(t *testing.T) {
	// 1) 显式 whipSignalAddr 优先于 whipPort；whipMediaAddr 可选
	cp := NewCameraPusher("ffmpeg.exe", "192.0.2.202", 30005, 30003, 9086, "192.0.2.202:30009", "192.0.2.202:30006")
	sh, sp, mh, mp, ok := cp.whipAddrs()
	if !ok || sh != "192.0.2.202" || sp != 30009 || mh != "192.0.2.202" || mp != 30006 {
		t.Fatalf("explicit whipAddrs = (%q,%d,%q,%d,%v)", sh, sp, mh, mp, ok)
	}
	if !cp.WhipAvailable() {
		t.Fatal("expected WhipAvailable() == true")
	}

	// 2) 回退旧 whipPort + deviceIP，media 空
	cp2 := NewCameraPusher("ffmpeg.exe", "192.0.2.22", 10006, 10000, 9086, "", "")
	sh, sp, mh, mp, ok = cp2.whipAddrs()
	if !ok || sh != "192.0.2.22" || sp != 9086 || mh != "" || mp != 0 {
		t.Fatalf("legacy whipPort whipAddrs = (%q,%d,%q,%d,%v)", sh, sp, mh, mp, ok)
	}

	// 3) 非法格式或全空返回 false
	cp3 := NewCameraPusher("ffmpeg.exe", "192.0.2.22", 10006, 10000, 0, "invalid-addr", "bad-media")
	if _, _, _, _, ok := cp3.whipAddrs(); ok || cp3.WhipAvailable() {
		t.Fatal("expected invalid whipSignalAddr with whipPort=0 to return ok=false")
	}

	// 4) 缺失 ffmpeg 仍返回 Available()=false；有 ffmpeg 且 tcpPort=0、WHIP 可用时返回 Available()=true
	missingFF := filepath.Join(t.TempDir(), "ffmpeg.exe")
	cp4 := NewCameraPusher(missingFF, "192.0.2.22", 0, 10000, 9086, "192.0.2.22:9086", "")
	if cp4.Available() {
		t.Fatal("expected missing ffmpegPath to return Available()=false")
	}
	presentFF := filepath.Join(t.TempDir(), "ffmpeg.exe")
	if err := os.WriteFile(presentFF, []byte("stub"), 0644); err != nil {
		t.Fatal(err)
	}
	cp5 := NewCameraPusher(presentFF, "192.0.2.22", 0, 10000, 9086, "192.0.2.22:9086", "")
	if !cp5.Available() {
		t.Fatal("expected WhipAvailable()=true with valid ffmpeg.exe and tcpPort=0 to return Available()=true")
	}
}

func TestComputeTransitionsTransportSwitch(t *testing.T) {
	p1 := computeTransitions(
		camTarget{cam: "Cam1", transport: camTransportTCP},
		camTarget{cam: "Cam1", transport: camTransportWhip},
	)
	if !p1.restartVideo {
		t.Fatalf("tcp -> whip must trigger restartVideo=true, got %+v", p1)
	}
	p2 := computeTransitions(
		camTarget{src: camSrcDesktop, mic: "Mic1", transport: camTransportWhip},
		camTarget{src: camSrcDesktop, mic: "Mic1", transport: camTransportTCP},
	)
	if !p2.restartVideo {
		t.Fatalf("whip -> tcp must trigger restartVideo=true, got %+v", p2)
	}
}

func TestWhipPusherDeadAbortsWriteAU(t *testing.T) {
	w := NewWhipPusherWithMedia("127.0.0.1", 9086, "127.0.0.1", 10007)
	w.markDead("PC failed")
	err := w.WriteAU([]byte{0x00, 0x00, 0x00, 0x01, 0x65})
	if err == nil || !strings.Contains(err.Error(), "PC failed") {
		t.Fatalf("expected WriteAU to return dead error, got %v", err)
	}
}

func TestWhipEnabledByDefaultAndSidebarDefaultTransport(t *testing.T) {
	if !whipEnabled() {
		t.Fatal("whipEnabled() must be true in default Windows builds without -tags whip")
	}
	s := &NativeSidebar{
		ui:                &WindowsUI{app: &App{}},
		transportSelected: "tcp",
	}
	// WHIP 可用时默认仍保持 TCP，但 WHIP 选项处于可切换状态（非 Disabled）
	s.SyncState(appState{WhipAvailable: true})
	if s.transportSelected != "tcp" {
		t.Fatalf("expected default transportSelected='tcp' even when WhipAvailable=true, got %q", s.transportSelected)
	}
	if len(s.transportOptions) < 2 || s.transportOptions[1].Disabled {
		t.Fatalf("expected WHIP option enabled when WhipAvailable=true, got %+v", s.transportOptions)
	}
	// 用户手动切到 WHIP 后，SyncState 保持 WHIP
	s.transportSelected = "whip"
	s.SyncState(appState{WhipAvailable: true})
	if s.transportSelected != "whip" {
		t.Fatalf("expected user-selected transportSelected='whip' to stick, got %q", s.transportSelected)
	}
	// 若能力关闭，已选 WHIP 必须回落 TCP 且选项置灰
	s.SyncState(appState{WhipAvailable: false})
	if s.transportSelected != "tcp" {
		t.Fatalf("expected fallback to 'tcp' when WhipAvailable=false, got %q", s.transportSelected)
	}
	if len(s.transportOptions) < 2 || !s.transportOptions[1].Disabled {
		t.Fatalf("expected WHIP option disabled when WhipAvailable=false, got %+v", s.transportOptions)
	}
}

func TestWhipChromaTVArgs(t *testing.T) {
	dshow := strings.Join(dshowFFmpegArgs("Cam", 4000, "tv"), " ")
	if !strings.Contains(dshow, "in_range=pc:out_range=tv:out_color_matrix=smpte170m") {
		t.Fatalf("expected dshow tv range conversion, got: %s", dshow)
	}
	if !strings.Contains(dshow, "-fflags nobuffer") || !strings.Contains(dshow, "threads=1") || !strings.Contains(dshow, "-bufsize 1000k") {
		t.Fatalf("expected low-latency dshow args, got: %s", dshow)
	}
	raw := strings.Join(rawvideoFFmpegArgs(1280, 720, 5000, "tv"), " ")
	if !strings.Contains(raw, "in_range=pc:out_range=tv:out_color_matrix=smpte170m") {
		t.Fatalf("expected rawvideo tv range conversion, got: %s", raw)
	}
	if !strings.Contains(raw, "threads=1") || !strings.Contains(raw, "-bufsize 1250k") {
		t.Fatalf("expected low-latency rawvideo args, got: %s", raw)
	}
}

func TestWhipAudioLowLatencyArgs(t *testing.T) {
	args := whipAudioFFmpegArgs("USB Mic")
	joined := strings.Join(args, " ")
	if !strings.Contains(joined, "-f dshow -audio_buffer_size 20 -i audio=USB Mic") {
		t.Fatalf("expected -audio_buffer_size 20 placed between -f dshow and -i, got: %s", joined)
	}
	if !strings.Contains(joined, "-fflags nobuffer") {
		t.Fatalf("expected -fflags nobuffer in audio args, got: %s", joined)
	}
}

func TestWhipFrameDurationClamping(t *testing.T) {
	t0 := time.Date(2026, 12, 14, 11, 0, 0, 0, time.UTC)
	if got := whipFrameDuration(t0, time.Time{}); got != whipDefaultFrameDur {
		t.Fatalf("first frame dur = %v, want %v", got, whipDefaultFrameDur)
	}
	if got := whipFrameDuration(t0.Add(36*time.Millisecond), t0); got != 36*time.Millisecond {
		t.Fatalf("27.7fps frame dur = %v, want 36ms", got)
	}
	if got := whipFrameDuration(t0.Add(67*time.Millisecond), t0); got != 67*time.Millisecond {
		t.Fatalf("15fps frame dur = %v, want 67ms", got)
	}
	if got := whipFrameDuration(t0.Add(1*time.Millisecond), t0); got != whipMinFrameDur {
		t.Fatalf("burst frame dur = %v, want min %v", got, whipMinFrameDur)
	}
	if got := whipFrameDuration(t0.Add(500*time.Millisecond), t0); got != whipMaxFrameDur {
		t.Fatalf("stalled frame dur = %v, want max %v", got, whipMaxFrameDur)
	}
}

func TestWhipStartCancelImmediately(t *testing.T) {
	// 1) 挂起在 /setSource 阶段：关闭 stop 必须立刻取消，不等 5s 超时
	done1 := make(chan struct{})
	hangSetSource := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		select {
		case <-r.Context().Done():
		case <-done1:
		}
	}))
	defer func() {
		close(done1)
		hangSetSource.Close()
	}()

	u, err := url.Parse(hangSetSource.URL)
	if err != nil {
		t.Fatal(err)
	}
	port, _ := strconv.Atoi(u.Port())
	wp := NewWhipPusher(u.Hostname(), port)
	stop := make(chan struct{})
	go func() {
		time.Sleep(60 * time.Millisecond)
		close(stop)
	}()
	startAt := time.Now()
	err = wp.Start(stop)
	elapsed := time.Since(startAt)
	if err == nil {
		wp.Stop()
		t.Fatal("expected Start to fail on stop cancellation")
	}
	if elapsed > time.Second {
		t.Fatalf("Start took %v on stop cancellation, want < 1s", elapsed)
	}

	// 2) 挂起在 POST /whip 阶段：关闭 stop 也必须立刻取消，不等 10s 超时
	done2 := make(chan struct{})
	hangWhip := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasPrefix(r.URL.Path, "/setSource") {
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write([]byte(`{"ok":true}`))
			return
		}
		select {
		case <-r.Context().Done():
		case <-done2:
		}
	}))
	defer func() {
		close(done2)
		hangWhip.Close()
	}()

	u2, _ := url.Parse(hangWhip.URL)
	port2, _ := strconv.Atoi(u2.Port())
	wp2 := NewWhipPusher(u2.Hostname(), port2)
	stop2 := make(chan struct{})
	go func() {
		time.Sleep(80 * time.Millisecond)
		close(stop2)
	}()
	startAt2 := time.Now()
	err2 := wp2.Start(stop2)
	elapsed2 := time.Since(startAt2)
	if err2 == nil {
		wp2.Stop()
		t.Fatal("expected Start to fail when cancelled during POST /whip")
	}
	if elapsed2 > time.Second {
		t.Fatalf("Start during POST /whip took %v on stop cancellation, want < 1s", elapsed2)
	}
	wp2.Stop()
}

func TestMungeAnswerDomainResolvesIPv4Only(t *testing.T) {
	answer := strings.Join([]string{
		"v=0",
		"m=video 47157 UDP/TLS/RTP/SAVPF 106",
		"c=IN IP4 10.6.157.2",
		"a=candidate:1 1 udp 2122260223 10.6.157.2 47157 typ host generation 0",
		"",
	}, "\n")
	munged := mungeAnswer(answer, "localhost", "30006")
	if !strings.Contains(munged, "c=IN IP4 127.0.0.1\r\n") {
		t.Fatalf("expected localhost resolved to IPv4 127.0.0.1 in c= line, got:\n%s", munged)
	}
	if !strings.Contains(munged, "127.0.0.1 30006 typ host") {
		t.Fatalf("expected localhost resolved to IPv4 127.0.0.1 in candidate line, got:\n%s", munged)
	}
	if strings.Contains(munged, "::1") {
		t.Fatalf("mungeAnswer must not emit IPv6 ::1 into IP4 SDP:\n%s", munged)
	}
}

func TestVideoLoopEncoderSkipsTLVFallbackWhenTCPPortZero(t *testing.T) {
	cp := NewCameraPusher("ffmpeg.exe", "127.0.0.1", 0, 10000, 1, "127.0.0.1:1", "")
	h := newRunHandle()
	intentional := false
	done := make(chan struct{})
	go func() {
		defer close(done)
		cp.videoLoopEncoder(h, camTarget{cam: "TestCam", transport: camTransportWhip}, &intentional)
	}()
	select {
	case <-done:
	case <-time.After(3 * time.Second):
		h.requestStop()
		t.Fatal("videoLoopEncoder with tcpPort=0 should exit immediately after WHIP failure instead of falling back to TLV")
	}
}
