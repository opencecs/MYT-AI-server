package devicesvc

import (
	"net/http"
	"net/http/httptest"
	"net/url"
	"testing"

	"github.com/moyunteng/myt/internal/config"
	"github.com/moyunteng/myt/internal/device/screenshot"
)

func TestScreenshotWrapper_V2SerialResolutionAndInvalidate(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "image/jpeg")
		_, _ = w.Write([]byte("fake-jpeg-bytes"))
	}))
	defer srv.Close()

	u, err := url.Parse(srv.URL)
	if err != nil {
		t.Fatalf("parse url: %v", err)
	}
	hostIP := u.Hostname()
	hostPort := u.Port()

	cm := config.NewManager(t.TempDir())
	_ = cm.InitDirs()
	_ = cm.SetDeployMode("v2")
	cm.SetDeviceList([]config.DeviceCache{{
		DeviceID: "sn-v2-001",
		IP:       hostIP,
		Version:  "v2",
		State:    0,
	}})

	svc := screenshot.NewService()
	svc.SetContainerGetter(func() []screenshot.ContainerTarget {
		return []screenshot.ContainerTarget{{
			DeviceID: "sn-v2-001",
			DeviceIP: hostIP,
			IndexNum: 2,
			PortBindings: map[string][]config.PortBinding{
				"9082/tcp": {{HostIP: hostIP, HostPort: hostPort}},
			},
		}}
	})
	svc.SetSelectedDevices([]string{"sn-v2-001"})

	w := NewScreenshotServiceWrapper(svc)
	w.SetConfigManager(cm)

	// 1. GetScreenshot 传 V2 序列号应解析为真实 IP 并成功取图
	dataURL, err := w.GetScreenshot("sn-v2-001", 2)
	if err != nil || dataURL == "" {
		t.Fatalf("GetScreenshot(serial) 应命中并抓图: err=%v len=%d", err, len(dataURL))
	}
	if _, ok := svc.GetScreenshotVersions()[hostIP+"_2"]; !ok {
		t.Fatalf("缓存 key 应以真实 IP 为前缀")
	}

	// 2. invalidateDevice(hostIP, true) 应同时清缓存并撤除序列号选择集，后续普通轮询不再重建缓存
	removed := w.invalidateDevice(hostIP, true)
	if len(removed) != 1 || removed[0] != hostIP+"_2" {
		t.Fatalf("invalidateDevice 返回异常: %v", removed)
	}
	svc.RefreshNow()
	if vers := svc.GetScreenshotVersions(); len(vers) != 0 {
		t.Fatalf("撤除选择后轮询不应重建该设备缓存: %v", vers)
	}
}
