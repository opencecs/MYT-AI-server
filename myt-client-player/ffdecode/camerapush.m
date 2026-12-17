//go:build darwin

// camerapush.m — macOS 摄像头/麦克风采集推流后端入口（枚举/Create/Start/Stop/Destroy + 采集回调桥）
// 视频实现在 camerapush_video.m，音频实现在 camerapush_audio.m，共享类型在 camerapush_internal.h。
// 供 go_legacy 纯 Go 侧经 purego 调用；纯系统框架，无第三方依赖。
// 构建：ffdecode/build_macos.sh 第三段。
//
// 真机验证说明：开发机无摄像头，已验证「设备为空时 Create/Start 优雅失败不崩溃」；
// 实际采集推流效果（色彩/延迟/麦克风匹配）需在有摄像头/麦克风的 Mac 上验证。

#include "camerapush_internal.h"

// ─── 采集回调桥 ───────────────────────────────────────────────────────────

@implementation CamPushDelegate
- (void)captureOutput:(AVCaptureOutput *)output
didOutputSampleBuffer:(CMSampleBufferRef)sampleBuffer
       fromConnection:(AVCaptureConnection *)connection {
    (void)connection;
    if (!sampleBuffer || !_cp) return;
    if ([output isKindOfClass:[AVCaptureVideoDataOutput class]]) {
        campush_videoDispatch(_cp, sampleBuffer);
    } else {
        campush_audioDispatch(_cp, sampleBuffer);
    }
}
@end

void campush_fail(CamPusher *cp, int code, NSString *msg) {
    if (cp && cp->errCb) {
        const char *c = msg.UTF8String ?: "";
        cp->errCb(code, c, (int)strlen(c));
    }
    NSLog(@"[camerapush] error %d: %@", code, msg);
}

// ─── 导出实现 ─────────────────────────────────────────────────────────────

CAMPUSH_API int CamPush_DeviceCount(void) {
    return (int)[[AVCaptureDevice devicesWithMediaType:AVMediaTypeVideo] count];
}

CAMPUSH_API int CamPush_DeviceNameAt(int idx, char *nameOut, int maxLen) {
    NSArray *devs = [AVCaptureDevice devicesWithMediaType:AVMediaTypeVideo];
    if (idx < 0 || idx >= (int)devs.count) return -1;
    campush_copyUtf8(nameOut, maxLen, [devs[idx] localizedName]);
    return (int)strlen(nameOut ?: "");
}

CAMPUSH_API int CamPush_MicCount(void) {
    return (int)[[AVCaptureDevice devicesWithMediaType:AVMediaTypeAudio] count];
}

CAMPUSH_API int CamPush_MicNameAt(int idx, char *nameOut, int maxLen) {
    NSArray *devs = [AVCaptureDevice devicesWithMediaType:AVMediaTypeAudio];
    if (idx < 0 || idx >= (int)devs.count) return -1;
    campush_copyUtf8(nameOut, maxLen, [devs[idx] localizedName]);
    return (int)strlen(nameOut ?: "");
}

// 无 ARC（与 metalrender.m 同模式，手动管理）：calloc/free + CF/ObjC 保留计数。
CAMPUSH_API void *CamPush_Create(CampushVideoCb videoCb, CampushAudioCb audioCb, CampushErrCb errCb) {
    CamPusher *cp = calloc(1, sizeof(CamPusher));
    if (!cp) return NULL;
    cp->videoCb = videoCb;
    cp->audioCb = audioCb;
    cp->errCb = errCb;
    cp->vtQ = dispatch_queue_create("myt.campush.vt", DISPATCH_QUEUE_SERIAL);
    cp->videoQ = dispatch_queue_create("myt.campush.video", DISPATCH_QUEUE_SERIAL);
    cp->audioQ = dispatch_queue_create("myt.campush.audio", DISPATCH_QUEUE_SERIAL);
    cp->dims.width = 1280; cp->dims.height = 720;
    return cp;
}

// devIdx/micIdx：<0 表示该路不推；返回 0 成功，<0 失败（无设备/参数非法/已运行）
CAMPUSH_API int CamPush_Start(void *handle, int devIdx, int micIdx) {
    CamPusher *cp = (CamPusher *)handle;
    if (!cp || (devIdx < 0 && micIdx < 0)) return -1;
    if (atomic_load(&cp->running)) return -2;

    NSArray *cams = [AVCaptureDevice devicesWithMediaType:AVMediaTypeVideo];
    NSArray *mics = [AVCaptureDevice devicesWithMediaType:AVMediaTypeAudio];
    AVCaptureDevice *cam = (devIdx >= 0 && devIdx < (int)cams.count) ? cams[devIdx] : nil;
    AVCaptureDevice *mic = (micIdx >= 0 && micIdx < (int)mics.count) ? mics[micIdx] : nil;
    if (!cam && !mic) return -3; // 本机无可用采集设备（无摄像头 Mac 的常规路径）

    cp->session = [[AVCaptureSession alloc] init];
    cp->session.sessionPreset = cam ? AVCaptureSessionPreset1280x720 : AVCaptureSessionPresetMedium;
    atomic_store(&cp->screenMode, 0);
    cp->delegate = [[CamPushDelegate alloc] init];
    cp->delegate.cp = cp;

    if (cam) {
        NSError *err = nil;
        AVCaptureDeviceInput *in = [AVCaptureDeviceInput deviceInputWithDevice:cam error:&err];
        if (!in) {
            campush_fail(cp, -5, err.localizedDescription ?: @"camera input failed");
            return -5;
        }
        [cp->session addInput:in];
        cp->videoOut = [[AVCaptureVideoDataOutput alloc] init];
        cp->videoOut.videoSettings = @{
            (NSString *)kCVPixelBufferPixelFormatTypeKey: @(kCVPixelFormatType_32BGRA),
        };
        cp->videoOut.alwaysDiscardsLateVideoFrames = YES;
        [cp->videoOut setSampleBufferDelegate:cp->delegate queue:cp->videoQ];
        [cp->session addOutput:cp->videoOut];
        atomic_store(&cp->videoOn, 1);
        if (campush_setupVT(cp, 1280, 720) != 0) return -4;
    }
    if (mic) {
        NSError *err = nil;
        AVCaptureDeviceInput *in = [AVCaptureDeviceInput deviceInputWithDevice:mic error:&err];
        if (!in) {
            campush_fail(cp, -6, err.localizedDescription ?: @"mic input failed");
            return -6;
        }
        [cp->session addInput:in];
        cp->audioOut = [[AVCaptureAudioDataOutput alloc] init];
        [cp->audioOut setSampleBufferDelegate:cp->delegate queue:cp->audioQ];
        [cp->session addOutput:cp->audioOut];
        atomic_store(&cp->audioOn, 1);
    }

    [cp->session startRunning];
    atomic_store(&cp->running, 1);
    NSLog(@"[camerapush] started cam=%d mic=%d", devIdx, micIdx);
    return 0;
}

CAMPUSH_API void CamPush_Stop(void *handle) {
    CamPusher *cp = (CamPusher *)handle;
    if (!cp) return;
    atomic_store(&cp->videoOn, 0);
    atomic_store(&cp->audioOn, 0);
    atomic_store(&cp->running, 0);
    atomic_store(&cp->screenMode, 0);
    campush_sckStop(cp); // SCK 路（sckStream 非空时收 SCStream，空则 no-op）
    if (cp->session) {
        [cp->session stopRunning];
        cp->session = nil;
    }
    if (cp->delegate) cp->delegate = nil;
    if (cp->vtSession) {
        VTCompressionSessionInvalidate(cp->vtSession);
        CFRelease(cp->vtSession);
        cp->vtSession = NULL;
    }
    if (cp->lastFmt) {
        CFRelease(cp->lastFmt);
        cp->lastFmt = NULL;
    }
    free(cp->spsPps);
    cp->spsPps = NULL;
    cp->spsPpsLen = 0;
    cp->frameSeq = 0;
    if (cp->aacConv) {
        AudioConverterDispose(cp->aacConv);
        cp->aacConv = NULL;
    }
}

CAMPUSH_API void CamPush_Destroy(void *handle) {
    CamPusher *cp = (CamPusher *)handle;
    if (!cp) return;
    CamPush_Stop(handle);
    free(cp->aacBuf);
    free(cp);
}

CAMPUSH_API int CamPush_IsRunning(void *handle) {
    CamPusher *cp = (CamPusher *)handle;
    return cp ? atomic_load(&cp->running) : 0;
}
