package teboxcast

import (
	"testing"
	"time"
)

// castclient_rotation_test.go — codec=48 旋转元数据解析用例。
// 参考语义（cast_view.c:502-508 / protocol.h:34-38）：payload 1 字节 = 四分之一
// 圈数（0..3 = 0/90/180/270°），&3 掩码；记录长度 > 帧头才取 payload；旧 viewer
// 静默跳过该 codec（不影响 H264/AAC 路径）。

// TestReadLoopRotationRecords 依次送入 48 号记录（0..3、越界值、空 payload），
// 验证 OnRotation 收到的四分之一圈数与掩码/跳过语义。
func TestReadLoopRotationRecords(t *testing.T) {
	// 记录序列：payload 0..3 正常吐出；4（&3=0）、255（&3=3）掩码；空 payload 跳过。
	records := [][]byte{
		buildRecord(CodecRotation, 0, 1, []byte{0}),
		buildRecord(CodecRotation, 0, 2, []byte{1}),
		buildRecord(CodecRotation, 0, 3, []byte{2}),
		buildRecord(CodecRotation, 0, 4, []byte{3}),
		buildRecord(CodecRotation, 0, 5, []byte{4}),   // &3 = 0
		buildRecord(CodecRotation, 0, 6, []byte{255}), // &3 = 3
		{CodecRotation, 0, 0, 0, 0, 0, 0, 0, 0, 0},    // 长度=帧头，无 payload → 跳过
		buildRecord(CodecRotation, 0, 7, []byte{2}),   // 尾随确认仍正常
	}
	addr, done := startFakeServer(t, records)

	var got []int
	client := NewCastClient("127.0.0.1", portOf(addr), "i1")
	client.OnRotation = func(q int) { got = append(got, q) }
	if err := client.Start(); err != nil {
		t.Fatalf("start: %v", err)
	}
	defer client.Close()

	select {
	case <-done:
	case <-time.After(2 * time.Second):
		t.Fatal("timeout waiting for server")
	}
	// 掩码用例后的空 payload 不吐回调：0,1,2,3,0,3,2 共 7 次。
	want := []int{0, 1, 2, 3, 0, 3, 2}
	if len(got) != len(want) {
		t.Fatalf("got %d callbacks %v, want %v", len(got), got, want)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Errorf("got[%d]=%d, want %d (all: %v)", i, got[i], want[i], want)
		}
	}
}

// TestReadLoopRotationNoCallback 未设 OnRotation 时零开销跳过，不崩不阻塞，
// 后续 H264 帧照常吐出（向后兼容）。
func TestReadLoopRotationNoCallback(t *testing.T) {
	records := [][]byte{
		buildRecord(CodecRotation, 0, 1, []byte{1}),
		buildRecord(CodecH264, 1, 2, []byte{0, 0, 0, 1, 0x67, 0xAA}),
	}
	addr, done := startFakeServer(t, records)

	frames := make(chan struct{}, 1)
	client := NewCastClient("127.0.0.1", portOf(addr), "i1")
	client.OnFrame = func(Frame) { frames <- struct{}{} }
	if err := client.Start(); err != nil {
		t.Fatalf("start: %v", err)
	}
	defer client.Close()

	select {
	case <-done:
	case <-time.After(2 * time.Second):
		t.Fatal("timeout waiting for server")
	}
	select {
	case <-frames:
	case <-time.After(500 * time.Millisecond):
		t.Fatal("H264 frame after rotation record not delivered")
	}
}

// TestReadLoopUnknownCodecsSkipped 其他未知 codec（HEVC=1、相机 JPEG=32 等）继续静默跳过。
func TestReadLoopUnknownCodecsSkipped(t *testing.T) {
	records := [][]byte{
		buildRecord(1, 0, 1, []byte{0x99}),
		buildRecord(32, 0, 2, []byte{0xFF, 0xD8}),
		buildRecord(CodecH264, 1, 3, []byte{0, 0, 0, 1, 0x67, 0xBB}),
	}
	addr, done := startFakeServer(t, records)

	frames := make(chan struct{}, 1)
	client := NewCastClient("127.0.0.1", portOf(addr), "i1")
	client.OnFrame = func(Frame) { frames <- struct{}{} }
	if err := client.Start(); err != nil {
		t.Fatalf("start: %v", err)
	}
	defer client.Close()

	select {
	case <-done:
	case <-time.After(2 * time.Second):
		t.Fatal("timeout waiting for server")
	}
	select {
	case <-frames:
	case <-time.After(500 * time.Millisecond):
		t.Fatal("H264 frame after unknown codecs not delivered")
	}
}
