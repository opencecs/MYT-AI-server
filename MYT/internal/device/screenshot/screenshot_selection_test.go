package screenshot

import (
	"context"
	"strings"
	"sync"
	"testing"
	"time"
)

// TestStaleSelectionResultDiscarded 覆盖 A 慢请求返回前切到 B：
// A 无论成功还是失败都不得写缓存/发通知，补跑后只有 B 的结果生效。
func TestStaleSelectionResultDiscarded(t *testing.T) {
	for _, failA := range []bool{false, true} {
		t.Run(map[bool]string{false: "success", true: "failure"}[failA], func(t *testing.T) {
			svc := NewService()
			svc.ctx, svc.cancel = context.WithCancel(context.Background())
			t.Cleanup(svc.cancel)
			aStarted := make(chan struct{})
			releaseA := make(chan struct{})
			svc.SetContainerGetter(func() []ContainerTarget {
				return []ContainerTarget{
					{DeviceID: "A", DeviceIP: "shared-key", IndexNum: 1, InstanceID: "a"},
					{DeviceID: "B", DeviceIP: "shared-key", IndexNum: 1, InstanceID: "b"},
				}
			})
			svc.SetTargetFetcher(func(ctx context.Context, target ContainerTarget) ([]byte, string, error) {
				if target.InstanceID == "a" {
					close(aStarted)
					<-releaseA
					if failA {
						return nil, "", context.DeadlineExceeded
					}
					return []byte("stale-a"), "image/jpeg", nil
				}
				return []byte("current-b"), "image/jpeg", nil
			})
			var mu sync.Mutex
			var notified []string
			svc.SetOnUpdated(func(keys []string) {
				mu.Lock()
				notified = append(notified, keys...)
				mu.Unlock()
			})
			svc.SetSelectedDevices([]string{"A"})
			done := make(chan struct{})
			go func() {
				svc.RefreshNow(true)
				close(done)
			}()
			select {
			case <-aStarted:
			case <-time.After(time.Second):
				t.Fatal("A 抓图未开始")
			}
			svc.SetSelectedDevices([]string{"B"})
			close(releaseA)
			select {
			case <-done:
			case <-time.After(2 * time.Second):
				t.Fatal("选择变化后的补跑未完成")
			}

			shots := svc.GetScreenshots([]string{"shared-key_1"})
			if got := shots["shared-key_1"]; !strings.Contains(got, "Y3VycmVudC1i") {
				t.Fatalf("同 key 的新代际应只保留 B，实际 %q", got)
			}
			mu.Lock()
			defer mu.Unlock()
			if len(notified) != 1 || notified[0] != "shared-key_1" {
				t.Fatalf("A 不得通知，最终应只通知 B 一次，实际 %v", notified)
			}
		})
	}
}

// TestStaleSelectionWithoutTargetDoesNotCommit A 切到无目标的 B 后没有补跑抓图，
// 慢 A 的成功与失败结果仍必须一致丢弃。
func TestStaleSelectionWithoutTargetDoesNotCommit(t *testing.T) {
	for _, failA := range []bool{false, true} {
		svc := NewService()
		svc.ctx, svc.cancel = context.WithCancel(context.Background())
		aStarted := make(chan struct{})
		releaseA := make(chan struct{})
		svc.SetContainerGetter(func() []ContainerTarget {
			return []ContainerTarget{{DeviceID: "A", DeviceIP: "old", IndexNum: 1, InstanceID: "a"}}
		})
		svc.SetTargetFetcher(func(ctx context.Context, target ContainerTarget) ([]byte, string, error) {
			close(aStarted)
			<-releaseA
			if failA {
				return nil, "", context.DeadlineExceeded
			}
			return []byte("stale-a"), "image/jpeg", nil
		})
		var notifications int
		var mu sync.Mutex
		svc.SetOnUpdated(func([]string) { mu.Lock(); notifications++; mu.Unlock() })
		svc.SetSelectedDevices([]string{"A"})
		done := make(chan struct{})
		go func() { svc.RefreshNow(); close(done) }()
		<-aStarted
		svc.SetSelectedDevices([]string{"B"})
		close(releaseA)
		<-done
		svc.cancel()
		if got := svc.GetScreenshotVersions(); len(got) != 0 {
			t.Fatalf("failA=%v：旧代际写入缓存 %v", failA, got)
		}
		mu.Lock()
		if notifications != 0 {
			t.Fatalf("failA=%v：旧代际通知 %d 次", failA, notifications)
		}
		mu.Unlock()
	}
}

func TestOwnerSelectionStateIndependent(t *testing.T) {
	host, maintenance := NewService(), NewService()
	host.SetSelectedDevices([]string{"h"})
	maintenance.SetSelectedDevices([]string{"m"})
	host.SetVisibleKeys([]string{"h_1"})
	maintenance.SetVisibleKeys([]string{"m_1"})
	if !host.selectedDeviceIDs["h"] || host.selectedDeviceIDs["m"] ||
		!maintenance.selectedDeviceIDs["m"] || maintenance.selectedDeviceIDs["h"] {
		t.Fatal("截图选择集不应跨实例")
	}
	if !host.visibleKeys["h_1"] || host.visibleKeys["m_1"] ||
		!maintenance.visibleKeys["m_1"] || maintenance.visibleKeys["h_1"] {
		t.Fatal("可见 key 不应跨实例")
	}
}

// TestVisibleKeysMismatchFallsBackToSelection 覆盖「非空零交集回退」：
// visibleKeys 非空但与目标 key 值域零交集（前端切模式后残留旧模式 key 的失配场景），
// dispatchPoll 不得滤光全部目标（截图永久加载中），应退回勾选全集正常抓图。
func TestVisibleKeysMismatchFallsBackToSelection(t *testing.T) {
	srv := startSnapServer(t, func() []byte { return []byte("snapdata") })
	port := portOf(srv)

	// 场景 1：零交集（切模式后残留旧模式 key）→ 不得滤光，回退勾选全集抓 2 个目标。
	svc := newTestService(t, snapTargets(port, 2), nil)
	svc.SetVisibleKeys([]string{"stale-mode_9"})
	svc.RefreshNow(true)
	if got := len(svc.GetScreenshotVersions()); got != 2 {
		t.Fatalf("零交集应回退勾选全集抓图（2 目标），实际缓存 %d 条", got)
	}

	// 场景 2：空集语义不回归 → 不做视口过滤，抓全部勾选目标。
	svc = newTestService(t, snapTargets(port, 2), nil)
	svc.RefreshNow(true)
	if got := len(svc.GetScreenshotVersions()); got != 2 {
		t.Fatalf("空集应退回勾选全集（2 目标），实际缓存 %d 条", got)
	}

	// 场景 3：正常匹配时视口过滤仍然生效 → 只抓视口内的 1 个目标。
	svc = newTestService(t, snapTargets(port, 2), nil)
	svc.SetVisibleKeys([]string{"127.0.0.1_1"})
	svc.RefreshNow(true)
	if got := len(svc.GetScreenshotVersions()); got != 1 {
		t.Fatalf("匹配的视口过滤应只抓 1 个目标，实际缓存 %d 条", got)
	}
}

// TestForcedRefreshCoalescesConcurrentCalls 同一 owner 的并发强制刷新串行合批，
// 不创建无界 goroutine，返回前至少有一轮已执行。
func TestForcedRefreshCoalescesConcurrentCalls(t *testing.T) {
	svc := newTestService(t, nil, nil)
	var wg sync.WaitGroup
	for i := 0; i < 8; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			svc.RefreshNow(true)
		}()
	}
	wg.Wait()
	if svc.dispatching != 0 {
		t.Fatal("强制刷新结束后 dispatching 未释放")
	}
}
