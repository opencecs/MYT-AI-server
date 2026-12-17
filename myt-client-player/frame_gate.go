package main

import (
	"sync"
	"sync/atomic"
	"time"
)

// frameGate 丢包感知帧门控状态机。
//
// 背景（pc-client/logs_stress 根因分析报告）：RTSP 链路丢包 3~4% 时，TCP 队头
// 阻塞 → naluCh(容量 8) 满 → P/B 帧被丢 → 参考链断裂 → 解码出「解码成功但内容
// 损坏」的花屏帧。该类帧有像素能渲染，现有 UV=0 探针抓不到，照常上屏，直到
// 下一个 IDR（4~11s）才恢复。
//
// 策略：检测到丢包（gortsplib OnPacketsLost 或 RTP 解码错误）即置「参考链污染」
// 标志并冻结渲染——后续 P/B 帧不投递（画面保留最后一帧，空帧丢弃路径本就保上
// 一帧）；下一个 IDR 到来时清标志、清空积压 P/B 后正常投递（复用 startDecode-
// Pipeline 现有 IDR 清理路径）。宁可短暂卡住不要花屏。
//
// 兜底：IDR 迟迟不来时不能永久黑屏。注意不能复用 stall 看门狗——lastFrame 在
// RTSP 读循环里照常刷新，stall 判定不了「有流但被门控冻结」；也不能用 5s 阈值
// （见 onStallTick 注释：与设备 heartbeat#5 周期踩线会引发重连风暴）。因此门控
// 自带看门狗：冻结超过 gateIDRTimeout 仍无 IDR → 自动放行渲染（恢复有帧即渲
// 染的旧行为，最坏情况是画面花屏但不黑屏）。
//
// 线程安全：标记位全部 atomic；OnPacketsLost 回调在 gortsplib 读循环 goroutine
// 触发，Poll/Guard/Release 在帧管线/看门狗 goroutine 触发。
type frameGate struct {
	mu           sync.Mutex // 保护 armed 看门狗定时器、timerGen 代际与 armedAt
	armed        *time.Timer
	timerGen     uint64
	armedAt      time.Time
	contaminated atomic.Bool // 参考链污染：P/B 帧不投递，等 IDR 重同步
	firstIDRSeen atomic.Bool // 会话内是否已见过 IDR（首个 IDR 前不门控，不挡冷启动首帧）
	droppedCount atomic.Int32
	gateEnabled  atomic.Bool // 门控总开关（连接建立时开启，断连关闭）
}

// gateIDRTimeout 冻结等待 IDR 的最长时限。采集端 omx_sc 配置 i-frame-interval=10s，
// 取 11s 覆盖完整 10s 自然 GOP（避免第 8~10s 先放行 2s 花屏帧再等到 IDR），
// 同时避免永久黑屏。与 stall 看门狗（15s，靠 lastFrame）独立，互不干扰。
const gateIDRTimeout = 11 * time.Second

var gate frameGate

// gateOn 开启门控（连接成功时调用）。每个新会话参考链从 IDR 起步，清历史状态。
func gateOn() {
	gate.mu.Lock()
	gate.timerGen++
	if gate.armed != nil {
		gate.armed.Stop()
		gate.armed = nil
	}
	gate.mu.Unlock()
	gate.contaminated.Store(false)
	gate.droppedCount.Store(0)
	gate.firstIDRSeen.Store(false)
	gate.gateEnabled.Store(true)
}

// gateOff 关闭门控（断连时调用）：停看门狗、复位全部标志。
func gateOff() {
	gate.mu.Lock()
	gate.timerGen++
	if gate.armed != nil {
		gate.armed.Stop()
		gate.armed = nil
	}
	gate.mu.Unlock()
	gate.contaminated.Store(false)
	gate.firstIDRSeen.Store(false)
	gate.gateEnabled.Store(false)
}

// gateOnPacketsLost 视频轨 RTP 序号缺口回调：丢失视频 RTP 包说明参考链可能已断裂
// （丢的可能是当前帧后续分片，也可能是 P 帧参考数据），统一置污染标志并冻结等 IDR。
func gateOnPacketsLost(lost uint64) {
	if lost == 0 {
		return
	}
	videoStats.RtpVideoLost.Add(int64(lost))
	gateMarkContaminated("rtp-video-lost", int(lost))
}

// gateOnDecodeError 视频 RTP 解码错误计数（rtsp_setup.go 的 rtpDec.Decode 错误路径）：
// 分片重组失败同样意味着参考链数据缺口，与丢包等价处理。
func gateOnDecodeError() {
	videoStats.RtpDecodeErr.Add(1)
	gateMarkContaminated("rtp-decode-error", 1)
}

// gateOnNaluDrop 解码队列满丢弃 P/B 帧后触发参考链污染门控：
// H.264 P 帧链式参考，丢掉任意 P 帧后继续送入后续 P 帧必出花屏，应冻结至下一个 IDR。
func gateOnNaluDrop() {
	gateMarkContaminated("nalu-drop", 1)
}

// gateForceWaitIDR 切流/重连专用（清晰度切换、tebox 内部重连）：
// 强制进入污染等待态，拦截新流首个 IDR 前可能混入的孤立 P/B 帧；
// 新流首帧即为 IDR 时会在 gateOnIDR 立即放行，零额外延迟。
func gateForceWaitIDR(reason string) {
	gate.gateEnabled.Store(true)
	gate.firstIDRSeen.Store(true)
	gate.droppedCount.Store(0)
	if gate.contaminated.CompareAndSwap(false, true) {
		videoStats.GateFreezes.Add(1)
		logf("[gate] %s，等待新流 IDR 重同步\n", reason)
	}
	gate.mu.Lock()
	gate.armLocked()
	gate.mu.Unlock()
}

// armLocked 在持 gate.mu 时武装/续期看门狗：递增 timerGen 代际，确保已过期触发的旧回调
// 不会误解除新一轮冻结。
func (g *frameGate) armLocked() {
	if g.armed != nil {
		g.armed.Stop()
	}
	g.timerGen++
	gen := g.timerGen
	g.armedAt = time.Now()
	g.armed = time.AfterFunc(gateIDRTimeout, func() {
		gateGuardTick(gen)
	})
}

// gateMarkContaminated 置污染标志并武装 IDR 看门狗。已处于污染态时不重复打日志
// （丢包常连片出现），仅续期看门狗。
func gateMarkContaminated(reason string, lost int) {
	if !gate.gateEnabled.Load() {
		return
	}
	// 首个 IDR 之前（会话冷启动阶段）参考链尚未建立，解码器靠 IDR 自建上下文，
	// 期间丢包不产生花屏（没有参考帧可污染），不门控，不挡首帧。
	if !gate.firstIDRSeen.Load() {
		return
	}
	if gate.contaminated.CompareAndSwap(false, true) {
		videoStats.GateFreezes.Add(1)
		logf("[gate] 参考链污染（%s 丢 %d 包），冻结渲染等 IDR 重同步\n", reason, lost)
	}
	gate.mu.Lock()
	gate.armLocked()
	gate.mu.Unlock()
}

// gateGuardTick 门控看门狗：冻结超过 gateIDRTimeout 仍无 IDR（IDR 迟到或设备
// 端长 GOP），放行渲染恢复「有帧即渲染」的旧行为——最坏退化为旧行为（花屏），
// 不永久黑屏。阈值刻意不踩 stall 体系的 5s 心跳周期（见 onStallTick 注释）。
func gateGuardTick(gen uint64) {
	gate.mu.Lock()
	if gate.timerGen != gen {
		gate.mu.Unlock()
		return
	}
	gate.armed = nil
	started := gate.armedAt
	wasContaminated := gate.contaminated.Swap(false)
	gate.mu.Unlock()
	if !wasContaminated {
		return
	}
	logf("[gate] 冻结 %.1fs 仍无 IDR，放行渲染（回退旧行为，等下个 IDR）\n",
		time.Since(started).Seconds())
}

// gatePoll 帧投递前查询：返回 true 表示该帧应当被门控拦截（不投递渲染）。
// 拦截范围只有非 IDR 帧；IDR 一律放行并在 gateOnIDR 里做重同步。
func gatePoll(isKey bool) bool {
	if !gate.gateEnabled.Load() {
		return false
	}
	return gate.contaminated.Load() && !isKey
}

// gateOnIDR IDR 到达：清污染标志、停看门狗，恢复投递。返回 true 表示刚经历了
// 一次门控恢复（供调用方打日志）。
func gateOnIDR() bool {
	gate.firstIDRSeen.Store(true)
	wasContaminated := gate.contaminated.Swap(false)
	if wasContaminated {
		gate.mu.Lock()
		gate.timerGen++
		if gate.armed != nil {
			gate.armed.Stop()
			gate.armed = nil
		}
		gate.mu.Unlock()
		logf("[gate] IDR 到达，清参考链污染，恢复渲染（期间丢弃 %d 个 P/B 帧）\n",
			gate.droppedCount.Swap(0))
	}
	return wasContaminated
}
