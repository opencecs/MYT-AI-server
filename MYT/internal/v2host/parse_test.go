package v2host

import (
	"context"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strconv"
	"testing"
)

func TestSlotIndex(t *testing.T) {
	cases := []struct {
		name string
		c    ContainerInfo
		want int
	}{
		{"label优先", ContainerInfo{Names: []string{"/myt_9"}, Labels: map[string]string{"idx": "3"}}, 3},
		{"名称末段", ContainerInfo{Names: []string{"/myt_12"}}, 12},
		{"三段式名称", ContainerInfo{Names: []string{"/1791449530041_4_1"}}, 4},
		{"dc中段带端口", ContainerInfo{Names: []string{"/sn_4_2-30001"}}, 4},
		{"无坑位", ContainerInfo{Names: []string{"/myt"}}, 0},
		{"末段非数字", ContainerInfo{Names: []string{"/myt_abc"}}, 0},
		{"空名称", ContainerInfo{}, 0},
	}
	for _, tc := range cases {
		if got := slotIndex(tc.c); got != tc.want {
			t.Errorf("%s: slotIndex=%d want=%d", tc.name, got, tc.want)
		}
	}
}

func TestToAndroidInfo(t *testing.T) {
	c := ContainerInfo{
		ID:     "abc123def456",
		Names:  []string{"/T_5"},
		Image:  "myt:latest",
		State:  "running",
		Status: "Up 2 hours",
		Ports: []PortJSON{
			{PrivatePort: 9082, PublicPort: 19082, Type: "tcp"},
			{PrivatePort: 10000, PublicPort: 20000, Type: "tcp"},
			{PrivatePort: 10001, PublicPort: 20001, Type: "udp"},
			{PrivatePort: 22, Type: "tcp"}, // 未发布，应被过滤
		},
	}
	a := ToAndroidInfo(c, "host1", "192.168.1.10")
	if a.ID != "abc123def456" || a.Name != "T_5" || a.Status != "running" {
		t.Fatalf("基础字段映射错误: %+v", a)
	}
	if a.IndexNum != 5 || a.DeviceID != "host1" || a.IP != "192.168.1.10" {
		t.Fatalf("坑位/归属映射错误: %+v", a)
	}
	if len(a.PortBindings) != 3 {
		t.Fatalf("端口映射条数=%d want=3", len(a.PortBindings))
	}
	if pb := a.PortBindings["9082/tcp"]; len(pb) != 1 || pb[0].HostPort != "19082" {
		t.Fatalf("9082/tcp 映射错误: %+v", a.PortBindings["9082/tcp"])
	}
	if _, ok := a.PortBindings["22/tcp"]; ok {
		t.Fatalf("未发布端口不应进映射")
	}
}

func TestToAndroidInfo_MacvlanNetwork(t *testing.T) {
	c := ContainerInfo{
		ID:    "macvlan1",
		Names: []string{"/1791449530041_6_1"},
		State: "running",
		NetworkSettings: &NetworkSettingsJSON{
			Networks: map[string]NetworkEndpointJSON{
				"bridge": {IPAddress: "172.17.0.5"},
				"myt":    {IPAddress: "192.0.2.99"},
			},
		},
	}
	a := ToAndroidInfo(c, "host1", "192.0.2.164")
	if a.IndexNum != 6 {
		t.Fatalf("IndexNum=%d want=6", a.IndexNum)
	}
	if a.NetworkName != "myt" || a.ContainerIP != "192.0.2.99" {
		t.Fatalf("macvlan 网络提取错误: NetworkName=%q ContainerIP=%q", a.NetworkName, a.ContainerIP)
	}
}

func TestContainerName(t *testing.T) {
	if got := containerName(ContainerInfo{Names: []string{"/x", "/y"}}); got != "x" {
		t.Fatalf("containerName=%q want=x", got)
	}
}

// ListCloudPhones 全量拉回 + IsCloudPhone 过滤：dc 建的无 idx 容器靠命名兜底
// 识别、myt_sdk/随机名容器必须排除（164 主机实测：957 容器中 9 台云机 + myt_sdk
// + 大量随机名残留容器，label filter 会漏检无 idx 云机）。
func TestListCloudPhones(t *testing.T) {
	var srv *httptest.Server
	srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/containers/json" {
			http.NotFound(w, r)
			return
		}
		if r.URL.Query().Get("all") != "1" {
			t.Errorf("必须 all=1（含已停止容器）: %s", r.URL.RawQuery)
		}
		w.Write([]byte(`[
			{"Id":"a1","Names":["/host_3_1"],"Labels":{"idx":"3"},"State":"running","Ports":[{"PrivatePort":9082,"PublicPort":11001,"Type":"tcp"}]},
			{"Id":"a2","Names":["/1791449530041_1_1"],"Labels":{},"State":"exited","Ports":[]},
			{"Id":"a3","Names":["/myt_sdk"],"Labels":{"myt_plugin_name":"myt_sdk"},"State":"running","Ports":[]},
			{"Id":"a4","Names":["/hungry_pare"],"State":"created","Ports":[]}
		]`))
	}))
	defer srv.Close()

	c := NewClient()
	c.port = portOfURL(srv.URL)
	got, err := c.ListCloudPhones(context.Background(), hostOfURL(srv.URL))
	if err != nil {
		t.Fatalf("ListCloudPhones: %v", err)
	}
	if len(got) != 2 {
		t.Fatalf("云机数=%d want=2（_3_1 命名 + dobox 命名，排除 myt_sdk/随机名）", len(got))
	}
	if got[0].ID != "a1" || got[1].ID != "a2" {
		t.Fatalf("过滤结果错误: %v", got)
	}
}

// --- 测试辅助：从 httptest URL 提取端口/主机（Client 的 port 字段可注入） ---

func portOfURL(raw string) int {
	u, _ := url.Parse(raw)
	n, _ := strconv.Atoi(u.Port())
	return n
}

func hostOfURL(raw string) string {
	u, _ := url.Parse(raw)
	return u.Hostname()
}
