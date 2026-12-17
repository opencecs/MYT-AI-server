// camerapush_internal.h — camerapush 内部共享类型（camerapush.m / camerapush_video.m / camerapush_audio.m）
#ifndef CAMPUSH_INTERNAL_H
#define CAMPUSH_INTERNAL_H

#import <AVFoundation/AVFoundation.h>
#import <CoreMedia/CoreMedia.h>
#import <CoreVideo/CoreVideo.h>
#import <VideoToolbox/VideoToolbox.h>
#import <AudioToolbox/AudioToolbox.h>
#import <Foundation/Foundation.h>
#include <stdlib.h>
#include <string.h>
#include <stdatomic.h>

// ─── Go 回调签名（Go 侧经 purego.NewCallback 提供，闭包须保活） ──────────────
// videoCb(dataPtr, dataLen, keyframe)：Annex-B NALU（含起始码，每回调一 NALU）
// audioCb(dataPtr, dataLen)：AAC raw 帧（无 ADTS 头）
// errCb(code, msgPtr, msgLen)：致命错误通知（code<0），msg 为 UTF-8
typedef void (*CampushVideoCb)(const void *data, int len, int keyframe);
typedef void (*CampushAudioCb)(const void *data, int len);
typedef void (*CampushErrCb)(int code, const void *msg, int msgLen);

@class CamPushDelegate;

typedef struct {
    CampushVideoCb videoCb;
    CampushAudioCb audioCb;
    CampushErrCb   errCb;

    AVCaptureSession          *session;
    AVCaptureVideoDataOutput  *videoOut;
    AVCaptureAudioDataOutput  *audioOut;
    CamPushDelegate           *delegate;
    dispatch_queue_t          videoQ;
    dispatch_queue_t          audioQ;

    VTCompressionSessionRef   vtSession;
    dispatch_queue_t          vtQ;      // 压缩会话专用串行队列（非实时安全）
    CMVideoDimensions         dims;

    // VT 输出 AVCC→Annex-B 转换状态（vtOutputCb，camerapush_video.m；vtQ 串行访问）
    CMFormatDescriptionRef    lastFmt;   // 上次提取参数集的格式描述（CFEqual 判变化）
    uint8_t                  *spsPps;    // 缓存的 SPS+PPS（各含 00000001 起始码）
    size_t                    spsPpsLen;
    long                      frameSeq;  // 帧计数（诊断日志用）

    AudioConverterRef         aacConv;
    AudioStreamBasicDescription inAsbd; // 采集 PCM 输入格式
    uint8_t                  *aacBuf;   // AAC 输出缓冲
    UInt32                    aacBufSize;

    // FillComplexBuffer 输入 proc 与调用点之间的单块 PCM 传递（audioQ 串行，无锁）
    const void               *pendingPcm;
    size_t                    pendingLen;

    // SCK 窗口捕获路（camerapush_sck.m；仅该路使用，其余恒 0/nil）
    id                        sckStream; // SCStream*（id 避免 weak framework 强类型依赖）
    id                        sckOutput; // SckFrameOutput*
    dispatch_queue_t          sckQueue;  // sampleHandler 队列
    int                       sckCropX, sckCropY, sckCropW, sckCropH; // 矩形路像素裁剪（0=整帧）
    atomic_int                sckFirstFrame; // SCStream 首帧到达标志（启动确认）

    atomic_int running;
    atomic_int videoOn;
    atomic_int audioOn;
    atomic_int screenMode; // 1=屏幕捕获路（帧全屏尺寸，需缩放到 720p 再编码）
} CamPusher;

#define CAMPUSH_API __attribute__((visibility("default")))

// 跨文件共享的实现（camerapush_video.m / camerapush_audio.m / camerapush_screen.m 提供）
void campush_videoDispatch(void *ctx, CMSampleBufferRef sb);
void campush_audioDispatch(void *ctx, CMSampleBufferRef sb);
int  campush_setupVT(CamPusher *cp, int w, int h);
void campush_fail(CamPusher *cp, int code, NSString *msg);
// 从格式描述提取 SPS/PPS 并缓存为 Annex-B（vtOutputCb 每关键帧前插入，camerapush_video.m）
void campush_extractParamSets(CamPusher *cp, CMFormatDescriptionRef fmt);
// 屏幕捕获路（camerapush_screen.m）：伪源整屏采集 + 缩放到 720p 推流目标尺寸
uint8_t *campush_screenNormalize(const uint8_t *src, int sw, int sh, int srcStride);
// SCK 窗口捕获路（camerapush_sck.m）：SCStream 帧回调分派 + 停止（CamPush_Stop 调）
void campush_sckFrameDispatch(CamPusher *cp, CMSampleBufferRef sb);
void campush_sckStop(CamPusher *cp);
// SCK 路视频编码入口（camerapush_video.m 提供；SCK 帧转码走同一 VT 管线）
void vtEncodeBGRA(CamPusher *cp, const uint8_t *bgra, int w, int h, int stride, int64_t pts);
#define CAMPUSH_SCREEN_W 1280
#define CAMPUSH_SCREEN_H 720

// 采集回调桥（camerapush.m 定义；delegate 按输出类型分派到上两个 dispatch）
@interface CamPushDelegate : NSObject <AVCaptureVideoDataOutputSampleBufferDelegate,
                                       AVCaptureAudioDataOutputSampleBufferDelegate>
@property (assign) CamPusher *cp;
@end

// 工具（camerapush.m）
static inline void campush_copyUtf8(char *dst, int maxLen, NSString *s) {
    if (!dst || maxLen <= 0) return;
    if (!s) { dst[0] = 0; return; }
    const char *c = s.UTF8String;
    int n = c ? (int)strlen(c) : 0;
    if (n > maxLen - 1) n = maxLen - 1;
    memcpy(dst, c, n);
    dst[n] = 0;
}

#endif // CAMPUSH_INTERNAL_H
