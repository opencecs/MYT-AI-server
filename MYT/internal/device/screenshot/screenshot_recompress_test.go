package screenshot

// screenshot_recompress_test.go — 重压缩 helper 单测。
//
// 覆盖：PNG→JPEG q75 显著缩小；已是大 JPEG 重编码仍缩小；小 JPEG 跳过不动；
// 非图字节透传；同输入输出逐字节一致（保证 storeImage 字节 diff 有效）。

import (
	"bytes"
	"image"
	"image/color"
	"image/jpeg"
	"image/png"
	"sync"
	"testing"
)

// makeTestImage 生成指定尺寸的测试图（伪随机噪声：接近真实截图的不可压缩性，
// 纯色/平滑渐变图 JPEG 压得过分好，测不出代表性数据）。
func makeTestImage(t *testing.T, w, h int) image.Image {
	t.Helper()
	img := image.NewRGBA(image.Rect(0, 0, w, h))
	seed := uint32(12345)
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			seed = seed*1664525 + 1013904223 // LCG 伪随机
			img.Set(x, y, color.RGBA{
				R: uint8(seed >> 16),
				G: uint8(seed >> 8),
				B: uint8(seed),
				A: 255,
			})
		}
	}
	return img
}

// encodeTestImage 把测试图编码为指定格式的字节。
func encodeTestImage(t *testing.T, img image.Image, format string, quality int) []byte {
	t.Helper()
	var buf bytes.Buffer
	var err error
	if format == "png" {
		err = png.Encode(&buf, img)
	} else {
		err = jpeg.Encode(&buf, img, &jpeg.Options{Quality: quality})
	}
	if err != nil {
		t.Fatalf("编码测试 %s 失败: %v", format, err)
	}
	return buf.Bytes()
}

func TestRecompressPNGToJPEG(t *testing.T) {
	src := encodeTestImage(t, makeTestImage(t, 320, 711), "png", 0)
	out, ct := recompressImage(src)
	if ct != "image/jpeg" {
		t.Fatalf("期望 image/jpeg，得到 %q", ct)
	}
	if !bytes.HasPrefix(out, jpegMagic) {
		t.Fatal("输出不是 JPEG 魔数")
	}
	ratio := float64(len(out)) / float64(len(src))
	t.Logf("PNG %dB → JPEG %dB（%.1f%%）", len(src), len(out), ratio*100)
	if ratio > 0.5 {
		t.Fatalf("压缩收益不足：PNG %d → JPEG %d", len(src), len(out))
	}
}

func TestRecompressLargeJPEG(t *testing.T) {
	// q95 的大 JPEG（模拟 V3/公网 1080p 原图）→ q75 应显著缩小
	src := encodeTestImage(t, makeTestImage(t, 320, 711), "jpeg", 95)
	out, ct := recompressImage(src)
	if ct != "image/jpeg" || !bytes.HasPrefix(out, jpegMagic) {
		t.Fatalf("期望原样返回 JPEG，得到 ct=%q", ct)
	}
	t.Logf("JPEG q95 %dB → q75 %dB", len(src), len(out))
	if len(out) >= len(src) {
		t.Fatalf("q75 重编码未缩小: %d → %d", len(src), len(out))
	}
}

func TestRecompressSmallJPEGSkipped(t *testing.T) {
	src := encodeTestImage(t, makeTestImage(t, 64, 128), "jpeg", 75)
	if len(src) >= recompressJPEGSkipSize {
		t.Fatalf("测试前提不成立：小 JPEG 应小于阈值 %d，实际 %d", recompressJPEGSkipSize, len(src))
	}
	out, ct := recompressImage(src)
	if ct != "image/jpeg" || !bytes.Equal(out, src) {
		t.Fatal("小 JPEG 应原样返回（避免无谓的一代画质损失）")
	}
}

func TestRecompressNonImagePassthrough(t *testing.T) {
	data := []byte(`{"error":"not an image"}`)
	out, ct := recompressImage(data)
	if ct != "" || !bytes.Equal(out, data) {
		t.Fatal("非图字节应原样透传且 contentType 为空")
	}
}

func TestRecompressDeterministic(t *testing.T) {
	src := encodeTestImage(t, makeTestImage(t, 320, 711), "png", 0)
	out1, _ := recompressImage(src)
	out2, _ := recompressImage(src)
	if !bytes.Equal(out1, out2) {
		t.Fatal("同输入两次重编码输出不一致，会破坏 storeImage 字节 diff")
	}
}

func TestRecompressUnchangedForSameSource(t *testing.T) {
	// storeImage 场景：服务端返回同画面同字节 → 重压缩结果也同字节 → diff 判"未变化"
	src := encodeTestImage(t, makeTestImage(t, 320, 711), "png", 0)
	a, ctA := recompressImage(src)
	b, ctB := recompressImage(src)
	if ctA != ctB || !bytes.Equal(a, b) {
		t.Fatal("重压缩破坏了未变化画面的字节一致性")
	}
}

func TestRecompressDownsamplePortrait1080p(t *testing.T) {
	src := encodeTestImage(t, makeTestImage(t, 1080, 1920), "jpeg", 85)
	out, ct := recompressImage(src)
	if ct != "image/jpeg" {
		t.Fatalf("期望 image/jpeg，得到 %q", ct)
	}
	cfg, err := jpeg.DecodeConfig(bytes.NewReader(out))
	if err != nil {
		t.Fatalf("解码输出尺寸失败: %v", err)
	}
	if cfg.Width != 480 || cfg.Height != 853 {
		t.Fatalf("1080×1920 应下采样为 480×853，实际 %dx%d", cfg.Width, cfg.Height)
	}
	t.Logf("1080p 竖屏 %dB → 480×853 q88 %dB", len(src), len(out))
}

func TestRecompressDownsampleLandscape1080p(t *testing.T) {
	src := encodeTestImage(t, makeTestImage(t, 1920, 1080), "jpeg", 85)
	out, ct := recompressImage(src)
	if ct != "image/jpeg" {
		t.Fatalf("期望 image/jpeg，得到 %q", ct)
	}
	cfg, err := jpeg.DecodeConfig(bytes.NewReader(out))
	if err != nil {
		t.Fatalf("解码输出尺寸失败: %v", err)
	}
	if cfg.Width != 853 || cfg.Height != 480 {
		t.Fatalf("1920×1080 横屏应按短边下采样为 853×480，实际 %dx%d", cfg.Width, cfg.Height)
	}
}

func TestRecompressLowEntropy1080pStillDownsampled(t *testing.T) {
	// 模拟白底黑字设置页（1080×1920 但 JPEG 体积 < 16KB）：不能被小图阈值跳过
	img := image.NewRGBA(image.Rect(0, 0, 1080, 1920))
	for y := 0; y < 1920; y++ {
		for x := 0; x < 1080; x++ {
			c := color.RGBA{255, 255, 255, 255}
			if y >= 200 && y < 206 && x >= 100 && x < 500 {
				c = color.RGBA{20, 20, 20, 255}
			}
			img.Set(x, y, c)
		}
	}
	src := encodeTestImage(t, img, "jpeg", 75)
	out, ct := recompressImage(src)
	if ct != "image/jpeg" {
		t.Fatalf("期望 image/jpeg，得到 %q", ct)
	}
	cfg, err := jpeg.DecodeConfig(bytes.NewReader(out))
	if err != nil {
		t.Fatalf("解码输出尺寸失败: %v", err)
	}
	if cfg.Width != 480 || cfg.Height != 853 {
		t.Fatalf("低熵 1080p 图也应下采样为 480×853（原 %dB），实际 %dx%d", len(src), cfg.Width, cfg.Height)
	}
}

func TestSharpenLumaBoostsEdgeContrastWithoutColorShift(t *testing.T) {
	// 构造灰底上的细竖线（模拟下采样后的柔和笔画边缘）
	src := image.NewRGBA(image.Rect(0, 0, 11, 11))
	for y := 0; y < 11; y++ {
		for x := 0; x < 11; x++ {
			v := uint8(200)
			if x == 5 {
				v = 80
			} else if x == 4 || x == 6 {
				v = 140
			}
			src.SetRGBA(x, y, color.RGBA{v, v, v, 255})
		}
	}
	out := sharpenLumaRGBA(src)
	center := out.RGBAAt(5, 5)
	if center.R >= 80 {
		t.Fatalf("期望深色笔画中心更清晰（亮度 < 80），实际 %d", center.R)
	}
	if center.R != center.G || center.G != center.B {
		t.Fatalf("灰度像素锐化不得偏色，实际 RGB=(%d,%d,%d)", center.R, center.G, center.B)
	}
	// 平坦区域（远离边缘）保持不变
	flat := out.RGBAAt(1, 5)
	if flat.R != 200 || flat.G != 200 || flat.B != 200 {
		t.Fatalf("平坦区域不应被扰动，实际 RGB=(%d,%d,%d)", flat.R, flat.G, flat.B)
	}
}

func TestRecompressImageConcurrentPoolDeterministic(t *testing.T) {
	src := encodeTestImage(t, makeTestImage(t, 720, 1280), "jpeg", 90)
	want, wantCT := recompressImage(src)
	if wantCT != "image/jpeg" || len(want) == 0 {
		t.Fatalf("基线重压缩异常: ct=%q len=%d", wantCT, len(want))
	}
	const workers = 16
	var wg sync.WaitGroup
	errs := make(chan string, workers)
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			got, ct := recompressImage(src)
			if ct != wantCT || !bytes.Equal(got, want) {
				errs <- "concurrent recompress mismatch"
			}
		}()
	}
	wg.Wait()
	close(errs)
	for msg := range errs {
		t.Fatal(msg)
	}
}
