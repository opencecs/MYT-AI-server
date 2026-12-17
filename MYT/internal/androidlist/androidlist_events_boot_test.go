package androidlist

import (
	"sync"
	"testing"

	"github.com/moyunteng/myt/internal/config"
	"github.com/moyunteng/myt/internal/eventws"
)

func TestOnBootAndRenameAndStatsEvents_ScreenshotAndStatusSync(t *testing.T) {
	cm := config.NewManager(t.TempDir())
	cm.SetAndroidList([]config.AndroidInfo{
		{
			ID: "e55611a4", Name: "slot_1", DeviceID: "d1",
			IP: "192.0.2.201", IndexNum: 1, Status: "starting",
		},
	})
	svc := NewService(cm)

	type shotEv struct {
		ip         string
		idx        int
		invalidate bool
		fetch      bool
	}
	var (
		mu   sync.Mutex
		evs  []shotEv
	)
	svc.SetScreenshotEventCallback(func(ip string, idx int, inv, fetch bool) {
		mu.Lock()
		evs = append(evs, shotEv{ip: ip, idx: idx, invalidate: inv, fetch: fetch})
		mu.Unlock()
	})

	// 1. 老 SDK 用容器名发 boot/ready → 状态翻 running 且触发不清旧图的单槽位抓图
	svc.OnBootEvent("d1", &eventws.EventFrame{Event: "boot", Action: "ready"},
		eventws.BootEventData{ContainerID: "slot_1"}, "running")
	if got := cm.GetAndroidsByDevice("d1")[0].Status; got != "running" {
		t.Fatalf("boot/ready 后状态应为 running，实际 %q", got)
	}
	mu.Lock()
	if len(evs) != 1 || evs[0].ip != "192.0.2.201" || evs[0].idx != 1 || evs[0].invalidate || !evs[0].fetch {
		t.Fatalf("boot/ready 应触发 invalidate=false,fetch=true 单槽位抓图，实际 %+v", evs)
	}
	mu.Unlock()

	// 2. container/rename 原地改名
	svc.OnContainerEvent("d1", "192.0.2.201:8000",
		&eventws.EventFrame{Event: "container", Action: "rename"},
		eventws.ContainerEventData{ContainerID: "e55611a4", Name: "slot_1_renamed"})
	if got := cm.GetAndroidsByDevice("d1")[0].Name; got != "slot_1_renamed" {
		t.Fatalf("rename 后名称应为 slot_1_renamed，实际 %q", got)
	}

	// 3. WS 健康门控：WS 健康设备调用 RefreshDevicesIfNeeded 不发起 HTTP 查询
	svc.SetWSHealthyChecker(func(id string) bool { return id == "d1" })
	if !svc.IsWSHealthy("d1") || svc.IsWSHealthy("d2") {
		t.Fatal("IsWSHealthy 判定异常")
	}
	if failed := svc.RefreshDevicesIfNeeded([]string{"d1"}); len(failed) != 0 {
		t.Fatalf("WS 健康设备应跳过 HTTP 查询，实际 failed=%v", failed)
	}
}
