package mytagent

import (
	"encoding/base64"
	"encoding/json"
	"testing"
	"time"
)

func makeTestJWT(t *testing.T, exp time.Time) string {
	t.Helper()
	hdr := base64.RawURLEncoding.EncodeToString([]byte(`{"alg":"HS256","typ":"JWT"}`))
	payloadBytes, err := json.Marshal(map[string]any{
		"sub": "u1",
		"exp": exp.Unix(),
	})
	if err != nil {
		t.Fatal(err)
	}
	payload := base64.RawURLEncoding.EncodeToString(payloadBytes)
	return hdr + "." + payload + ".sig"
}

func TestParseJWTExpiryAndTokenValidation(t *testing.T) {
	now := time.Now().Truncate(time.Second)

	// 1. 正常 JWT：能准确解析 exp
	exp := now.Add(15 * time.Minute)
	tok := makeTestJWT(t, exp)
	got := parseJWTExpiry(tok)
	if !got.Equal(exp) {
		t.Fatalf("parseJWTExpiry(%s) = %v, want %v", tok, got, exp)
	}

	// 2. 临近过期的 JWT（剩余 90s < 2min 提前窗口）：即便刚刚拿到（tokenAt=now），也必须判定无效
	nearTok := makeTestJWT(t, now.Add(90*time.Second))
	s := &MytAgentService{
		sessionToken: nearTok,
		tokenAt:      now,
		tokenExp:     computeTokenExp(nearTok, now),
	}
	if s.isTokenValidLocked(now) {
		t.Fatalf("剩余不足 %v 的 JWT 不应被视为有效缓存", tokenRefreshBuffer)
	}

	// 3. 剩余充足的 JWT（剩余 10min > 2min 提前窗口）：判定有效
	farTok := makeTestJWT(t, now.Add(10*time.Minute))
	s.sessionToken = farTok
	s.tokenAt = now
	s.tokenExp = computeTokenExp(farTok, now)
	if !s.isTokenValidLocked(now) {
		t.Fatalf("剩余 10 分钟的 JWT 应被视为有效缓存")
	}

	// 4. 非 JWT 字符串：按 10 分钟兜底，不会 panic
	if got := parseJWTExpiry("opaque-token"); !got.IsZero() {
		t.Fatalf("非 JWT 字符串应返回零值，实际 %v", got)
	}
	fallbackExp := computeTokenExp("opaque-token", now)
	if !fallbackExp.Equal(now.Add(10 * time.Minute)) {
		t.Fatalf("非 JWT 兜底过期时间错误: got %v want %v", fallbackExp, now.Add(10*time.Minute))
	}
}
