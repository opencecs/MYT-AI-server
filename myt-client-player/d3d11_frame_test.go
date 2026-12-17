//go:build windows

package main

// d3d11_frame_test.go — NV12→BGRA 转换小型样本单测（BT.601 limited-range）。

import (
	"testing"
	"time"
)

func TestNV12ToBGRAColors(t *testing.T) {
	// 2x2 NV12：Y 4 字节 + UV 2 字节（一行 UV，2 像素共享 1 组 → 实际 1 组交错 UV）
	// 样本：全帧 Y=235,U=128,V=128 → 白（255,255,255）
	w, h := int32(2), int32(2)
	nv12 := []byte{235, 235, 235, 235, 128, 128}
	bgra, gw, gh := nv12ToBGRA(nv12, w, h)
	if gw != w || gh != h {
		t.Fatalf("尺寸异常: %dx%d", gw, gh)
	}
	for i := 0; i < 4; i++ {
		b, g, r := bgra[i*4], bgra[i*4+1], bgra[i*4+2]
		if b != 255 || g != 255 || r != 255 || bgra[i*4+3] != 0xFF {
			t.Fatalf("白色样本像素 %d = BGRA(%d,%d,%d,%d), want (255,255,255,255)", i, b, g, r, bgra[i*4+3])
		}
	}
}

func TestNV12ToBGRABlackAndRed(t *testing.T) {
	w, h := int32(2), int32(2)
	// 像素 0：Y=16（luma=0）；像素 1：Y=81（luma=65）。2x2 共享一组 UV（U=90,V=240）
	// → 整帧红调：像素 0 = 暗红 clamp(0,0,179)，像素 1 = 红 (0,0,255)
	nv12 := []byte{16, 81, 16, 81, 90, 240}
	bgra, _, _ := nv12ToBGRA(nv12, w, h)
	// 像素 0：r=(0+409*112+128)>>8=179, g=(-100*(-38)-208*112)>>8<0→0, b=516*(-38)<0→0
	if bgra[2] != 179 || bgra[1] != 0 || bgra[0] != 0 {
		t.Fatalf("像素0 应为暗红 BGRA(0,0,179): (%d,%d,%d)", bgra[0], bgra[1], bgra[2])
	}
	// 像素 1：luma=65 → r=(298*65+409*112+128)>>8=255, g<0→0, b<0→0 → 红
	if bgra[6] != 255 || bgra[5] != 0 || bgra[4] != 0 {
		t.Fatalf("红样本应 BGRA(0,0,255): (%d,%d,%d)", bgra[4], bgra[5], bgra[6])
	}
	// alpha 恒 255
	for i := 0; i < 4; i++ {
		if bgra[i*4+3] != 0xFF {
			t.Fatalf("alpha 应为 255")
		}
	}
}

func TestNV12ToBGRAClamp(t *testing.T) {
	// Y=255,U=0,V=0（u=v=-128 超界）→ 按公式 r=74 g=416 b=20 → g clamp 到 255
	w, h := int32(1), int32(1)
	nv12 := []byte{255, 0, 0}
	bgra, _, _ := nv12ToBGRA(nv12, w, h)
	r, g, b := bgra[2], bgra[1], bgra[0]
	if r != 74 || g != 255 || b != 20 {
		t.Fatalf("clamp 异常: BGRA(%d,%d,%d), want (20,255,74)", b, g, r)
	}
}

func TestProbeWindowAdaptiveSampling(t *testing.T) {
	r := &D3D11Renderer{}
	base := time.Now()
	r.probeFullUntil.Store(base.Add(probeFullWindowDuration).UnixNano())

	// 窗口期内应逐帧触发探针
	for i := 0; i < 10; i++ {
		if !r.shouldRunProbe(base.Add(time.Duration(i*33) * time.Millisecond)) {
			t.Fatalf("窗口期内第 %d 帧应运行探针", i)
		}
	}

	// 超过窗口期后，每 probeSteadySampleStep 帧仅抽检 1 次（第 1、16、31... 帧）
	steady := base.Add(probeFullWindowDuration + time.Second)
	hits := 0
	for i := 0; i < probeSteadySampleStep*2; i++ {
		if r.shouldRunProbe(steady) {
			hits++
		}
	}
	if hits != 2 {
		t.Fatalf("稳态 %d 帧应抽检 2 次，实际 %d 次", probeSteadySampleStep*2, hits)
	}

	// 连续坏帧期间无论是否超窗口期，都必须逐帧探针
	r.badStreakCb.Store(1)
	if !r.shouldRunProbe(steady) {
		t.Fatalf("连续坏帧计数 > 0 时应逐帧探针")
	}
}
