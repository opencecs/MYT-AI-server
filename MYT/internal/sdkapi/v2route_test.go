package sdkapi

import (
	"encoding/json"
	"strings"
	"testing"
)

// TestV2EnvelopeOk 验证 v2 成功信封形态：{code:0, message, data?}——
// parseMutationResponse/parseAPIResponse 与前端 deviceFetch 都按此判定。
func TestV2EnvelopeOk(t *testing.T) {
	if got := string(v2EnvelopeOk(nil)); got != `{"code":0,"message":"success"}` {
		t.Fatalf("nil data envelope unexpected: %s", got)
	}
	raw := v2EnvelopeOk(map[string]any{"id": "abc"})
	var m map[string]any
	if err := json.Unmarshal(raw, &m); err != nil {
		t.Fatalf("envelope not json: %v", err)
	}
	if m["code"].(float64) != 0 || m["message"] != "success" {
		t.Fatalf("envelope fields unexpected: %v", m)
	}
	if d, ok := m["data"].(map[string]any); !ok || d["id"] != "abc" {
		t.Fatalf("envelope data unexpected: %v", m["data"])
	}
}

// TestV2AnyConvert 验证宽松类型转换：前端 indexNum/分辨率字段 number 与 string
// 双形态并存。
func TestV2AnyConvert(t *testing.T) {
	cases := []struct {
		in      any
		wantInt int
		wantStr string
	}{
		{float64(3), 3, "3"},
		{"720", 720, "720"},
		{" 1152 ", 1152, " 1152 "},
		{nil, 0, ""},
		{true, 0, ""},
	}
	for _, tc := range cases {
		if got := anyToInt(tc.in); got != tc.wantInt {
			t.Fatalf("anyToInt(%v) = %d, want %d", tc.in, got, tc.wantInt)
		}
		if got := anyToString(tc.in); got != tc.wantStr {
			t.Fatalf("anyToString(%v) = %q, want %q", tc.in, got, tc.wantStr)
		}
	}
	// json.Number 形态
	n := json.Number("42")
	if anyToInt(n) != 42 || anyToString(n) != "42" {
		t.Fatalf("json.Number convert unexpected: %d %q", anyToInt(n), anyToString(n))
	}
}

// TestV2RequireOpsGuard 未注入 v2Ops 时派发必须明确报错（不允许静默退化 81）。
func TestV2RequireOpsGuard(t *testing.T) {
	c := NewV2Client("10.0.0.1", 0)
	_, err := c.v2Dispatch("POST", "/android/start", []byte(`{"name":"x"}`))
	if err == nil || !strings.Contains(err.Error(), "未注入") {
		t.Fatalf("expected 未注入 error, got %v", err)
	}
}

// TestV2ClientHasDefaultUsernameForAuth 验证 NewV2Client 初始化了 Username，
// 确保开启 8000 密码认证时 v2PassthroughVpc 能发送正确的 Basic Auth 头。
func TestV2ClientHasDefaultUsernameForAuth(t *testing.T) {
	c := NewV2Client("10.0.0.1", 0)
	c.SetPassword("123456")
	c.SetV2HostType("p1_10")
	if c.Username != DeviceUser {
		t.Fatalf("Username=%q want %q", c.Username, DeviceUser)
	}
	if c.v2HostType != "p1_10" {
		t.Fatalf("v2HostType=%q want p1_10", c.v2HostType)
	}
}
