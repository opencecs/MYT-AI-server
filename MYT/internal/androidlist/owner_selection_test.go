package androidlist

import (
	"errors"
	"testing"
	"time"

	"github.com/moyunteng/myt/internal/config"
)

// TestRefreshDevicesNowAlwaysQueriesOfflineDevices 每次显式刷新都查询，
// 不受 owner 同集合去重、设备离线标记和后台退避影响。
func TestRefreshDevicesNowAlwaysQueriesOfflineDevices(t *testing.T) {
	cm := config.NewManager(t.TempDir())
	cm.SetDeviceList([]config.DeviceCache{
		{DeviceID: "d1", IP: "", State: 1},
		{DeviceID: "d2", IP: "", State: 1},
	})
	svc := NewService(cm)
	calls := make([]string, 0, 3)
	svc.SetPublicListAndroids(func(deviceID string) ([]config.AndroidInfo, error) {
		calls = append(calls, deviceID)
		return []config.AndroidInfo{{ID: "c-" + deviceID, DeviceID: deviceID}}, nil
	})
	svc.SetSelectedDevicesForOwner("host", []string{"d1"})
	svc.SetSelectedDevicesForOwner("host", []string{"d1"})
	if len(calls) != 0 {
		t.Fatal("owner 同集合设置不应查询")
	}
	if failed := svc.RefreshDevicesNow([]string{"d1"}); len(failed) != 0 {
		t.Fatalf("强制查询不应跳过离线设备: %v", failed)
	}
	if failed := svc.RefreshDevicesNow([]string{"d1"}); len(failed) != 0 {
		t.Fatalf("重复强制查询应照常执行: %v", failed)
	}
	if len(calls) != 2 || calls[0] != "d1" || calls[1] != "d1" {
		t.Fatalf("每次显式刷新必须真查: %v", calls)
	}
	if got := svc.selectedIDsSnapshot(); len(got) != 1 || !got["d1"] {
		t.Fatalf("owner 查询范围应保留: %v", got)
	}
}

func TestRefreshDevicesNowReturnsFailure(t *testing.T) {
	cm := config.NewManager(t.TempDir())
	cm.SetDeviceList([]config.DeviceCache{{DeviceID: "d1", State: 1}})
	svc := NewService(cm)
	svc.SetPublicListAndroids(func(string) ([]config.AndroidInfo, error) {
		return nil, errors.New("offline")
	})
	start := time.Now()
	failed := svc.RefreshDevicesNow([]string{"d1"})
	if len(failed) != 1 || failed[0] != "d1" {
		t.Fatalf("失败标识应返回调用方: %v", failed)
	}
	if time.Since(start) > time.Second {
		t.Fatal("测试查询不应出现后台退避等待")
	}
}
