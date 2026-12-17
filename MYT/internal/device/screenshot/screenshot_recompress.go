package screenshot

// screenshot_recompress.go — 截图高质量缩略图与重压缩（清晰度 + 载荷双优化）。
//
// 背景：
//   - 原图通常为 720×1280 / 1080×1920，而卡片墙单卡列宽仅 ~120~225px。
//     把 1080p 原图直接丢给浏览器做 5×~9× 单步下采样，Chromium/Skia GPU 会落入
//     双线性 / Trilinear Mipmap，导致小字笔画发虚、发灰、像蒙雾。
//   - 同时 9082 原图已是 JPEG，若再按 q75 二次编码会进一步吃掉文字高频边缘。
//
// 处理（纯 Go 零外部依赖，三条抓图通道唯一汇聚点）：
//   1. 短边 > 480px 时：先做可分离精确面积平均（Area-Average）下采样至短边 480px
//      （竖屏 1080×1920 → 480×853，横屏 1920×1080 → 853×480，在 100%~200% DPI 下
//      保持 2× 以上像素冗余，避免浏览器掉进深层 Mipmap，同时将单张解码显存降低 ~85%）；
//   2. 紧接一步 3×3 轻量亮度 Unsharp Mask（仅锐化亮度 Y、带噪声门限，不引入彩色镶边），
//      专门补偿下采样造成的文字笔画对比度衰减；
//   3. 以 JPEG q88 编码（缩略图体积小且显著减少文字周围的振铃/涂抹噪点）。
//   4. 短边本就 ≤ 480px 时不缩放：PNG 转 JPEG q88，小 JPEG 原样保留避免二次劣化。
//
// 确定性说明：纯确定性像素计算，相同输入字节输出逐字节一致，保证 storeImage 字节 diff 有效。

import (
	"bytes"
	"image"
	"image/color"
	"image/jpeg"
	"image/png"
	"io"
	"log"
	"math"
	"runtime"
	"sync"
)

const (
	// recompressMaxShortSide 缩略图短边上限（像素）：竖屏控宽 480、横屏控高 480。
	recompressMaxShortSide = 480
	// recompressJPEGQuality JPEG 编码质量：480px 缩略图下 q88 体积仍很小且保留清晰文字边缘。
	recompressJPEGQuality = 88
	// recompressJPEGSkipSize 已是 JPEG、短边 ≤ 480 且体积不超过该阈值（32KB，覆盖 level=1/2
	// 180×320 与 360×640 常规截图）时直接原样保留，避免无意义的二次有损编码。
	recompressJPEGSkipSize = 32 << 10
	// 轻量亮度 Unsharp Mask 参数：强度 0.35（35/100），门限 2（屏蔽平坦区域微弱噪点）。
	sharpenAmountNum = 35
	sharpenAmountDen = 100
	sharpenThreshold = 2

	// 池化缓冲回收入池上限，避免偶发超大分辨率截图长期占内存。
	maxPooledBytes = 16 << 20
	maxPooledF32   = 4 << 20
	maxPooledI32   = 2 << 20
)

// recompressSem 限制重压缩 CPU 并发数，避免 32+ 个 I/O worker 同时跑图像编解码打满宿主机 CPU 拖卡前端 UI。
var recompressSem = make(chan struct{}, recompressConcurrency())

func recompressConcurrency() int {
	n := runtime.NumCPU() / 2
	if n < 2 {
		return 2
	}
	if n > 6 {
		return 6
	}
	return n
}

var (
	rgbBufPool  = sync.Pool{New: func() any { b := make([]byte, 0); return &b }}
	tmpF32Pool  = sync.Pool{New: func() any { b := make([]float32, 0); return &b }}
	lumaI32Pool = sync.Pool{New: func() any { b := make([]int32, 0); return &b }}
	rgbaPixPool = sync.Pool{New: func() any { b := make([]byte, 0); return &b }}
)

func getByteSlice(pool *sync.Pool, n int) (*[]byte, []byte) {
	bp := pool.Get().(*[]byte)
	if cap(*bp) < n {
		*bp = make([]byte, n)
	} else {
		*bp = (*bp)[:n]
	}
	return bp, *bp
}

func putByteSlice(pool *sync.Pool, bp *[]byte) {
	if cap(*bp) <= maxPooledBytes {
		pool.Put(bp)
	}
}

// pngMagic / jpegMagic 图片魔数（输入格式按魔数判断，不信任响应头）。
var (
	pngMagic  = []byte{0x89, 'P', 'N', 'G', 0x0D, 0x0A, 0x1A, 0x0A}
	jpegMagic = []byte{0xFF, 0xD8, 0xFF}
)

// recompressImage 把抓到的图转为清晰缩略图 JPEG，返回 (新字节, 新 Content-Type)。
//
// 输入按魔数判断：
//   - PNG → 解码，短边 > 480 时面积平均下采样 + 轻量亮度锐化，编码 JPEG q88；
//   - JPEG → 短边 ≤ 480 且体积 ≤ 16KB 直接原样返回（零二次劣化）；
//     短边 > 480 时下采样 + 轻量亮度锐化 + JPEG q88（即使纯色文字图原体积较小也必须下采样，
//     避免浏览器 7× 硬缩导致发糊）；
//   - 其他/解码失败 → 原样透传、contentType 返回空串。
func recompressImage(data []byte) ([]byte, string) {
	switch {
	case bytes.HasPrefix(data, pngMagic):
		out, ok := processImage(data, png.Decode, true)
		if !ok {
			log.Printf("[screenshot] PNG→JPEG 重编码失败或无收益，保留原图: len=%d", len(data))
			return data, ""
		}
		return out, "image/jpeg"
	case bytes.HasPrefix(data, jpegMagic):
		if len(data) <= recompressJPEGSkipSize {
			// 只读 JPEG 头几十字节确认尺寸：短边 ≤ 480 的常规小图原样跳过（避免二次有损压缩），
			// 大分辨率低熵文字图仍走高质量面积平均下采样 + 轻量亮度锐化。
			if cfg, err := jpeg.DecodeConfig(bytes.NewReader(data)); err == nil && minInt(cfg.Width, cfg.Height) <= recompressMaxShortSide {
				return data, "image/jpeg"
			}
		}
		out, ok := processImage(data, jpeg.Decode, false)
		if !ok {
			log.Printf("[screenshot] JPEG 重编码失败或无收益，保留原图: len=%d", len(data))
			return data, "image/jpeg"
		}
		return out, "image/jpeg"
	default:
		return data, ""
	}
}

// processImage 解码 →（按需下采样 + 轻量亮度锐化）→ JPEG q88 编码。
// 发生下采样或格式转换（PNG→JPEG）时优先产出清晰缩略图；同尺寸 JPEG 仅在体积变小时替换。
func processImage(data []byte, decode func(io.Reader) (image.Image, error), isPNG bool) ([]byte, bool) {
	recompressSem <- struct{}{}
	defer func() { <-recompressSem }()

	img, err := decode(bytes.NewReader(data))
	if err != nil {
		return nil, false
	}

	b := img.Bounds()
	srcW, srcH := b.Dx(), b.Dy()
	if srcW <= 0 || srcH <= 0 {
		return nil, false
	}

	dstW, dstH := fitShortSide(srcW, srcH, recompressMaxShortSide)
	resized := dstW < srcW || dstH < srcH

	var outImg image.Image = img
	var rgbaBP *[]byte
	if resized {
		var down *image.RGBA
		down, rgbaBP = downsampleAreaRGBAPooled(img, dstW, dstH)
		sharpenLumaRGBAInPlace(down)
		outImg = down
	}

	var buf bytes.Buffer
	err = jpeg.Encode(&buf, outImg, &jpeg.Options{Quality: recompressJPEGQuality})
	if rgbaBP != nil {
		putByteSlice(&rgbaPixPool, rgbaBP)
	}
	if err != nil {
		return nil, false
	}
	out := buf.Bytes()
	// 同尺寸 JPEG 若未缩小则不替换，避免白吃一代画质损失；
	// PNG 转 JPEG 要求体积有收益；已做下采样锐化的高分辨率图直接采用以保证小字清晰度。
	if !resized && len(out) >= len(data) {
		return nil, false
	}
	if isPNG && !resized && len(out) >= len(data) {
		return nil, false
	}
	return out, true
}

func minInt(a, b int) int {
	if a < b {
		return a
	}
	return b
}

// fitShortSide 按短边上限等比缩放尺寸；短边未超限时返回原尺寸。
func fitShortSide(w, h, maxShort int) (int, int) {
	short := minInt(w, h)
	if short <= maxShort || maxShort <= 0 {
		return w, h
	}
	scale := float64(maxShort) / float64(short)
	dw := int(math.Round(float64(w) * scale))
	dh := int(math.Round(float64(h) * scale))
	if dw < 1 {
		dw = 1
	}
	if dh < 1 {
		dh = 1
	}
	return dw, dh
}

// imageToRGBInto 将任意 image.Image 提取到复用缓冲的紧凑 3 字节/像素 RGB 切片（消除每帧 6MB 堆分配）。
func imageToRGBInto(img image.Image, rgb []byte) (int, int) {
	b := img.Bounds()
	w, h := b.Dx(), b.Dy()

	switch src := img.(type) {
	case *image.YCbCr:
		for y := 0; y < h; y++ {
			sy := b.Min.Y + y
			rowOff := y * w * 3
			for x := 0; x < w; x++ {
				sx := b.Min.X + x
				yi := src.YOffset(sx, sy)
				ci := src.COffset(sx, sy)
				r, g, bl := color.YCbCrToRGB(src.Y[yi], src.Cb[ci], src.Cr[ci])
				off := rowOff + x*3
				rgb[off] = r
				rgb[off+1] = g
				rgb[off+2] = bl
			}
		}
	case *image.RGBA:
		for y := 0; y < h; y++ {
			srcOff := (b.Min.Y+y-src.Rect.Min.Y)*src.Stride + (b.Min.X-src.Rect.Min.X)*4
			dstOff := y * w * 3
			for x := 0; x < w; x++ {
				rgb[dstOff] = src.Pix[srcOff]
				rgb[dstOff+1] = src.Pix[srcOff+1]
				rgb[dstOff+2] = src.Pix[srcOff+2]
				srcOff += 4
				dstOff += 3
			}
		}
	case *image.NRGBA:
		for y := 0; y < h; y++ {
			srcOff := (b.Min.Y+y-src.Rect.Min.Y)*src.Stride + (b.Min.X-src.Rect.Min.X)*4
			dstOff := y * w * 3
			for x := 0; x < w; x++ {
				rgb[dstOff] = src.Pix[srcOff]
				rgb[dstOff+1] = src.Pix[srcOff+1]
				rgb[dstOff+2] = src.Pix[srcOff+2]
				srcOff += 4
				dstOff += 3
			}
		}
	default:
		for y := 0; y < h; y++ {
			sy := b.Min.Y + y
			rowOff := y * w * 3
			for x := 0; x < w; x++ {
				r, g, bl, _ := img.At(b.Min.X+x, sy).RGBA()
				off := rowOff + x*3
				rgb[off] = uint8(r >> 8)
				rgb[off+1] = uint8(g >> 8)
				rgb[off+2] = uint8(bl >> 8)
			}
		}
	}
	return w, h
}

type areaSpan struct {
	start   int
	weights []float32
}

// buildAreaSpans 预计算一维精确面积平均权重表（边缘小数加权，零摩尔纹/步进抖动）。
func buildAreaSpans(srcLen, dstLen int) []areaSpan {
	spans := make([]areaSpan, dstLen)
	scale := float64(srcLen) / float64(dstLen)
	invScale := float32(1.0 / scale)
	for d := 0; d < dstLen; d++ {
		f0 := float64(d) * scale
		f1 := float64(d+1) * scale
		i0 := int(math.Floor(f0))
		i1 := int(math.Ceil(f1))
		if i0 < 0 {
			i0 = 0
		}
		if i1 > srcLen {
			i1 = srcLen
		}
		if i1 <= i0 {
			i1 = i0 + 1
		}
		ws := make([]float32, i1-i0)
		for s := i0; s < i1; s++ {
			lo := math.Max(f0, float64(s))
			hi := math.Min(f1, float64(s+1))
			w := hi - lo
			if w < 0 {
				w = 0
			}
			ws[s-i0] = float32(w) * invScale
		}
		spans[d] = areaSpan{start: i0, weights: ws}
	}
	return spans
}

// downsampleAreaRGBAPooled 可分离二维精确面积平均下采样（使用 sync.Pool 复用全部临时大缓冲，
// 调用方在消费完返回图像后须归还 pixBP 到 rgbaPixPool）。
func downsampleAreaRGBAPooled(img image.Image, dstW, dstH int) (*image.RGBA, *[]byte) {
	b := img.Bounds()
	srcW, srcH := b.Dx(), b.Dy()
	rgbBP, srcRGB := getByteSlice(&rgbBufPool, srcW*srcH*3)
	defer putByteSlice(&rgbBufPool, rgbBP)
	imageToRGBInto(img, srcRGB)

	xSpans := buildAreaSpans(srcW, dstW)
	ySpans := buildAreaSpans(srcH, dstH)

	// Pass 1: 水平下采样 srcW×srcH → dstW×srcH（复用 float32 缓冲）
	tmpNeed := srcH * dstW * 3
	tmpBP := tmpF32Pool.Get().(*[]float32)
	if cap(*tmpBP) < tmpNeed {
		*tmpBP = make([]float32, tmpNeed)
	} else {
		*tmpBP = (*tmpBP)[:tmpNeed]
	}
	tmp := *tmpBP
	defer func() {
		if cap(*tmpBP) <= maxPooledF32 {
			tmpF32Pool.Put(tmpBP)
		}
	}()

	for y := 0; y < srcH; y++ {
		srcRow := y * srcW * 3
		tmpRow := y * dstW * 3
		for dx := 0; dx < dstW; dx++ {
			sp := xSpans[dx]
			var r, g, bl float32
			srcIdx := srcRow + sp.start*3
			for _, w := range sp.weights {
				r += float32(srcRGB[srcIdx]) * w
				g += float32(srcRGB[srcIdx+1]) * w
				bl += float32(srcRGB[srcIdx+2]) * w
				srcIdx += 3
			}
			outIdx := tmpRow + dx*3
			tmp[outIdx] = r
			tmp[outIdx+1] = g
			tmp[outIdx+2] = bl
		}
	}

	// Pass 2: 垂直下采样 dstW×srcH → dstW×dstH（复用 RGBA 像素缓冲）
	pixBP, pix := getByteSlice(&rgbaPixPool, dstW*dstH*4)
	dst := &image.RGBA{Pix: pix, Stride: dstW * 4, Rect: image.Rect(0, 0, dstW, dstH)}
	tmpStride := dstW * 3
	for dy := 0; dy < dstH; dy++ {
		sp := ySpans[dy]
		dstRow := dy * dst.Stride
		for dx := 0; dx < dstW; dx++ {
			var r, g, bl float32
			colOff := dx * 3
			for i, w := range sp.weights {
				tIdx := (sp.start+i)*tmpStride + colOff
				r += tmp[tIdx] * w
				g += tmp[tIdx+1] * w
				bl += tmp[tIdx+2] * w
			}
			pIdx := dstRow + dx*4
			dst.Pix[pIdx] = clampByte(int(r + 0.5))
			dst.Pix[pIdx+1] = clampByte(int(g + 0.5))
			dst.Pix[pIdx+2] = clampByte(int(bl + 0.5))
			dst.Pix[pIdx+3] = 255
		}
	}
	return dst, pixBP
}

// downsampleAreaRGBA 供单测/独立调用方使用的非池化包装。
func downsampleAreaRGBA(img image.Image, dstW, dstH int) *image.RGBA {
	pooled, bp := downsampleAreaRGBAPooled(img, dstW, dstH)
	out := image.NewRGBA(pooled.Rect)
	copy(out.Pix, pooled.Pix)
	putByteSlice(&rgbaPixPool, bp)
	return out
}

// sharpenLumaRGBAInPlace 3×3 轻量亮度 Unsharp Mask 原地版本：
// 预计算整图亮度表（复用 int32 缓冲）后直接原地更新 src.Pix，消除第二张整图 RGBA 分配。
func sharpenLumaRGBAInPlace(src *image.RGBA) {
	w, h := src.Rect.Dx(), src.Rect.Dy()
	if w < 3 || h < 3 {
		return
	}
	lumaNeed := w * h
	lumaBP := lumaI32Pool.Get().(*[]int32)
	if cap(*lumaBP) < lumaNeed {
		*lumaBP = make([]int32, lumaNeed)
	} else {
		*lumaBP = (*lumaBP)[:lumaNeed]
	}
	luma := *lumaBP
	defer func() {
		if cap(*lumaBP) <= maxPooledI32 {
			lumaI32Pool.Put(lumaBP)
		}
	}()

	for y := 0; y < h; y++ {
		pOff := y * src.Stride
		lOff := y * w
		for x := 0; x < w; x++ {
			r := int32(src.Pix[pOff])
			g := int32(src.Pix[pOff+1])
			b := int32(src.Pix[pOff+2])
			luma[lOff+x] = (77*r + 150*g + 29*b + 128) >> 8
			pOff += 4
		}
	}

	for y := 1; y < h-1; y++ {
		rowAbove := (y - 1) * w
		rowCur := y * w
		rowBelow := (y + 1) * w
		pRow := y * src.Stride
		for x := 1; x < w-1; x++ {
			yc := int(luma[rowCur+x])
			blur := (4*yc +
				2*int(luma[rowCur+x-1]+luma[rowCur+x+1]+luma[rowAbove+x]+luma[rowBelow+x]) +
				int(luma[rowAbove+x-1]+luma[rowAbove+x+1]+luma[rowBelow+x-1]+luma[rowBelow+x+1]) +
				8) >> 4
			diff := yc - blur
			if diff <= sharpenThreshold && diff >= -sharpenThreshold {
				continue
			}
			delta := (diff * sharpenAmountNum) / sharpenAmountDen
			pOff := pRow + x*4
			src.Pix[pOff] = clampByte(int(src.Pix[pOff]) + delta)
			src.Pix[pOff+1] = clampByte(int(src.Pix[pOff+1]) + delta)
			src.Pix[pOff+2] = clampByte(int(src.Pix[pOff+2]) + delta)
		}
	}
}

// sharpenLumaRGBA 供单测使用的非原地包装。
func sharpenLumaRGBA(src *image.RGBA) *image.RGBA {
	dst := image.NewRGBA(src.Rect)
	copy(dst.Pix, src.Pix)
	sharpenLumaRGBAInPlace(dst)
	return dst
}

func clampByte(v int) uint8 {
	if v <= 0 {
		return 0
	}
	if v >= 255 {
		return 255
	}
	return uint8(v)
}
