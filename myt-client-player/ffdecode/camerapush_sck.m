//go:build darwin

// camerapush_sck.m — ScreenCaptureKit 窗口捕获路（darwin B 方案：复刻 windows
// 自动选窗语义，对齐 camera_push_wgc.go / camera_push_winrect.go）：
//
//   screenWindow（mode=0 自动选窗）：CGWindowListCopyWindowInfo(onscreen) 枚举，
//     取「与播放器窗口 frame 相交、非本进程、有标题」的 z 序最高窗口（前=高，
//     复刻 findOccludedWindow）→ SCContentFilter initWithDesktopIndependentWindow:
//     （被遮挡可抓；单窗口抓取天然不含播放器自身 → windows WDA_EXCLUDEFROMCAPTURE
//     等价）。找不到候选（桌面干净）→ 降级走播放器矩形路。
//   screenWindowRect（mode=1 播放器矩形）：SCContentFilter initWithDisplay:
//     excludingApplications:exceptingWindows:（12.3 起；排除播放器自身窗口 =
//     WDA 等价）抓播放器所在显示器整屏 → dylib 内按播放器窗口矩形（NSWindow
//     frame → 全局 points → 像素，CGDisplayBounds 比例换算）裁剪 → 既有
//     campush_screenNormalize 归一化 1280x720 补黑边。
//     注：SCStreamConfiguration.sourceRect/destinationRect 是 macOS 14+ API，
//     为守住 12.3 兼容不用；「整屏采集 + dylib 裁剪」是任务许可的等价备选。
//
// 输出格式确认：SCStreamOutputTypeScreen 的 CMSampleBuffer 是**原始合成帧**
// （CVPixelBuffer，非编码 H264）——SCStream 的内建编码走 SCRecordingOutput
// （文件录制），不提供 H264 回调口。故不走 campush_extractParamSets/avccToAnnexB
// （VT 输出口径），而是复用屏幕捕获路管线：BGRA → screenNormalize →
// vtEncodeBGRA → vtOutputCb（SPS/PPS + Annex-B）→ videoCb。Go 侧 auSplitter 零改动。
//
// 版本守卫：ScreenCaptureKit 需 macOS 12.3+。编译用 -weak_framework
// ScreenCaptureKit（不强链，旧系统 dylib 加载不失败），运行时 sckAvailable()
// 查 weak 符号 + NSProcessInfo.operatingSystemVersion，不足则
// CamPush_StartScreenWindow 返回 -10（Go 侧降级整屏 AVCaptureScreenInput 路）。
//
// 权限：与 AVCaptureScreenInput 同走系统「屏幕录制」TCC 授权；未授权时
// getShareableContent 回调错误/无内容，按失败处理不崩溃。
#include "camerapush_internal.h"
#import <AppKit/AppKit.h>
#import <ScreenCaptureKit/ScreenCaptureKit.h>

// ─── 版本守卫与可用性 ─────────────────────────────────────────────────────

static BOOL sckOSVersionOK(void) {
    NSOperatingSystemVersion v = [[NSProcessInfo processInfo] operatingSystemVersion];
    if (v.majorVersion > 12) return YES;
    if (v.majorVersion == 12 && v.minorVersion >= 3) return YES;
    return NO;
}

// sckAvailable weak 符号 + 版本双守卫。
static BOOL sckAvailable(void) {
    if (NSClassFromString(@"SCStream") == nil) return NO; // weak framework 未加载
    return sckOSVersionOK();
}

// ─── 播放器窗口矩形（全局 points，原点主屏左上 y 向下——CG/SC 坐标系） ───────

static BOOL sckPlayerRectInGlobalPoints(CGRect *outRect) {
    NSWindow *win = [NSApp mainWindow];
    if (!win) win = [NSApp keyWindow];
    if (!win) {
        // VM/headless 等无法激活窗口的环境：mainWindow/keyWindow 恒 nil，
        // 回落首个可见窗口（生产=播放器主窗口；probe=自建测试窗）
        for (NSWindow *w in [NSApp windows]) {
            if ([w isVisible]) { win = w; break; }
        }
    }
    if (!win) return NO;
    NSRect wf = [win frame];
    if (wf.size.width <= 1 || wf.size.height <= 1) return NO;
    CGFloat primaryH = [[[NSScreen screens] firstObject] frame].size.height;
    *outRect = CGRectMake(wf.origin.x, primaryH - wf.origin.y - wf.size.height,
                          wf.size.width, wf.size.height);
    return YES;
}

// 播放器窗口中心所在显示器（无则 mainScreen）。
static NSScreen *sckScreenForRect(CGRect r) {
    CGFloat primaryH = [[[NSScreen screens] firstObject] frame].size.height;
    CGPoint center = CGPointMake(r.origin.x + r.size.width / 2,
                                 r.origin.y + r.size.height / 2);
    for (NSScreen *s in [NSScreen screens]) {
        NSRect sf = [s frame];
        CGRect g = CGRectMake(sf.origin.x, primaryH - sf.origin.y - sf.size.height,
                              sf.size.width, sf.size.height);
        if (CGRectContainsPoint(g, center)) return s;
    }
    return [NSScreen mainScreen];
}

// ─── 窗口枚举（windows findOccludedWindow 复刻：相交/z 序最高/非本进程/有标题） ──

// 枚举谓词（ CamPush_WindowCount/NameAt 与 sckPickTargetWindow 共用）：
// onscreen、非本进程、有标题、与 playerRect 相交、尺寸 >1。
// 返回 YES=计入，windowID/nameOut 可空指针。
typedef BOOL (*sckWindowFilter)(CFDictionaryRef info, pid_t selfPID, CGRect playerRect,
                                uint32_t *windowIDOut, NSString **nameOut);

static BOOL sckWindowMatches(CFDictionaryRef info, pid_t selfPID, CGRect playerRect,
                             uint32_t *windowIDOut, NSString **nameOut) {
    CFNumberRef pidRef = CFDictionaryGetValue(info, kCGWindowOwnerPID);
    CFStringRef nameRef = CFDictionaryGetValue(info, kCGWindowName);
    CFDictionaryRef boundsRef = CFDictionaryGetValue(info, kCGWindowBounds);
    if (!pidRef || !boundsRef) return NO;
    pid_t pid = 0;
    if (!CFNumberGetValue(pidRef, kCFNumberIntType, &pid) || pid == selfPID) return NO;
    if (!nameRef || CFStringGetLength(nameRef) == 0) return NO; // 有标题（无 TCC 时 name 为 NULL）
    CGRect b = CGRectNull;
    if (!CGRectMakeWithDictionaryRepresentation(boundsRef, &b) ||
        b.size.width <= 1 || b.size.height <= 1) return NO;
    // 矩形相交判定（与 camera_push_wgc.go findOccludedWindow 一致）
    if (CGRectGetMaxX(b) <= playerRect.origin.x ||
        b.origin.x >= CGRectGetMaxX(playerRect) ||
        CGRectGetMaxY(b) <= playerRect.origin.y ||
        b.origin.y >= CGRectGetMaxY(playerRect)) {
        return NO;
    }
    if (windowIDOut) {
        CFNumberRef idRef = CFDictionaryGetValue(info, kCGWindowNumber);
        if (!idRef) return NO;
        if (!CFNumberGetValue(idRef, kCFNumberIntType, (int32_t *)windowIDOut)) return NO;
    }
    if (nameOut) *nameOut = (__bridge NSString *)nameRef;
    return YES;
}

// sckPickTargetWindow 自动选窗：数组顺序即 z 序（前=高），取第一个命中。
// 返回窗口 ID（0=无候选，调用方降级矩形路）。
static uint32_t sckPickTargetWindow(CGRect playerRect) {
    CFArrayRef list = CGWindowListCopyWindowInfo(
        kCGWindowListOptionOnScreenOnly | kCGWindowListExcludeDesktopElements,
        kCGNullWindowID);
    if (!list) return 0;
    pid_t selfPID = getpid();
    uint32_t picked = 0;
    for (NSUInteger i = 0; i < CFArrayGetCount(list); i++) {
        uint32_t wid = 0;
        if (sckWindowMatches(CFArrayGetValueAtIndex(list, i), selfPID, playerRect,
                             &wid, NULL)) {
            picked = wid;
            break;
        }
    }
    CFRelease(list);
    return picked;
}

// ─── SCStream 帧回调 → （裁剪）→ 720p 归一化 → VT 编码（复用屏幕捕获路管线） ───

// campush_sckFrameDispatch SCStream 帧回调（SckFrameOutput，采集队列）→
// 拷 BGRA →（可选 sckCrop 裁剪）→ screenNormalize 720p → vtEncodeBGRA。
// 与 campush_videoDispatch 的 screenMode 分支同构，720p 口径与屏幕路一致。
void campush_sckFrameDispatch(CamPusher *cp, CMSampleBufferRef sb) {
    if (!atomic_load(&cp->videoOn) || !sb) return;
    atomic_store(&cp->sckFirstFrame, 1); // 启动确认信号（见 sckStartStream 双条件等待）
    // 帧状态：非 Complete（Idle/Blank/Started 等）丢弃
    NSNumber *status = CMGetAttachment(sb, (__bridge CFStringRef)SCStreamFrameInfoStatus, NULL);
    if (status && (SCFrameStatus)status.integerValue != SCFrameStatusComplete) return;
    CVPixelBufferRef pix = CMSampleBufferGetImageBuffer(sb);
    if (!pix) return;
    CMTime pts = CMSampleBufferGetPresentationTimeStamp(sb);
    CVPixelBufferRetain(pix);
    dispatch_async(cp->vtQ, ^{
        CVPixelBufferLockBaseAddress(pix, kCVPixelBufferLock_ReadOnly);
        if (CVPixelBufferIsPlanar(pix)) {
            // 配置恒 BGRA 非平面；出现平面格式说明配置漂移，跳帧
            CVPixelBufferUnlockBaseAddress(pix, kCVPixelBufferLock_ReadOnly);
            CVPixelBufferRelease(pix);
            return;
        }
        uint8_t *base = CVPixelBufferGetBaseAddress(pix);
        size_t stride = CVPixelBufferGetBytesPerRow(pix);
        int wid = (int)CVPixelBufferGetWidth(pix);
        int hgt = (int)CVPixelBufferGetHeight(pix);
        uint8_t *src = base;
        int srcStride = (int)stride, srcW = wid, srcH = hgt;
        uint8_t *copyBuf = NULL;
        if (cp->sckCropW > 0 && cp->sckCropH > 0 &&
            cp->sckCropX + cp->sckCropW <= wid && cp->sckCropY + cp->sckCropH <= hgt) {
            // 矩形路（screenWindowRect）：按播放器窗口像素矩形裁剪（拷贝后交 normalize）
            size_t cneed = (size_t)cp->sckCropW * cp->sckCropH * 4;
            copyBuf = malloc(cneed);
            if (copyBuf) {
                for (int y = 0; y < cp->sckCropH; y++) {
                    const uint8_t *row = base + (size_t)(cp->sckCropY + y) * stride +
                                         (size_t)cp->sckCropX * 4;
                    memcpy(copyBuf + (size_t)y * cp->sckCropW * 4, row,
                           (size_t)cp->sckCropW * 4);
                }
                src = copyBuf;
                srcStride = cp->sckCropW * 4;
                srcW = cp->sckCropW;
                srcH = cp->sckCropH;
            }
        } else {
            // 窗口路（screenWindow）：SC 按窗口原生尺寸出帧，整帧直接 normalize
            size_t need = stride * (size_t)hgt;
            copyBuf = malloc(need);
            if (copyBuf) memcpy(copyBuf, base, need);
        }
        CVPixelBufferUnlockBaseAddress(pix, kCVPixelBufferLock_ReadOnly);
        CVPixelBufferRelease(pix);
        if (!copyBuf) return;
        int64_t ptsVal = pts.timescale ? pts.value * 30 / pts.timescale : 0;
        uint8_t *norm = campush_screenNormalize(src, srcW, srcH, srcStride);
        free(copyBuf);
        if (!norm) return;
        campush_setupVT(cp, CAMPUSH_SCREEN_W, CAMPUSH_SCREEN_H);
        vtEncodeBGRA(cp, norm, CAMPUSH_SCREEN_W, CAMPUSH_SCREEN_H,
                     CAMPUSH_SCREEN_W * 4, ptsVal);
        free(norm);
    });
}

// ─── SCStream 输出适配器 ─────────────────────────────────────────────────

@interface SckFrameOutput : NSObject <SCStreamOutput>
@property (assign) CamPusher *cp;
@end

@implementation SckFrameOutput
- (void)stream:(SCStream *)stream didOutputSampleBuffer:(CMSampleBufferRef)sampleBuffer
       ofType:(SCStreamOutputType)type {
    (void)stream;
    if (type != SCStreamOutputTypeScreen || !sampleBuffer || !_cp) return;
    campush_sckFrameDispatch(_cp, sampleBuffer);
}
@end

// ─── mic 纯音频 session（SCK 路无视频 session；对齐屏幕路的 mic 语义） ─────

// sckStartMicSession 建「仅麦克风」AVCaptureSession（mic input + audio output）。
// 复用 CamPushDelegate 的 audio 分派（campush_audioDispatch）。失败仅记日志
// （与 CamPush_StartScreen 的 mic 容错一致：mic 缺席不阻断视频路）。
static void sckStartMicSession(CamPusher *cp, int micIdx) {
    if (micIdx < 0) return;
    NSArray *mics = [AVCaptureDevice devicesWithMediaType:AVMediaTypeAudio];
    AVCaptureDevice *mic = (micIdx < (int)mics.count) ? mics[micIdx] : nil;
    if (!mic) return;
    NSError *err = nil;
    AVCaptureDeviceInput *in = [AVCaptureDeviceInput deviceInputWithDevice:mic error:&err];
    if (!in) {
        NSLog(@"[camerapush] sck mic input failed: %@", err.localizedDescription);
        return;
    }
    AVCaptureSession *session = [[AVCaptureSession alloc] init];
    session.sessionPreset = AVCaptureSessionPresetMedium; // 仅音频路
    [session addInput:in];
    cp->audioOut = [[AVCaptureAudioDataOutput alloc] init];
    [cp->audioOut setSampleBufferDelegate:cp->delegate queue:cp->audioQ];
    [session addOutput:cp->audioOut];
    [session startRunning];
    cp->session = session;
    atomic_store(&cp->audioOn, 1);
}

// ─── 停止（CamPush_Stop 调用） ──────────────────────────────────────────

void campush_sckStop(CamPusher *cp) {
    atomic_store(&cp->videoOn, 0);
    SCStream *stream = cp->sckStream;
    cp->sckStream = nil;
    cp->sckOutput = nil;
    cp->sckQueue = nil;
    cp->sckCropX = cp->sckCropY = cp->sckCropW = cp->sckCropH = 0;
    if (!stream) return;
    // 等 stopCapture 完成（≤2s），保证 sampleHandlerQueue 不再投帧（cp 随后可能被 free）
    dispatch_semaphore_t sem = dispatch_semaphore_create(0);
    [stream stopCaptureWithCompletionHandler:^(NSError *err) {
        if (err) NSLog(@"[camerapush] sck stop error: %@", err);
        dispatch_semaphore_signal(sem);
    }];
    dispatch_semaphore_wait(sem, dispatch_time(DISPATCH_TIME_NOW, 2 * NSEC_PER_SEC));
}

// ─── 导出：候选窗口枚举（Go 侧日志/调试；纯 CGWindowList，不依赖 SCK） ──────

static CFArrayRef sckWindowListSnap(CGRect *playerRectOut) {
    if (!sckPlayerRectInGlobalPoints(playerRectOut)) return NULL;
    return CGWindowListCopyWindowInfo(
        kCGWindowListOptionOnScreenOnly | kCGWindowListExcludeDesktopElements,
        kCGNullWindowID);
}

// CamPush_WindowCount 与播放器窗口相交的有标题窗口数（onscreen，排除自身 pid）。
CAMPUSH_API int CamPush_WindowCount(void) {
    CGRect pr;
    CFArrayRef list = sckWindowListSnap(&pr);
    if (!list) return 0;
    pid_t selfPID = getpid();
    int count = 0;
    for (NSUInteger i = 0; i < CFArrayGetCount(list); i++) {
        if (sckWindowMatches(CFArrayGetValueAtIndex(list, i), selfPID, pr, NULL, NULL)) {
            count++;
        }
    }
    CFRelease(list);
    return count;
}

// CamPush_WindowNameAt 候选窗口名（z 序第 idx 个命中者；idx 从 0 起）。
CAMPUSH_API int CamPush_WindowNameAt(int idx, char *nameOut, int maxLen) {
    if (idx < 0) return -1;
    CGRect pr;
    CFArrayRef list = sckWindowListSnap(&pr);
    if (!list) return -1;
    pid_t selfPID = getpid();
    int seen = 0, written = -1;
    for (NSUInteger i = 0; i < CFArrayGetCount(list); i++) {
        NSString *name = nil;
        if (sckWindowMatches(CFArrayGetValueAtIndex(list, i), selfPID, pr, NULL, &name)) {
            if (seen++ == idx) {
                campush_copyUtf8(nameOut, maxLen, name);
                written = (int)strlen(nameOut ?: "");
                break;
            }
        }
    }
    CFRelease(list);
    return written;
}

// ─── SCStream 组装与启动 ─────────────────────────────────────────────────

// sckBuildBaseConfig 720p/30fps 基础配置（尺寸字段按调用方覆盖）。
static SCStreamConfiguration *sckBuildBaseConfig(void) {
    SCStreamConfiguration *cfg = [[SCStreamConfiguration alloc] init];
    cfg.minimumFrameInterval = CMTimeMake(1, 30); // 30fps 对齐屏幕捕获路
    cfg.queueDepth = 3;
    cfg.showsCursor = YES;
    cfg.capturesAudio = NO; // 音频走独立 mic session（sckStartMicSession）
    cfg.pixelFormat = kCVPixelFormatType_32BGRA;
    return cfg;
}

// sckStartStream 建 SCStream 并开始采集。返回 0 成功。
// startCaptureWithCompletionHandler 的交付队列同样不可控（可能是调用队列），
// 等待用独立 semaphore + 后台等待线程（见 CamPush_StartScreenWindow 注释）。
static int sckStartStream(CamPusher *cp, SCContentFilter *filter, SCStreamConfiguration *cfg) {
    NSError *err = nil;
    SCStream *stream = [[SCStream alloc] initWithFilter:filter configuration:cfg delegate:nil];
    if (!stream) {
        campush_fail(cp, -11, @"SCStream init failed");
        return -11;
    }
    SckFrameOutput *out = [[SckFrameOutput alloc] init];
    out.cp = cp;
    dispatch_queue_t q = dispatch_queue_create("myt.campush.sck", DISPATCH_QUEUE_SERIAL);
    if (![stream addStreamOutput:out type:SCStreamOutputTypeScreen
             sampleHandlerQueue:q error:&err]) {
        campush_fail(cp, -12, [NSString stringWithFormat:
            @"addStreamOutput failed (errCode=%ld)", (long)(err ? err.code : 0)]);
        return -12;
    }
    atomic_store(&cp->sckFirstFrame, 0);
    dispatch_semaphore_t startedSem = dispatch_semaphore_create(0);
    __block BOOL started = NO;
    __block long startErrCode = 0;
    [stream startCaptureWithCompletionHandler:^(NSError *e) {
        started = (e == nil);
        startErrCode = e ? (long)e.code : 0;
        dispatch_semaphore_signal(startedSem);
    }];
    // 等待双条件：handler 回来（真机常态）**或首帧到达**。SC 的 handler 可能交付
    // 到主队列——purego/Go 进程主队列无排空者（无 NSApp runloop），等它必超时；
    // 帧回调走自建串行队列不受影响，首帧到达即采集实际已启动。
    for (int i = 0; i < 40; i++) { // 最多 8s
        if (atomic_load(&cp->sckFirstFrame)) { started = YES; break; }
        if (dispatch_semaphore_wait(startedSem, dispatch_time(DISPATCH_TIME_NOW, (int64_t)(0.2 * NSEC_PER_SEC))) == 0) {
            if (!started) break;
            break;
        }
    }
    if (!started) {
        campush_fail(cp, -13, [NSString stringWithFormat:
            @"startCapture failed/timeout (errCode=%ld)", startErrCode]);
        return -13;
    }
    cp->sckStream = stream;
    cp->sckOutput = out;
    cp->sckQueue = q;
    atomic_store(&cp->videoOn, 1);
    atomic_store(&cp->screenMode, 1); // 帧走 720p 归一化 + VT 管线（同屏幕捕获路）
    return 0;
}

// sckRectPath 播放器矩形路（screenWindowRect + 自动选窗降级）：
// 显示器整屏（排除自身窗口）+ 像素矩形裁剪（帧回调内 sckCrop 生效）。
// SC 帧输出原生分辨率（cfg.width/height=显示器像素），裁剪精度不打折。
static int sckRectPath(CamPusher *cp, SCShareableContent *content) {
    CGRect playerRect;
    if (!sckPlayerRectInGlobalPoints(&playerRect)) {
        campush_fail(cp, -16, @"no player window rect");
        return -16;
    }
    CGDirectDisplayID wantID = (CGDirectDisplayID)[[[sckScreenForRect(playerRect)
        deviceDescription] objectForKey:@"NSScreenNumber"] unsignedIntValue];
    SCDisplay *target = nil;
    for (SCDisplay *d in content.displays) {
        if ((CGDirectDisplayID)d.displayID == wantID) { target = d; break; }
    }
    if (!target) target = content.displays.firstObject;
    if (!target) {
        campush_fail(cp, -15, @"no display in shareable content");
        return -15;
    }
    // 排除播放器自身窗口（windows WDA_EXCLUDEFROMCAPTURE 等价）：
    // excludingApplications 留空（不排除任何 app），exceptingWindows 剔除本进程窗口。
    NSMutableArray *selfWindows = [NSMutableArray array];
    pid_t selfPID = getpid();
    for (SCWindow *w in content.windows) {
        if (w.owningApplication && w.owningApplication.processID == selfPID &&
            CGRectIntersectsRect(w.frame, playerRect)) {
            [selfWindows addObject:w];
        }
    }
    SCContentFilter *filter = [[SCContentFilter alloc]
        initWithDisplay:target excludingApplications:@[] exceptingWindows:selfWindows];

    // 裁剪矩形：全局 points → 显示器内像素（CGDisplayBounds 比例换算）
    CGRect dispBounds = CGDisplayBounds(target.displayID);
    if (dispBounds.size.width <= 0 || dispBounds.size.height <= 0) {
        campush_fail(cp, -17, @"bad display bounds");
        return -17;
    }
    double scale = target.width / dispBounds.size.width;
    cp->sckCropX = (int)((playerRect.origin.x - dispBounds.origin.x) * scale);
    cp->sckCropY = (int)((playerRect.origin.y - dispBounds.origin.y) * scale);
    cp->sckCropW = (int)(playerRect.size.width * scale);
    cp->sckCropH = (int)(playerRect.size.height * scale);

    SCStreamConfiguration *cfg = sckBuildBaseConfig();
    cfg.width = (size_t)target.width;   // 整屏原生像素采集（裁剪在帧回调内）
    cfg.height = (size_t)target.height;
    int ret = sckStartStream(cp, filter, cfg);
    if (ret != 0) {
        cp->sckCropX = cp->sckCropY = cp->sckCropW = cp->sckCropH = 0;
    }
    return ret;
}

// sckStartFlow SCK 启动流程主体（content 已就绪；见 CamPush_StartScreenWindow）。
// 返回 0 成功；负值错误码。
static int sckStartFlow(CamPusher *cp, int mode, int micIdx,
                        SCShareableContent *content, NSError *contentErr) {
    // 诊断日志只落整数（不用 NSError 对象格式化，规避悬空对象 msgSend 崩溃）
    unsigned long nd = content ? (unsigned long)content.displays.count : 0;
    unsigned long nw = content ? (unsigned long)content.windows.count : 0;
    long ecode = contentErr ? (long)contentErr.code : 0;
    NSLog(@"[camerapush] sck shareable content: displays=%lu windows=%lu errCode=%ld",
          nd, nw, ecode);
    if (!content) {
        campush_fail(cp, -14, [NSString stringWithFormat:
            @"no shareable content (TCC? errCode=%ld)", ecode]);
        return -14;
    }

    cp->delegate = [[CamPushDelegate alloc] init];
    cp->delegate.cp = cp;

    int ret;
    NSString *how;
    if (mode == 0) {
        CGRect playerRect = CGRectNull;
        sckPlayerRectInGlobalPoints(&playerRect);
        uint32_t wid = CGRectIsNull(playerRect) ? 0 : sckPickTargetWindow(playerRect);
        SCWindow *target = nil;
        if (wid != 0) {
            for (SCWindow *w in content.windows) {
                if ((uint32_t)w.windowID == wid) { target = w; break; }
            }
        }
        if (target) {
            SCContentFilter *filter =
                [[SCContentFilter alloc] initWithDesktopIndependentWindow:target];
            how = [NSString stringWithFormat:@"window %u (%@ %.0fx%.0f)",
                   (unsigned)wid, target.title ?: @"", target.frame.size.width,
                   target.frame.size.height];
            ret = sckStartStream(cp, filter, sckBuildBaseConfig()); // 窗口原生尺寸出帧
        } else {
            how = @"rect fallback (no candidate window)";
            ret = sckRectPath(cp, content);
        }
    } else {
        how = @"player rect";
        ret = sckRectPath(cp, content);
    }
    if (ret != 0) return ret;

    sckStartMicSession(cp, micIdx);
    atomic_store(&cp->running, 1);
    NSLog(@"[camerapush] sck capture started mode=%d how=%@ crop=%d,%d,%d,%d",
          mode, how, cp->sckCropX, cp->sckCropY, cp->sckCropW, cp->sckCropH);
    return 0;
}

// CamPush_StartScreenWindow SCK 窗口捕获推流。
// mode: 0=自动选窗（screenWindow；找不到候选降级播放器矩形路）1=播放器矩形
// （screenWindowRect）。micIdx>=0 时建纯音频 session（与屏幕路 mic 语义一致）。
// 返回 0 成功；-10=环境不支持（版本/weak 符号缺失，Go 侧降级整屏路）；-99=超时。
// 线程模型：SCShareableContent 的 completionHandler 交付队列不可控（调用队列/
// 内部队列），**阻塞等待它的队列绝不能是它可能交付的队列**（实测流程队列自阻塞
// 5s 超时后读到悬空 err 对象，msgSend 崩溃）。故 getShareableContent 与启动流程
// 都在专用队列异步执行、completionHandler 内收尾，调用方用 dispatch_group 同步
// 等待（等待线程 ≠ 流程队列，无自阻塞）。
CAMPUSH_API int CamPush_StartScreenWindow(void *handle, int mode, int micIdx) {
    CamPusher *cp = (CamPusher *)handle;
    if (!cp) return -1;
    if (atomic_load(&cp->running)) return -2;
    if (!sckAvailable()) return -10;

    __block int ret = -99; // 默认超时（group_wait 超时或流程未走到）
    dispatch_queue_t flowQ = dispatch_queue_create("myt.campush.sckflow", DISPATCH_QUEUE_SERIAL);
    dispatch_group_t group = dispatch_group_create();
    dispatch_group_enter(group);
    dispatch_async(flowQ, ^{
        // @autoreleasepool：purego/Go 调用线程无排空环境，ObjC autoreleased 对象兜底
        @autoreleasepool {
            [SCShareableContent getShareableContentExcludingDesktopWindows:YES
                                                     onScreenWindowsOnly:YES
                                                       completionHandler:^(SCShareableContent *c, NSError *e) {
                @autoreleasepool {
                    ret = sckStartFlow(cp, mode, micIdx, c, e);
                }
                dispatch_group_leave(group);
            }];
        }
    });
    dispatch_group_wait(group, dispatch_time(DISPATCH_TIME_NOW, 10 * NSEC_PER_SEC));
    dispatch_release(flowQ);
    dispatch_release(group);
    return ret;
}
