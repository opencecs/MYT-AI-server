//go:build windows

package main

// whip_audio_test.go — WHIP 音频链路纯函数测试（μ-law 往返 + 重采样）。
// 不做真机 e2e（设备端 fkcam 音频链路另验）。

import (
	"math"
	"testing"
)

// genSine 生成指定频率/幅度的 int16 正弦样本。
func genSine(hz float64, n int, amp int16) []int16 {
	out := make([]int16, n)
	for i := range out {
		v := float64(amp) * math.Sin(2*math.Pi*hz*float64(i)/44100)
		out[i] = int16(math.Round(v))
	}
	return out
}

// TestMuLawRoundTrip 正弦/极值样本 encode→decode 误差在 ±量化步长内。
// μ-law 对数量化在幅值 A 附近的量化步长约 ≈ A/16（低段为段内线性 8 级），
// 用「相对幅值 8%」作为宽松上界覆盖全幅值范围；极值/静音单独断言。
func TestMuLawRoundTrip(t *testing.T) {
	// 静音与极值：编解码应基本还原（0→0；±满幅→±接近满幅）
	if got := mulawToPcm([]byte{mulawEncodeOne(0)})[0]; got != 0 {
		t.Errorf("mulaw(0) 往返 = %d, want 0", got)
	}
	for _, v := range []int16{100, -100, 16000, -16000, 32000, -32000, 32767, -32768} {
		got := mulawToPcm([]byte{mulawEncodeOne(v)})[0]
		if v > 0 && got <= 0 || v < 0 && got >= 0 {
			t.Errorf("mulaw(%d) 往返符号丢失: got %d", v, got)
		}
		if rel := math.Abs(float64(got-v)) / math.Abs(float64(v)); rel > 0.08 {
			t.Errorf("mulaw(%d) 往返 = %d，相对误差 %.1f%% > 8%%", v, got, rel*100)
		}
	}
	// 1kHz 正弦（幅度 16000）：逐样本误差在量化范围内
	// μ-law 第 7 段步长 256、第 6 段 128，逐段放宽：|误差| ≤ max(256, |v|/8)
	sine := genSine(1000, 1000, 16000)
	for i, v := range sine {
		got := mulawToPcm([]byte{mulawEncodeOne(v)})[0]
		bound := int(math.Max(256, math.Abs(float64(v))/8))
		if diff := int(got) - int(v); diff < -bound || diff > bound {
			t.Errorf("sine[%d]=%d 往返 = %d，超出 ±%d", i, v, got, bound)
		}
	}
}

// TestMuLawKnownVectors 已知锚点：μ-law 标准零（0xFF=解码 0 附近）与满幅符号位。
func TestMuLawKnownVectors(t *testing.T) {
	// 0xFF（取反后 0x00 → sign=0,exp=0,man=0 → 0x84）是 μ-law 的"静音"编码
	if got := mulawEncodeOne(0); got != 0xFF {
		t.Errorf("mulawEncodeOne(0) = %02X, want FF", got)
	}
	// 最大正值：+32767 → clamp 32635 +0x84=0x7FFF → exp=7,man=15,sign=0
	// → ^(0x7F)=0x80
	if got := mulawEncodeOne(32767); got != 0x80 {
		t.Errorf("mulawEncodeOne(32767) = %02X, want 80", got)
	}
	// 最大负值 → 同上 + sign → ^(0xFF)=0x00
	if got := mulawEncodeOne(-32768); got != 0x00 {
		t.Errorf("mulawEncodeOne(-32768) = %02X, want 00", got)
	}
	// ±1 落在 μ-law 死区（编码 0xFF/0x7F），解码为 0 是标准行为
	if got := mulawEncodeOne(1); got != 0xFF {
		t.Errorf("mulawEncodeOne(1) = %02X, want FF", got)
	}
	if got := mulawEncodeOne(-1); got != 0x7F {
		t.Errorf("mulawEncodeOne(-1) = %02X, want 7F", got)
	}
}

// TestResample44k1To8k 1kHz 正弦 1s（44100 样本）→ 8000 样本，频率保持
// （过零检测：8000 样本 @1kHz 应有 8 个正过零），输出单调分段对应输入。
func TestResample44k1To8k(t *testing.T) {
	const inN = 44100
	in := genSine(1000, inN, 12000)
	out := make([]int16, 8000)
	n := resample44k1To8k(in, out)
	if n != 8000 {
		t.Fatalf("resample 1s 输出 = %d 样本, want 8000", n)
	}
	// 过零计数（正过零：prev<=0 && cur>0）：1kHz 正弦 1s = 1000 个周期 = 1000 次正过零
	zc := 0
	for i := 1; i < n; i++ {
		if out[i-1] <= 0 && out[i] > 0 {
			zc++
		}
	}
	if zc != 1000 {
		t.Errorf("1kHz@1s 正过零 = %d, want 1000", zc)
	}
	// 幅值保持：最近邻抽取不衰减峰值
	peak := int16(0)
	for _, v := range out[:2000] {
		if v > peak {
			peak = v
		}
	}
	if peak < 11000 {
		t.Errorf("输出峰值 %d 过低（最近邻应保持 ~12000）", peak)
	}
	// 漂移检查：0.5s 处（输出 idx 4000）应对应输入 idx 4000*441/80=22050，即 10.5 个周期 → 半周期处过零附近（值≈0）
	mid := out[4000]
	if mid > 1500 {
		t.Errorf("0.5s 处采样值 %d 应接近 0（相位无漂移）", mid)
	}
	// 不足整帧：输入 441 样本 → 恰好 80 输出
	in2 := genSine(440, 441, 8000)
	out2 := make([]int16, 100)
	if n2 := resample44k1To8k(in2, out2); n2 != 80 {
		t.Errorf("441 输入样本 → %d 输出, want 80", n2)
	}
}
