package main

import (
	"bytes"
	"testing"
)

func TestPackAndPutAnnexB(t *testing.T) {
	if got := packAnnexB(nil); got != nil {
		t.Fatalf("empty nalus should return nil")
	}
	if got := packAnnexB([][]byte{{}, {}}); got != nil {
		t.Fatalf("all-empty nalus should return nil")
	}

	sps := []byte{0x67, 0x42, 0x00, 0x1E}
	pps := []byte{0x68, 0xCE, 0x3C, 0x80}
	idr := []byte{0x65, 0x88, 0x84}

	buf := packAnnexB([][]byte{sps, {}, pps, idr})
	want := []byte{
		0x00, 0x00, 0x00, 0x01, 0x67, 0x42, 0x00, 0x1E,
		0x00, 0x00, 0x00, 0x01, 0x68, 0xCE, 0x3C, 0x80,
		0x00, 0x00, 0x00, 0x01, 0x65, 0x88, 0x84,
	}
	if !bytes.Equal(buf, want) {
		t.Fatalf("packAnnexB mismatch:\n got=%x\nwant=%x", buf, want)
	}
	putAnnexB(buf)

	// 超大缓冲放回不应 panic
	big := make([]byte, annexBPoolMaxCap+1024)
	putAnnexB(big)
}

func TestVideoStatsSnapshot(t *testing.T) {
	var s VideoStats
	s.Reset()
	s.FramesReceived.Add(10)
	s.FramesDecoded.Add(9)
	s.FramesRendered.Add(8)
	s.ObserveDecodeUs(1000)
	s.ObserveDecodeUs(3000)
	s.ObserveQueueDepth(3)
	s.ObserveQueueDepth(7)
	s.ObserveQueueDepth(2)

	snap := s.Snapshot()
	if snap.FramesReceived != 10 || snap.FramesDecoded != 9 || snap.FramesRendered != 8 {
		t.Fatalf("unexpected frame counts: %+v", snap)
	}
	if snap.AvgDecodeUs != 2000 || snap.MaxDecodeUs != 3000 {
		t.Fatalf("unexpected decode timing: avg=%d max=%d", snap.AvgDecodeUs, snap.MaxDecodeUs)
	}
	if snap.MaxQueueDepth != 7 {
		t.Fatalf("MaxQueueDepth=%d, want 7", snap.MaxQueueDepth)
	}
}
