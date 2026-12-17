package main

import (
	"testing"
	"time"
)

// TestFrameGateStaleTimerDoesNotUnfreezeNewContamination 回归测试：
// 旧冻结周期遗留的看门狗代际回调不得误解除新一轮污染冻结。
func TestFrameGateStaleTimerDoesNotUnfreezeNewContamination(t *testing.T) {
	gateOff()
	defer gateOff()

	gateOn()
	// 首次 IDR 建立参考链
	gateOnIDR()

	// 第一轮污染，记录旧代际号
	gateOnPacketsLost(1)
	gate.mu.Lock()
	staleGen := gate.timerGen
	gate.mu.Unlock()
	if !gatePoll(false) {
		t.Fatal("expected gate frozen after first packet loss")
	}

	// IDR 到达恢复，随后立即发生新一轮污染（递增到新代际）
	gateOnIDR()
	gateOnPacketsLost(2)
	if !gatePoll(false) {
		t.Fatal("expected gate frozen after second packet loss")
	}

	// 模拟旧定时器在竞态窗口延迟触发
	gateGuardTick(staleGen)
	if !gatePoll(false) {
		t.Fatal("stale timer generation must not unfreeze new contamination")
	}

	// 当前代际真正到期时才应放行
	gate.mu.Lock()
	curGen := gate.timerGen
	gate.mu.Unlock()
	gateGuardTick(curGen)
	if gatePoll(false) {
		t.Fatal("current timer generation should unfreeze gate on timeout")
	}
}

// TestShouldDropErrorFrameResetOnGoodFrame 回归测试：
// 收到好帧（flags == 0）后必须重置连续错帧计数与兜底放行状态。
func TestShouldDropErrorFrameResetOnGoodFrame(t *testing.T) {
	resetErrorFrameFilter()
	defer resetErrorFrameFilter()

	// 前 errFrameFilterMaxConsecutive-1 帧被丢弃，第 errFrameFilterMaxConsecutive 帧触发兜底放行
	for i := 0; i < errFrameFilterMaxConsecutive-1; i++ {
		if !shouldDropErrorFrame(1) {
			t.Fatalf("expected error frame #%d dropped before threshold", i+1)
		}
	}
	if shouldDropErrorFrame(1) {
		t.Fatal("expected error frame bypassed upon reaching consecutive threshold")
	}

	// 收到 1 帧好帧（flags == 0）：必须重置计数并重新开启错帧过滤
	if shouldDropErrorFrame(0) {
		t.Fatal("good frame (flags==0) must never be dropped")
	}
	if !shouldDropErrorFrame(1) {
		t.Fatal("error frame filter should be re-enabled after receiving a good frame")
	}

	// 确保无时间依赖警告
	_ = time.Second
}
