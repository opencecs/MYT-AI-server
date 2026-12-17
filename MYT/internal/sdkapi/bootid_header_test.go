package sdkapi

import (
	"net/http"
	"net/http/httptest"
	"net/url"
	"strconv"
	"sync"
	"testing"

	apiv3 "cnb.cool/openmyt/myt-sdk-golang/api/v3"
)

func TestShouldAttachRefreshBootIDHeader(t *testing.T) {
	cases := []struct {
		method string
		path   string
		want   bool
	}{
		{"POST", "/android/start", true},
		{"POST", "/android/restart", true},
		{"POST", "/android/switchImage", true},
		{"POST", "/android/change-image", true},
		{"POST", "/android/switchModel", true},
		{"POST", "/android/move", true},
		{"POST", "/android", true},
		{"PUT", "/android", true},
		{"POST", "/android/import?name=ct1", true},
		{"POST", "/android/importLocal", true},
		{"POST", "/android/importLegacy", true},
		{"POST", "/android/importByUrl", true},
		{"POST", "/android/modifyInfo", true},
		// V2 容器路径
		{"POST", "/androidV2", true},
		{"PUT", "/androidV2", true},
		{"POST", "/androidV2/switchImage", true},
		{"POST", "/androidV2/change-image", true},
		{"POST", "/androidV2/move", true},
		{"POST", "/androidV2/import?filename=a.tar.gz", true},
		{"POST", "/androidV2/importLocal", true},
		{"POST", "/macvlan", true},
		{"PUT", "/macvlan", true},
		{"POST", "/mytMacvlan", true},
		{"PUT", "/mytMacvlan", true},
		// 公网透传前缀归一化
		{"POST", "/v1/devices/dev-123/passthrough/android/restart", true},
		{"POST", "/v1/devices/dev-123/passthrough/android/start", true},
		{"POST", "/v1/devices/dev-123/passthrough/android/importLocal", true},
		{"PUT", "/v1/devices/dev-123/passthrough/android", true},
		{"POST", "/v1/devices/dev-123/passthrough/androidV2", true},
		{"PUT", "/v1/devices/dev-123/passthrough/androidV2", true},
		{"POST", "/v1/devices/dev-123/passthrough/androidV2/switchImage", true},
		{"POST", "/v1/devices/dev-123/passthrough/androidV2/change-image", true},
		{"POST", "/v1/devices/dev-123/passthrough/androidV2/move", true},
		{"POST", "/v1/devices/dev-123/passthrough/androidV2/import", true},
		{"POST", "/v1/devices/dev-123/passthrough/androidV2/importLocal", true},
		{"GET", "/v1/devices/dev-123/passthrough/android", false},
		{"POST", "/v1/devices/dev-123/passthrough/android/stop", false},
		// 非开机/重启操作不带头
		{"POST", "/android/stop", false},
		{"GET", "/android", false},
		{"GET", "/androidV2", false},
		{"DELETE", "/android?name=ct1", false},
		{"DELETE", "/androidV2?name=ct1", false},
		{"POST", "/mytVpc/addRule", false},
	}

	for _, tc := range cases {
		if got := shouldAttachRefreshBootIDHeader(tc.method, tc.path); got != tc.want {
			t.Errorf("shouldAttachRefreshBootIDHeader(%q, %q) = %v, want %v", tc.method, tc.path, got, tc.want)
		}
	}
}

func TestBootIDHeaderInjectionEndToEnd(t *testing.T) {
	t.Cleanup(func() { SetRefreshBootID(false) })

	type capturedReq struct {
		method string
		path   string
		header string
	}
	var mu sync.Mutex
	var captured []capturedReq

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		captured = append(captured, capturedReq{
			method: r.Method,
			path:   r.URL.Path,
			header: r.Header.Get(HeaderRefreshBootID),
		})
		mu.Unlock()
		w.Header().Set("Content-Type", "application/json")
		if r.Method == http.MethodGet && r.URL.Path == "/android" {
			_, _ = w.Write([]byte(`{"code":0,"message":"ok","data":{"count":0,"list":[]}}`))
			return
		}
		_, _ = w.Write([]byte(`{"code":0,"message":"ok","data":{}}`))
	}))
	defer srv.Close()

	u, err := url.Parse(srv.URL)
	if err != nil {
		t.Fatal(err)
	}
	port, err := strconv.Atoi(u.Port())
	if err != nil {
		t.Fatal(err)
	}

	popLast := func() capturedReq {
		t.Helper()
		mu.Lock()
		defer mu.Unlock()
		if len(captured) == 0 {
			t.Fatal("未收到预期的 HTTP 请求")
		}
		last := captured[len(captured)-1]
		captured = captured[:len(captured)-1]
		return last
	}

	localClient := NewClient("127.0.0.1")
	localClient.BaseURL = srv.URL
	localClient.v3 = apiv3.New(
		"127.0.0.1",
		apiv3.WithPort(port),
		apiv3.WithHTTPClient(&http.Client{Transport: deviceRoundTripper}),
	)

	publicClient := NewPublicClient("dev-123", "tok", "")
	publicClient.BaseURL = srv.URL

	// 1. 开关关闭时：开机/重启均不附带头
	SetRefreshBootID(false)
	if err := localClient.StartAndroid("ct-01"); err != nil {
		t.Fatalf("StartAndroid err: %v", err)
	}
	if req := popLast(); req.header != "" {
		t.Fatalf("关闭开关后 StartAndroid 不应带 %s，got %q", HeaderRefreshBootID, req.header)
	}

	if err := localClient.RestartAndroid("ct-01"); err != nil {
		t.Fatalf("RestartAndroid(v3) err: %v", err)
	}
	if req := popLast(); req.header != "" {
		t.Fatalf("关闭开关后 RestartAndroid(v3) 不应带 %s，got %q", HeaderRefreshBootID, req.header)
	}

	// 2. 开关开启时：开机/重启/重置/切机型/移动/公网透传均带 X-Myt-Refresh-Bootid: 1
	SetRefreshBootID(true)

	checkReceivesHeader := func(name string, fn func() error, wantPath string) {
		t.Helper()
		if err := fn(); err != nil {
			t.Fatalf("%s err: %v", name, err)
		}
		req := popLast()
		if req.path != wantPath {
			t.Fatalf("%s path = %q, want %q", name, req.path, wantPath)
		}
		if req.header != "1" {
			t.Fatalf("%s 应附带 %s=1，got %q", name, HeaderRefreshBootID, req.header)
		}
	}

	checkReceivesHeader("StartAndroid", func() error { return localClient.StartAndroid("ct-01") }, "/android/start")
	checkReceivesHeader("RestartAndroid(v3)", func() error { return localClient.RestartAndroid("ct-01") }, "/android/restart")
	checkReceivesHeader("RestartAndroid(public)", func() error { return publicClient.RestartAndroid("ct-01") }, "/v1/devices/dev-123/passthrough/android/restart")
	checkReceivesHeader("ResetAndroid", func() error { return localClient.ResetAndroid("ct-01", true) }, "/android")
	checkReceivesHeader("SwitchModel", func() error { return localClient.SwitchModel(SwitchModelOptions{Name: "ct-01", ModelID: "1"}) }, "/android/switchModel")
	checkReceivesHeader("MoveAndroid", func() error { return localClient.MoveAndroid("ct-01", 2) }, "/android/move")

	// 3. 非开机/重启接口（Stop / List）开启开关时也不带头
	if err := localClient.StopAndroid("ct-01"); err != nil {
		t.Fatalf("StopAndroid err: %v", err)
	}
	if req := popLast(); req.header != "" {
		t.Fatalf("StopAndroid 不应带 %s，got %q", HeaderRefreshBootID, req.header)
	}

	if _, err := localClient.ListAndroids(); err != nil {
		t.Fatalf("ListAndroids err: %v", err)
	}
	if req := popLast(); req.header != "" {
		t.Fatalf("ListAndroids 不应带 %s，got %q", HeaderRefreshBootID, req.header)
	}
}
