package screenshot

import (
	"context"
	"sync"
	"testing"
)

// TestInvalidateSlotBlocksInFlightFetch 验证在途抓图期间触发 InvalidateSlot 时，
// 稍后返回的旧帧必须被丢弃，不得重新写回缓存或产生新版本。
func TestInvalidateSlotBlocksInFlightFetch(t *testing.T) {
	s := NewService()
	s.ctx, s.cancel = context.WithCancel(context.Background())
	defer s.cancel()

	started := make(chan struct{})
	release := make(chan struct{})
	imgOld := []byte("\xff\xd8\xff\xe0old-frame-bytes")
	imgNew := []byte("\xff\xd8\xff\xe0new-frame-bytes")

	var mu sync.Mutex
	callNum := 0
	s.SetTargetFetcher(func(ctx context.Context, target ContainerTarget) ([]byte, string, error) {
		mu.Lock()
		callNum++
		n := callNum
		mu.Unlock()
		if n == 1 {
			close(started)
			<-release
			return imgOld, "image/jpeg", nil
		}
		return imgNew, "image/jpeg", nil
	})

	target := ContainerTarget{
		DeviceID:   "dev-1",
		DeviceIP:   "10.0.0.1",
		IndexNum:   1,
		InstanceID: "inst-1",
	}
	key := "10.0.0.1_1"

	var wg sync.WaitGroup
	var oldBefore, oldAfter int64
	var oldItem *CacheItem
	wg.Add(1)
	go func() {
		defer wg.Done()
		oldBefore, oldAfter, oldItem = s.fetchSingleForGeneration(target, key, false, 0)
	}()

	// 等待第 1 次抓图真正进入在途状态后，触发槽位失效
	<-started
	s.InvalidateSlot("10.0.0.1", 1)
	close(release)
	wg.Wait()

	if oldBefore != oldAfter || oldItem != nil {
		t.Fatalf("expected in-flight fetch to be discarded after InvalidateSlot, got before=%d after=%d item=%v", oldBefore, oldAfter, oldItem)
	}
	if vers := s.GetScreenshotVersions(); len(vers) != 0 {
		t.Fatalf("expected cache empty after discarded in-flight fetch, got %v", vers)
	}

	// 失效之后新发起的抓图应当正常落库并产生新版本
	before2, after2, item2 := s.fetchSingleForGeneration(target, key, false, 0)
	if before2 == after2 || item2 == nil || after2 == 0 {
		t.Fatalf("expected post-invalidate fetch to succeed, got before=%d after=%d item=%v", before2, after2, item2)
	}
}

// TestInvalidateDeviceBlocksOnlyTargetDeviceInFlight 验证 InvalidateDevice 只阻断目标设备的在途抓图，
// 不误伤其他设备的并发抓图。
func TestInvalidateDeviceBlocksOnlyTargetDeviceInFlight(t *testing.T) {
	s := NewService()
	s.ctx, s.cancel = context.WithCancel(context.Background())
	defer s.cancel()

	started1 := make(chan struct{})
	started2 := make(chan struct{})
	release := make(chan struct{})
	img := []byte("\xff\xd8\xff\xe0frame")

	s.SetTargetFetcher(func(ctx context.Context, target ContainerTarget) ([]byte, string, error) {
		if target.DeviceIP == "10.0.0.1" {
			close(started1)
		} else {
			close(started2)
		}
		<-release
		return img, "image/jpeg", nil
	})

	t1 := ContainerTarget{DeviceID: "d1", DeviceIP: "10.0.0.1", IndexNum: 1, InstanceID: "i1"}
	t2 := ContainerTarget{DeviceID: "d2", DeviceIP: "10.0.0.2", IndexNum: 1, InstanceID: "i2"}

	var wg sync.WaitGroup
	wg.Add(2)
	go func() { defer wg.Done(); s.fetchSingleForGeneration(t1, "10.0.0.1_1", false, 0) }()
	go func() { defer wg.Done(); s.fetchSingleForGeneration(t2, "10.0.0.2_1", false, 0) }()

	<-started1
	<-started2
	s.InvalidateDevice("10.0.0.1")
	close(release)
	wg.Wait()

	vers := s.GetScreenshotVersions()
	if vers["10.0.0.1_1"] != 0 {
		t.Fatalf("expected invalidated device fetch discarded, got version=%d", vers["10.0.0.1_1"])
	}
	if vers["10.0.0.2_1"] == 0 {
		t.Fatalf("expected unaffected device fetch stored, got version=0")
	}
}

// TestClearCacheBlocksInFlightFetch 验证 ClearCache 能阻断清缓存前发起的在途抓图。
func TestClearCacheBlocksInFlightFetch(t *testing.T) {
	s := NewService()
	s.ctx, s.cancel = context.WithCancel(context.Background())
	defer s.cancel()

	started := make(chan struct{})
	release := make(chan struct{})
	s.SetTargetFetcher(func(ctx context.Context, target ContainerTarget) ([]byte, string, error) {
		close(started)
		<-release
		return []byte("\xff\xd8\xff\xe0frame"), "image/jpeg", nil
	})

	target := ContainerTarget{DeviceID: "d1", DeviceIP: "10.0.0.1", IndexNum: 1, InstanceID: "i1"}
	var wg sync.WaitGroup
	wg.Add(1)
	go func() { defer wg.Done(); s.fetchSingleForGeneration(target, "10.0.0.1_1", false, 0) }()

	<-started
	s.ClearCache()
	close(release)
	wg.Wait()

	if vers := s.GetScreenshotVersions(); len(vers) != 0 {
		t.Fatalf("expected cache empty after ClearCache during in-flight fetch, got %v", vers)
	}
}
