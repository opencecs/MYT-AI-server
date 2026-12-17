package main

import "testing"

func TestRtpSeqTracker(t *testing.T) {
	var tr rtpSeqTracker

	// 首个包初始化
	if lost := tr.Observe(65534); lost != 0 {
		t.Fatalf("first packet lost=%d, want 0", lost)
	}
	// 连续递增与 uint16 回绕
	for _, seq := range []uint16{65535, 0, 1, 2} {
		if lost := tr.Observe(seq); lost != 0 {
			t.Fatalf("seq=%d lost=%d, want 0", seq, lost)
		}
	}
	// 重复包不判丢包
	if lost := tr.Observe(2); lost != 0 {
		t.Fatalf("duplicate seq=2 lost=%d, want 0", lost)
	}
	// 迟到/乱序包不判丢包且不回退 lastSeq
	if lost := tr.Observe(0); lost != 0 {
		t.Fatalf("reordered seq=0 lost=%d, want 0", lost)
	}
	if lost := tr.Observe(65535); lost != 0 {
		t.Fatalf("reordered wrapped seq=65535 lost=%d, want 0", lost)
	}
	// 正常继续推进到 3
	if lost := tr.Observe(3); lost != 0 {
		t.Fatalf("seq=3 after reorder lost=%d, want 0", lost)
	}
	// 前向跳变丢 3 个包（4, 5, 6 丢失，直接到 7）
	if lost := tr.Observe(7); lost != 3 {
		t.Fatalf("gap 3->7 lost=%d, want 3", lost)
	}
	// 跨 uint16 回绕丢包：65535 -> 2 丢失 0, 1 共 2 包
	var trWrap rtpSeqTracker
	trWrap.Observe(65535)
	if lost := trWrap.Observe(2); lost != 2 {
		t.Fatalf("wrap gap 65535->2 lost=%d, want 2", lost)
	}
}
