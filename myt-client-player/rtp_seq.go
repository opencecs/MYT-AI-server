package main

// rtp_seq.go — 视频轨 RTP 序号连续性追踪器。
// 仅挂在 H.264 视频轨 OnPacketRTP 回调，精准检测视频丢包（避免音频/lgcmd 丢包误触发视频冻结）。

type rtpSeqTracker struct {
	initialized bool
	lastSeq     uint16
}

// Observe 记录一个视频 RTP 包的 SequenceNumber，返回本次检测到的前向丢失包数。
// 按 RFC 1982 半空间回绕语义：
//   - diff == 0        : 重复包，返回 0
//   - diff == 1        : 正常连续包，推进 lastSeq，返回 0
//   - 1 < diff < 32768 : 前向缺口，推进 lastSeq，返回 diff-1
//   - diff >= 32768    : 迟到/乱序包，不回退 lastSeq，返回 0
func (t *rtpSeqTracker) Observe(seq uint16) uint64 {
	if !t.initialized {
		t.initialized = true
		t.lastSeq = seq
		return 0
	}
	diff := seq - t.lastSeq
	if diff == 0 || diff >= 0x8000 {
		return 0
	}
	t.lastSeq = seq
	if diff > 1 {
		return uint64(diff - 1)
	}
	return 0
}
