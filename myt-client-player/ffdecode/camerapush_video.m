//go:build darwin

// camerapush_video.m — 视频路：BGRA 采集帧 → CVPixelBuffer(420f) → VTCompressionSession 硬编 H264 → Annex-B NALU 回调给 Go
// 参数对齐 windows camera_push_encoder.go：1280x720@30、2000kbps ABR、baseline、
// zerolatency（RealTime+禁帧重排）、GOP≈1s。
#include "camerapush_internal.h"

// ─── BGRA → YUV420(BiPlanar) 转换 + 编码 ──────────────────────────────────

// vtEncodeBGRA 在 vtQ 上执行：软件色彩转换（BT.601 limited）后送压缩会话。
// 注：VTCompressionSession 不接受 BGRA 直入，需先转 420f；开发机无摄像头，
// 色彩表现与延迟需真机验证（见任务报告）。
// 非 static：SCK 窗口捕获路（camerapush_sck.m）复用同一编码管线（头文件声明）。
void vtEncodeBGRA(CamPusher *cp, const uint8_t *bgra, int w, int h, int stride, int64_t pts) {
    if (!cp->vtSession) return;
    CVPixelBufferRef pix = NULL;
    CVReturn cr = CVPixelBufferCreate(kCFAllocatorDefault, w, h,
                                      kCVPixelFormatType_420YpCbCr8BiPlanarVideoRange, NULL, &pix);
    if (cr != kCVReturnSuccess || !pix) return;

    CVPixelBufferLockBaseAddress(pix, 0);
    uint8_t *yPlane  = CVPixelBufferGetBaseAddressOfPlane(pix, 0);
    uint8_t *cbPlane = CVPixelBufferGetBaseAddressOfPlane(pix, 1);
    size_t yStride  = CVPixelBufferGetBytesPerRowOfPlane(pix, 0);
    size_t cbStride = CVPixelBufferGetBytesPerRowOfPlane(pix, 1);
    int cw = (w + 1) / 2;

    // BT.601 limited（Y=16..235, C=16..240）：设备端解码按常规 limited 解释
    for (int y = 0; y < h; y++) {
        const uint8_t *row = bgra + (size_t)y * stride;
        uint8_t *yRow = yPlane + (size_t)y * yStride;
        for (int x = 0; x < w; x++) {
            int b = row[x * 4], g = row[x * 4 + 1], r = row[x * 4 + 2];
            yRow[x] = (uint8_t)(((66 * r + 129 * g + 25 * b + 128) >> 8) + 16);
        }
        if (y % 2 == 0) {
            uint8_t *cbRow = cbPlane + (size_t)(y / 2) * cbStride;
            for (int x = 0; x < cw; x++) {
                int x2 = x * 2;
                int xa = (x2 + 1 < w) ? x2 + 1 : x2;
                int b = row[x2 * 4], g = row[x2 * 4 + 1], r = row[x2 * 4 + 2];
                int b2 = row[xa * 4], g2 = row[xa * 4 + 1], r2 = row[xa * 4 + 2];
                int cb  = (((-38 * r  - 74 * g  + 112 * b  + 128) >> 8) + 128
                        +  ((-38 * r2 - 74 * g2 + 112 * b2 + 128) >> 8) + 128) >> 1;
                int cr2 = (((112 * r  - 94 * g  - 18 * b  + 128) >> 8) + 128
                        +  ((112 * r2 - 94 * g2 - 18 * b2 + 128) >> 8) + 128) >> 1;
                cbRow[x * 2]     = (uint8_t)cb;   // 2 平面交织：Cb Cr 交替
                cbRow[x * 2 + 1] = (uint8_t)cr2;
            }
        }
    }
    CVPixelBufferUnlockBaseAddress(pix, 0);

    CMTime presentation = CMTimeMake(pts, 30);
    OSStatus st = VTCompressionSessionEncodeFrame(cp->vtSession, pix, presentation,
                                                  kCMTimeInvalid, NULL, NULL, NULL);
    CVPixelBufferRelease(pix);
    if (st != noErr) NSLog(@"[camerapush] encode frame failed %d", (int)st);
}

// ─── AVCC → Annex-B 转换（VTCompressionSession 输出是 AVCC：4B 大端长度 + NALU） ──

// avccToAnnexB 把 AVCC 裸块逐 NALU 展开为 Annex-B（每个 NALU 前加 00 00 00 01）。
// 单一连续输出缓冲（逐 NALU 追加 + 扩容）；成功返回缓冲（调用方 free），失败 NULL。
static uint8_t *avccToAnnexB(const uint8_t *avcc, size_t avccLen, size_t *outLen) {
    *outLen = 0;
    if (!avcc || avccLen < 4) return NULL;
    // 保守上界：每 4B 长度前缀换成 4B 起始码，长度不变；再加余量
    uint8_t *out = malloc(avccLen + 16);
    if (!out) return NULL;
    size_t pos = 0, cap = avccLen + 16;
    size_t i = 0;
    int nalCount = 0;
    while (i + 4 <= avccLen) {
        uint32_t naluLen = ((uint32_t)avcc[i] << 24) | ((uint32_t)avcc[i+1] << 16) |
                           ((uint32_t)avcc[i+2] << 8) | (uint32_t)avcc[i+3];
        i += 4;
        if (naluLen == 0 || i + naluLen > avccLen) break; // 长度字段损坏，截断剩余
        if (pos + 4 + naluLen > cap) {
            size_t ncap = cap * 2 + naluLen + 16;
            uint8_t *nb = realloc(out, ncap);
            if (!nb) { free(out); return NULL; }
            out = nb; cap = ncap;
        }
        out[pos++] = 0; out[pos++] = 0; out[pos++] = 0; out[pos++] = 1;
        memcpy(out + pos, avcc + i, naluLen);
        pos += naluLen;
        i += naluLen;
        nalCount++;
    }
    if (nalCount == 0) { free(out); return NULL; }
    *outLen = pos;
    return out;
}

// 压缩输出：AVCC → Annex-B（每关键帧前插 SPS/PPS）→ videoCb(len, keyframe)
// 时序对齐 windows 侧 ffmpeg（libx264 repeat-headers=1）：每个 IDR 帧前带 SPS/PPS，
// auSplitter 流式拆分后自然走 sendSPSPPS / sendFrame，无需 dylib 感知协议层。
static void vtOutputCb(void *outputCallbackRefCon, void *sourceFrameRefCon,
                       OSStatus status, VTEncodeInfoFlags infoFlags,
                       CMSampleBufferRef sampleBuffer) {
    (void)sourceFrameRefCon; (void)infoFlags;
    CamPusher *cp = (CamPusher *)outputCallbackRefCon;
    if (status != noErr || !sampleBuffer || !cp->videoCb) return;
    CMBlockBufferRef bb = CMSampleBufferGetDataBuffer(sampleBuffer);
    if (!bb) return;
    size_t len = CMBlockBufferGetDataLength(bb);
    if (len <= 0) return;
    uint8_t *avcc = malloc(len);
    if (!avcc) return;
    if (CMBlockBufferCopyDataBytes(bb, 0, len, avcc) != kCMBlockBufferNoErr) {
        free(avcc);
        return;
    }
    BOOL key = NO;
    CFArrayRef attachments = CMSampleBufferGetSampleAttachmentsArray(sampleBuffer, NO);
    if (attachments && CFArrayGetCount(attachments) > 0) {
        CFDictionaryRef dict = CFArrayGetValueAtIndex(attachments, 0);
        CFBooleanRef dep = NULL;
        if (dict && CFDictionaryGetValueIfPresent(dict, kCMSampleAttachmentKey_DependsOnOthers, (const void **)&dep)) {
            key = (dep == kCFBooleanFalse);
        }
    }
    size_t frameLen = 0;
    uint8_t *frame = avccToAnnexB(avcc, (size_t)len, &frameLen);
    free(avcc);
    if (!frame) {
        NSLog(@"[camerapush] vtOut: AVCC->AnnexB failed len=%zu", len);
        return;
    }
    // SPS/PPS：格式描述变化（含首帧）时重新提取，缓存于 Annex-B 形态；
    // 每个 IDR 前插入（对齐 windows repeat-headers=1 行为）
    CMFormatDescriptionRef fmt = CMSampleBufferGetFormatDescription(sampleBuffer);
    if (fmt && (!cp->lastFmt || !CFEqual(fmt, cp->lastFmt))) {
        if (cp->lastFmt) CFRelease(cp->lastFmt);
        cp->lastFmt = fmt;
        CFRetain(cp->lastFmt);
        campush_extractParamSets(cp, fmt);
    }
    if (key && cp->spsPpsLen > 0) {
        size_t total = cp->spsPpsLen + frameLen;
        uint8_t *withSps = malloc(total);
        if (withSps) {
            memcpy(withSps, cp->spsPps, cp->spsPpsLen);
            memcpy(withSps + cp->spsPpsLen, frame, frameLen);
            free(frame);
            frame = withSps;
            frameLen = total;
        }
    }
    // 诊断：首 5 帧逐帧 + 每 100 帧一行 NALU 摘要（个数/总长/首 NALU 类型）
    cp->frameSeq++;
    if (cp->frameSeq <= 5 || cp->frameSeq % 100 == 0) {
        int nTypes[32] = {0};
        int nNals = 0;
        for (size_t i = 0; i + 4 < frameLen; ) {
            if (frame[i]==0 && frame[i+1]==0 && frame[i+2]==0 && frame[i+3]==1) {
                int t = frame[i+4] & 0x1f;
                if (t < 32) nTypes[t]++;
                nNals++;
                i += 4;
            } else {
                i++;
            }
        }
        NSLog(@"[camerapush] vtOut frame#%ld key=%d len=%zu nals=%d sps=%d pps=%d idr=%d slice=%d first=%d",
              cp->frameSeq, key?1:0, frameLen, nNals, nTypes[7], nTypes[8], nTypes[5], nTypes[1],
              frameLen > 4 ? (frame[4] & 0x1f) : -1);
    }
    cp->videoCb(frame, (int)frameLen, key ? 1 : 0);
    free(frame);
}

// campush_extractParamSets 从格式描述提取 SPS/PPS 并包 Annex-B 起始码缓存。
// 失败容错：打日志继续（该帧仍按 IDR 或普通帧发出，不崩）。
// 非 static：camerapush_internal.h 对外声明（跨文件可见约定）。
void campush_extractParamSets(CamPusher *cp, CMFormatDescriptionRef fmt) {
    static const uint8_t sc[4] = {0, 0, 0, 1};
    uint8_t *spsBuf = NULL, *ppsBuf = NULL;
    size_t spsLen = 0, ppsLen = 0;
    size_t count = 0;
    for (int idx = 0; idx < 2; idx++) { // 0=SPS 1=PPS
        const uint8_t *ps = NULL;
        size_t psLen = 0;
        OSStatus st = CMVideoFormatDescriptionGetH264ParameterSetAtIndex(
            fmt, idx, &ps, &psLen, NULL, NULL);
        if (st != noErr || !ps || psLen == 0) {
            NSLog(@"[camerapush] param set[%d] extract failed %d (continue)", idx, (int)st);
            free(spsBuf);
            free(ppsBuf);
            cp->spsPpsLen = 0;
            return;
        }
        uint8_t **dst = (idx == 0) ? &spsBuf : &ppsBuf;
        size_t *dstLen = (idx == 0) ? &spsLen : &ppsLen;
        *dst = malloc(4 + psLen);
        if (!*dst) { free(spsBuf); free(ppsBuf); cp->spsPpsLen = 0; return; }
        memcpy(*dst, sc, 4);
        memcpy(*dst + 4, ps, psLen);
        *dstLen = 4 + psLen;
        count++;
    }
    free(cp->spsPps);
    cp->spsPps = malloc(spsLen + ppsLen);
    if (!cp->spsPps) {
        free(spsBuf); free(ppsBuf);
        cp->spsPpsLen = 0;
        return;
    }
    memcpy(cp->spsPps, spsBuf, spsLen);
    memcpy(cp->spsPps + spsLen, ppsBuf, ppsLen);
    cp->spsPpsLen = spsLen + ppsLen;
    free(spsBuf); free(ppsBuf);
    NSLog(@"[camerapush] sps/pps extracted len=%zu (sets=%zu)", cp->spsPpsLen, count);
}

// 压缩输出与 AVCC→Annex-B 转换实现见 camerapush_video.m（vtOutputCb）。

// 建/复用压缩会话（会话随分辨率首次确定时创建）
// campush_extractParamSets 实现在上方 vtOutputCb 同文件区域。
int campush_setupVT(CamPusher *cp, int w, int h) {
    if (cp->vtSession) return 0;
    OSStatus st = VTCompressionSessionCreate(NULL, w, h, kCMVideoCodecType_H264,
                                             NULL, NULL, NULL, vtOutputCb, cp, &cp->vtSession);
    if (st != noErr) {
        campush_fail(cp, -4, [NSString stringWithFormat:@"VTCompressionSessionCreate failed %d", (int)st]);
        return -1;
    }
    int32_t bitrate = 2000 * 1024;
    CFNumberRef brNum = CFNumberCreate(NULL, kCFNumberSInt32Type, &bitrate);
    VTSessionSetProperty(cp->vtSession, kVTCompressionPropertyKey_AverageBitRate, brNum);
    CFRelease(brNum);
    VTSessionSetProperty(cp->vtSession, kVTCompressionPropertyKey_ProfileLevel,
                         kVTProfileLevel_H264_Baseline_AutoLevel);
    VTSessionSetProperty(cp->vtSession, kVTCompressionPropertyKey_RealTime, kCFBooleanTrue);
    int32_t one = 1;
    CFNumberRef gop = CFNumberCreate(NULL, kCFNumberSInt32Type, &one);
    VTSessionSetProperty(cp->vtSession, kVTCompressionPropertyKey_MaxKeyFrameInterval, gop);
    CFRelease(gop);
    VTSessionSetProperty(cp->vtSession, kVTCompressionPropertyKey_AllowFrameReordering, kCFBooleanFalse);
    VTCompressionSessionPrepareToEncodeFrames(cp->vtSession);
    return 0;
}

// campush_videoDispatch 采集回调（videoQ）→ 拷贝 BGRA → vtQ 上转码编码
void campush_videoDispatch(void *ctx, CMSampleBufferRef sb) {
    CamPusher *cp = (CamPusher *)ctx;
    if (!atomic_load(&cp->videoOn) || !sb) return;
    CVPixelBufferRef pix = CMSampleBufferGetImageBuffer(sb);
    if (!pix) return;
    CMTime pts = CMSampleBufferGetPresentationTimeStamp(sb);
    CVPixelBufferRetain(pix);
    dispatch_async(cp->vtQ, ^{
        CVPixelBufferLockBaseAddress(pix, kCVPixelBufferLock_ReadOnly);
        if (CVPixelBufferIsPlanar(pix)) {
            // 采集配置恒 BGRA 非平面；出现平面格式说明配置漂移，跳帧
            CVPixelBufferUnlockBaseAddress(pix, kCVPixelBufferLock_ReadOnly);
            CVPixelBufferRelease(pix);
            return;
        }
        uint8_t *base = CVPixelBufferGetBaseAddress(pix);
        size_t stride = CVPixelBufferGetBytesPerRow(pix);
        size_t hgt = CVPixelBufferGetHeight(pix);
        size_t wid = CVPixelBufferGetWidth(pix);
        size_t need = stride * hgt;
        uint8_t *copyBuf = malloc(need);
        if (copyBuf) {
            memcpy(copyBuf, base, need);
            CVPixelBufferUnlockBaseAddress(pix, kCVPixelBufferLock_ReadOnly);
            int64_t ptsVal = pts.timescale ? pts.value * 30 / pts.timescale : 0;
            if (atomic_load(&cp->screenMode)) {
                // 屏幕捕获：AVCaptureScreenInput 输出恒全屏尺寸且无分辨率控制 API，
                // 等比缩放+补边到 1280x720（对齐 windows normalizeBGRA 口径），
                // 与设备端相机注入管线的 720p 建流约束一致
                uint8_t *norm = campush_screenNormalize(copyBuf, (int)wid, (int)hgt, (int)stride);
                free(copyBuf);
                if (!norm) {
                    CVPixelBufferRelease(pix);
                    return;
                }
                campush_setupVT(cp, CAMPUSH_SCREEN_W, CAMPUSH_SCREEN_H);
                vtEncodeBGRA(cp, norm, CAMPUSH_SCREEN_W, CAMPUSH_SCREEN_H,
                             CAMPUSH_SCREEN_W * 4, ptsVal);
                free(norm);
            } else {
                campush_setupVT(cp, (int)wid, (int)hgt);
                vtEncodeBGRA(cp, copyBuf, (int)wid, (int)hgt, (int)stride, ptsVal);
                free(copyBuf);
            }
        } else {
            CVPixelBufferUnlockBaseAddress(pix, kCVPixelBufferLock_ReadOnly);
        }
        CVPixelBufferRelease(pix);
    });
}
