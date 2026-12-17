package main

import (
	"sync/atomic"
	"time"
)

// video_stats.go — 投屏视频管线轻量级原子健康指标。
// 零锁热路径打点，挂载到控制服务器 GET /stats JSON 接口，并在异常计数增长时
// 低频（每 30s）输出一行汇总日志，便于秒级定界花屏/丢帧根因。

// VideoStats 视频管线原子统计。
type VideoStats struct {
	FramesReceived    atomic.Int64 // 进入管线的视频帧总数
	FramesDecoded     atomic.Int64 // 解码产出有效帧数
	FramesRendered    atomic.Int64 // 成功提交给渲染器的帧数
	RtpVideoLost      atomic.Int64 // 视频轨 RTP 序号缺口丢包数
	RtpDecodeErr      atomic.Int64 // 视频 RTP 分片重组错误数
	NaluDropped       atomic.Int64 // naluCh 队列满丢弃的 P/B 帧数
	GateFreezes       atomic.Int64 // 触发参考链污染冻结的次数
	GateDropped       atomic.Int64 // 冻结期间拦截的 P/B 帧数
	DecodeErrDropped  atomic.Int64 // FFmpeg decode_error_flags 过滤丢弃帧数
	DecodeErrBypassed atomic.Int64 // 连续错帧达到阈值后放行显示的帧数
	UvZeroDropped     atomic.Int64 // UV=0 单帧坏帧丢弃数
	UvZeroDegraded    atomic.Int64 // UV=0 连续坏帧灰度降级数
	BlackDropped      atomic.Int64 // 黑帧滑动窗口拦截数
	DecodeTotalUs     atomic.Int64 // 累计解码耗时（微秒）
	DecodeSamples     atomic.Int64 // 解码耗时采样次数
	MaxDecodeUs       atomic.Int64 // 单帧最大解码耗时（微秒）
	MaxQueueDepth     atomic.Int32 // 观测到的 naluCh 最大深度
	SrcW              atomic.Int32 // 最近有效帧宽
	SrcH              atomic.Int32 // 最近有效帧高
	IsTexture         atomic.Bool  // 当前是否走 GPU 零拷贝纹理路径
	IsSoftware        atomic.Bool  // 当前是否软解

	lastLogNs  atomic.Int64 // 上次打汇总日志的时间戳
	lastAnom   atomic.Int64 // 上次打日志时的异常事件总和（无新增异常时不刷屏）
}

// VideoStatsSnapshot GET /stats 输出的 JSON 快照。
type VideoStatsSnapshot struct {
	FramesReceived    int64 `json:"framesReceived"`
	FramesDecoded     int64 `json:"framesDecoded"`
	FramesRendered    int64 `json:"framesRendered"`
	RtpVideoLost      int64 `json:"rtpVideoLost"`
	RtpDecodeErr      int64 `json:"rtpDecodeErr"`
	NaluDropped       int64 `json:"naluDropped"`
	GateFreezes       int64 `json:"gateFreezes"`
	GateDropped       int64 `json:"gateDropped"`
	GateContaminated  bool  `json:"gateContaminated"`
	DecodeErrDropped  int64 `json:"decodeErrDropped"`
	DecodeErrBypassed int64 `json:"decodeErrBypassed"`
	UvZeroDropped     int64 `json:"uvZeroDropped"`
	UvZeroDegraded    int64 `json:"uvZeroDegraded"`
	BlackDropped      int64 `json:"blackDropped"`
	AvgDecodeUs       int64 `json:"avgDecodeUs"`
	MaxDecodeUs       int64 `json:"maxDecodeUs"`
	MaxQueueDepth     int32 `json:"maxQueueDepth"`
	SrcW              int32 `json:"srcW"`
	SrcH              int32 `json:"srcH"`
	IsTexture         bool  `json:"isTexture"`
	IsSoftware        bool  `json:"isSoftware"`
}

var videoStats VideoStats

// Reset 清空会话统计（新连接启动时调用）。
func (s *VideoStats) Reset() {
	s.FramesReceived.Store(0)
	s.FramesDecoded.Store(0)
	s.FramesRendered.Store(0)
	s.RtpVideoLost.Store(0)
	s.RtpDecodeErr.Store(0)
	s.NaluDropped.Store(0)
	s.GateFreezes.Store(0)
	s.GateDropped.Store(0)
	s.DecodeErrDropped.Store(0)
	s.DecodeErrBypassed.Store(0)
	s.UvZeroDropped.Store(0)
	s.UvZeroDegraded.Store(0)
	s.BlackDropped.Store(0)
	s.DecodeTotalUs.Store(0)
	s.DecodeSamples.Store(0)
	s.MaxDecodeUs.Store(0)
	s.MaxQueueDepth.Store(0)
	s.SrcW.Store(0)
	s.SrcH.Store(0)
	s.IsTexture.Store(false)
	s.IsSoftware.Store(false)
	s.lastLogNs.Store(0)
	s.lastAnom.Store(0)
}

// ObserveDecodeUs 记录单帧解码耗时（微秒）。
func (s *VideoStats) ObserveDecodeUs(us int64) {
	if us < 0 {
		return
	}
	s.DecodeTotalUs.Add(us)
	s.DecodeSamples.Add(1)
	for {
		cur := s.MaxDecodeUs.Load()
		if us <= cur || s.MaxDecodeUs.CompareAndSwap(cur, us) {
			break
		}
	}
}

// ObserveQueueDepth 记录观测到的 naluCh 深度峰值。
func (s *VideoStats) ObserveQueueDepth(depth int32) {
	for {
		cur := s.MaxQueueDepth.Load()
		if depth <= cur || s.MaxQueueDepth.CompareAndSwap(cur, depth) {
			break
		}
	}
}

// Snapshot 返回当前统计快照。
func (s *VideoStats) Snapshot() VideoStatsSnapshot {
	samples := s.DecodeSamples.Load()
	var avgUs int64
	if samples > 0 {
		avgUs = s.DecodeTotalUs.Load() / samples
	}
	return VideoStatsSnapshot{
		FramesReceived:    s.FramesReceived.Load(),
		FramesDecoded:     s.FramesDecoded.Load(),
		FramesRendered:    s.FramesRendered.Load(),
		RtpVideoLost:      s.RtpVideoLost.Load(),
		RtpDecodeErr:      s.RtpDecodeErr.Load(),
		NaluDropped:       s.NaluDropped.Load(),
		GateFreezes:       s.GateFreezes.Load(),
		GateDropped:       s.GateDropped.Load(),
		GateContaminated:  gate.contaminated.Load(),
		DecodeErrDropped:  s.DecodeErrDropped.Load(),
		DecodeErrBypassed: s.DecodeErrBypassed.Load(),
		UvZeroDropped:     s.UvZeroDropped.Load(),
		UvZeroDegraded:    s.UvZeroDegraded.Load(),
		BlackDropped:      s.BlackDropped.Load(),
		AvgDecodeUs:       avgUs,
		MaxDecodeUs:       s.MaxDecodeUs.Load(),
		MaxQueueDepth:     s.MaxQueueDepth.Load(),
		SrcW:              s.SrcW.Load(),
		SrcH:              s.SrcH.Load(),
		IsTexture:         s.IsTexture.Load(),
		IsSoftware:        s.IsSoftware.Load(),
	}
}

// anomalyTotal 返回各类异常指标之和，用于判断是否有新异常需要打汇总日志。
func (s *VideoStats) anomalyTotal() int64 {
	return s.RtpVideoLost.Load() +
		s.RtpDecodeErr.Load() +
		s.NaluDropped.Load() +
		s.GateFreezes.Load() +
		s.DecodeErrDropped.Load() +
		s.DecodeErrBypassed.Load() +
		s.UvZeroDropped.Load() +
		s.UvZeroDegraded.Load() +
		s.BlackDropped.Load()
}

// MaybeLogSummary 每 30s 检查一次：若期间有新增异常事件，输出一行精简汇总日志。
func (s *VideoStats) MaybeLogSummary() {
	now := time.Now().UnixNano()
	last := s.lastLogNs.Load()
	if last != 0 && now-last < int64(30*time.Second) {
		return
	}
	anom := s.anomalyTotal()
	if anom == s.lastAnom.Load() {
		return
	}
	if !s.lastLogNs.CompareAndSwap(last, now) {
		return
	}
	s.lastAnom.Store(anom)
	snap := s.Snapshot()
	logf("[stats] rx=%d dec=%d ren=%d rtpLost=%d rtpErr=%d qDrop=%d gate=%d/%d errDrop=%d/%d uv0=%d/%d blk=%d decUs=%d/%d maxQ=%d %dx%d gpu=%v sw=%v\n",
		snap.FramesReceived, snap.FramesDecoded, snap.FramesRendered,
		snap.RtpVideoLost, snap.RtpDecodeErr, snap.NaluDropped,
		snap.GateFreezes, snap.GateDropped,
		snap.DecodeErrDropped, snap.DecodeErrBypassed,
		snap.UvZeroDropped, snap.UvZeroDegraded, snap.BlackDropped,
		snap.AvgDecodeUs, snap.MaxDecodeUs, snap.MaxQueueDepth,
		snap.SrcW, snap.SrcH, snap.IsTexture, snap.IsSoftware)
}
