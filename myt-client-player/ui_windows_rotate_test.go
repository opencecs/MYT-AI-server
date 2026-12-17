//go:build windows

package main

import (
	"math"
	"testing"
)

func TestComputeRotatedVideoSizeNoBlackBars(t *testing.T) {
	// 1. 单台默认竖屏外壳 480x798（流 1280x720）旋转变横屏（eff=1280x720）
	// 应精准对齐 16:9，相对偏差 < 1%，零黑边
	w1, h1 := computeRotatedVideoSize(480, 798, 1280, 720, 1800, 960, false)
	ratio1 := float64(w1) / float64(h1)
	want1 := 1280.0 / 720.0
	if math.Abs(ratio1-want1)/want1 > 0.01 {
		t.Fatalf("转横屏后比例失配: %dx%d (%.4f vs %.4f)", w1, h1, ratio1, want1)
	}
	if !decideThresholdFill(w1, h1, 1280, 720, false) {
		t.Fatalf("转横屏后应满足零黑边填满判定: %dx%d", w1, h1)
	}

	// 2. 横屏 1000x563 转回竖屏（eff=720x1280），遇到 125%/150% DPI 小工作区 maxVideoH=740
	// 旧逻辑会单边截断高度到 740 但宽留 563 → 563/740=0.761 导致巨大左右黑边；
	// 新逻辑必须等比缩窄宽度到 ~416，偏差 < 1%，零左右黑边。
	w2, h2 := computeRotatedVideoSize(1000, 563, 720, 1280, 1400, 740, false)
	if h2 > 740 || w2 > 1400 {
		t.Fatalf("超出工作区上限: %dx%d", w2, h2)
	}
	ratio2 := float64(w2) / float64(h2)
	want2 := 720.0 / 1280.0
	if math.Abs(ratio2-want2)/want2 > 0.01 {
		t.Fatalf("受限工作区转竖屏后比例失配（会出左右黑边）: %dx%d (%.4f vs %.4f)", w2, h2, ratio2, want2)
	}
	if !decideThresholdFill(w2, h2, 1280, 720, true) {
		t.Fatalf("受限工作区转竖屏后应满足零黑边填满判定: %dx%d", w2, h2)
	}

	// 3. 全面屏流 720x1600（20:9）转横屏（eff=1600x720）
	w3, h3 := computeRotatedVideoSize(360, 800, 1600, 720, 1800, 960, false)
	ratio3 := float64(w3) / float64(h3)
	want3 := 1600.0 / 720.0
	if math.Abs(ratio3-want3)/want3 > 0.01 {
		t.Fatalf("20:9 全面屏转横屏比例失配: %dx%d (%.4f vs %.4f)", w3, h3, ratio3, want3)
	}
}

func TestClampVideoSizeKeepAspectNeverDistorts(t *testing.T) {
	// 超高（900x1600 放进 1200x700）必须同时缩宽到 394x700，严禁 900x700
	w, h := clampVideoSizeKeepAspect(900, 1600, 720, 1280, 1200, 700)
	if w > 1200 || h > 700 {
		t.Fatalf("超界: %dx%d", w, h)
	}
	if math.Abs(float64(w)/float64(h)-720.0/1280.0) > 0.01 {
		t.Fatalf("等比截断失效: %dx%d", w, h)
	}
}
