//go:build darwin

// camerapush_audio.m — 音频路：AVCaptureAudioDataOutput PCM → AudioToolbox AAC 编码 → 回调给 Go
// 输出 44100Hz mono AAC（对齐 windows ffmpeg -ar 44100 -ac 1）；采样率/声道以
// 采集实际 ASBD 为准，首帧建立 AudioConverter，格式漂移时重建。
#include "camerapush_internal.h"

// AudioConverterFillComplexBuffer 输入 proc：把 pendingPcm 单块喂给转换器。
// audioQ 串行调用，pending 字段无锁。
static OSStatus aacComplexInputProc(AudioConverterRef inConverter,
                                    UInt32 *ioNumberDataPackets,
                                    AudioBufferList *ioData,
                                    AudioStreamPacketDescription **outDesc,
                                    void *inUserData) {
    (void)inConverter;
    CamPusher *cp = (CamPusher *)inUserData;
    if (!cp->pendingPcm || cp->pendingLen == 0 || cp->inAsbd.mBytesPerFrame == 0) {
        *ioNumberDataPackets = 0;
        return noErr; // 供完数据，转换器结束本次调用
    }
    UInt32 frames = (UInt32)(cp->pendingLen / cp->inAsbd.mBytesPerFrame);
    UInt32 want = *ioNumberDataPackets * 1024;
    if (frames > want) frames = want;
    UInt32 bytes = frames * cp->inAsbd.mBytesPerFrame;
    if (bytes > ioData->mBuffers[0].mDataByteSize) bytes = ioData->mBuffers[0].mDataByteSize;
    if (bytes > cp->pendingLen) bytes = (UInt32)cp->pendingLen;
    memcpy(ioData->mBuffers[0].mData, cp->pendingPcm, bytes);
    ioData->mBuffers[0].mDataByteSize = bytes;
    *ioNumberDataPackets = bytes / cp->inAsbd.mBytesPerFrame / 1024;
    if (outDesc) {
        outDesc[0][0].mStartOffset = 0;
        outDesc[0][0].mVariableFramesInPacket = 1024;
        outDesc[0][0].mDataByteSize = bytes;
    }
    cp->pendingPcm = NULL;
    cp->pendingLen = 0;
    return noErr;
}

// ensureAacConverter 按实际采集 ASBD 建（或重建）AAC 转换器。返回 0 成功。
static int ensureAacConverter(CamPusher *cp, const AudioStreamBasicDescription *asbd) {
    if (cp->aacConv && asbd->mSampleRate == cp->inAsbd.mSampleRate) return 0;
    if (cp->aacConv) { AudioConverterDispose(cp->aacConv); cp->aacConv = NULL; }
    cp->inAsbd = *asbd;

    AudioStreamBasicDescription out = *asbd;
    out.mFormatID = kAudioFormatMPEG4AAC;
    out.mFormatFlags = 0;
    out.mBytesPerPacket = 0;   // AAC 变长包
    out.mFramesPerPacket = 1024;
    out.mBytesPerFrame = 0;
    out.mChannelsPerFrame = 1; // 对齐 windows -ac 1
    out.mBitsPerChannel = 0;

    UInt32 br = 64000;
    AudioConverterSetProperty(cp->aacConv, kAudioConverterEncodeBitRate, sizeof(br), &br);
    OSStatus st = AudioConverterNew(&cp->inAsbd, &out, &cp->aacConv);
    if (st != noErr) {
        campush_fail(cp, -3, [NSString stringWithFormat:@"AudioConverterNew failed %d", (int)st]);
        atomic_store(&cp->audioOn, 0);
        return -1;
    }
    return 0;
}

// audioDidSample 在 audioQ 上：PCM 块 → AAC → audioCb
static void audioDidSample(CamPusher *cp, CMSampleBufferRef sb) {
    if (!atomic_load(&cp->audioOn)) return;
    CMBlockBufferRef bb = CMSampleBufferGetDataBuffer(sb);
    if (!bb) return;
    size_t len = (size_t)CMBlockBufferGetDataLength(bb);
    if (len == 0) return;
    char *pcm = malloc(len);
    if (!pcm) return;
    if (CMBlockBufferCopyDataBytes(bb, 0, len, pcm) != kCMBlockBufferNoErr) {
        free(pcm);
        return;
    }

    CMFormatDescriptionRef fmt = CMSampleBufferGetFormatDescription(sb);
    if (fmt) {
        const AudioStreamBasicDescription *asbd = CMAudioFormatDescriptionGetStreamBasicDescription(fmt);
        if (asbd && ensureAacConverter(cp, asbd) != 0) { free(pcm); return; }
    }
    if (!cp->aacConv) { free(pcm); return; }

    if (!cp->aacBuf) {
        cp->aacBufSize = 8192;
        cp->aacBuf = malloc(cp->aacBufSize);
        if (!cp->aacBuf) { free(pcm); return; }
    }

    cp->pendingPcm = pcm;
    cp->pendingLen = len;
    AudioBufferList outList;
    outList.mNumberBuffers = 1;
    outList.mBuffers[0].mNumberChannels = 1;
    outList.mBuffers[0].mDataByteSize = cp->aacBufSize;
    outList.mBuffers[0].mData = cp->aacBuf;
    AudioStreamPacketDescription descs[1];
    UInt32 packets = 1;
    OSStatus convErr = AudioConverterFillComplexBuffer(cp->aacConv, aacComplexInputProc,
                                                       cp, &packets, &outList, descs);
    if (convErr == noErr && outList.mBuffers[0].mDataByteSize > 0 && cp->audioCb) {
        cp->audioCb(cp->aacBuf, (int)outList.mBuffers[0].mDataByteSize);
    }
    free(pcm);
}

// campush_audioDispatch 采集回调（audioQ）→ 转换 → 回调
void campush_audioDispatch(void *ctx, CMSampleBufferRef sb) {
    CamPusher *cp = (CamPusher *)ctx;
    if (!sb) return;
    CFRetain(sb);
    dispatch_async(cp->audioQ, ^{
        audioDidSample(cp, sb);
        CFRelease(sb);
    });
}
