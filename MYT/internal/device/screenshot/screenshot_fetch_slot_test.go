package screenshot

import (
	"context"
	"sync"
	"testing"
	"time"
)

func TestFetchSlotAsync_BypassesRealtimePausedAndResetsFailCount(t *testing.T) {
	s := NewService()
	s.SetContainerGetter(func() []ContainerTarget {
		return []ContainerTarget{
			{DeviceID: "d1", DeviceIP: "192.0.2.201", IndexNum: 2, InstanceID: "inst2"},
		}
	})
	s.SetOwnerSelectedDevices("host", []string{"d1"})
	s.SetTargetFetcher(func(context.Context, ContainerTarget) ([]byte, string, error) {
		return []byte("fresh-desktop-frame"), "image/jpeg", nil
	})

	// 模拟「截图时间=关闭」（realtimePaused=true）且开机期间已累积 FailCount=6 标为 offline
	s.SetPollIntervalSec(0, nil)
	s.mu.Lock()
	s.cache["192.0.2.201_2"] = &CacheItem{Status: "offline", FailCount: maxFailCount}
	s.mu.Unlock()

	var (
		mu       sync.Mutex
		notified map[string]int64
	)
	done := make(chan struct{})
	s.SetOnVersionsUpdated(func(changed map[string]int64) {
		mu.Lock()
		notified = changed
		mu.Unlock()
		select {
		case <-done:
		default:
			close(done)
		}
	})

	s.Start()
	defer s.Stop()

	s.FetchSlotAsync("192.0.2.201", 2)

	select {
	case <-done:
	case <-time.After(2 * time.Second):
		t.Fatal("FetchSlotAsync 未在超时内完成抓图并推送版本号")
	}

	mu.Lock()
	ver := notified["192.0.2.201_2"]
	mu.Unlock()
	if ver <= 0 {
		t.Fatalf("期望推送有效版本号，实际 %v", notified)
	}

	s.mu.RLock()
	item := s.cache["192.0.2.201_2"]
	s.mu.RUnlock()
	if item == nil || item.Status != "ok" || item.FailCount != 0 {
		t.Fatalf("缓存项应恢复 ok 且 FailCount=0，实际 %+v", item)
	}
}
