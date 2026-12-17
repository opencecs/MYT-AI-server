package main

import (
	"sync"
	"sync/atomic"
)

// frameState 帧管线状态（解码/丢帧/降级标志）。
// 通过匿名嵌入 App，字段自动提升为 a.firstFrameSent 等。
type frameState struct {
	firstFrameSent      atomic.Bool
	firstFramePresented atomic.Bool  // 首帧已 Present 上屏（UI 线程设，用于侧边栏延时触发等）
	overlay             overlayState // 连接状态浮窗并发状态机（主控"已连接，等待画面..."显隐与重连复位）
	droppedFrames       atomic.Int32 // 智能丢帧丢弃的帧数（日志用）
	droppedKeys         atomic.Int32 // 智能丢帧丢弃的 IDR 数（日志用，正常应为 0）
	framesDecoded       atomic.Int32 // 跳过解码器输出的第 1 帧（UV/解码缓冲未就绪可能产生绿色闪屏）
	gpuFrameLogCount    atomic.Int32
	pipeMu              sync.Mutex    // 保护 naluCh/naluDone/audioCh/audioDone 生命周期切换与并发访问
	naluCh              chan naluJob  // async NALU decode channel（不 close，靠 naluDone 通知退出）
	naluDone            chan struct{} // 通知 decodeLoop 退出（避免 close(naluCh) 引发回调并发写 panic）
	audioCh             chan []byte   // async AAC decode channel（移出 gortsplib 读循环，防音频解码拖慢 TCP 读取）
	audioDone           chan struct{} // 通知 audioLoop 退出（避免关闭 audioCh 引发回调并发写 panic）
	// badStreak 连续 UV=0 损坏帧计数（单帧丢弃保上一帧，连续 ≥2 帧才灰度降级）。
	// 实际计数由渲染器维护（D3D11Renderer.badStreakCb，d3d11_frame.go 探针路径）；
	// 灰度输出由渲染端 shader/C 侧分级逻辑完成（不依赖 app 层动作）。
	badStreak    atomic.Int32
	texFallbackDone     atomic.Bool  // 纹理管线损坏→降级 BGRA 只执行一次
	swFallbackDone      atomic.Bool  // 硬解卡死→回退软解只执行一次（mpv force_fallback）
	audioInitFailed     atomic.Bool

	// lastSPS/lastPPS 最近一次码流的参数集（预灌用）：重连时若新会话 SDP 的
	// SPS/PPS 与上次一致，先灌一遍让解码器提前建好 codec 上下文，首个 IDR
	// 立即可解（省一次「等 IDR → 建 codec → 解码」的往返）。
	lastSPS []byte
	lastPPS []byte
	spsMu   sync.Mutex
}
