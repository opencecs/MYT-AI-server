package cloudapi

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"log"
	"net/http"
	"strings"
	"time"

	"github.com/moyunteng/myt/internal/consts"
)

const (
	// tokenRefreshBuffer 与 myt-cloud 网关一致：距过期不足 2 分钟提前刷新。
	tokenRefreshBuffer = 2 * time.Minute
	// verifyHealthWindow B 端 token 健康记忆窗口：窗口内已证实有效的 token
	// 遇到设备透传 401 时直接判定为设备 8000 密码错，零次多余 refresh，避免把正常 token 轮换作废。
	verifyHealthWindow = 10 * time.Second
	// verifyProbeTimeout 401 区分探活超时。
	verifyProbeTimeout = 8 * time.Second
)

// SetCredentialsFn 注入账号密码获取回调（cm.GetAuthCredentials），
// 启用 B 端网关直连鉴权（POST /v1/auth/login 与 /v1/auth/refresh），
// 与 agent.opencecs.com 彻底隔离，避免双方共享同一份一次性 refresh_token 互相作废。
func (c *Client) SetCredentialsFn(fn func() (string, string)) {
	c.mu.Lock()
	c.credsFn = fn
	c.mu.Unlock()
}

// ResetAuth 清空已缓存的 B 端网关 token（账号退出/切换时可调用）。
func (c *Client) ResetAuth() {
	c.mu.Lock()
	c.accessToken = ""
	c.refreshToken = ""
	c.tokenUser = ""
	c.tokenExpiry = time.Time{}
	c.lastVerifiedAt = time.Time{}
	c.cachedToken = ""
	c.mu.Unlock()
}

// SetBaseURLForTest 覆盖网关基址（单元测试注入 httptest.Server）。
func (c *Client) SetBaseURLForTest(baseURL string) (restore func()) {
	c.mu.Lock()
	old := c.baseURL
	c.baseURL = strings.TrimRight(baseURL, "/")
	c.mu.Unlock()
	return func() {
		c.mu.Lock()
		c.baseURL = old
		c.mu.Unlock()
	}
}

func (c *Client) gatewayBaseURL() string {
	c.mu.RLock()
	base := c.baseURL
	c.mu.RUnlock()
	if base != "" {
		return base
	}
	return GatewayURL
}

func parseJWTExpiry(tok string) time.Time {
	parts := strings.Split(tok, ".")
	if len(parts) != 3 {
		return time.Time{}
	}
	raw, err := base64.RawURLEncoding.DecodeString(parts[1])
	if err != nil {
		return time.Time{}
	}
	var claims struct {
		Exp int64 `json:"exp"`
	}
	if json.Unmarshal(raw, &claims) != nil || claims.Exp <= 0 {
		return time.Time{}
	}
	return time.Unix(claims.Exp, 0)
}

func computeGatewayExpiry(tok string, expiresIn int, now time.Time) time.Time {
	if exp := parseJWTExpiry(tok); !exp.IsZero() {
		return exp
	}
	if expiresIn > 0 {
		return now.Add(time.Duration(expiresIn) * time.Second)
	}
	return now.Add(10 * time.Minute)
}

func (c *Client) directTokenValidLocked(user string, now time.Time) bool {
	if c.accessToken == "" || c.tokenUser != user {
		return false
	}
	if !c.tokenExpiry.IsZero() {
		return now.Add(tokenRefreshBuffer).Before(c.tokenExpiry)
	}
	return false
}

// directToken 直连 B 端网关获取有效 access_token（过期前 2 分钟自动刷新，失败回退重登）。
func (c *Client) directToken(credsFn func() (string, string)) (string, error) {
	user, pwd := credsFn()
	if user == "" || pwd == "" {
		c.ResetAuth()
		return "", fmt.Errorf("%s 未获取到魔云腾账号凭证，请先登录", consts.ErrCodeNotLoggedIn)
	}
	now := time.Now()
	c.mu.RLock()
	if c.directTokenValidLocked(user, now) {
		tok := c.accessToken
		c.mu.RUnlock()
		return tok, nil
	}
	c.mu.RUnlock()

	c.refreshMu.Lock()
	defer c.refreshMu.Unlock()

	now = time.Now()
	c.mu.RLock()
	if c.directTokenValidLocked(user, now) {
		tok := c.accessToken
		c.mu.RUnlock()
		return tok, nil
	}
	sameUser := c.tokenUser == user
	rt := c.refreshToken
	c.mu.RUnlock()

	if sameUser && rt != "" {
		if tok, err := c.refreshDirectLocked(user, rt); err == nil && tok != "" {
			return tok, nil
		}
	}
	return c.loginDirectLocked(user, pwd)
}

// forceRefreshGateway 收到网关级 401（如 GET /v1/devices，不存在设备 8000 密码）时强制刷新 B 端 token。
func (c *Client) forceRefreshGateway(staleToken string) (string, error) {
	c.mu.RLock()
	credsFn := c.credsFn
	legacyForce := c.forceRefreshFn
	c.mu.RUnlock()

	if credsFn == nil {
		c.mu.Lock()
		c.cachedToken = ""
		c.mu.Unlock()
		if legacyForce != nil {
			tok, err := legacyForce(staleToken)
			if err == nil && tok != "" {
				c.mu.Lock()
				c.cachedToken = tok
				c.mu.Unlock()
			}
			return tok, err
		}
		return "", nil
	}

	user, pwd := credsFn()
	if user == "" || pwd == "" {
		c.ResetAuth()
		return "", fmt.Errorf("%s 未获取到魔云腾账号凭证，请先登录", consts.ErrCodeNotLoggedIn)
	}

	c.refreshMu.Lock()
	defer c.refreshMu.Unlock()

	now := time.Now()
	c.mu.RLock()
	if c.directTokenValidLocked(user, now) && c.accessToken != staleToken {
		tok := c.accessToken
		c.mu.RUnlock()
		return tok, nil
	}
	sameUser := c.tokenUser == user
	rt := c.refreshToken
	c.mu.RUnlock()

	if sameUser && rt != "" {
		if tok, err := c.refreshDirectLocked(user, rt); err == nil && tok != "" {
			return tok, nil
		}
	}
	return c.loginDirectLocked(user, pwd)
}

// VerifyOrRefresh 供设备透传接口（DeviceAction / eventws）遇 401 时区分
// 「B 端网关 JWT 失效」与「设备 8000 密码错」：
//   - 若已有其他协程换出了新 token，直接返回新 token（与 staleToken 不同，调用方重试一次）；
//   - 若当前 token 在健康记忆窗口（10s）内已被网关 200 证实有效，直接返回原 token（零刷新、零轮换），
//     调用方看到返回值等于 staleToken 即确认是设备 8000 密码错；
//   - 否则串行探活一次 GET /v1/devices：200 → 记健康并返回原 token（不轮换）；
//     401 → 确认为 B 端 JWT 失效，执行 refresh/login 返回新 token；
//     网络/5xx 异常 → 返回 error（避免把网关抖动误判为设备 8000 待认证）。
func (c *Client) VerifyOrRefresh(staleToken string) (string, error) {
	c.mu.RLock()
	credsFn := c.credsFn
	legacyForce := c.forceRefreshFn
	c.mu.RUnlock()

	if credsFn == nil {
		if legacyForce != nil {
			return legacyForce(staleToken)
		}
		return staleToken, nil
	}

	user, pwd := credsFn()
	if user == "" || pwd == "" {
		c.ResetAuth()
		return "", fmt.Errorf("%s 未获取到魔云腾账号凭证，请先登录", consts.ErrCodeNotLoggedIn)
	}

	c.refreshMu.Lock()
	defer c.refreshMu.Unlock()

	now := time.Now()
	c.mu.RLock()
	valid := c.directTokenValidLocked(user, now)
	cur := c.accessToken
	lastOK := c.lastVerifiedAt
	sameUser := c.tokenUser == user
	rt := c.refreshToken
	c.mu.RUnlock()

	if valid && cur != staleToken {
		return cur, nil
	}
	if valid && cur == staleToken && !lastOK.IsZero() && now.Sub(lastOK) < verifyHealthWindow {
		return cur, nil
	}

	// token 未被近期证实有效：串行探活一次，确认是 B 端失效还是设备 8000 密码错
	if valid && cur != "" {
		status, err := c.probeGatewayToken(cur)
		if err != nil {
			return "", fmt.Errorf("网关健康探测失败: %w", err)
		}
		if status == http.StatusOK {
			c.mu.Lock()
			if c.accessToken == cur {
				c.lastVerifiedAt = time.Now()
			}
			c.mu.Unlock()
			return cur, nil
		}
		if status != http.StatusUnauthorized {
			return "", fmt.Errorf("网关健康探测异常: HTTP %d", status)
		}
	}

	// 确认 B 端 JWT 已失效：刷新，刷新失败则重登
	if sameUser && rt != "" {
		if tok, err := c.refreshDirectLocked(user, rt); err == nil && tok != "" {
			return tok, nil
		}
	}
	return c.loginDirectLocked(user, pwd)
}

func (c *Client) markTokenHealthy(tok string) {
	if tok == "" {
		return
	}
	c.mu.Lock()
	if c.accessToken == tok {
		c.lastVerifiedAt = time.Now()
	}
	c.mu.Unlock()
}

func (c *Client) probeGatewayToken(tok string) (int, error) {
	ctx, cancel := context.WithTimeout(context.Background(), verifyProbeTimeout)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, c.gatewayBaseURL()+"/v1/devices", nil)
	if err != nil {
		return 0, err
	}
	req.Header.Set("Authorization", "Bearer "+tok)
	resp, err := gatewayHTTP.Do(req)
	if err != nil {
		return 0, err
	}
	defer resp.Body.Close()
	_, _ = io.Copy(io.Discard, resp.Body)
	return resp.StatusCode, nil
}

func (c *Client) loginDirectLocked(account, password string) (string, error) {
	body, _ := json.Marshal(map[string]string{
		"account":  account,
		"password": password,
	})
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, c.gatewayBaseURL()+"/v1/auth/login", bytes.NewReader(body))
	if err != nil {
		return "", err
	}
	req.Header.Set("Content-Type", "application/json")

	resp, err := gatewayHTTP.Do(req)
	if err != nil {
		return "", fmt.Errorf("B 端网关登录请求失败: %w", err)
	}
	defer resp.Body.Close()
	raw, _ := io.ReadAll(resp.Body)
	if resp.StatusCode != http.StatusOK {
		return "", fmt.Errorf("%s B 端网关登录失败 (HTTP %d): %s", consts.ErrCodeNotLoggedIn, resp.StatusCode, strings.TrimSpace(string(raw)))
	}

	var result struct {
		AccessToken  string `json:"access_token"`
		RefreshToken string `json:"refresh_token"`
		ExpiresIn    int    `json:"expires_in"`
		UID          string `json:"uid"`
	}
	if err := json.Unmarshal(raw, &result); err != nil {
		return "", fmt.Errorf("B 端网关登录响应解析失败: %w", err)
	}
	if result.AccessToken == "" {
		return "", fmt.Errorf("B 端网关登录返回空 access_token")
	}

	now := time.Now()
	c.mu.Lock()
	c.accessToken = result.AccessToken
	c.refreshToken = result.RefreshToken
	c.tokenUser = account
	c.tokenExpiry = computeGatewayExpiry(result.AccessToken, result.ExpiresIn, now)
	c.lastVerifiedAt = now
	c.cachedToken = result.AccessToken
	c.mu.Unlock()

	log.Printf("[gateway] B 端网关直连登录成功: uid=%s expires_in=%ds", result.UID, result.ExpiresIn)
	return result.AccessToken, nil
}

func (c *Client) refreshDirectLocked(account, rt string) (string, error) {
	body, _ := json.Marshal(map[string]string{
		"refresh_token": rt,
	})
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, c.gatewayBaseURL()+"/v1/auth/refresh", bytes.NewReader(body))
	if err != nil {
		return "", err
	}
	req.Header.Set("Content-Type", "application/json")

	resp, err := gatewayHTTP.Do(req)
	if err != nil {
		return "", fmt.Errorf("B 端网关刷新请求失败: %w", err)
	}
	defer resp.Body.Close()
	raw, _ := io.ReadAll(resp.Body)
	if resp.StatusCode != http.StatusOK {
		log.Printf("[gateway] B 端网关 refresh 失败 (HTTP %d)，将回退重登", resp.StatusCode)
		return "", fmt.Errorf("B 端网关刷新失败 (HTTP %d): %s", resp.StatusCode, strings.TrimSpace(string(raw)))
	}

	var result struct {
		AccessToken  string `json:"access_token"`
		RefreshToken string `json:"refresh_token"`
		ExpiresIn    int    `json:"expires_in"`
	}
	if err := json.Unmarshal(raw, &result); err != nil {
		return "", fmt.Errorf("B 端网关刷新响应解析失败: %w", err)
	}
	if result.AccessToken == "" {
		return "", fmt.Errorf("B 端网关刷新返回空 access_token")
	}

	now := time.Now()
	c.mu.Lock()
	c.accessToken = result.AccessToken
	if result.RefreshToken != "" {
		c.refreshToken = result.RefreshToken
	}
	c.tokenUser = account
	c.tokenExpiry = computeGatewayExpiry(result.AccessToken, result.ExpiresIn, now)
	c.lastVerifiedAt = now
	c.cachedToken = result.AccessToken
	c.mu.Unlock()

	log.Printf("[gateway] B 端网关 token 刷新成功: expires_in=%ds", result.ExpiresIn)
	return result.AccessToken, nil
}
