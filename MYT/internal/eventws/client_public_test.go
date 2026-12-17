package eventws

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/coder/websocket"
	"github.com/moyunteng/myt/internal/config"
)

// mockGateway 模拟公网网关透传：接受 /v1/devices/{id}/passthrough/ws/events
// 路径的 WS 升级（记录鉴权头），行为与 mockSDK 相同（hello+snapshot+事件广播）。
type mockGateway struct {
	server *httptest.Server
	mu     sync.Mutex
	conns  []*websocket.Conn

	authSeen []string // 每次握手收到的 Authorization 头
	pathSeen []string // 每次握手收到的路径
}

func newMockGateway(t *testing.T) *mockGateway {
	t.Helper()
	g := &mockGateway{}
	g.server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		// 记录握手请求头与路径（断言 Bearer/透传路径）
		g.mu.Lock()
		g.authSeen = append(g.authSeen, r.Header.Get("Authorization"))
		g.pathSeen = append(g.pathSeen, r.URL.Path)
		g.mu.Unlock()

		if !strings.HasPrefix(r.URL.Path, "/v1/devices/") ||
			!strings.HasSuffix(r.URL.Path, "/passthrough/ws/events") {
			http.NotFound(w, r) // 非透传路径一律 404（对齐真实网关 unknown endpoint）
			return
		}
		c, err := websocket.Accept(w, r, nil)
		if err != nil {
			return
		}
		g.mu.Lock()
		g.conns = append(g.conns, c)
		g.mu.Unlock()

		ctx := r.Context()
		c.Write(ctx, websocket.MessageText,
			[]byte(`{"type":"hello","proto":1,"sdkVersion":"v208","deviceId":"pubdev1"}`))
		c.Write(ctx, websocket.MessageText,
			[]byte(`{"type":"snapshot","seq":10,"data":{"count":1,"list":[{"id":"c1","name":"a","status":"running"}]}}`))
		for {
			if _, _, err := c.Reader(ctx); err != nil {
				return
			}
		}
	}))
	t.Cleanup(g.server.Close)
	return g
}

// host 返回网关地址（host:port 形态，与 SetPublicDialer 的 gatewayHost 一致）。
func (g *mockGateway) host() string {
	u := g.server.URL
	return u[strings.LastIndex(u, "/")+1:]
}

func (g *mockGateway) broadcast(frame string) {
	g.mu.Lock()
	defer g.mu.Unlock()
	for _, c := range g.conns {
		c.Write(context.Background(), websocket.MessageText, []byte(frame))
	}
}

func (g *mockGateway) handshakes() (auths, paths []string) {
	g.mu.Lock()
	defer g.mu.Unlock()
	return append([]string{}, g.authSeen...), append([]string{}, g.pathSeen...)
}

// TestPublicConnDialAndFrames 公网形态端到端：网关透传路径拨号 + Bearer 头 +
// hello/snapshot 帧消费 + host 回调语义为 device_id（公网容器缓存的 IP 字段
// 约定存 device_id——截图 key 与网关透传标识依赖它，绝不能是网关地址）。
func TestPublicConnDialAndFrames(t *testing.T) {
	g := newMockGateway(t)
	h := &recordingHandlers{}
	var gotHost string
	var hostMu sync.Mutex
	wrapped := &capturingHandlers{inner: h, onSnapshot: func(host string) {
		hostMu.Lock()
		gotHost = host
		hostMu.Unlock()
	}}

	c := newPublicConn("pubdev1", g.host(), func() (string, error) { return "jwt-token-xyz", nil }, wrapped)
	if c.gatewayPath == "" {
		t.Fatalf("public conn 应携带网关透传路径")
	}
	go c.run()
	defer c.Stop()

	waitFor(t, 5*time.Second, func() bool {
		h.mu.Lock()
		defer h.mu.Unlock()
		return h.hellos >= 1 && h.snapshots >= 1
	})

	// 事件帧照常消费（帧协议与本地同构）
	g.broadcast(`{"type":"event","seq":11,"event":"container","action":"stats","data":[{"containerId":"c1","cpuUsage":5.5}]}`)
	waitFor(t, 5*time.Second, func() bool {
		h.mu.Lock()
		defer h.mu.Unlock()
		return h.statsSeen >= 1
	})

	// 拨号头：Bearer（每次拨号现取的 token）
	auths, paths := g.handshakes()
	if len(auths) == 0 {
		t.Fatalf("mock 网关未收到握手")
	}
	if auths[0] != "Bearer jwt-token-xyz" {
		t.Fatalf("Authorization 头应为 Bearer JWT，实际 %q", auths[0])
	}
	if !strings.HasPrefix(paths[0], "/v1/devices/pubdev1/passthrough/ws/events") {
		t.Fatalf("拨号路径应为网关透传形态，实际 %q", paths[0])
	}

	// host 回调语义：device_id（非网关地址）
	hostMu.Lock()
	defer hostMu.Unlock()
	if gotHost != "pubdev1" {
		t.Fatalf("OnSnapshot 的 host 回调应为 device_id（公网缓存约定），实际 %q", gotHost)
	}
}

// capturingHandlers 包装一层以捕获 host 参数（recordingHandlers 不记录 host）。
type capturingHandlers struct {
	inner      *recordingHandlers
	onSnapshot func(host string)
}

func (c *capturingHandlers) OnHello(deviceID, host string, f *HelloFrame) {
	c.inner.OnHello(deviceID, host, f)
}
func (c *capturingHandlers) OnSnapshot(deviceID, host string, s *SnapshotFrame) {
	c.onSnapshot(host)
	c.inner.OnSnapshot(deviceID, host, s)
}
func (c *capturingHandlers) OnContainerEvent(deviceID, host string, ev *EventFrame, d ContainerEventData) {
	c.inner.OnContainerEvent(deviceID, host, ev, d)
}
func (c *capturingHandlers) OnBootEvent(deviceID string, ev *EventFrame, d BootEventData, uiStatus string) {
	c.inner.OnBootEvent(deviceID, ev, d, uiStatus)
}
func (c *capturingHandlers) OnStatsEvent(deviceID string, ev *EventFrame, stats []ContainerStatsItem) {
	c.inner.OnStatsEvent(deviceID, ev, stats)
}
func (c *capturingHandlers) OnSystemStats(deviceID string, ev *EventFrame, raw json.RawMessage) {
	c.inner.OnSystemStats(deviceID, ev, raw)
}
func (c *capturingHandlers) OnTagsChangedEvent(deviceID string, ev *EventFrame, tags []string) {
	c.inner.OnTagsChangedEvent(deviceID, ev, tags)
}

// TestSetPublicDialerKeepsScheme 网关地址 scheme 保留契约：cloudapi.GatewayURL
// 是带 scheme 的完整地址，dialURL 按 scheme 推导 ws/wss（https 基址拨 wss://，
// 硬拼 ws:// 会被 nginx 301——2026-12-09 网关域名化 https 化后必现）。
// SetPublicDialer 必须保留 scheme（尾部斜杠仍剥掉）。
func TestSetPublicDialerKeepsScheme(t *testing.T) {
	svc := NewService()
	svc.SetPublicDialer(func() (string, error) { return "jwt", nil }, "http://gw.example.com:8081/")
	svc.mu.Lock()
	gw := svc.publicGateway
	svc.mu.Unlock()
	if gw != "http://gw.example.com:8081" {
		t.Fatalf("网关地址应保留 scheme、剥掉尾部斜杠，实际 %q", gw)
	}
}

// TestDialURLScheme 网关 scheme → WS scheme 推导：https→wss、http→ws、
// 裸 host:port 回退 ws://（公网明文惯例）；local 直连路径不受影响。
func TestDialURLScheme(t *testing.T) {
	cases := []struct{ gatewayPath, want string }{
		{"https://ivi.opencecs.com", "wss://ivi.opencecs.com/v1/devices/d1/passthrough/ws/events"},
		{"http://gw.example.com:8081", "ws://gw.example.com:8081/v1/devices/d1/passthrough/ws/events"},
		{"gw.example.com:8081", "ws://gw.example.com:8081/v1/devices/d1/passthrough/ws/events"},
	}
	for _, tc := range cases {
		c := newPublicConn("d1", tc.gatewayPath, func() (string, error) { return "jwt", nil }, nil)
		if got := c.dialURL(); got != tc.want {
			t.Fatalf("gatewayPath=%q dialURL=%q want %q", tc.gatewayPath, got, tc.want)
		}
	}
	local := newConn("d1", "192.0.2.1:8000", nil, nil)
	if got := local.dialURL(); got != "ws://192.0.2.1:8000/ws/events" {
		t.Fatalf("local dialURL=%q", got)
	}
}

// TestSyncConnectsPublicDevices Sync 对空 IP 设备：配置了公网拨号 → 建连；
// 未配置 → 维持不建连现状（回归保护）。
func TestSyncConnectsPublicDevices(t *testing.T) {
	g := newMockGateway(t)
	svc := NewService()
	svc.SetHandlers(&recordingHandlers{})
	defer svc.Stop()

	// 未配置 publicDialer：空 IP 设备不连（现状）
	svc.Sync([]config.DeviceCache{{DeviceID: "pub1", IP: ""}})
	time.Sleep(300 * time.Millisecond) // 给潜在拨号留出时间窗口
	if svc.Connected("pub1") {
		t.Fatalf("未配置公网拨号时空 IP 设备不应建连（维持现状）")
	}

	// 配置后：空 IP 设备经网关建连
	svc.SetPublicDialer(func() (string, error) { return "jwt", nil }, g.host())
	svc.Sync([]config.DeviceCache{{DeviceID: "pub1", IP: ""}})
	waitFor(t, 5*time.Second, func() bool { return svc.Connected("pub1") })
}

// TestSyncStopsPublicConnsOnLocalList 模式切换语义：本地列表对账时公网连接全停。
func TestSyncStopsPublicConnsOnLocalList(t *testing.T) {
	g := newMockGateway(t)
	svc := NewService()
	svc.SetHandlers(&recordingHandlers{})
	svc.SetPublicDialer(func() (string, error) { return "jwt", nil }, g.host())
	defer svc.Stop()

	svc.Sync([]config.DeviceCache{{DeviceID: "pub1", IP: ""}})
	waitFor(t, 5*time.Second, func() bool { return svc.Connected("pub1") })

	// 切到 local 列表（带 IP 的另一台设备）：pub1 不在列表 → 连接被停
	svc.Sync([]config.DeviceCache{{DeviceID: "local1", IP: "192.0.2.1"}})
	waitFor(t, 5*time.Second, func() bool { return !svc.Connected("pub1") })
}

// TestPublicConnSendsDevicePasswordAndSeparates401 验证：
// 1. 公网 WS 握手同时携带 Authorization: Bearer <jwt> 和 X-Device-Password: <pwd>；
// 2. B 端 JWT 过期触发 401 时调用 refreshToken 刷新并立即重试，期间不误报 stateAuthFail(2)；
// 3. B 端刷新失败上报 stateOffline(1) 而非 stateAuthFail(2)；
// 4. B 端 JWT 正常但设备 8000 密码错误（刷新后仍 401）才上报 stateAuthFail(2)。
func TestPublicConnSendsDevicePasswordAndSeparates401(t *testing.T) {
	t.Run("expired B-end JWT refreshes and succeeds without State=2", func(t *testing.T) {
		var mu sync.Mutex
		var gotAuths, gotPwds []string

		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			auth := r.Header.Get("Authorization")
			pwd := r.Header.Get("X-Device-Password")
			mu.Lock()
			gotAuths = append(gotAuths, auth)
			gotPwds = append(gotPwds, pwd)
			mu.Unlock()

			if auth != "Bearer fresh-jwt" || pwd != "dev8000-secret" {
				w.WriteHeader(http.StatusUnauthorized)
				_, _ = w.Write([]byte(`{"code":61,"message":"Authentication Failed"}`))
				return
			}
			c, err := websocket.Accept(w, r, nil)
			if err != nil {
				return
			}
			ctx := r.Context()
			_ = c.Write(ctx, websocket.MessageText, []byte(`{"type":"hello","proto":1,"sdkVersion":"v208","deviceId":"pubdev1"}`))
			for {
				if _, _, err := c.Reader(ctx); err != nil {
					return
				}
			}
		}))
		t.Cleanup(srv.Close)

		var statesMu sync.Mutex
		var states []int
		h := &recordingHandlers{}
		c := newPublicConn("pubdev1", srv.URL, func() (string, error) { return "stale-jwt", nil }, h)
		c.getPassword = func(id string) string {
			if id == "pubdev1" {
				return "dev8000-secret"
			}
			return ""
		}
		c.refreshToken = func(stale string) (string, error) {
			if stale != "stale-jwt" {
				t.Errorf("refreshToken 应收到旧 token，实际 %q", stale)
			}
			return "fresh-jwt", nil
		}
		c.onState = func(st int) {
			statesMu.Lock()
			states = append(states, st)
			statesMu.Unlock()
		}

		go c.run()
		defer c.Stop()

		waitFor(t, 5*time.Second, func() bool {
			h.mu.Lock()
			defer h.mu.Unlock()
			return h.hellos >= 1
		})

		statesMu.Lock()
		for _, st := range states {
			if st == stateAuthFail {
				t.Fatalf("B 端 JWT 过期后刷新成功不应上报 stateAuthFail(2)，实际状态序列=%v", states)
			}
		}
		statesMu.Unlock()

		mu.Lock()
		defer mu.Unlock()
		if len(gotAuths) < 2 {
			t.Fatalf("应经历至少 2 次握手（旧 token 401 → 刷新后新 token 200），实际 %d", len(gotAuths))
		}
		if gotPwds[0] != "dev8000-secret" || gotPwds[1] != "dev8000-secret" {
			t.Fatalf("公网握手应携带 X-Device-Password，实际 %v", gotPwds)
		}
	})

	t.Run("B-end refresh failure reports offline not State=2", func(t *testing.T) {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.WriteHeader(http.StatusUnauthorized)
		}))
		t.Cleanup(srv.Close)

		var statesMu sync.Mutex
		var states []int
		c := newPublicConn("pubdev2", srv.URL, func() (string, error) { return "stale-jwt", nil }, &recordingHandlers{})
		c.refreshToken = func(stale string) (string, error) {
			return "", context.DeadlineExceeded
		}
		c.onState = func(st int) {
			statesMu.Lock()
			states = append(states, st)
			statesMu.Unlock()
		}

		_, _, _ = c.connectOnce()
		statesMu.Lock()
		defer statesMu.Unlock()
		if len(states) != 1 || states[0] != stateOffline {
			t.Fatalf("B 端刷新失败应仅上报 stateOffline(1)，实际 %v", states)
		}
	})

	t.Run("fresh B-end JWT with wrong 8000 password reports State=2", func(t *testing.T) {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.WriteHeader(http.StatusUnauthorized)
		}))
		t.Cleanup(srv.Close)

		var statesMu sync.Mutex
		var states []int
		c := newPublicConn("pubdev3", srv.URL, func() (string, error) { return "valid-jwt", nil }, &recordingHandlers{})
		c.getPassword = func(id string) string { return "wrong-pwd" }
		c.refreshToken = func(stale string) (string, error) { return "valid-jwt-2", nil }
		c.onState = func(st int) {
			statesMu.Lock()
			states = append(states, st)
			statesMu.Unlock()
		}

		_, _, _ = c.connectOnce()
		statesMu.Lock()
		defer statesMu.Unlock()
		if len(states) != 1 || states[0] != stateAuthFail {
			t.Fatalf("刷新 B 端 JWT 后仍 401 应判定设备 8000 认证失败 stateAuthFail(2)，实际 %v", states)
		}
	})
}

// TestSyncSkipsGatewayOfflinePublicDevices 回归：网关明确 online=false（GatewayOffline=true）
// 的公网历史设备不建 WS 连接；在线设备翻离线时自动断开旧 WS 连接。
func TestSyncSkipsGatewayOfflinePublicDevices(t *testing.T) {
	g := newMockGateway(t)
	svc := NewService()
	svc.SetHandlers(&recordingHandlers{})
	svc.SetPublicDialer(func() (string, error) { return "jwt", nil }, g.host())
	defer svc.Stop()

	svc.Sync([]config.DeviceCache{
		{DeviceID: "pub-on", IP: "", GatewayOffline: false},
		{DeviceID: "pub-off", IP: "", GatewayOffline: true},
	})
	waitFor(t, 5*time.Second, func() bool { return svc.Connected("pub-on") })
	if svc.Connected("pub-off") {
		t.Fatalf("GatewayOffline=true 的公网设备不应建立 WS 连接")
	}

	// pub-on 翻为网关离线后应立即断开 WS
	svc.Sync([]config.DeviceCache{
		{DeviceID: "pub-on", IP: "", GatewayOffline: true},
		{DeviceID: "pub-off", IP: "", GatewayOffline: true},
	})
	waitFor(t, 5*time.Second, func() bool { return !svc.Connected("pub-on") })
}
