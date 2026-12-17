// Package mytagent MYT Agent 远程网关接入层：网关鉴权（session JWT 续期轮换）、
// 双 WS 连接信息下发与 HTTP/ASR 代理，供前端直连网关。
package mytagent

import (
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/moyunteng/myt/internal/auth"
	"github.com/moyunteng/myt/internal/config"
	"github.com/moyunteng/myt/internal/consts"
	"github.com/wailsapp/wails/v3/pkg/application"
)

// MytAgentService MYT Agent 远程服务接入层。
//
// 鉴权：调 Agent 网关 /api/ai/login（账号密码）拿网关签发的 session JWT，
// 该 JWT 用于 WS/HTTP 调智能体网关接口。网关只认它自己签发的 session_token。
type MytAgentService struct {
	cm         *config.Manager
	app        *application.App
	client     *http.Client
	paymentSvc PaymentSource // 预留（账号密码来源），当前不使用

	mu           sync.RWMutex
	sessionToken string // 网关签发的 session JWT（15 分钟有效）
	refreshToken string // 续期 token（7 天有效，一次性轮换）
	uid          string
	tokenAt      time.Time
	tokenExp     time.Time // JWT payload 中的真实 exp（防服务端复用的旧 JWT 剩余寿命不足 10min）
	refreshMu    sync.Mutex // 串行化 refresh（refresh_token 一次性，防并发烧掉）
}

// AgentConnInfo 前端连接 MYT Agent 所需的信息
type AgentConnInfo struct {
	BaseURL      string `json:"baseUrl"`
	WsURL        string `json:"wsUrl"`
	EventsURL    string `json:"eventsUrl"`
	SessionToken string `json:"sessionToken"`
	UID          string `json:"uid"`
}

// NewMytAgentService 创建 MYT Agent 网关接入服务。
func NewMytAgentService(cm *config.Manager) *MytAgentService {
	return &MytAgentService{
		cm:     cm,
		client: &http.Client{Timeout: 30 * time.Second},
	}
}

// SetApp 注入 Wails 应用实例。
func (s *MytAgentService) SetApp(app *application.App) { s.app = app }

// SetPaymentService 注入授权服务（提供统一鉴权 token）。
func (s *MytAgentService) SetPaymentService(p PaymentSource) { s.paymentSvc = p }

// GetAuthCredentials 返回魔云腾账号密码（供 cloudapi 网关登录复用）
func (s *MytAgentService) GetAuthCredentials() (string, string) {
	return s.cm.GetAuthCredentials()
}

// tokenRefreshBuffer 与 myt-cloud 网关一致：距 JWT 真实 exp 不足 2 分钟即提前续期。
const tokenRefreshBuffer = 2 * time.Minute

// parseJWTExpiry 解析 JWT payload 的 exp 字段（Unix 秒）。非 JWT 或解析失败返回零值。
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

func computeTokenExp(tok string, now time.Time) time.Time {
	if exp := parseJWTExpiry(tok); !exp.IsZero() {
		return exp
	}
	return now.Add(10 * time.Minute)
}

func (s *MytAgentService) isTokenValidLocked(now time.Time) bool {
	if s.sessionToken == "" {
		return false
	}
	if !s.tokenExp.IsZero() {
		return now.Add(tokenRefreshBuffer).Before(s.tokenExp)
	}
	return now.Sub(s.tokenAt) < 10*time.Minute
}

// ensureToken 返回有效的网关 session JWT。
// 按 JWT 真实 exp 提前 2 分钟续期；过期先用 refresh_token 续期（/api/ai/refresh），
// refresh 失败或无 refresh 时回退账号密码重登。
func (s *MytAgentService) ensureToken() (string, error) {
	now := time.Now()
	s.mu.RLock()
	valid := s.isTokenValidLocked(now)
	tok := s.sessionToken
	s.mu.RUnlock()
	if valid {
		return tok, nil
	}

	// 串行续期：refresh_token 一次性，防并发烧掉
	s.refreshMu.Lock()
	defer s.refreshMu.Unlock()

	now = time.Now()
	s.mu.RLock()
	valid = s.isTokenValidLocked(now)
	tok = s.sessionToken
	rt := s.refreshToken
	s.mu.RUnlock()
	if valid {
		return tok, nil
	}
	return s.refreshOrReloginLocked(rt, tok)
}

// ForceRefreshToken 收到 B 端网关 401 时强制失效旧 token 并重新续期/重登。
// 并发去重：若已有其他协程换出了与 staleToken 不同的新 token，直接复用；
// 若 staleToken 是 5 秒内刚刚换出来的（如 50 台设备的 8000 密码同时 401），不触发续期风暴。
func (s *MytAgentService) ForceRefreshToken(staleToken string) (string, error) {
	s.refreshMu.Lock()
	defer s.refreshMu.Unlock()

	now := time.Now()
	s.mu.RLock()
	cur := s.sessionToken
	rt := s.refreshToken
	age := now.Sub(s.tokenAt)
	valid := s.isTokenValidLocked(now)
	s.mu.RUnlock()

	if cur != "" && cur != staleToken && valid {
		return cur, nil
	}
	if cur != "" && cur == staleToken && age < 5*time.Second && valid {
		return cur, nil
	}
	return s.refreshOrReloginLocked(rt, cur)
}

func (s *MytAgentService) refreshOrReloginLocked(rt, oldTok string) (string, error) {
	if rt != "" {
		if newTok, _, err := s.refresh(rt, oldTok); err == nil && newTok != "" {
			return newTok, nil
		}
	}
	uname, pwd := s.cm.GetAuthCredentials()
	if uname == "" || pwd == "" {
		return "", auth.ErrNotLoggedIn
	}
	if err := s.login(uname, pwd); err != nil {
		return "", err
	}
	s.mu.RLock()
	tok := s.sessionToken
	s.mu.RUnlock()
	return tok, nil
}

// refresh 调 POST /api/ai/refresh 用 refresh_token 换新 session_token + 新 refresh_token。
func (s *MytAgentService) refresh(refreshToken, oldSessionToken string) (string, string, error) {
	body, _ := json.Marshal(map[string]string{"refresh_token": refreshToken})
	req, err := http.NewRequest(http.MethodPost, consts.AgentGatewayURL+"/api/ai/refresh", strings.NewReader(string(body)))
	if err != nil {
		return "", "", err
	}
	req.Header.Set("Content-Type", "application/json")
	if oldSessionToken != "" {
		req.Header.Set("Authorization", "Bearer "+oldSessionToken)
	}
	resp, err := s.client.Do(req)
	if err != nil {
		return "", "", fmt.Errorf("MYT Agent 续期请求失败: %w", err)
	}
	defer resp.Body.Close()
	respBody, _ := io.ReadAll(resp.Body)
	if resp.StatusCode != 200 {
		return "", "", fmt.Errorf("MYT Agent 续期失败 (HTTP %d)", resp.StatusCode)
	}
	var result struct {
		OK           bool   `json:"ok"`
		Error        string `json:"error"`
		SessionToken string `json:"session_token"`
		RefreshToken string `json:"refresh_token"`
	}
	if err := json.Unmarshal(respBody, &result); err != nil {
		return "", "", fmt.Errorf("MYT Agent 续期响应解析失败: %w", err)
	}
	if !result.OK || result.SessionToken == "" {
		if result.Error != "" {
			return "", "", fmt.Errorf("MYT Agent 续期失败: %s", result.Error)
		}
		return "", "", fmt.Errorf("MYT Agent 续期失败")
	}
	now := time.Now()
	s.mu.Lock()
	s.sessionToken = result.SessionToken
	if result.RefreshToken != "" {
		s.refreshToken = result.RefreshToken
	}
	s.tokenAt = now
	s.tokenExp = computeTokenExp(result.SessionToken, now)
	s.mu.Unlock()
	return result.SessionToken, result.RefreshToken, nil
}

// login 调 Agent 网关 /api/ai/login 登录网关，拿网关签发的 session JWT。
func (s *MytAgentService) login(username, password string) error {
	body, _ := json.Marshal(map[string]string{"username": username, "password": password})
	resp, err := s.client.Post(consts.AgentGatewayURL+"/api/ai/login", "application/json", strings.NewReader(string(body)))
	if err != nil {
		return fmt.Errorf("MYT Agent 登录请求失败: %w", err)
	}
	defer resp.Body.Close()

	respBody, _ := io.ReadAll(resp.Body)
	if resp.StatusCode != 200 {
		return fmt.Errorf("MYT Agent 登录失败 (HTTP %d)", resp.StatusCode)
	}

	var result struct {
		OK           bool   `json:"ok"`
		Message      string `json:"message"`
		UID          string `json:"uid"`
		SessionToken string `json:"session_token"`
		RefreshToken string `json:"refresh_token"`
	}
	if err := json.Unmarshal(respBody, &result); err != nil {
		return fmt.Errorf("MYT Agent 登录响应解析失败: %w", err)
	}
	if !result.OK {
		return fmt.Errorf("MYT Agent 登录失败: %s", result.Message)
	}
	if result.SessionToken == "" {
		return fmt.Errorf("MYT Agent 登录返回空 token")
	}

	now := time.Now()
	s.mu.Lock()
	s.sessionToken = result.SessionToken
	s.refreshToken = result.RefreshToken
	s.uid = result.UID
	s.tokenAt = now
	s.tokenExp = computeTokenExp(result.SessionToken, now)
	s.mu.Unlock()

	return nil
}

// GetConnectionInfo 返回前端连接 MYT Agent 的信息（自动登录/刷新网关 session JWT）
func (s *MytAgentService) GetConnectionInfo() (*AgentConnInfo, error) {
	tok, err := s.ensureToken()
	if err != nil {
		return nil, err
	}
	s.mu.RLock()
	uid := s.uid
	s.mu.RUnlock()
	return s.buildConnInfo(tok, uid), nil
}

// GetSessionToken 返回当前网关 session JWT（供 cloudapi 适配层等复用）。
func (s *MytAgentService) GetSessionToken() (string, error) {
	return s.ensureToken()
}

func (s *MytAgentService) buildConnInfo(token, uid string) *AgentConnInfo {
	base := consts.AgentGatewayURL
	// 按基址 scheme 推导 WS scheme（https→wss，http→ws）。
	wsBase := strings.Replace(base, "http://", "ws://", 1)
	if strings.HasPrefix(base, "https://") {
		wsBase = strings.Replace(base, "https://", "wss://", 1)
	}
	return &AgentConnInfo{
		BaseURL:      base,
		WsURL:        wsBase + "/ws?token=" + token,
		EventsURL:    wsBase + "/events?token=" + token,
		SessionToken: token,
		UID:          uid,
	}
}

// --- HTTP/WS 代理方法已拆分到 mytagent_service_proxy.go ---
// HttpProxy / HttpProxyBlob / AsrRecognize / HttpProxyUpload
