package main

import "testing"

func TestOverlayState_ColdStartNormal(t *testing.T) {
	var ov overlayState

	txt, click := ov.OnConnState(ConnConnecting, 0, false)
	if txt == "" || click {
		t.Fatalf("connecting got (%q, %v), want non-empty text and non-clickable", txt, click)
	}

	txt, click = ov.OnConnState(ConnConnected, 0, false)
	if txt != overlayWaitingFrameText || click {
		t.Fatalf("connected got (%q, %v), want waiting text", txt, click)
	}

	act, gen := ov.OnFramePresented(true)
	if act != overlayHideDelayed || gen == 0 {
		t.Fatalf("frame 1 got (%v, %d), want delayed hide", act, gen)
	}
	// 500ms 延迟窗内 kept text 避免 WM_PAINT 画空胶囊
	if cur := ov.CurrentText(); cur == "" {
		t.Fatal("delayed hide window should keep overlay text until CommitDelayedHide")
	}

	// 第 2 帧在延迟期到达：不重复起定时器
	act2, _ := ov.OnFramePresented(true)
	if act2 != overlayHideNone {
		t.Fatalf("frame 2 in delay window got %v, want overlayHideNone", act2)
	}

	if !ov.CommitDelayedHide(gen) {
		t.Fatal("CommitDelayedHide should succeed for matching generation")
	}
	if cur := ov.CurrentText(); cur != "" {
		t.Fatalf("after CommitDelayedHide got %q, want empty", cur)
	}
}

func TestOverlayState_FrameBeforeConnConnectedRace(t *testing.T) {
	var ov overlayState

	ov.OnConnState(ConnConnecting, 0, false)
	act, _ := ov.OnFramePresented(false)
	if act != overlayHideImmediate {
		t.Fatalf("frame while connecting got %v, want immediate hide", act)
	}
	// 滞后的 ConnConnected 到达时，presentedSeq > waitBaseline，不应再弹等待文案
	txt, _ := ov.OnConnState(ConnConnected, 0, false)
	if txt != "" {
		t.Fatalf("late ConnConnected resurrected overlay: %q", txt)
	}
}

func TestOverlayState_TeboxTransientReconnectWithoutDisconnect(t *testing.T) {
	var ov overlayState

	ov.OnConnState(ConnConnected, 0, false)
	act, gen := ov.OnFramePresented(true)
	if act != overlayHideDelayed {
		t.Fatalf("cold frame got %v, want delayed", act)
	}
	if !ov.CommitDelayedHide(gen) {
		t.Fatal("CommitDelayedHide failed")
	}

	// tebox 短暂断连：仅切 ConnRetrying，不调 OnDisconnect()
	txt, _ := ov.OnConnState(ConnRetrying, 0, false)
	if txt == "" || txt == overlayWaitingFrameText {
		t.Fatalf("retrying text got %q", txt)
	}

	// 恢复连上：先 MarkWaitingNewStream，再 ConnConnected
	ov.MarkWaitingNewStream()
	txt, _ = ov.OnConnState(ConnConnected, 0, false)
	if txt != overlayWaitingFrameText {
		t.Fatalf("tebox reconnect got %q, want waiting text", txt)
	}

	// 新流帧到达：coldFirstFrameDone 已为 true，应立刻隐藏（无论 allowDelay=true/false）
	act, _ = ov.OnFramePresented(true)
	if act != overlayHideImmediate {
		t.Fatalf("frame after transient reconnect got %v, want overlayHideImmediate", act)
	}
	if cur := ov.CurrentText(); cur != "" {
		t.Fatalf("after frame recovery got %q, want empty", cur)
	}
}

func TestOverlayState_StaleWMAppOverlayRace(t *testing.T) {
	var ov overlayState

	ov.OnConnState(ConnConnected, 0, false)
	// UI 处理 WM_APP_OVERLAY 之前，帧就已经呈现并消除了等待提示
	act, _ := ov.OnFramePresented(false)
	if act != overlayHideImmediate {
		t.Fatalf("got %v, want immediate hide", act)
	}
	// UI 收到 WM_APP_OVERLAY 时实时读 CurrentText() 应为空串
	if cur := ov.CurrentText(); cur != "" {
		t.Fatalf("stale WM_APP_OVERLAY read %q, want empty", cur)
	}
}

func TestOverlayState_QuickDisconnectCancelsDelayedHide(t *testing.T) {
	var ov overlayState

	ov.OnConnState(ConnConnected, 0, false)
	act, gen := ov.OnFramePresented(true)
	if act != overlayHideDelayed {
		t.Fatalf("got %v, want delayed hide", act)
	}

	// 500ms 内发生闪断
	discText, _ := ov.OnConnState(ConnDisconnected, 0, false)
	if discText == "" {
		t.Fatal("disconnect text should be non-empty")
	}

	// 旧 500ms 定时器终于到期：必须被代际拒绝，且不能清掉断连提示
	if ov.CommitDelayedHide(gen) {
		t.Fatal("stale CommitDelayedHide should return false after disconnect")
	}
	if cur := ov.CurrentText(); cur != discText {
		t.Fatalf("disconnect overlay clobbered: got %q, want %q", cur, discText)
	}
}

func TestOverlayState_ClaritySwitchQuiet(t *testing.T) {
	var ov overlayState

	ov.OnConnState(ConnConnected, 0, false)
	_, gen := ov.OnFramePresented(true)
	ov.CommitDelayedHide(gen)

	// 清晰度切换期间强制把 waitBaseline 前移或直接 quiet=true
	txt, _ := ov.OnConnState(ConnConnected, 0, true)
	if txt != "" {
		t.Fatalf("quiet ConnConnected got %q, want empty", txt)
	}
}

func TestOverlayState_FullDisconnectRestoresColdDelay(t *testing.T) {
	var ov overlayState

	ov.OnConnState(ConnConnected, 0, false)
	_, gen := ov.OnFramePresented(true)
	ov.CommitDelayedHide(gen)

	ov.OnDisconnect()
	ov.OnConnState(ConnConnecting, 0, false)
	ov.OnConnState(ConnConnected, 0, false)

	act, gen2 := ov.OnFramePresented(true)
	if act != overlayHideDelayed || gen2 == gen {
		t.Fatalf("reconnect after OnDisconnect got (%v, %d), want delayed hide with new gen", act, gen2)
	}
	if !ov.CommitDelayedHide(gen2) {
		t.Fatal("CommitDelayedHide after full reconnect failed")
	}
}

func TestOverlayState_StrayFrameDoesNotHideRetryingOrKicked(t *testing.T) {
	var ov overlayState

	retText, _ := ov.OnConnState(ConnRetrying, 1, false)
	if act, _ := ov.OnFramePresented(false); act != overlayHideNone {
		t.Fatalf("frame during ConnRetrying got %v, want overlayHideNone", act)
	}
	if cur := ov.CurrentText(); cur != retText {
		t.Fatalf("ConnRetrying text changed to %q", cur)
	}

	kickText, click := ov.OnConnState(ConnKicked, 0, false)
	if !click {
		t.Fatal("ConnKicked should be clickable")
	}
	if act, _ := ov.OnFramePresented(false); act != overlayHideNone {
		t.Fatalf("frame during ConnKicked got %v, want overlayHideNone", act)
	}
	if cur, curClick := ov.CurrentSnapshot(); cur != kickText || !curClick {
		t.Fatalf("ConnKicked snapshot changed to (%q, %v)", cur, curClick)
	}
}
