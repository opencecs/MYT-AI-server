package main

import (
	"testing"
	"time"
)

func TestFrameGateNonIDRCannotClearContamination(t *testing.T) {
	videoStats.Reset()
	gateOff()
	defer gateOff()

	gateOn()

	// 冷启动阶段（未见过 IDR）丢包不应阻塞首帧
	gateOnPacketsLost(3)
	if gatePoll(false) {
		t.Fatalf("cold start before first IDR should not contaminate")
	}

	// 首个 IDR 到达
	if recovered := gateOnIDR(); recovered {
		t.Fatalf("first IDR should not report recovery from contamination")
	}
	if !gate.firstIDRSeen.Load() {
		t.Fatalf("firstIDRSeen should be true after IDR")
	}

	// 发生视频丢包 → 进入污染冻结
	gateOnPacketsLost(2)
	if !gate.contaminated.Load() {
		t.Fatalf("gate should be contaminated after video packet loss")
	}
	if !gatePoll(false) {
		t.Fatalf("P/B frame must be blocked while contaminated")
	}
	if gatePoll(true) {
		t.Fatalf("IDR frame must never be blocked")
	}

	// 下一个真正 IDR 到来 → 恢复正常
	if recovered := gateOnIDR(); !recovered {
		t.Fatalf("IDR after contamination must report recovery=true")
	}
	if gate.contaminated.Load() {
		t.Fatalf("gate contamination should be cleared after IDR")
	}
	if gatePoll(false) {
		t.Fatalf("P/B frame should pass after IDR recovery")
	}
}

func TestFrameGateForceWaitIDR(t *testing.T) {
	videoStats.Reset()
	gateOff()
	defer gateOff()

	gateForceWaitIDR("clarity-switch")
	if !gatePoll(false) {
		t.Fatalf("P frame before new stream IDR must be blocked")
	}
	if gatePoll(true) {
		t.Fatalf("new stream IDR must pass immediately")
	}
	if !gateOnIDR() {
		t.Fatalf("new stream IDR should clear forced wait state")
	}
	if gatePoll(false) {
		t.Fatalf("P frame after new stream IDR should pass")
	}
}

func TestStartDecodePipelineGateAndNaluDrop(t *testing.T) {
	videoStats.Reset()
	gateOff()
	defer gateOff()

	// 仅启动回调路径（不挂实际解码器，手动堵满 naluCh 模拟解码器跟不上）
	app := NewApp()
	gateOn()

	// 构造不启动消费 goroutine 的独立队列，精准验证回调逻辑：
	// 这里直接通过 startDecodePipeline 启动后，利用阻塞的假通道状态前先用真实队列验证：
	// 1. P 帧不能清污染（回归测试：修复漏写 if isKey 的 Bug）
	cb := app.startDecodePipeline(time.Now())
	defer app.stopPipelines()

	idrNalu := [][]byte{{0x65, 0x88, 0x84, 0x00}} // type 5 = IDR
	pNalu := [][]byte{{0x41, 0x9A, 0x22, 0x00}}   // type 1 = non-IDR slice

	// 先送首 IDR 建立参考链
	cb(idrNalu, 10*time.Millisecond)
	if !gate.firstIDRSeen.Load() {
		t.Fatalf("firstIDRSeen should be set after IDR")
	}

	// 触发视频丢包污染
	gateOnPacketsLost(1)
	if !gate.contaminated.Load() {
		t.Fatalf("expected contaminated=true after packet loss")
	}

	// 送多个 P 帧：必须全部被拦截，且 contaminated 保持 true（旧 Bug 会在此被清为 false）
	for i := 0; i < 5; i++ {
		cb(pNalu, time.Duration(20+i*10)*time.Millisecond)
		if !gate.contaminated.Load() {
			t.Fatalf("P frame #%d wrongly cleared gate contamination", i)
		}
	}
	if got := videoStats.GateDropped.Load(); got != 5 {
		t.Fatalf("expected 5 gate-dropped P frames, got %d", got)
	}

	// 再送 IDR：必须恢复
	cb(idrNalu, 100*time.Millisecond)
	if gate.contaminated.Load() {
		t.Fatalf("IDR should clear contamination")
	}
}

func TestDrainNonKeyAndDrainAll(t *testing.T) {
	ch := make(chan naluJob, 8)
	ch <- naluJob{annexB: packAnnexB([][]byte{{0x41, 1}}), pts: 1, isKey: false}
	ch <- naluJob{annexB: packAnnexB([][]byte{{0x41, 2}}), pts: 2, isKey: false}
	ch <- naluJob{annexB: packAnnexB([][]byte{{0x65, 3}}), pts: 3, isKey: true}
	ch <- naluJob{annexB: packAnnexB([][]byte{{0x41, 4}}), pts: 4, isKey: false}
	ch <- naluJob{annexB: packAnnexB([][]byte{{0x65, 5}}), pts: 5, isKey: true}

	if cleared := drainNonKey(ch); cleared != 3 {
		t.Fatalf("drainNonKey cleared=%d, want 3", cleared)
	}
	// 剩余应仅含 2 个 IDR 且严格保持 FIFO 顺序（pts=3 在 pts=5 之前）
	if len(ch) != 2 {
		t.Fatalf("remaining len=%d, want 2", len(ch))
	}
	first := <-ch
	second := <-ch
	if !first.isKey || !second.isKey || first.pts != 3 || second.pts != 5 {
		t.Fatalf("expected IDR order [3, 5], got [(key=%v pts=%d), (key=%v pts=%d)]",
			first.isKey, first.pts, second.isKey, second.pts)
	}
	// 放回验证 drainAllNalu
	ch <- first
	ch <- second
	if cleared := drainAllNalu(ch); cleared != 2 {
		t.Fatalf("drainAllNalu cleared=%d, want 2", cleared)
	}
	if len(ch) != 0 {
		t.Fatalf("expected empty channel after drainAllNalu, got %d", len(ch))
	}
}
