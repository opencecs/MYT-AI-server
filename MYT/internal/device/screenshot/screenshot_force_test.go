package screenshot

import (
	"context"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

// TestForcePendingSurvivesCompetingPoll 覆盖旧轮置空闲后另一轮抢先启动的窗口：
// 旧轮补跑 CAS 失败时不得清掉 pending，须由抢先启动的在途轮结束后补跑。
func TestForcePendingSurvivesCompetingPoll(t *testing.T) {
	svc := newTestService(t, []ContainerTarget{{DeviceID: "d1", DeviceIP: "dev", IndexNum: 1, InstanceID: "one"}}, nil)
	firstStarted := make(chan struct{})
	secondStarted := make(chan struct{})
	releaseFirst := make(chan struct{})
	releaseSecond := make(chan struct{})
	var calls atomic.Int32
	svc.SetTargetFetcher(func(ctx context.Context, target ContainerTarget) ([]byte, string, error) {
		switch calls.Add(1) {
		case 1:
			close(firstStarted)
			<-releaseFirst
		case 2:
			close(secondStarted)
			<-releaseSecond
		}
		return []byte("image"), "image/jpeg", nil
	})

	firstDone := make(chan struct{})
	go func() { svc.RefreshNow(); close(firstDone) }()
	select {
	case <-firstStarted:
	case <-time.After(time.Second):
		t.Fatal("首轮未开始")
	}

	// 模拟强制刷新在首轮在途时登记 pending，以及旧 defer 刚置空闲、
	// 尚未来得及消费 pending 时，另一轮经 dispatchPoll 抢占 dispatching。
	svc.forceMu.Lock()
	svc.forcePending = true
	svc.forceMu.Unlock()
	atomic.StoreInt32(&svc.dispatching, 0)
	secondDone := make(chan struct{})
	go func() { svc.RefreshNow(); close(secondDone) }()
	select {
	case <-secondStarted:
	case <-time.After(time.Second):
		t.Fatal("竞争轮未启动")
	}
	close(releaseFirst)
	select {
	case <-firstDone:
	case <-time.After(time.Second):
		t.Fatal("首轮未结束")
	}
	close(releaseSecond)
	select {
	case <-secondDone:
	case <-time.After(time.Second):
		t.Fatal("竞争轮及其强制补跑未结束")
	}
	if got := calls.Load(); got != 3 {
		t.Fatalf("强制刷新 pending 被竞争轮吞掉：抓图轮数=%d，want 3", got)
	}
}

func TestForcedRefreshDuringPollUsesLatestSelection(t *testing.T) {
	svc := NewService()
	svc.ctx, svc.cancel = context.WithCancel(context.Background())
	t.Cleanup(svc.cancel)
	release := make(chan struct{})
	started := make(chan struct{})
	var once sync.Once
	svc.SetTargetFetcher(func(ctx context.Context, target ContainerTarget) ([]byte, string, error) {
		once.Do(func() { close(started) })
		<-release
		return []byte("image"), "image/jpeg", nil
	})
	svc.SetContainerGetter(func() []ContainerTarget {
		return []ContainerTarget{
			{DeviceID: "d1", DeviceIP: "dev", IndexNum: 1, InstanceID: "one"},
			{DeviceID: "d2", DeviceIP: "dev", IndexNum: 2, InstanceID: "two"},
		}
	})
	svc.SetSelectedDevices([]string{"d1"})
	var requests atomic.Int32
	svc.SetOnUpdated(func([]string) { requests.Add(1) })
	var wg sync.WaitGroup
	wg.Add(1)
	go func() { defer wg.Done(); svc.RefreshNow(true) }()
	select {
	case <-started:
	case <-time.After(time.Second):
		t.Fatal("首轮未开始")
	}
	second := make(chan struct{})
	selectedB := make(chan struct{})
	go func() {
		svc.SetSelectedDevices([]string{"d2"})
		close(selectedB)
		<-release
		svc.RefreshNow(true)
		close(second)
	}()
	<-selectedB
	close(release)
	select {
	case <-second:
	case <-time.After(2 * time.Second):
		t.Fatal("在途轮询吞掉了重复强制刷新")
	}
	wg.Wait()
	versions := svc.GetScreenshotVersions()
	if _, ok := versions["dev_1"]; ok {
		t.Fatalf("旧选择的慢结果不应写入缓存: %v", versions)
	}
	if _, ok := versions["dev_2"]; !ok {
		t.Fatalf("补跑未使用最后选择集: %v", versions)
	}
	if requests.Load() == 0 {
		t.Fatal("最新选择的补跑必须通知")
	}
}
