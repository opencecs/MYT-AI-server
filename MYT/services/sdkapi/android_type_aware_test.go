package sdkapi

import (
	"context"
	"encoding/json"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"reflect"
	"sync"
	"testing"

	"github.com/moyunteng/myt/internal/config"
	sdkapi "github.com/moyunteng/myt/internal/sdkapi"
)

func TestIsV2ImageType(t *testing.T) {
	cases := []struct {
		raw  string
		want bool
	}{
		{"V2", true},
		{"v2", true},
		{" V2 ", true},
		{"V3", false},
		{"v3", false},
		{"", false},
		{"V1", false},
	}
	for _, tc := range cases {
		if got := isV2ImageType(tc.raw); got != tc.want {
			t.Errorf("isV2ImageType(%q) = %v, want %v", tc.raw, got, tc.want)
		}
	}
}

func TestIsV2ImageInstance_ModesAndTypes(t *testing.T) {
	cm := config.NewManager(t.TempDir())
	cm.SetDeployMode("local")
	cm.UpsertDevice(config.DeviceCache{
		DeviceID: "dev-201",
		IP:       "192.0.2.201",
	})
	cm.SetAndroidList([]config.AndroidInfo{
		{DeviceID: "dev-201", IP: "192.0.2.201", Name: "sim_v3", AndroidType: "V3"},
		{DeviceID: "dev-201", IP: "192.0.2.201", Name: "box_v2", AndroidType: "V2"},
		{DeviceID: "dev-201", IP: "192.0.2.201", Name: "legacy_empty", AndroidType: ""},
	})

	svc := NewSdkApiServiceWrapper(nil)
	svc.SetConfigManager(cm)

	if svc.isV2ImageInstance("192.0.2.201", "sim_v3") {
		t.Fatal("V3 模拟器不应被判定为 V2 容器")
	}
	if !svc.isV2ImageInstance("192.0.2.201", "box_v2") {
		t.Fatal("V2 容器应被判定为 V2")
	}
	if svc.isV2ImageInstance("192.0.2.201", "legacy_empty") {
		t.Fatal("空 androidType 老固件不应被判定为 V2")
	}
	if svc.isV2ImageInstance("192.0.2.201", "unknown") {
		t.Fatal("未知实例不应被判定为 V2")
	}

	// public 模式使用 device_id 作为 deviceIP 键（按部署模式隔离，写入 public 列表）
	cm.SetDeployMode("public")
	cm.UpsertDevice(config.DeviceCache{
		DeviceID: "dev-201",
		IP:       "dev-201",
	})
	cm.SetAndroidList([]config.AndroidInfo{
		{DeviceID: "dev-201", IP: "dev-201", Name: "sim_v3", AndroidType: "V3"},
		{DeviceID: "dev-201", IP: "dev-201", Name: "box_v2", AndroidType: "V2"},
	})
	if !svc.isV2ImageInstance("dev-201", "box_v2") {
		t.Fatal("public 模式下 V2 容器应命中 V2 判定")
	}
	if svc.isV2ImageInstance("dev-201", "sim_v3") {
		t.Fatal("public 模式下 V3 模拟器不应命中 V2 判定")
	}

	// v2 部署模式走超级 SDK，直接跳过（即便缓存里有 AndroidType="V2" 也不标记）
	cm.SetDeployMode("v2")
	cm.UpsertDevice(config.DeviceCache{
		DeviceID: "dev-201",
		IP:       "192.0.2.201",
	})
	cm.SetAndroidList([]config.AndroidInfo{
		{DeviceID: "dev-201", IP: "192.0.2.201", Name: "box_v2", AndroidType: "V2"},
	})
	if svc.isV2ImageInstance("192.0.2.201", "box_v2") {
		t.Fatal("v2 部署模式下应直接跳过 V2 镜像判型")
	}
}

func TestChangeImage_MixedV3AndV2Split(t *testing.T) {
	type reqRecord struct {
		path  string
		names []string
		image string
	}
	var mu sync.Mutex
	var records []reqRecord

	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		raw, _ := io.ReadAll(r.Body)
		var body struct {
			ContainerNames []string `json:"containerNames"`
			Image          string   `json:"image"`
		}
		_ = json.Unmarshal(raw, &body)
		mu.Lock()
		records = append(records, reqRecord{
			path:  r.URL.Path,
			names: body.ContainerNames,
			image: body.Image,
		})
		mu.Unlock()
		if r.URL.Path == "/android/change-image" {
			_, _ = io.WriteString(w, `{"code":0,"data":{"taskId":"task-v1","message":"v1 ok"}}`)
			return
		}
		_, _ = io.WriteString(w, `{"code":0,"data":{"taskId":"task-v2","message":"v2 ok"}}`)
	}))
	defer ts.Close()

	// 临时劫持 DeviceTransport.DialContext 将测试 IP 10.255.0.99:8000 路由到 httptest 服务器
	origDial := sdkapi.DeviceTransport.DialContext
	testAddr := ts.Listener.Addr().String()
	sdkapi.DeviceTransport.DialContext = func(ctx context.Context, network, addr string) (net.Conn, error) {
		if addr == "10.255.0.99:8000" {
			return (&net.Dialer{}).DialContext(ctx, network, testAddr)
		}
		return origDial(ctx, network, addr)
	}
	defer func() {
		sdkapi.DeviceTransport.DialContext = origDial
		sdkapi.DeviceTransport.CloseIdleConnections()
	}()

	cm := config.NewManager(t.TempDir())
	cm.SetDeployMode("local")
	cm.UpsertDevice(config.DeviceCache{DeviceID: "dev-99", IP: "10.255.0.99"})
	cm.SetAndroidList([]config.AndroidInfo{
		{DeviceID: "dev-99", IP: "10.255.0.99", Name: "sim_1", AndroidType: "V3"},
		{DeviceID: "dev-99", IP: "10.255.0.99", Name: "box_2", AndroidType: "V2"},
		{DeviceID: "dev-99", IP: "10.255.0.99", Name: "sim_3", AndroidType: "V3"},
		{DeviceID: "dev-99", IP: "10.255.0.99", Name: "box_4", AndroidType: "V2"},
	})

	svc := NewSdkApiServiceWrapper(nil)
	svc.SetConfigManager(cm)

	tid, msg, err := svc.ChangeImage("10.255.0.99", []string{"sim_1", "box_2", "sim_3", "box_4"}, "reg/new:latest")
	if err != nil {
		t.Fatalf("ChangeImage mixed failed: %v", err)
	}
	if tid != "task-v1,task-v2" {
		t.Fatalf("taskID = %q, want %q", tid, "task-v1,task-v2")
	}
	if msg != "v1 ok; v2 ok" {
		t.Fatalf("msg = %q, want %q", msg, "v1 ok; v2 ok")
	}
	if len(records) != 2 {
		t.Fatalf("expected 2 requests (V1 + V2), got %d: %+v", len(records), records)
	}
	if records[0].path != "/android/change-image" || !reflect.DeepEqual(records[0].names, []string{"sim_1", "sim_3"}) {
		t.Fatalf("first request = %+v, want /android/change-image [sim_1 sim_3]", records[0])
	}
	if records[1].path != "/androidV2/change-image" || !reflect.DeepEqual(records[1].names, []string{"box_2", "box_4"}) {
		t.Fatalf("second request = %+v, want /androidV2/change-image [box_2 box_4]", records[1])
	}
}
