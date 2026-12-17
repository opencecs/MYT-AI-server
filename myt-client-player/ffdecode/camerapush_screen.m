//go:build darwin

// camerapush_screen.m — 屏幕捕获路：CGGetActiveDisplayList 枚举 + AVCaptureScreenInput 采集
// → 等比缩放/补边到 1280x720 → 复用既有 VT 压缩管线（camerapush_video.m）。
// 供 go_legacy 伪源（screenDevice/screenDesktop/screenWindow/screenWindowRect）推流；
// macOS 单实现：所有伪源统一推整块显示器（windows 侧 Window/WindowRect 语义不拆分，
// 见 camera_push_darwin.go 报告说明）。
//
// 权限：AVCaptureScreenInput 首次使用触发系统「屏幕录制」TCC 授权弹窗；未授权时
// 采集会话能 startRunning 但帧为空/黑屏，由上层 IsRunning + 超时兜底（不崩溃）。
#include "camerapush_internal.h"
#import <AppKit/AppKit.h>

// campush_screenPushSize 与 windows rawPushW/rawPushH 对齐（camera_push_screen.go）：
// 设备端相机注入管线按 720p 建 ImageReader/HAL 流，非标准分辨率进不了相机队列。
#define CAMPUSH_SCREEN_W 1280
#define CAMPUSH_SCREEN_H 720

// ─── 屏幕枚举（CGGetActiveDisplayList，VM 虚拟显示器同样算 display） ─────────

CAMPUSH_API int CamPush_ScreenCount(void) {
    uint32_t max = 8, count = 0;
    CGDirectDisplayID ids[8];
    if (CGGetActiveDisplayList(max, ids, &count) != kCGErrorSuccess) return 0;
    return (int)count;
}

// 名称格式「显示器 N (WxH)」（N 从 1 起，按 CGGetActiveDisplayList 顺序；与
// windows 伪源 srcLabel 命名风格对齐——纯中文可读名，无设备路径）。
CAMPUSH_API int CamPush_ScreenNameAt(int idx, char *nameOut, int maxLen) {
    uint32_t count = 0;
    CGDirectDisplayID ids[8];
    if (CGGetActiveDisplayList(8, ids, &count) != kCGErrorSuccess) return -1;
    if (idx < 0 || (uint32_t)idx >= count) return -1;
    CGDirectDisplayID d = ids[idx];
    CGFloat pw = CGDisplayPixelsWide(d);
    CGFloat ph = CGDisplayPixelsHigh(d);
    if (pw <= 0 || ph <= 0) { pw = CGDisplayBounds(d).size.width; ph = CGDisplayBounds(d).size.height; }
    if (pw <= 0 || ph <= 0) return -1;
    NSString *name = [NSString stringWithFormat:@"显示器 %d (%.0fx%.0f)", idx + 1, pw, ph];
    campush_copyUtf8(nameOut, maxLen, name);
    return (int)strlen(nameOut ?: "");
}

// ─── 屏幕捕获（AVCaptureScreenInput，无 preset、无 device input） ────────────

// Campush_StartScreen 屏幕捕获推流：screenIdx=显示器索引（CamPush_ScreenNameAt 同序），
// micIdx>=0 时挂麦克风（音频路与 CamPush_Start 完全一致——桌面捕获音频仍走麦克风，
// 对齐 windows 伪源音频语义）。返回 0 成功，<0 失败。
CAMPUSH_API int CamPush_StartScreen(void *handle, int screenIdx, int micIdx) {
    CamPusher *cp = (CamPusher *)handle;
    if (!cp) return -1;
    if (atomic_load(&cp->running)) return -2;

    uint32_t count = 0;
    CGDirectDisplayID ids[8];
    if (CGGetActiveDisplayList(8, ids, &count) != kCGErrorSuccess || count == 0 ||
        screenIdx < 0 || (uint32_t)screenIdx >= count) {
        campush_fail(cp, -3, @"no display for screen capture");
        return -3;
    }

    cp->session = [[AVCaptureSession alloc] init];
    // AVCaptureScreenInput 不走 preset 约束（无摄像头 device input），保持默认
    cp->delegate = [[CamPushDelegate alloc] init];
    cp->delegate.cp = cp;

    AVCaptureScreenInput *screenIn = [[AVCaptureScreenInput alloc] initWithDisplayID:ids[screenIdx]];
    if (!screenIn) {
        campush_fail(cp, -4, @"AVCaptureScreenInput init failed");
        return -4;
    }
    // 帧率对齐 windows 伪源 15fps（camera_push_screen.go 帧泵口径）与摄像头路 30fps
    // 之间取 30：VT GOP=1s 按 30fps 口径，屏幕帧率取 30 保 GOP 语义一致
    screenIn.minFrameDuration = CMTimeMake(1, 30);
    screenIn.capturesMouseClicks = NO;
    if (![cp->session canAddInput:screenIn]) {
        campush_fail(cp, -5, @"session canAddInput(screen) failed");
        return -5;
    }
    [cp->session addInput:screenIn];

    cp->videoOut = [[AVCaptureVideoDataOutput alloc] init];
    cp->videoOut.videoSettings = @{
        (NSString *)kCVPixelBufferPixelFormatTypeKey: @(kCVPixelFormatType_32BGRA),
    };
    cp->videoOut.alwaysDiscardsLateVideoFrames = YES;
    [cp->videoOut setSampleBufferDelegate:cp->delegate queue:cp->videoQ];
    if (![cp->session canAddOutput:cp->videoOut]) {
        campush_fail(cp, -6, @"session canAddOutput(video) failed");
        return -6;
    }
    [cp->session addOutput:cp->videoOut];
    atomic_store(&cp->videoOn, 1);

    if (micIdx >= 0) {
        NSArray *mics = [AVCaptureDevice devicesWithMediaType:AVMediaTypeAudio];
        AVCaptureDevice *mic = (micIdx < (int)mics.count) ? mics[micIdx] : nil;
        if (mic) {
            NSError *err = nil;
            AVCaptureDeviceInput *in = [AVCaptureDeviceInput deviceInputWithDevice:mic error:&err];
            if (in) {
                [cp->session addInput:in];
                cp->audioOut = [[AVCaptureAudioDataOutput alloc] init];
                [cp->audioOut setSampleBufferDelegate:cp->delegate queue:cp->audioQ];
                [cp->session addOutput:cp->audioOut];
                atomic_store(&cp->audioOn, 1);
            } else {
                NSLog(@"[camerapush] screen mic input failed: %@", err.localizedDescription);
            }
        }
    }

    [cp->session startRunning];
    atomic_store(&cp->running, 1);
    atomic_store(&cp->screenMode, 1);
    NSLog(@"[camerapush] screen capture started display=%d mic=%d", screenIdx, micIdx);
    return 0;
}

// campush_screenNormalize 把任意尺寸 BGRA 帧等比缩放 + 补黑边居中到 1280x720
// （照 windows normalizeBGRA 口径，camera_push_screen.go：最近邻、QR 条形锐度优先）。
// 输出 malloc 缓冲（1280*720*4），失败返回 NULL。outStride 恒 CAMPUSH_SCREEN_W*4。
uint8_t *campush_screenNormalize(const uint8_t *src, int sw, int sh, int srcStride) {
    if (!src || sw <= 0 || sh <= 0) return NULL;
    const int dw = CAMPUSH_SCREEN_W, dh = CAMPUSH_SCREEN_H;
    uint8_t *dst = calloc(1, (size_t)dw * dh * 4); // 零值 = 黑（alpha 编码忽略）
    if (!dst) return NULL;
    double scaleW = (double)dw / sw, scaleH = (double)dh / sh;
    double scale = scaleW < scaleH ? scaleW : scaleH;
    int ndw = (int)((double)sw * scale), ndh = (int)((double)sh * scale);
    if (ndw > dw) ndw = dw;
    if (ndh > dh) ndh = dh;
    int offX = (dw - ndw) / 2, offY = (dh - ndh) / 2;
    for (int y = 0; y < ndh; y++) {
        int sy = (int)((double)y / scale);
        if (sy >= sh) sy = sh - 1;
        const uint8_t *srcRow = src + (size_t)sy * srcStride;
        uint8_t *dstRow = dst + (size_t)(y + offY) * dw * 4;
        for (int x = 0; x < ndw; x++) {
            int sx = (int)((double)x / scale);
            if (sx >= sw) sx = sw - 1;
            memcpy(dstRow + (size_t)(x + offX) * 4, srcRow + (size_t)sx * 4, 4);
        }
    }
    return dst;
}
