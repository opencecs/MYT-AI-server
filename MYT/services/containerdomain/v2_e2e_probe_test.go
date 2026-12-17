package containerdomain

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/moyunteng/myt/internal/config"
	"github.com/moyunteng/myt/internal/device/screenshot"
)

// TestV2ScreenshotE2EProbe v2 截图端到端探针（「全部加载中」回归排查）：
// 设备表 v2 条目 + owner host 容器 + 真 screenshot.Service（httptest 假 9082 图源），
// 验证「targets → 抓图 → 版本号」全链产出非空版本号。断在中间任何一环，versions 为空。
func TestV2ScreenshotE2EProbe(t *testing.T) {
	img := []byte("ÿØÿàFAKEJPEG")
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "image/jpeg")
		w.Write(img)
	}))
	defer srv.Close()
	srvAddr := srv.Listener.Addr().String() // 127.0.0.1:port
	idx := len(srvAddr) - 1
	for idx > 0 && srvAddr[idx-1] != ':' {
		idx--
	}
	host, port := srvAddr[:idx-1], srvAddr[idx:]

	cm := config.NewManager(t.TempDir())
	_ = cm.InitDirs()
	if err := cm.SetDeployMode("v2"); err != nil {
		t.Fatalf("SetDeployMode: %v", err)
	}
	cm.SetDeviceList([]config.DeviceCache{{
		DeviceID: "sn-e2e", IP: host, Version: "v2", State: 0,
	}})
	domains := NewContainerDomains(cm)
	domains.ReplaceAndroidListForDevice("sn-e2e", []config.AndroidInfo{{
		ID: "ctr-e2e", DeviceID: "sn-e2e", IP: host,
		Status: "running", IndexNum: 3,
		PortBindings: map[string][]config.PortBinding{
			"9082/tcp": {{HostIP: host, HostPort: port}},
		},
	}})
	store, _ := domains.ownerStore(OwnerHost)

	shot := screenshot.NewService()
	shot.SetContainerGetter(func() []screenshot.ContainerTarget {
		return ScreenshotTargets(cm, store)
	})
	shot.SetSelectedDevices([]string{"sn-e2e"})
	shot.Start()
	defer shot.Stop()

	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		versions := shot.GetScreenshotVersions()
		if len(versions) > 0 {
			t.Logf("全链 OK: versions=%v", versions)
			return
		}
		time.Sleep(100 * time.Millisecond)
	}
	versions := shot.GetScreenshotVersions()
	t.Fatalf("5s 内无截图版本号（全链断点）: targets=%d versions=%v",
		len(ScreenshotTargets(cm, store)), fmt.Sprintf("%v", versions))
}
