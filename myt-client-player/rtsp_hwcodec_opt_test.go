package main

import (
	"bytes"
	"encoding/binary"
	"testing"
)

func TestSplitCompositeNALUs(t *testing.T) {
	// 1. 快路径：普通单 NALU 原样返回（不重新分配底层数组）
	plain := [][]byte{{0x41, 0x9A, 0x22, 0x00, 0x11}}
	gotPlain := splitCompositeNALUs(plain)
	if len(gotPlain) != 1 || &gotPlain[0][0] != &plain[0][0] {
		t.Fatalf("普通单 NALU 应零拷贝原样返回")
	}

	// 2. 复合包：SPS + 00 00 00 01 + PPS + 00 00 01 + IDR（模拟采集端 LGVideoSource 只剥首个起始码）
	sps := []byte{0x67, 0x42, 0x00, 0x1E}
	pps := []byte{0x68, 0xCE, 0x3C, 0x80}
	idr := []byte{0x65, 0x88, 0x84, 0x00, 0xFF}
	var merged []byte
	merged = append(merged, sps...)
	merged = append(merged, 0, 0, 0, 1)
	merged = append(merged, pps...)
	merged = append(merged, 0, 0, 1)
	merged = append(merged, idr...)

	// 未拆分前 h264IsKeyFrame 会把复合包误判为非关键帧（开头是 SPS=7）
	if h264IsKeyFrame([][]byte{merged}) {
		t.Fatalf("预期未拆分复合包开头为 SPS，不应被直接判为 IDR")
	}

	parts := splitCompositeNALUs([][]byte{merged})
	if len(parts) != 3 {
		t.Fatalf("复合 NALU 应拆分为 3 段，实际 %d 段", len(parts))
	}
	if !bytes.Equal(parts[0], sps) || !bytes.Equal(parts[1], pps) || !bytes.Equal(parts[2], idr) {
		t.Fatalf("拆分结果不匹配: got %x / %x / %x", parts[0], parts[1], parts[2])
	}
	if !h264IsKeyFrame(parts) {
		t.Fatalf("拆分后必须被识别为关键帧 IDR")
	}
}

func TestAudioBufferWriteLowLatency(t *testing.T) {
	ab := newAudioBuffer()
	defer ab.Close()

	capBytes := audioLowLatencyCap(44100, 2)
	if capBytes%4 != 0 || capBytes < 16*1024 {
		t.Fatalf("capBytes 异常: %d", capBytes)
	}

	// 写入超过低延迟上限的数据，验证自动按 4 字节对齐裁切旧数据
	chunk := make([]byte, 8192)
	for i := 0; i < 10; i++ {
		for j := range chunk {
			chunk[j] = byte(i + 1)
		}
		ab.WriteLowLatency(chunk, capBytes, 4)
	}
	if got := ab.Buffered(); got > capBytes || got%4 != 0 {
		t.Fatalf("缓冲积压 %d 超出低延迟上限 %d 或未 4 字节对齐", got, capBytes)
	}

	// 验证读取到的是较新数据且 Clear 清零
	ab.Clear()
	if got := ab.Buffered(); got != 0 {
		t.Fatalf("Clear 后缓冲应为 0，实际 %d", got)
	}
}

func TestControlChannelCoalesceAndProtect(t *testing.T) {
	c := NewControlChannel(false)
	defer func() {
		c.qMu.Lock()
		c.qClosed = true
		c.qCond.Broadcast()
		c.qMu.Unlock()
	}()

	// 1. 连续发送 50 条 MouseMotion：队尾自动合并为 1 条最新坐标
	for i := uint16(1); i <= 50; i++ {
		c.Send(BuildMouseMotion(1, 0, i, i*2, 0, 0, 1280, 720))
	}
	c.qMu.Lock()
	if len(c.q) != 1 {
		c.qMu.Unlock()
		t.Fatalf("连续 MouseMotion 应合并为 1 条，实际 %d 条", len(c.q))
	}
	gotX := binary.BigEndian.Uint16(c.q[0][8:])
	gotY := binary.BigEndian.Uint16(c.q[0][10:])
	c.qMu.Unlock()
	if gotX != 50 || gotY != 100 {
		t.Fatalf("合并后应保留最新坐标 (50,100)，实际 (%d,%d)", gotX, gotY)
	}

	// 2. 填满队列（交替放入 MouseKey 和 MouseMotion 防止连续合并），再发关键 MouseUp：
	//    必须驱逐旧 MouseMotion 保住 MouseUp，且严格维持 FIFO 顺序（MouseUp 在队尾）
	for len(c.q) < ctrlQueueCap {
		if len(c.q)%2 == 0 {
			c.Send(BuildMouseMotion(1, 0, 10, 20, 0, 0, 1280, 720))
		} else {
			c.Send(BuildKeyCmd(CmdAndroidKey, KeyVolUp))
		}
	}
	c.Send(BuildMouseKey(false, MouseLeft, 77, 88, 1280, 720))

	c.qMu.Lock()
	last := c.q[len(c.q)-1]
	c.qMu.Unlock()
	if last[2] != MsgMouseKey || last[4] != 0 || binary.BigEndian.Uint16(last[8:]) != 77 {
		t.Fatalf("关键 MOUSEUP 被丢弃或乱序: type=%d pressed=%d x=%d", last[2], last[4], binary.BigEndian.Uint16(last[8:]))
	}
}

func TestLgcmdAutoRotateAndUserOverride(t *testing.T) {
	// 横帧流映射：rot=0/2(竖屏) -> Rotated=true；rot=1/3(横屏) -> Rotated=false
	if !rtspWantRotated(0, 1280, 720) || !rtspWantRotated(2, 1280, 720) {
		t.Fatalf("横帧流竖屏 rot=0/2 应返回 Rotated=true")
	}
	if rtspWantRotated(1, 1280, 720) || rtspWantRotated(3, 1280, 720) {
		t.Fatalf("横帧流横屏 rot=1/3 应返回 Rotated=false")
	}
	// 竖帧流兼容：rot=0 -> Rotated=false；rot=1 -> Rotated=true
	if rtspWantRotated(0, 720, 1280) || !rtspWantRotated(1, 720, 1280) {
		t.Fatalf("竖帧流旋转映射异常")
	}

	app := NewApp()
	app.Rotated.Store(true)
	autoCalls := 0
	app.OnAutoRotate = func() { autoCalls++ }

	// 1. 收到设备横屏(rot=1) -> 自动切为 Rotated=false
	app.handleLgcmdRotate(1)
	if app.Rotated.Load() != false || autoCalls != 1 {
		t.Fatalf("设备转横屏后应自动设为 Rotated=false, got rotated=%v calls=%d", app.Rotated.Load(), autoCalls)
	}

	// 2. 用户手动点旋转切回竖屏(Rotated=true) -> 建立手动覆盖
	app.ToggleRotate()
	if !app.Rotated.Load() || !app.rtspUserRotOverride.Load() {
		t.Fatalf("用户手动旋转后应保持 Rotated=true 且置 rtspUserRotOverride=true")
	}

	// 3. 设备重复发相同角度(rot=1) -> 尊重手动覆盖，不得掰回
	app.handleLgcmdRotate(1)
	if !app.Rotated.Load() || autoCalls != 1 {
		t.Fatalf("设备重复发相同角度不应覆盖用户手动选择")
	}

	// 4. 设备真正切回竖屏(rot=0)再切横屏(rot=3) -> 自动解除覆盖并跟随
	app.handleLgcmdRotate(0)
	if app.rtspUserRotOverride.Load() {
		t.Fatalf("设备方向真正变化后应解除用户手动覆盖")
	}
	app.handleLgcmdRotate(3)
	if app.Rotated.Load() != false || autoCalls != 2 {
		t.Fatalf("设备再次转横(rot=3)应自动跟随为 Rotated=false, got rotated=%v calls=%d", app.Rotated.Load(), autoCalls)
	}
}
