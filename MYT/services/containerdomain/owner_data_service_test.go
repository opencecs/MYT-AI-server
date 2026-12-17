package containerdomain

import (
	"context"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strconv"
	"testing"
	"time"

	"github.com/moyunteng/myt/internal/androidlist"
	"github.com/moyunteng/myt/internal/config"
	"github.com/moyunteng/myt/internal/device/screenshot"
)

func TestContainerDomainsInitializeFromShared(t *testing.T) {
	cm := config.NewManager(t.TempDir())
	cm.SetAndroidList([]config.AndroidInfo{{
		ID: "cached", DeviceID: "d1", Tags: []string{"A"}, Profile: &config.AndroidProfile{Country: "CN"},
	}})
	domains := NewContainerDomains(cm)
	for _, owner := range []string{OwnerHost, OwnerMaintenance} {
		got := domains.GetAndroidListForOwner(owner)
		if len(got) != 1 || got[0].ID != "cached" {
			t.Fatalf("%s 未继承启动缓存: %+v", owner, got)
		}
		got[0].Tags[0] = "changed"
		got[0].Profile.Country = "US"
		if again := domains.GetAndroidListForOwner(owner); again[0].Tags[0] != "A" || again[0].Profile.Country != "CN" {
			t.Fatalf("%s 缓存读取共享引用", owner)
		}
	}
}

func TestContainerDomainsFanOutDoesNotMutateInput(t *testing.T) {
	cm := config.NewManager(t.TempDir())
	domains := NewContainerDomains(cm)
	seed := []config.AndroidInfo{{ID: "c1", DeviceID: "d1", IP: "10.0.0.1", ContainerIP: "172.1.0.2", Status: "running"}}
	domains.ReplaceAndroidListForDevice("d1", seed)
	input := []config.DeviceAndroidResult{{DeviceID: "d1", Androids: []config.AndroidInfo{{
		ID: "c1", DeviceID: "d1", ContainerIP: "172.1.0.2", Status: "running",
	}}}}
	domains.MergeAndroidList(input, time.Now().Add(-time.Second))
	if input[0].Androids[0].IP != "" {
		t.Fatal("fan-out 修改了调用方输入")
	}
	for _, owner := range []string{OwnerShared, OwnerHost, OwnerMaintenance} {
		var got []config.AndroidInfo
		if owner == OwnerShared {
			got = cm.GetAndroidList()
		} else {
			got = domains.GetAndroidListForOwner(owner)
		}
		if len(got) != 1 || got[0].IP != "10.0.0.1" {
			t.Fatalf("%s 未独立继承地址: %+v", owner, got)
		}
	}
}

func TestOwnerDataReadAndScreenshotSharing(t *testing.T) {
	cm := config.NewManager(t.TempDir())
	domains := NewContainerDomains(cm)
	wrapper := NewOwnerDataServiceWrapper(domains, androidlist.NewService(domains))
	domains.ReplaceAndroidListForDevice("d1", []config.AndroidInfo{{ID: "c1", DeviceID: "d1"}})
	if !reflect.DeepEqual(wrapper.GetAndroidList(OwnerHost), cm.GetAndroidList()) {
		t.Fatal("写入应立即可见")
	}
	if got := wrapper.GetAndroidList("shared"); got != nil {
		t.Fatal("新 API 不允许 shared owner")
	}
	if got := wrapper.GetAndroidList("bad"); got != nil {
		t.Fatal("未知 owner 应返回 nil")
	}
	// host 与 maintenance 独立选择集在单实例内并集抓图、互不误清
	wrapper.SetSelectedDevices(OwnerHost, []string{"h"})
	wrapper.SetSelectedDevices(OwnerMaintenance, []string{"m"})
	wrapper.sharedShot.SetContainerGetter(func() []screenshot.ContainerTarget {
		return []screenshot.ContainerTarget{
			{DeviceID: "h", DeviceIP: "10.0.0.1", IndexNum: 1, InstanceID: "h1"},
			{DeviceID: "m", DeviceIP: "10.0.0.2", IndexNum: 1, InstanceID: "m1"},
		}
	})
	wrapper.sharedShot.SetTargetFetcher(func(context.Context, screenshot.ContainerTarget) ([]byte, string, error) {
		return []byte("img"), "image/jpeg", nil
	})
	wrapper.sharedShot.RefreshNow(true)
	if got := len(wrapper.GetScreenshotVersions(OwnerHost)); got != 2 {
		t.Fatalf("共享单实例应按并集抓图(2)，实际 %d", got)
	}
	// 删除单个设备 h 不得误清 m 的选择集
	wrapper.InvalidateAllDevices("h", true)
	wrapper.sharedShot.ClearCache()
	wrapper.sharedShot.RefreshNow(true)
	vers := wrapper.GetScreenshotVersions(OwnerMaintenance)
	if len(vers) != 1 || vers["10.0.0.2_1"] == 0 {
		t.Fatalf("删除单个设备 h 后 m 仍应继续抓图，实际 %v", vers)
	}
}

func seedScreenshot(t *testing.T, shot *screenshot.Service, prefix string) {
	t.Helper()
	shot.SetSelectedDevices(nil)
	shot.SetContainerGetter(func() []screenshot.ContainerTarget {
		return []screenshot.ContainerTarget{{DeviceID: prefix, DeviceIP: prefix, IndexNum: 1, InstanceID: "seed"}}
	})
	shot.SetSelectedDevices([]string{prefix})
	shot.SetTargetFetcher(func(context.Context, screenshot.ContainerTarget) ([]byte, string, error) {
		return []byte("old-image"), "image/jpeg", nil
	})
	shot.RefreshNow()
	if len(shot.GetScreenshotVersions()) != 1 {
		t.Fatal("截图预置失败")
	}
}

func newScreenshotDomainsFixture(t *testing.T) (*config.Manager, *screenshot.Service, *OwnerDataServiceWrapper) {
	t.Helper()
	cm := config.NewManager(t.TempDir())
	domains := NewContainerDomains(cm)
	shared := screenshot.NewService()
	owners := NewOwnerDataServiceWrapper(domains, androidlist.NewService(domains))
	owners.SetSharedScreenshot(shared)
	return cm, shared, owners
}

func TestScreenshotOperationInvalidatesSharedCache(t *testing.T) {
	_, shared, owners := newScreenshotDomainsFixture(t)
	seedScreenshot(t, shared, "10.0.0.1")
	shared.SetSelectedDevices(nil)
	owners.InvalidateAllSlots("10.0.0.1", 1)
	if len(shared.GetScreenshotVersions()) != 0 || len(owners.GetScreenshotVersions(OwnerHost)) != 0 {
		t.Fatal("失效操作未清共享截图缓存")
	}
}

func TestOwnerScreenshotHTTPSharedRoute(t *testing.T) {
	cm := config.NewManager(t.TempDir())
	wrapper := NewOwnerDataServiceWrapper(NewContainerDomains(cm), nil)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "image/jpeg")
		_, _ = w.Write([]byte("owner-image"))
	}))
	defer srv.Close()
	port := strconv.Itoa(srv.Listener.Addr().(*net.TCPAddr).Port)
	target := screenshot.ContainerTarget{
		DeviceID: "dev", DeviceIP: "127.0.0.1", IndexNum: 1,
		PortBindings: map[string][]config.PortBinding{"9082/tcp": {{HostPort: port}}},
	}
	wrapper.sharedShot.SetContainerGetter(func() []screenshot.ContainerTarget { return []screenshot.ContainerTarget{target} })
	wrapper.SetSelectedDevices(OwnerHost, []string{"dev"})
	wrapper.sharedShot.Start()
	wrapper.sharedShot.RefreshNow(true)
	wrapper.sharedShot.Stop()
	req := httptest.NewRequest(http.MethodGet, "/host/127.0.0.1_1?v=1", nil)
	res := httptest.NewRecorder()
	wrapper.ServeHTTP(res, req)
	body, _ := io.ReadAll(res.Body)
	if res.Code != http.StatusOK || string(body) != "owner-image" {
		t.Fatalf("host HTTP 应命中共享缓存: code=%d body=%q", res.Code, body)
	}
	// 共享缓存架构下 maintenance 与 host 复用同一份缓存，避免重复抓图与双份内存
	res = httptest.NewRecorder()
	wrapper.ServeHTTP(res, httptest.NewRequest(http.MethodGet, "/maintenance/127.0.0.1_1?v=1", nil))
	if res.Code != http.StatusOK {
		t.Fatalf("maintenance 应复用共享缓存: %d", res.Code)
	}
	res = httptest.NewRecorder()
	wrapper.ServeHTTP(res, httptest.NewRequest(http.MethodGet, "/shared/127.0.0.1_1", nil))
	if res.Code != http.StatusNotFound {
		t.Fatalf("新 HTTP 路由不得接受 shared: %d", res.Code)
	}
}
