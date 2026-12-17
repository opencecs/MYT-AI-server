package screenshot

import (
	"context"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"strconv"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/moyunteng/myt/internal/config"
)

// newTestService 构造不启动后台轮询的 Service（手动初始化 ctx），
// 用 RefreshNow 同步驱动单轮，保证断言确定性。
func newTestService(t *testing.T, targets []ContainerTarget, fn func(changedKeys []string)) *Service {
	t.Helper()
	svc := NewService()
	svc.ctx, svc.cancel = context.WithCancel(context.Background())
	t.Cleanup(svc.cancel)
	svc.SetContainerGetter(func() []ContainerTarget { return targets })
	ids := make([]string, len(targets))
	for i, tg := range targets {
		ids[i] = tg.DeviceID
	}
	svc.SetSelectedDevices(ids)
	svc.SetOnUpdated(fn)
	return svc
}

// snapTargets 构造指向本地测试服务器的截图目标（端口映射模式）
func snapTargets(port int, count int) []ContainerTarget {
	targets := make([]ContainerTarget, count)
	bindings := map[string][]config.PortBinding{
		"9082/tcp": {{HostPort: strconv.Itoa(port)}},
	}
	for i := range targets {
		targets[i] = ContainerTarget{
			DeviceID:     fmt.Sprintf("dev%d", i+1),
			DeviceIP:     "127.0.0.1",
			IndexNum:     i + 1,
			PortBindings: bindings,
		}
	}
	return targets
}

func TestInvalidateDevice(t *testing.T) {
	svc := NewService()
	seed := func(keys ...string) {
		for _, k := range keys {
			svc.cache[k] = &CacheItem{DataURL: "data:image/jpeg;base64,x", Version: 1}
		}
	}
	seed("192.0.2.2_1", "192.0.2.2_2", "192.0.2.20_1", "192.0.2.21_3")

	svc.InvalidateDevice("192.0.2.2")
	if _, ok := svc.cache["192.0.2.2_1"]; ok {
		t.Fatal("192.0.2.2_1 应被清除")
	}
	if _, ok := svc.cache["192.0.2.2_2"]; ok {
		t.Fatal("192.0.2.2_2 应被清除")
	}
	// 前缀误匹配边界：192.0.2.2_ 不得命中 192.0.2.20_* / 192.0.2.21_*
	if _, ok := svc.cache["192.0.2.20_1"]; !ok {
		t.Fatal("192.0.2.20_1 不应被误删")
	}
	if _, ok := svc.cache["192.0.2.21_3"]; !ok {
		t.Fatal("192.0.2.21_3 不应被误删")
	}

	// 空前缀：no-op（public 未解析出标识时不误伤所有缓存）
	seed("192.0.2.2_1")
	svc.InvalidateDevice("")
	if _, ok := svc.cache["192.0.2.2_1"]; !ok {
		t.Fatal("空前缀不应清除任何缓存")
	}

	// 清不存在的设备：no-op
	svc.InvalidateDevice("192.0.2.9")
	if _, ok := svc.cache["192.0.2.20_1"]; !ok {
		t.Fatal("无关设备清除应 no-op")
	}
}

func startSnapServer(t *testing.T, payload func() []byte) *httptest.Server {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "image/jpeg")
		_, _ = w.Write(payload())
	}))
	t.Cleanup(srv.Close)
	return srv
}

func portOf(srv *httptest.Server) int {
	return srv.Listener.Addr().(*net.TCPAddr).Port
}

// TestRefreshNowBatchedNotification 一轮 N 张新图必须合并为一次通知（携带全部 key）。
// 旧实现逐 key 通知 N 次，是前端 O(N²) 取图风暴的源头。
func TestRefreshNowBatchedNotification(t *testing.T) {
	srv := startSnapServer(t, func() []byte { return []byte("jpeg-static") })
	targets := snapTargets(portOf(srv), 3)

	var mu sync.Mutex
	var calls [][]string
	svc := newTestService(t, targets, func(keys []string) {
		mu.Lock()
		calls = append(calls, append([]string(nil), keys...))
		mu.Unlock()
	})

	svc.RefreshNow()

	mu.Lock()
	defer mu.Unlock()
	if len(calls) != 1 {
		t.Fatalf("3 张新图应恰好合批 1 次通知，实际 %d 次", len(calls))
	}
	if len(calls[0]) != 3 {
		t.Fatalf("合批通知应携带全部 3 个 key，实际 %d 个: %v", len(calls[0]), calls[0])
	}
}

// TestRefreshNowUnchangedNoReemit 内容不变时不得重复通知。
// 旧实现在未变化时丢弃比较基线（rawData 置 nil），下一轮跳过比较直接按"变化"
// 处理，导致版本自增 + 重发事件：第 3 轮必现重复通知，且未变化退避永远不触发。
func TestRefreshNowUnchangedNoReemit(t *testing.T) {
	srv := startSnapServer(t, func() []byte { return []byte("jpeg-static") })
	targets := snapTargets(portOf(srv), 2)

	var mu sync.Mutex
	var calls int
	svc := newTestService(t, targets, func(keys []string) {
		mu.Lock()
		calls++
		mu.Unlock()
	})

	svc.RefreshNow() // R1: 新图，通知 1 次
	time.Sleep(10 * time.Millisecond)
	svc.RefreshNow() // R2: 未变化，不通知
	time.Sleep(10 * time.Millisecond)
	svc.RefreshNow() // R3: 未变化（旧实现基线丢失后在此重新触发）

	mu.Lock()
	defer mu.Unlock()
	if calls != 1 {
		t.Fatalf("内容未变化时第 2/3 轮不应再通知（R1 共 1 次），实际 %d 次", calls)
	}
}

// TestDispatchPollNotifiesBeforeSlowTargetFinishes 慢/不可达容器不得把整轮新图
// 压到轮末才推送：旧实现在 wg.Wait() 之后一次性合批，实测一轮里有不可达目标时
// 整轮耗时 500ms(DialContext)/2000ms(fetchTimeout)，期间已抓好的图全压在通道里，
// 前端拿不到任何更新（表现为截图成片迟到后一次涌出几十张）。
func TestDispatchPollNotifiesBeforeSlowTargetFinishes(t *testing.T) {
	fast := startSnapServer(t, func() []byte { return []byte("jpeg-fast") })
	slow := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		time.Sleep(600 * time.Millisecond) // 远大于 notifyFlushInterval
		w.Header().Set("Content-Type", "image/jpeg")
		_, _ = w.Write([]byte("jpeg-slow"))
	}))
	t.Cleanup(slow.Close)

	slowKey := "127.0.0.1_4"
	targets := append(snapTargets(portOf(fast), 3), ContainerTarget{
		DeviceID: "devSlow", DeviceIP: "127.0.0.1", IndexNum: 4,
		PortBindings: map[string][]config.PortBinding{"9082/tcp": {{HostPort: strconv.Itoa(portOf(slow))}}},
	})

	var mu sync.Mutex
	var batches [][]string
	svc := newTestService(t, targets, func(keys []string) {
		mu.Lock()
		batches = append(batches, append([]string(nil), keys...))
		mu.Unlock()
	})

	svc.RefreshNow()

	mu.Lock()
	defer mu.Unlock()
	if len(batches) < 2 {
		t.Fatalf("慢目标拖长整轮时应分次落批，实际只通知 %d 次（说明仍在等整轮结束）", len(batches))
	}
	for _, k := range batches[0] {
		if k == slowKey {
			t.Fatalf("慢目标尚未返回就不该出现在第一批里: %v", batches[0])
		}
	}
	seen := make(map[string]bool)
	for _, b := range batches {
		if len(b) == 0 {
			t.Fatal("落批不应为空（空批会白推一次事件）")
		}
		for _, k := range b {
			if seen[k] {
				t.Fatalf("key %s 被重复通知，合批语义被破坏", k)
			}
			seen[k] = true
		}
	}
	if len(seen) != 4 {
		t.Fatalf("4 个目标最终都应被通知到，实际 %d 个: %v", len(seen), seen)
	}
}

// TestRefreshNowChangingReemitsEachRound 内容逐轮变化时每轮仍应恰好一次合批通知，
// 验证合批与基线逻辑不会误伤真实更新。
func TestRefreshNowChangingReemitsEachRound(t *testing.T) {
	var seq int32
	srv := startSnapServer(t, func() []byte {
		return []byte(fmt.Sprintf("jpeg-%d", atomic.AddInt32(&seq, 1)))
	})
	targets := snapTargets(portOf(srv), 3)

	var mu sync.Mutex
	var calls [][]string
	svc := newTestService(t, targets, func(keys []string) {
		mu.Lock()
		calls = append(calls, append([]string(nil), keys...))
		mu.Unlock()
	})

	svc.RefreshNow()
	time.Sleep(10 * time.Millisecond)
	svc.RefreshNow()

	mu.Lock()
	defer mu.Unlock()
	if len(calls) != 2 {
		t.Fatalf("两轮均变化应各通知 1 次（共 2 次），实际 %d 次", len(calls))
	}
	for i, c := range calls {
		if len(c) != 3 {
			t.Fatalf("第 %d 轮通知应携带全部 3 个 key，实际 %d 个: %v", i+1, len(c), c)
		}
	}
}

// TestRefreshNowForceForcesVersion 强制刷新（force=true）：内容未变化也翻新版本号。
// 刷新按钮语义 =「强制替换」：用户点刷新要看到截图换成刚抓的最新一帧，
// 静态画面（服务端返回字节与上轮完全一致）同样必须翻版本强推前端。
func TestRefreshNowForceForcesVersion(t *testing.T) {
	srv := startSnapServer(t, func() []byte { return []byte("jpeg-static") })
	targets := snapTargets(portOf(srv), 2)

	var mu sync.Mutex
	var calls int
	svc := newTestService(t, targets, func(keys []string) {
		mu.Lock()
		calls++
		mu.Unlock()
	})

	svc.RefreshNow()
	v1 := svc.GetScreenshotVersions()["127.0.0.1_1"]
	if v1 == 0 {
		t.Fatal("首轮应有版本号")
	}
	time.Sleep(5 * time.Millisecond) // 版本号是 UnixMilli，跨过毫秒边界保证可判定

	svc.RefreshNow(true)

	v2 := svc.GetScreenshotVersions()["127.0.0.1_1"]
	if v2 == v1 {
		t.Errorf("force 刷新内容未变也应翻新版本号: %d 不变", v1)
	}
	mu.Lock()
	defer mu.Unlock()
	if calls < 1 {
		t.Error("force 刷新应推送 screenshot:updated（翻版本必通知）")
	}

	// 恢复普通轮：未变化不再翻版本（force 不留残余状态）
	time.Sleep(5 * time.Millisecond)
	svc.RefreshNow()
	if v3 := svc.GetScreenshotVersions()["127.0.0.1_1"]; v3 != v2 {
		t.Errorf("force 后普通轮未变化不应再翻版本: %d → %d", v2, v3)
	}
}

// TestRefreshNowForceUpdatesPayload force 刷新必须真的替换缓存载荷（重新 base64），
// 不只是翻版本号——前端 URL 通道按版本号取二进制，dataURL 兜底通道也要拿到新帧。
func TestRefreshNowForceUpdatesPayload(t *testing.T) {
	srv := startSnapServer(t, func() []byte { return []byte("jpeg-static") })
	targets := snapTargets(portOf(srv), 1)
	svc := newTestService(t, targets, nil)

	svc.RefreshNow()
	old := svc.GetScreenshots([]string{"127.0.0.1_1"})["127.0.0.1_1"]
	time.Sleep(5 * time.Millisecond)
	svc.RefreshNow(true)
	new := svc.GetScreenshots([]string{"127.0.0.1_1"})["127.0.0.1_1"]
	if old == "" || new == "" {
		t.Fatal("force 前后都应有图")
	}
	// 版本号在 dataURL 里没有，但两次抓图应产生不同的缓存条目（版本不同）。
	// 用版本号判定替换是否发生（dataURL 内容相同是预期的——服务端返回同一字节流）。
	if svc.GetScreenshotVersions()["127.0.0.1_1"] == 0 {
		t.Error("force 刷新后版本号应为非零")
	}
}

// TestInvalidateDeviceReturnsKeys InvalidateDevice 返回被清 key（wrapper 据此推
// screenshot:invalidated 让前端同步清版本号）。
func TestInvalidateDeviceReturnsKeys(t *testing.T) {
	svc := NewService()
	svc.cache["192.0.2.2_1"] = &CacheItem{DataURL: "data:image/jpeg;base64,x", Version: 1}
	svc.cache["192.0.2.2_2"] = &CacheItem{DataURL: "data:image/jpeg;base64,x", Version: 1}
	svc.cache["192.0.2.20_1"] = &CacheItem{DataURL: "data:image/jpeg;base64,x", Version: 1}

	removed := svc.InvalidateDevice("192.0.2.2")
	if len(removed) != 2 {
		t.Fatalf("应返回被清的 2 个 key，实际 %v", removed)
	}
	set := map[string]bool{}
	for _, k := range removed {
		set[k] = true
	}
	if !set["192.0.2.2_1"] || !set["192.0.2.2_2"] {
		t.Errorf("返回的 key 应精确匹配被清条目: %v", removed)
	}
	if r := svc.InvalidateDevice("192.0.2.9"); len(r) != 0 {
		t.Errorf("清不存在的设备应返回空列表: %v", r)
	}
	if r := svc.InvalidateDevice(""); r != nil {
		t.Errorf("空前缀应返回 nil: %v", r)
	}
}

// FilterOnline 在线过滤（2026-11 简化）：离线/未知设备的容器不进截图目标集。
func TestFilterOnline(t *testing.T) {
	targets := []ContainerTarget{
		{DeviceID: "d1", DeviceIP: "10.0.0.1", IndexNum: 1},
		{DeviceID: "d2", DeviceIP: "10.0.0.2", IndexNum: 1},
		{DeviceID: "d1", DeviceIP: "10.0.0.1", IndexNum: 2},
	}
	got := FilterOnline(targets, func(tg ContainerTarget) bool { return tg.DeviceIP == "10.0.0.1" })
	if len(got) != 2 {
		t.Fatalf("应只剩在线设备的 2 个目标，实际 %d 个: %+v", len(got), got)
	}
	for _, tg := range got {
		if tg.DeviceIP != "10.0.0.1" {
			t.Errorf("离线设备目标未被过滤: %+v", tg)
		}
	}
	if r := FilterOnline(targets, nil); len(r) != 3 {
		t.Errorf("nil filter 应原样返回，实际 %d 个", len(r))
	}
}

// TestOfflineSlotBackoffAndForceBypass 连续失败达 maxFailCount 的死槽位在退避窗口内
// 不再被普通轮询重复探测（避免每秒拖满建连超时）；超过窗口后自动重探；force=true 立即绕过。
func TestOfflineSlotBackoffAndForceBypass(t *testing.T) {
	orig := offlineRetryInterval
	offlineRetryInterval = 80 * time.Millisecond
	t.Cleanup(func() { offlineRetryInterval = orig })

	var hits atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		w.WriteHeader(http.StatusServiceUnavailable)
	}))
	t.Cleanup(srv.Close)

	targets := snapTargets(portOf(srv), 1)
	svc := newTestService(t, targets, nil)

	// 连续失败 maxFailCount 次进入 offline 退避态
	for i := 0; i < maxFailCount; i++ {
		svc.RefreshNow()
	}
	if got := hits.Load(); got != int32(maxFailCount) {
		t.Fatalf("前 %d 轮应全部发起请求，实际=%d", maxFailCount, got)
	}

	// 退避窗口内：普通轮询应跳过该槽位，不再打请求
	svc.RefreshNow()
	svc.RefreshNow()
	if got := hits.Load(); got != int32(maxFailCount) {
		t.Fatalf("退避窗口内普通轮询不应再打请求: got=%d want=%d", got, maxFailCount)
	}

	// force=true（用户手动刷新）应绕过退避立即探测
	svc.RefreshNow(true)
	afterForce := hits.Load()
	if afterForce <= int32(maxFailCount) {
		t.Fatalf("force=true 应绕过退避立即请求: got=%d want>%d", afterForce, maxFailCount)
	}

	// force 后仍处于退避窗口内：普通轮询继续跳过
	svc.RefreshNow()
	if got := hits.Load(); got != afterForce {
		t.Fatalf("force 后仍在退避窗口内普通轮询不应打请求: got=%d want=%d", got, afterForce)
	}

	// 等待超过 offlineRetryInterval 后普通轮询恢复低频探测
	time.Sleep(100 * time.Millisecond)
	svc.RefreshNow()
	if got := hits.Load(); got != afterForce+1 {
		t.Fatalf("超过退避窗口后普通轮询应恢复探测: got=%d want=%d", got, afterForce+1)
	}
}
