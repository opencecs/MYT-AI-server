//go:build windows

package main

// whip_fallback_test.go — bridge 容器回退验证：对 9086 不可达的目标（bridge 容器
// 在 PC 侧无路由），WhipPusher.Start 必须失败且 Stop 幂等——videoLoopEncoder
// 依赖此语义走 TLV 回退（日志 "WHIP start failed, falling back to TLV"）。

import (
	"os"
	"testing"
	"time"
)

// TestWhipPusherBridgeFallback 对 bridge 容器 IP（PC 无路由，模拟「容器无 9086 映射」
// 的 WHIP 失败场景）验证 Start 失败 + 回退语义。
func TestWhipPusherBridgeFallback(t *testing.T) {
	if os.Getenv("MYT_WHIP_SKIP") == "1" {
		t.Skip("MYT_WHIP_SKIP=1")
	}
	// dnstest887（bridge 网络 10.6.157.2:9086）——PC 直连不可达（无路由）
	w := NewWhipPusher("10.6.157.2", 9086)
	start := time.Now()
	err := w.Start(nil)
	elapsed := time.Since(start)
	if err == nil {
		w.Stop()
		t.Fatal("bridge 目标 Start 应失败（PC 无 10.6.157.x 路由，9086 信令不可达），实际成功")
	}
	t.Logf("bridge 目标 Start 失败符合预期（耗时 %v）: %v", elapsed, err)
	// 失败路径 Stop 幂等清场（videoLoopEncoder 里 w.Stop() 后走 TLV）
	w.Stop()
	if w.peer.Load() != nil || w.sessionURL != "" {
		t.Errorf("Stop 未清场: peer=%v sessionURL=%q", w.peer.Load(), w.sessionURL)
	}
	t.Log("Stop 幂等清场 OK —— videoLoopEncoder 将打日志 [enc] WHIP start failed, falling back to TLV 并走 TLV 路")
}
