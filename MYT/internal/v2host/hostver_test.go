package v2host

import (
	"net/http"
	"net/http/httptest"
	"net/url"
	"testing"
	"time"
)

// TestGetHostFirmwareVersion 用 httptest 模拟 81 接口验证解析与容错分支
// （实测样例：{"code":200,"msg":"QL-r1q-2026.v0.8.9.202611020224-v2"}）。
func TestGetHostFirmwareVersion(t *testing.T) {
	cases := []struct {
		name   string
		body   string
		status int
		want   string
	}{
		{"成功", `{"code":200,"msg":"QL-r1q-2026.v0.8.9.202611020224-v2"}`, 200, "QL-r1q-2026.v0.8.9.202611020224-v2"},
		{"code=0 也视为成功", `{"code":0,"msg":"QL-q1-2026.v0.8.9-v3"}`, 200, "QL-q1-2026.v0.8.9-v3"},
		{"code 异常返回空串", `{"code":500,"msg":"err"}`, 200, ""},
		{"msg 为空返回空串", `{"code":200,"msg":""}`, 200, ""},
		{"非 JSON 返回空串", `not json`, 200, ""},
		{"HTTP 404 返回空串", `404 page`, 404, ""},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.URL.Path != "/get_host_ver/127.0.0.1" {
					t.Errorf("路径错误: %s", r.URL.Path)
				}
				w.WriteHeader(tc.status)
				_, _ = w.Write([]byte(tc.body))
			}))
			defer srv.Close()
			c := NewClient()
			c.sdkPort = portOf(srv)
			if got := c.GetHostFirmwareVersion("127.0.0.1"); got != tc.want {
				t.Errorf("got %q, want %q", got, tc.want)
			}
		})
	}
}

// TestFirmwareVersionViaSDK 用 httptest 模拟 8000 /info（信封 code/message/data）
// 验证降级通道解析与容错分支（实机样例：
// {"code":0,"message":"OK","data":{"status":"ok","firmwareVersion":"QL-...-0721"}}）。
func TestFirmwareVersionViaSDK(t *testing.T) {
	cases := []struct {
		name   string
		body   string
		status int
		want   string
	}{
		{"成功", `{"code":0,"message":"OK","data":{"status":"ok","currentVersion":"3","deviceId":"x","firmwareVersion":"QL-r1q-2026.v0.8.8.202608110721"}}`, 200, "QL-r1q-2026.v0.8.8.202608110721"},
		{"code 非零返回空串", `{"code":1,"message":"err","data":{"firmwareVersion":"QL-x"}}`, 200, ""},
		{"firmwareVersion 为空返回空串", `{"code":0,"message":"OK","data":{}}`, 200, ""},
		{"非 JSON 返回空串", `not json`, 200, ""},
		{"HTTP 404 返回空串", `404 page`, 404, ""},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.URL.Path != "/info" {
					t.Errorf("路径错误: %s", r.URL.Path)
				}
				w.WriteHeader(tc.status)
				_, _ = w.Write([]byte(tc.body))
			}))
			defer srv.Close()
			c := NewClient()
			// 8000 是固定端口，单测经本地 httptest 端口重定向验证解析逻辑
			srvURL := srv.URL
			c.sdkHC = &http.Client{Timeout: 5 * time.Second, Transport: redirectTransport(srvURL)}
			if got := c.FirmwareVersionViaSDK("127.0.0.1"); got != tc.want {
				t.Errorf("got %q, want %q", got, tc.want)
			}
		})
	}
}

// redirectTransport 把请求重定向到 httptest 服务器（8000 端口写死，单测用）。
func redirectTransport(srvURL string) http.RoundTripper {
	return roundTripFunc(func(req *http.Request) (*http.Response, error) {
		u, _ := url.Parse(srvURL)
		req.URL.Scheme, req.URL.Host = u.Scheme, u.Host
		return http.DefaultTransport.RoundTrip(req)
	})
}

type roundTripFunc func(*http.Request) (*http.Response, error)

func (f roundTripFunc) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

// TestWithGenSuffix 尾缀补齐规则（8000 降级串无 -vN → 补 UDP 代际标记）
func TestWithGenSuffix(t *testing.T) {
	cases := []struct {
		name    string
		version string
		gen     string
		want    string
	}{
		{"无尾缀补 v2", "QL-r1q-2026.v0.8.8.202608110721", "v2", "QL-r1q-2026.v0.8.8.202608110721-v2"},
		{"已有尾缀不追加", "QL-r1q-2026.v0.8.9.202611020224-v2", "v2", "QL-r1q-2026.v0.8.9.202611020224-v2"},
		{"已有尾缀 gen 不同不覆盖", "QL-x-v3", "v2", "QL-x-v3"},
		{"尾缀带非数字视为无尾缀", "QL-r1q-2026.v0.8.8-dev", "v2", "QL-r1q-2026.v0.8.8-dev-v2"},
		{"gen 为空返回空串", "QL-r1q-2026.v0.8.8.202608110721", "", ""},
		{"version 为空返回空串", "", "v2", ""},
		{"首尾空白被裁剪", "  QL-r1q-2026.v0.8.8  ", "v3", "QL-r1q-2026.v0.8.8-v3"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := WithGenSuffix(tc.version, tc.gen); got != tc.want {
				t.Errorf("got %q, want %q", got, tc.want)
			}
		})
	}
}

// TestHostGenMarker 代际标记提取（只认 "v2"/"v3" 短标记，真实固件串不算）
func TestHostGenMarker(t *testing.T) {
	cases := []struct {
		version, want string
	}{
		{"v2", "v2"},
		{"V2", "v2"},
		{" v2 ", "v2"},
		{"v10", "v10"},
		{"", ""},
		{"QL-r1q-2026.v0.8.9.202611020224-v2", ""}, // 已被 81 覆盖的真实固件串
		{"myt-sdk-go-v2", ""},                      // 非 vN 短标记
		{"vx", ""},
	}
	for _, tc := range cases {
		if got := HostGenMarker(tc.version); got != tc.want {
			t.Errorf("HostGenMarker(%q) = %q, want %q", tc.version, got, tc.want)
		}
	}
}
