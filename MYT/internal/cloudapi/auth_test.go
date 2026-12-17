package cloudapi

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"
	"time"
)

func TestDirectAuthAndVerifyOrRefresh(t *testing.T) {
	var mu sync.Mutex
	var loginCalls, refreshCalls, listCalls int
	validToken := "tok-v1"
	validRT := "rt-v1"
	refreshMustFail := false

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		defer mu.Unlock()
		switch r.URL.Path {
		case "/v1/auth/login":
			loginCalls++
			validToken = "tok-login-" + string(rune('0'+loginCalls))
			validRT = "rt-login-" + string(rune('0'+loginCalls))
			_ = json.NewEncoder(w).Encode(map[string]any{
				"access_token":  validToken,
				"refresh_token": validRT,
				"expires_in":    900,
				"uid":           "u1",
			})
		case "/v1/auth/refresh":
			refreshCalls++
			if refreshMustFail {
				w.WriteHeader(http.StatusUnauthorized)
				_, _ = w.Write([]byte(`{"code":"E_UNAUTHORIZED"}`))
				return
			}
			validToken = "tok-ref-" + string(rune('0'+refreshCalls))
			validRT = "rt-ref-" + string(rune('0'+refreshCalls))
			_ = json.NewEncoder(w).Encode(map[string]any{
				"access_token":  validToken,
				"refresh_token": validRT,
				"expires_in":    900,
			})
		case "/v1/devices":
			listCalls++
			if r.Header.Get("Authorization") != "Bearer "+validToken {
				w.WriteHeader(http.StatusUnauthorized)
				_, _ = w.Write([]byte(`{"code":"E_UNAUTHORIZED"}`))
				return
			}
			_ = json.NewEncoder(w).Encode(map[string]any{
				"devices": []map[string]any{{"device_id": "d1", "online": true}},
				"total":   1,
			})
		case "/v1/devices/d1/passthrough/info/device":
			// 模拟设备 8000 密码错（即使 B 端 token 有效也返回 401）
			w.WriteHeader(http.StatusUnauthorized)
			_, _ = w.Write([]byte(`{"code":61,"message":"Authentication Failed"}`))
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(srv.Close)

	c := NewClient()
	restore := c.SetBaseURLForTest(srv.URL)
	t.Cleanup(restore)
	c.SetCredentialsFn(func() (string, string) { return "alice", "secret" })

	// 1. 首次拉列表触发直连登录 + /v1/devices 200
	devs, total, err := c.ListDevicesWithTotal()
	if err != nil || total != 1 || len(devs) != 1 {
		t.Fatalf("ListDevicesWithTotal failed: devs=%v total=%d err=%v", devs, total, err)
	}
	tok1 := c.AccessToken()

	// 2. 健康记忆窗口（10s）内遇到设备 8000 的 401：VerifyOrRefresh 零额外 HTTP、零 refresh 轮换
	_, status, err := c.DeviceAction("GET", "/passthrough/info/device", "d1", nil, "wrong-pwd")
	if err != nil || status != http.StatusUnauthorized {
		t.Fatalf("DeviceAction expected 401, got status=%d err=%v", status, err)
	}
	mu.Lock()
	if refreshCalls != 0 || listCalls != 1 {
		mu.Unlock()
		t.Fatalf("健康窗口内设备 8000 401 不应触发 refresh 或额外探活: refresh=%d list=%d", refreshCalls, listCalls)
	}
	mu.Unlock()

	// 3. 超过健康记忆窗口后，B 端 token 仍有效：探活一次 /v1/devices 200，仍不触发 refresh
	c.mu.Lock()
	c.lastVerifiedAt = time.Now().Add(-30 * time.Second)
	c.mu.Unlock()
	gotTok, err := c.VerifyOrRefresh(tok1)
	if err != nil || gotTok != tok1 {
		t.Fatalf("B 端 token 探活 200 时应原样返回且不轮换: got=%q want=%q err=%v", gotTok, tok1, err)
	}
	mu.Lock()
	if refreshCalls != 0 || listCalls != 2 {
		mu.Unlock()
		t.Fatalf("探活 200 后不应 refresh: refresh=%d list=%d", refreshCalls, listCalls)
	}
	// 4. 模拟服务端把旧 token 吊销：探活 401 → 真正执行 refresh 换出新 token
	validToken = "revoked-on-server"
	mu.Unlock()
	c.mu.Lock()
	c.lastVerifiedAt = time.Now().Add(-30 * time.Second)
	c.mu.Unlock()
	tok2, err := c.VerifyOrRefresh(tok1)
	if err != nil || tok2 == tok1 || tok2 == "" {
		t.Fatalf("B 端 token 真失效后应刷新出新 token: tok2=%q err=%v", tok2, err)
	}
	mu.Lock()
	if refreshCalls != 1 {
		mu.Unlock()
		t.Fatalf("应触发 1 次 refresh，实际 %d", refreshCalls)
	}
	// 5. 模拟 refresh 也 401：自动回退直连 /v1/auth/login 重登
	validToken = "revoked-again"
	refreshMustFail = true
	mu.Unlock()
	c.mu.Lock()
	c.lastVerifiedAt = time.Now().Add(-30 * time.Second)
	c.mu.Unlock()
	tok3, err := c.VerifyOrRefresh(tok2)
	if err != nil || tok3 == tok2 || tok3 == "" {
		t.Fatalf("refresh 失败后应回退重登换出新 token: tok3=%q err=%v", tok3, err)
	}
	mu.Lock()
	if loginCalls != 2 {
		mu.Unlock()
		t.Fatalf("应回退重登 1 次（总 login=2），实际 %d", loginCalls)
	}
	mu.Unlock()
}
