// Package cloudapi 公网版（public 模式）网关适配层。
//
// local 模式客户端直连设备 SDK API（http://<设备IP>:8000 + Basic Auth）；
// public 模式客户端走网关透传，统一用 Authorization: Bearer <授权token>
// + X-Device-Password 路由到真实设备。
//
// 鉴权统一使用授权 token（moyunteng.com 签发，由 PaymentServiceWrapper.GetToken 提供），
// 网关侧已改造为接受该 token，客户端不再调用 /v1/auth/login、/v1/auth/refresh。
//
// 设备接口契约：
//   - 设备列表：GET /v1/devices → {devices:[...], total}
//   - 设备操作：{METHOD} /v1/devices/{deviceID}{path} + Bearer + X-Device-Password
package cloudapi

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"sync"
	"time"

	"github.com/moyunteng/myt/internal/consts"
	"github.com/moyunteng/myt/internal/util"
)

// GatewayURL 公网网关地址（B端直连，不走 CDN）。值收敛到 internal/consts。
const GatewayURL = consts.PublicGatewayURL

// gatewayHTTP 全局共享 HTTP 客户端（连接池复用，60s 超时）
var gatewayHTTP = &http.Client{
	Timeout: 60 * time.Second,
	Transport: &http.Transport{
		MaxIdleConns:        100,
		MaxIdleConnsPerHost: 20,
		IdleConnTimeout:     90 * time.Second,
	},
}

// Client 网关客户端。线程安全，优先通过 credsFn 直连 B 端网关 /v1/auth/login 与
// /v1/auth/refresh 独立维护 token（与 agent.opencecs.com 隔离）；未配置 credsFn 时
// 回退 tokenFn（兼容单测与历史注入）。
type Client struct {
	mu             sync.RWMutex
	refreshMu      sync.Mutex                              // 串行化直连登录/刷新/探活（refresh_token 一次性轮换）
	baseURL        string                                  // 默认为空（走 GatewayURL），单测可覆盖
	credsFn        func() (string, string)                 // B 端网关直连账号密码来源
	accessToken    string                                  // 直连登录拿到的 B 端 access_token
	refreshToken   string                                  // 直连登录拿到的 B 端 refresh_token
	tokenUser      string                                  // 当前 accessToken 所属账号（换号自动失效）
	tokenExpiry    time.Time                               // B 端 access_token 过期时间
	lastVerifiedAt time.Time                               // 最近一次被网关 200 证实有效的时间
	tokenFn        func() (string, error)                  // 兜底 token 获取入口（单测/兼容）
	forceRefreshFn func(staleToken string) (string, error) // 兜底 401 强制刷新入口
	cachedToken    string                                  // 缓存最近取到的 token（兼容无 tokenFn 场景）
	listDevices    func() ([]GatewayDevice, int, error)    // 测试替身；生产为空时走 HTTP
}

// SetListDevicesForTest 注入设备列表测试替身，返回恢复函数。
func (c *Client) SetListDevicesForTest(fn func() ([]GatewayDevice, int, error)) (restore func()) {
	c.mu.Lock()
	original := c.listDevices
	c.listDevices = fn
	c.mu.Unlock()
	return func() {
		c.mu.Lock()
		c.listDevices = original
		c.mu.Unlock()
	}
}

// NewClient 创建网关客户端（未配置 token 来源，需调 SetTokenFn 注入）。
func NewClient() *Client {
	return &Client{}
}

// SetTokenFn 注入 B 端网关 token 获取函数（由 setup 注入 mytAgentSvc.GetSessionToken）。
func (c *Client) SetTokenFn(fn func() (string, error)) {
	c.mu.Lock()
	c.tokenFn = fn
	c.cachedToken = ""
	c.mu.Unlock()
}

// SetForceRefreshFn 注入遇 401 强制刷新 B 端 token 的回调（mytAgentSvc.ForceRefreshToken）。
func (c *Client) SetForceRefreshFn(fn func(staleToken string) (string, error)) {
	c.mu.Lock()
	c.forceRefreshFn = fn
	c.mu.Unlock()
}

// IsLoggedIn 是否已配置 token 来源且能取到 token
func (c *Client) IsLoggedIn() bool {
	tok, err := c.token()
	return err == nil && tok != ""
}

// AccessToken 返回当前授权 token（兼容旧调用方，同步取一次 token）
func (c *Client) AccessToken() string {
	tok, _ := c.token()
	return tok
}

// token 取 B 端网关 token：优先直连网关鉴权（credsFn）；未注入 credsFn 时回退 tokenFn。
func (c *Client) token() (string, error) {
	c.mu.RLock()
	credsFn := c.credsFn
	fn := c.tokenFn
	cached := c.cachedToken
	c.mu.RUnlock()
	if credsFn != nil {
		return c.directToken(credsFn)
	}
	if fn == nil {
		if cached != "" {
			return cached, nil
		}
		return "", fmt.Errorf("%s 网关客户端未配置 token 来源", consts.ErrCodeNotLoggedIn)
	}
	tok, err := fn()
	if err != nil || tok == "" {
		return "", fmt.Errorf("%s 获取授权 token 失败: %w", consts.ErrCodeNotLoggedIn, err)
	}
	c.mu.Lock()
	c.cachedToken = tok
	c.mu.Unlock()
	return tok, nil
}

// EnsureValidToken 返回有效授权 token（兼容旧调用方，等价于 token()）。
func (c *Client) EnsureValidToken() (string, error) {
	return c.token()
}

// DeviceAction 转发设备请求到网关（透传到真实设备）。
// method: GET/POST/DELETE/PUT；path: 设备 SDK 原路径（如 /android/start）；
// deviceID: 目标设备 ID；body: 请求体（可为 nil）；devicePassword: 设备 SDK 密码（可为空）。
// 返回网关透传的设备原始响应。遇 401 先经 VerifyOrRefresh 确认是 B 端 token 失效才换新重试。
func (c *Client) DeviceAction(method, path, deviceID string, body interface{}, devicePassword string) ([]byte, int, error) {
	return c.deviceActionWithRetry(method, path, deviceID, body, devicePassword, 0, true)
}

// DeviceActionWithTimeout 同 DeviceAction，支持指定单次请求超时（如公网型号探测用短超时 8s，避免挂死 60s）。
func (c *Client) DeviceActionWithTimeout(method, path, deviceID string, body interface{}, devicePassword string, timeout time.Duration) ([]byte, int, error) {
	return c.deviceActionWithRetry(method, path, deviceID, body, devicePassword, timeout, true)
}

func (c *Client) deviceActionWithRetry(method, path, deviceID string, body interface{}, devicePassword string, timeout time.Duration, allowRetry bool) ([]byte, int, error) {
	if deviceID == "" {
		return nil, 0, fmt.Errorf("device_id 必填")
	}
	token, err := c.token()
	if err != nil {
		return nil, 0, err
	}

	targetURL := fmt.Sprintf("%s/v1/devices/%s%s", c.gatewayBaseURL(), deviceID, path)
	var reqBody io.Reader
	if body != nil {
		raw, _ := json.Marshal(body)
		reqBody = bytes.NewReader(raw)
	}
	ctx := context.Background()
	var cancel context.CancelFunc
	if timeout > 0 {
		ctx, cancel = context.WithTimeout(ctx, timeout)
		defer cancel()
	}
	req, err := http.NewRequestWithContext(ctx, method, targetURL, reqBody)
	if err != nil {
		return nil, 0, err
	}
	req.Header.Set("Authorization", "Bearer "+token)
	req.Header.Set("Accept", "*/*")
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	if devicePassword != "" {
		req.Header.Set("X-Device-Password", devicePassword)
	}

	start := time.Now()
	resp, err := gatewayHTTP.Do(req)
	if err != nil {
		util.Debugf("[gateway] %s %s → 失败: %v (%s)", method, targetURL, err, time.Since(start).Round(time.Millisecond))
		return nil, 0, fmt.Errorf("网关请求失败: %w", err)
	}
	util.Debugf("[gateway] %s %s → %d (%s)", method, targetURL, resp.StatusCode, time.Since(start).Round(time.Millisecond))
	defer resp.Body.Close()
	respBody, _ := io.ReadAll(resp.Body)

	// 401 先经 VerifyOrRefresh 区分 B 端 token 失效 vs 设备 8000 密码错：
	// 仅当换出了新 token（newTok != token）才重试一次；若 B 端 token 健康未变，直接返回 401 避免无效重打与轮换风暴。
	if resp.StatusCode == http.StatusUnauthorized && allowRetry {
		if newTok, rerr := c.VerifyOrRefresh(token); rerr == nil && newTok != "" && newTok != token {
			return c.deviceActionWithRetry(method, path, deviceID, body, devicePassword, timeout, false)
		}
	}
	return respBody, resp.StatusCode, nil
}
