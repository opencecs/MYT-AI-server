package screenshot

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func TestServeHTTPCacheControlShortTTL(t *testing.T) {
	svc := NewService()
	svc.mu.Lock()
	svc.cache["10.0.0.1_1"] = &CacheItem{
		rawData:     []byte{0xFF, 0xD8, 0xFF, 0xD9},
		contentType: "image/jpeg",
		Version:     42,
		Status:      "ok",
		UpdatedAt:   time.Now(),
	}
	svc.mu.Unlock()

	req := httptest.NewRequest(http.MethodGet, "/10.0.0.1_1?v=42", nil)
	rec := httptest.NewRecorder()
	svc.ServeHTTP(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d", rec.Code)
	}
	cc := rec.Header().Get("Cache-Control")
	if !strings.Contains(cc, "max-age=30") || strings.Contains(cc, "immutable") || strings.Contains(cc, "31536000") {
		t.Fatalf("expected short max-age=30 Cache-Control without immutable/1y, got %q", cc)
	}
}

func TestEvictCacheOverBudgetPrefersOffscreenOldest(t *testing.T) {
	svc := NewService()
	now := time.Now()
	svc.mu.Lock()
	svc.ownerVisible["host"] = map[string]bool{"vis_1": true}
	svc.cache["vis_1"] = &CacheItem{rawData: make([]byte, 100), UpdatedAt: now.Add(-10 * time.Second)}
	svc.cache["off_old"] = &CacheItem{rawData: make([]byte, 100), UpdatedAt: now.Add(-5 * time.Second)}
	svc.cache["off_new"] = &CacheItem{rawData: make([]byte, 100), UpdatedAt: now}
	svc.evictCacheOverBudgetLocked(200)
	_, hasVis := svc.cache["vis_1"]
	_, hasOld := svc.cache["off_old"]
	_, hasNew := svc.cache["off_new"]
	svc.mu.Unlock()

	if !hasVis {
		t.Fatal("visible key should be protected over offscreen entries")
	}
	if hasOld {
		t.Fatal("oldest offscreen key should have been evicted")
	}
	if !hasNew {
		t.Fatal("newer offscreen key within budget should remain")
	}
}

func TestCollectOffscreenPreheatSkipsCachedAndHonorsLimit(t *testing.T) {
	svc := NewService()
	svc.mu.Lock()
	// 10.0.0.1_2 已有缓存图（不应重复预热），10.0.0.1_3 已连续失败离线（不应浪费预热名额）
	svc.cache["10.0.0.1_2"] = &CacheItem{rawData: []byte{1, 2, 3}, UpdatedAt: time.Now()}
	svc.cache["10.0.0.1_3"] = &CacheItem{FailCount: maxFailCount, Status: "offline", UpdatedAt: time.Now()}
	svc.mu.Unlock()

	scopes := []pollScope{{
		selected: map[string]bool{"dev1": true},
		visible:  map[string]bool{"10.0.0.1_1": true},
	}}
	allTargets := []ContainerTarget{
		{DeviceID: "dev1", DeviceIP: "10.0.0.1", IndexNum: 1}, // 视口内（already）
		{DeviceID: "dev1", DeviceIP: "10.0.0.1", IndexNum: 2}, // 已有缓存
		{DeviceID: "dev1", DeviceIP: "10.0.0.1", IndexNum: 3}, // 连续失败
		{DeviceID: "dev1", DeviceIP: "10.0.0.1", IndexNum: 4}, // 应预热 #1
		{DeviceID: "dev1", DeviceIP: "10.0.0.1", IndexNum: 5}, // 应预热 #2
		{DeviceID: "dev1", DeviceIP: "10.0.0.1", IndexNum: 6}, // 超出 limit=2
	}
	already := map[string]bool{"10.0.0.1_1": true}
	got := svc.collectOffscreenPreheat(scopes, allTargets, already, 2)
	if len(got) != 2 || got[0].IndexNum != 4 || got[1].IndexNum != 5 {
		t.Fatalf("unexpected preheat targets: %+v", got)
	}
}
