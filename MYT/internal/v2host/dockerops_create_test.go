package v2host

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strconv"
	"strings"
	"testing"
)

func TestBuildCreatePayloadBridgeExposesTopLevelPorts(t *testing.T) {
	c := NewClient()
	payload, err := c.buildCreatePayload(context.Background(), "192.0.2.164", CreateContainerRequest{
		Name:     "test_6_1",
		Index:    6,
		ImageURL: "registry.cn-guangzhou.aliyuncs.com/mytos/dobox:Q10_base_202508291202",
	}, "/mmc/data/test/data:/data")
	if err != nil {
		t.Fatalf("buildCreatePayload failed: %v", err)
	}

	raw, err := json.Marshal(payload)
	if err != nil {
		t.Fatalf("marshal payload failed: %v", err)
	}
	var parsed struct {
		ExposedPorts map[string]json.RawMessage `json:"ExposedPorts"`
		Config       map[string]json.RawMessage `json:"Config"`
		Labels       map[string]string          `json:"Labels"`
		HostConfig   struct {
			PortBindings map[string][]struct {
				HostPort string `json:"HostPort"`
			} `json:"PortBindings"`
		} `json:"HostConfig"`
	}
	if err := json.Unmarshal(raw, &parsed); err != nil {
		t.Fatalf("unmarshal payload failed: %v", err)
	}
	if len(parsed.Config) != 0 {
		t.Fatalf("Docker /containers/create 不应包含顶层 Config 字段，实际=%v", parsed.Config)
	}
	if len(parsed.ExposedPorts) == 0 {
		t.Fatal("顶层 ExposedPorts 不能为空，否则 Docker 会忽略 HostConfig.PortBindings")
	}
	for port := range parsed.HostConfig.PortBindings {
		if _, ok := parsed.ExposedPorts[port]; !ok {
			t.Errorf("PortBindings 中的 %s 缺失对应的顶层 ExposedPorts 声明", port)
		}
	}
	for port, want := range map[string]string{
		"5555/tcp":  "5006",
		"9082/tcp":  "10020",
		"10000/tcp": "10018",
		"10006/tcp": "11061",
		"10007/udp": "11062",
	} {
		got := parsed.HostConfig.PortBindings[port]
		if len(got) != 1 || got[0].HostPort != want {
			t.Errorf("slot 6 %s HostPort=%+v want=%s", port, got, want)
		}
	}
	if parsed.Labels["shType"] != "no" || parsed.Labels["mytsdk_network"] != "bridge" {
		t.Errorf("unexpected labels: %+v", parsed.Labels)
	}
}

func TestBuildCreatePayloadBoardTypes(t *testing.T) {
	c := NewClient()

	// P1 板型：myt_p1 + /dev/video0 + b 252:* + 无 /dev/mali0 bind
	p1Payload, err := c.buildCreatePayload(context.Background(), "192.0.2.10", CreateContainerRequest{
		Name:      "p1_1_1",
		Index:     1,
		ImageURL:  "dobox:p1",
		BoardType: "p1_10",
	}, "/mmc/data/p1/data:/data")
	if err != nil {
		t.Fatalf("p1 buildCreatePayload failed: %v", err)
	}
	p1Cmd := p1Payload["Cmd"].([]string)
	if p1Cmd[0] != "androidboot.hardware=myt_p1" {
		t.Errorf("p1 hardware=%q want androidboot.hardware=myt_p1", p1Cmd[0])
	}
	p1HC := p1Payload["HostConfig"].(map[string]any)
	for _, b := range p1HC["Binds"].([]string) {
		if strings.Contains(b, "/dev/mali0") {
			t.Errorf("p1 should not bind /dev/mali0, got %v", p1HC["Binds"])
		}
	}
	p1Rules := strings.Join(p1HC["DeviceCgroupRules"].([]string), ",")
	if !strings.Contains(p1Rules, "b 252:* rmw") {
		t.Errorf("p1 cgroup rules=%q want b 252:* rmw", p1Rules)
	}

	// A1 板型：qcom_a1 + /dev/kgsl-3d0 + c 240:* + b 254:*
	a1Payload, err := c.buildCreatePayload(context.Background(), "192.0.2.11", CreateContainerRequest{
		Name:      "a1_1_1",
		Index:     1,
		ImageURL:  "dobox:a1",
		BoardType: "a1",
	}, "/mmc/data/a1/data:/data")
	if err != nil {
		t.Fatalf("a1 buildCreatePayload failed: %v", err)
	}
	a1Cmd := a1Payload["Cmd"].([]string)
	if a1Cmd[0] != "androidboot.hardware=qcom_a1" {
		t.Errorf("a1 hardware=%q want androidboot.hardware=qcom_a1", a1Cmd[0])
	}
	a1HC := a1Payload["HostConfig"].(map[string]any)
	a1Rules := strings.Join(a1HC["DeviceCgroupRules"].([]string), ",")
	if !strings.Contains(a1Rules, "c 240:* rmw") || !strings.Contains(a1Rules, "b 254:* rmw") {
		t.Errorf("a1 cgroup rules=%q missing c 240 / b 254", a1Rules)
	}
}

func TestRandomMacUniqueness(t *testing.T) {
	seen := make(map[string]bool, 64)
	for i := 0; i < 64; i++ {
		seen[randomMac()] = true
	}
	if len(seen) < 60 {
		t.Fatalf("randomMac entropy too low: only %d unique MACs in 64 calls", len(seen))
	}
}

func TestPullImageDirectNoCallbackDoesNotPanic(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte(`{"status":"Pull complete"}` + "\n"))
	}))
	defer srv.Close()

	u, _ := url.Parse(srv.URL)
	port, _ := strconv.Atoi(u.Port())
	c := NewClient()
	c.port = port

	if err := c.PullImageDirect(context.Background(), u.Hostname(), "dobox:test"); err != nil {
		t.Fatalf("PullImageDirect with 0 callbacks failed: %v", err)
	}
}

func TestStopContainerDirectUsesTQueryParam(t *testing.T) {
	var gotQuery string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotQuery = r.URL.RawQuery
		w.WriteHeader(http.StatusNoContent)
	}))
	defer srv.Close()

	u, _ := url.Parse(srv.URL)
	port, _ := strconv.Atoi(u.Port())
	c := NewClient()
	c.port = port

	if err := c.StopContainerDirect(context.Background(), u.Hostname(), "box1"); err != nil {
		t.Fatalf("StopContainerDirect failed: %v", err)
	}
	if gotQuery != "t=10" {
		t.Fatalf("stop query=%q want t=10", gotQuery)
	}
}

func TestParseStoppedMacvlanIPAndPluginExclusion(t *testing.T) {
	pluginCtr := ContainerInfo{
		Names:  []string{"/myt_plugin_1_test"},
		Labels: map[string]string{"myt_plugin_id": "1"},
	}
	if IsCloudPhone(pluginCtr) {
		t.Fatal("plugin container with myt_plugin_id should not be classified as cloud phone")
	}

	stoppedMacvlan := ContainerInfo{
		ID:     "cid1",
		Names:  []string{"/box_1_1"},
		State:  "exited",
		Labels: map[string]string{"idx": "1"},
		NetworkSettings: &NetworkSettingsJSON{
			Networks: map[string]NetworkEndpointJSON{
				"myt": {
					IPAddress:  "",
					IPAMConfig: &NetworkIPAMConfigJSON{IPv4Address: "192.0.2.99"},
				},
			},
		},
	}
	a := ToAndroidInfo(stoppedMacvlan, "dev1", "192.0.2.164")
	if a.NetworkName != "myt" || a.ContainerIP != "192.0.2.99" {
		t.Fatalf("stopped macvlan parsed network=%q ip=%q want myt / 192.0.2.99", a.NetworkName, a.ContainerIP)
	}
}
