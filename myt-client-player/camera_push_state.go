//go:build !linux

package main

// camera_push_state.go — 摄像头推流状态机（平台无关部分）：
// 目标态模型、启停 handle、过渡计划计算。
// 采集/编码实现（windows=ffmpeg dshow，darwin=AVFoundation dylib）在平台文件。

import (
	"io"
	"net"
	"os/exec"
	"strconv"
	"sync"
	"time"
)

// 视频源类型：cam=PC 摄像头（dshow，现状）；screenDevice=窗口画面（播放器解码帧）；
// screenDesktop=电脑桌面；screenWindow=被遮挡窗口（WGC，camera_push_wgc.go）。
// 伪源走 ffmpeg rawvideo 管线（见 camera_push_screen.go）。
const (
	camSrcCam        = ""             // 现状：真实摄像头
	camSrcDevice     = "screenDevice" // 窗口画面（播放器解码帧）
	camSrcDesktop    = "screenDesktop"
	camSrcWindow     = "screenWindow"     // 被遮挡窗口（WGC，见 camera_push_wgc.go）
	camSrcWindowRect = "screenWindowRect" // 窗口矩形桌面画面（WDA+WGC monitor，camera_push_winrect.go）
)

// camTarget 描述一次推流的期望组合：cam/mic 任一为空表示不推该路。
// src 为视频源类型；cam 仅在 src=cam 时有意义（dshow 设备名），
// 伪源时 cam 恒空（needsVideo 由 src 判定）。
// transport 为传输层选择（Windows 默认内置 WHIP）：""/"tcp"=TLV over TCP，
// "whip"=WHIP 固定端口链路（需启动参数配置信令/媒体地址，见 CameraPusher.whipAddrs；
// 未配置时侧边栏 WHIP 选项置灰，分发层也会回落 TLV）。
type camTarget struct {
	cam       string
	mic       string
	src       string
	transport string
}

// 推流传输层枚举（camTarget.transport）。
const (
	camTransportTCP  = "tcp"  // TLV over TCP（历史口径；transport=="" 同义，兼容旧状态）
	camTransportWhip = "whip" // WHIP 固定 UDP 端口链路（WhipRelay 10007）
)

// isPseudoSrc 伪源判定（rawvideo 管线，非真实摄像头）。
func isPseudoSrc(src string) bool {
	return src == camSrcDevice || src == camSrcDesktop ||
		src == camSrcWindow || src == camSrcWindowRect
}

// empty 表示完全停止（无视频且无音频）。
func (t camTarget) empty() bool { return t.cam == "" && t.mic == "" && t.src == "" }

// needsVideo / needsAudio 判定各路是否需要运行。
// 伪源（isPseudoSrc）只占 src，cam 为空，needsVideo 由 src 判定。
func (t camTarget) needsVideo() bool { return t.cam != "" || t.src != "" }
func (t camTarget) needsAudio() bool { return t.mic != "" }

// audioViaVideo 表示音频是否应搭在视频连接上注入（只要有视频会话——含真实摄像头与所有伪源——
// 均优先共用视频 TCP 连接），否则走独立 TCP 的 audio-only 路。
func (t camTarget) audioViaVideo() bool { return t.needsVideo() && t.needsAudio() }

// runHandle 管理一路独立可启停的子循环（视频路或 audio-only 路）。
// stop 关闭即请求该路退出；done 在该路 goroutine 收尾后关闭，供上层等待串行化。
type runHandle struct {
	stop   chan struct{}
	done   chan struct{}
	cmd    *exec.Cmd      // 采集子进程（仅 windows ffmpeg 路），darwin 为 nil
	stdout io.ReadCloser  // 视频路：ffmpeg Annex-B 输出（videoLoopEncoder 消费）
	stdin  io.WriteCloser // 伪源视频路：rawvideo BGRA 输入（screenFramePump 写）
}

func newRunHandle() *runHandle {
	return &runHandle{stop: make(chan struct{}), done: make(chan struct{})}
}

// requestStop 幂等地请求该路停止（重复调用不会 panic）。
func (h *runHandle) requestStop() {
	select {
	case <-h.stop:
	default:
		close(h.stop)
	}
}

// waitDone 等待某路 done，最多 dur；超时返回 false（子进程疑似卡死，调用方继续推进）。
func waitDone(done chan struct{}, dur time.Duration) bool {
	select {
	case <-done:
		return true
	case <-time.After(dur):
		return false
	}
}

// transitionPlan 描述从 active 到 desired 需要执行的动作集合。
// 采用方案 A：mic 变化若影响视频路构成，则整条视频路重启（画面短暂重握手 <1s）。
type transitionPlan struct {
	restartVideo     bool // 停旧视频路并起新视频路（含可能的音频注入）
	startVideo       bool // 仅起视频路（active 无视频、desired 有视频）
	stopVideo        bool // 仅停视频路（active 有视频、desired 无视频）
	restartAudioOnly bool // 停旧独立音频路并起新独立音频路（纯音频热切麦克风）
	startAudioOnly   bool // 起独立音频路（desired 需音频且不走视频）
	stopAudioOnly    bool // 停独立音频路
}

// computeTransitions 是纯函数：给定已生效态与期望态，算出如何调整。
// 判定原则——只要「视频是否存在」、源/摄像头名、或「音频是否随视频 / 麦克风设备名」发生变化，
// 就需要重建视频路；audio-only 路仅在「需要音频且无视频会话」时存在，换麦时需重启。
func computeTransitions(active, desired camTarget) transitionPlan {
	var p transitionPlan

	activeHasVideo := active.needsVideo()
	desiredHasVideo := desired.needsVideo()

	// 视频路是否需要（重新）建立：desired 要有视频，且其构成相对 active 发生变化
	// （摄像头名变了、源类型变了、传输层变了、音频随视频的状态变了、或随视频的
	// 麦克风设备名变了）。
	videoShapeChanged := active.cam != desired.cam ||
		active.src != desired.src ||
		active.transport != desired.transport ||
		active.audioViaVideo() != desired.audioViaVideo() ||
		(desired.audioViaVideo() && active.mic != desired.mic)

	switch {
	case desiredHasVideo && !activeHasVideo:
		p.startVideo = true
	case desiredHasVideo && activeHasVideo && videoShapeChanged:
		p.restartVideo = true
	case !desiredHasVideo && activeHasVideo:
		p.stopVideo = true
	}

	// audio-only 路：desired 需要音频且没有视频会话承载它时才存在；换麦需重启。
	wantAudioOnly := desired.needsAudio() && !desiredHasVideo
	haveAudioOnly := active.needsAudio() && !activeHasVideo
	switch {
	case wantAudioOnly && !haveAudioOnly:
		p.startAudioOnly = true
	case wantAudioOnly && haveAudioOnly && active.mic != desired.mic:
		p.restartAudioOnly = true
	case haveAudioOnly && !wantAudioOnly:
		p.stopAudioOnly = true
	}
	return p
}

// ─── Start/apply 状态机（平台共享；采集实现经 cp.videoLoop / cp.audioOnlyLoop
//     由平台文件提供：windows=ffmpeg dshow，darwin=camerapush.dylib） ─────────

// Start 幂等地把推流调整到目标组合 (camName, micName, src)，传输层恒为 TLV TCP
// （历史口径，供旧调用方与跨平台实现使用；darwin/linux 桩同样只暴露本签名）。
// 需要选 WHIP 时用 StartT（transport 参数版，windows UI/分发层接侧边栏传输选择）。
func (cp *CameraPusher) Start(camName, micName, src string) error {
	return cp.StartT(camName, micName, src, "")
}

// StartT 同 Start，多一个 transport 传输层选择：""/"tcp"=TLV over TCP（默认，
// 与 Start 完全同口径），"whip"=WHIP 固定端口链路（需启动参数启用，未启用时
// 由 videoLoopEncoder 回退 TLV，回退语义保留）。
func (cp *CameraPusher) StartT(camName, micName, src, transport string) error {
	cp.apply(camTarget{cam: camName, mic: micName, src: src, transport: transport})
	return nil
}

// SetApp 注入宿主 App（伪源 screenDevice 抓帧用；构造后调用一次）。
func (cp *CameraPusher) SetApp(app *App) { cp.app = app }

// Source 当前推流视频源（"cam"/"screenDevice"/"screenDesktop"，未推流为 "cam"）。
func (cp *CameraPusher) Source() string {
	cp.mu.Lock()
	defer cp.mu.Unlock()
	if isPseudoSrc(cp.desired.src) {
		return cp.desired.src
	}
	return camSrcCam
}

// srcLabel 伪源/源类型的可读名（日志与 appState 上报用，跨平台共享）。
func srcLabel(src string) string {
	switch src {
	case camSrcDevice:
		return "screenDevice"
	case camSrcDesktop:
		return "screenDesktop"
	case camSrcWindow:
		return "screenWindow"
	case camSrcWindowRect:
		return "screenWindowRect"
	default:
		return "cam"
	}
}

// transportOrTcp transport 的日志可读名（""/unknown 统一显示 tcp，跨平台共享）。
func transportOrTcp(transport string) string {
	if transport == camTransportWhip {
		return camTransportWhip
	}
	return camTransportTCP
}

// apply 是状态机核心：计算 active→desired 的过渡计划并串行执行。
// 全程持锁做决策与登记 handle，真正的阻塞式启停在锁外进行，避免死锁。
func (cp *CameraPusher) apply(desired camTarget) {
	cp.transitionMu.Lock()
	defer cp.transitionMu.Unlock()

	cp.mu.Lock()
	if desired == cp.desired && cp.running {
		cp.mu.Unlock()
		return
	}
	plan := computeTransitions(cp.active, desired)
	prevSrc := cp.active.src // 锁内快照，避免解锁后与 reapVideo 竞态读 cp.active
	coldStartVideo := (plan.startVideo || plan.restartVideo) && cp.active.empty()
	cp.desired = desired
	cp.running = !desired.empty()

	// 先把要停的旧路的 stop 关闭并从结构里摘除，防止新命令读到半死 handle。
	var oldVideo, oldAudio *runHandle
	if plan.stopVideo || plan.restartVideo {
		oldVideo = cp.video
		cp.video = nil
	}
	if plan.stopAudioOnly || plan.restartAudioOnly {
		oldAudio = cp.audio
		cp.audio = nil
	}

	// 需要起的新路：先建 handle 占位，goroutine 在锁外启动。
	var newVideo, newAudio *runHandle
	if plan.startVideo || plan.restartVideo {
		newVideo = newRunHandle()
		cp.video = newVideo
	}
	if plan.startAudioOnly || plan.restartAudioOnly {
		newAudio = newRunHandle()
		cp.audio = newAudio
	}
	target := desired // 快照，供子循环读取，避免后续 desired 变更竞态
	cp.mu.Unlock()

	// 冷启动视频路：平台钩子清理残留（windows=杀旧推流进程；darwin=无跨进程状态）。
	if coldStartVideo {
		cp.cleanupStaleState()
	}

	// 写共享状态文件（多窗口互斥用；darwin 无跨进程状态，no-op），按最终 desired 反映。
	cp.syncStateFile(target)

	// 等待被停的旧路彻底退出，保证同资源不被两路同时占用；加超时兜底防子进程卡死拖垮状态机。
	if oldVideo != nil {
		oldVideo.requestStop()
		waitDone(oldVideo.done, 3*time.Second)
	}
	if oldAudio != nil {
		oldAudio.requestStop()
		waitDone(oldAudio.done, 3*time.Second)
	}

	// screenWindowRect 与 screenWindow 停止/切源时均收掉 WGC 会话（winRectStop 幂等：
	// 若有 WDA 则恢复并关闭 WGC；若仅 screenWindow 则释放 WGC session 与复用缓冲）。
	// 须在起新视频路之前执行，避免误杀新会话刚建好的 WGC。
	if (plan.stopVideo || plan.restartVideo) && (prevSrc == camSrcWindowRect || prevSrc == camSrcWindow) {
		winRectStop()
	}

	if newVideo != nil {
		go cp.videoLoop(newVideo, target)
	}
	if newAudio != nil {
		go cp.audioOnlyLoop(newAudio, target.mic)
	}

	// 过渡登记完成：active 收敛到 desired，供下次 apply 做 diff。
	cp.mu.Lock()
	cp.active = desired
	cp.mu.Unlock()
}

// reapVideo 在视频路结束后清理登记；若非主动停止且期望态仍要求音频、当前又无活着的
// audio-only 路（视频崩溃但用户还想听声音），自动降级起 audio-only。
func (cp *CameraPusher) reapVideo(h *runHandle, intentional bool) {
	cp.mu.Lock()
	if cp.video == h {
		cp.video = nil
	}
	needFallback := !intentional && cp.desired.needsAudio() && cp.audio == nil
	var nh *runHandle
	if needFallback {
		nh = newRunHandle()
		cp.audio = nh
		// 实际生效组合已降级为「无视频 + 音频」，同步 active 使后续 apply diff 正确。
		cp.active = camTarget{mic: cp.desired.mic}
	}
	mic := cp.desired.mic
	cp.mu.Unlock()
	if nh != nil {
		logf("[cam] falling back to audio-only (mic=%s)", mic)
		go cp.audioOnlyLoop(nh, mic)
	}
}

// reapAudio 在 audio-only 路结束后清理自己的 handle 登记（若仍是当前那一路）。
func (cp *CameraPusher) reapAudio(h *runHandle) {
	cp.mu.Lock()
	if cp.audio == h {
		cp.audio = nil
	}
	cp.mu.Unlock()
}

// CameraPusher 管理摄像头+麦克风推流。
// Start(cam,mic) 为幂等目标态调整：把运行中的各路子循环收敛到 desired，
// 支持运行中增删视频/音频，而非一次性开关。视频路与 audio-only 路各持独立
// runHandle，可单独启停互不牵连。结构体平台共享；ffmpegPath/statePath 仅
// windows 有意义（darwin 忽略）。
type CameraPusher struct {
	mu           sync.Mutex
	transitionMu sync.Mutex // 串行化 apply 全过程，避免快速连点时新旧两路并存争抢采集设备
	ffmpegPath   string     // ffmpeg.exe 路径（视频采集编码 + 音频采集，windows）
	deviceIP     string
	tcpPort      int
	vport        int
	statePath    string // 跨窗口共享状态文件（windows；darwin 为空）
	app          *App   // 伪源 screenDevice 抓帧用（captureRendererFrame）
	whipPort     int    // fkcam WHIP ingest 端口（旧口径：容器可达端口；0=不启用）。
	// 保留兼容：whipPort>0 且未传 -cam-whip-signal 时换算为信令地址 deviceIP:whipPort、
	// 媒体不 munge（macvlan 直连口径），见 whipAddrs。
	whipSignalAddr string // WHIP 信令目标 host:port（-cam-whip-signal，fkcam 9086 HTTP 控制口的可达地址；空=未显式配置）
	whipMediaAddr  string // WHIP 媒体目标 host:port（-cam-whip-media，容器 10007 的宿主映射口；空=不 munge，macvlan 直连口径）

	desired camTarget  // 期望组合（唯一事实源）
	active  camTarget  // 已生效组合（用于 diff）
	video   *runHandle // 视频会话，nil=未跑
	audio   *runHandle // audio-only 会话（独立 TCP + injectAudio），nil=未跑
	running bool       // desired 非空即 true，供 IsRunning()

	// 设备列表短时缓存（合并 ListCameras/ListMics 的单次 ffmpeg -list_devices 枚举）
	devCacheMu sync.Mutex
	devCacheAt time.Time
	cachedCams []string
	cachedMics []string
}

// whipAddrs 返回 WHIP 传输的信令/媒体目标（host:port 拆分后）；未启用返回 ok=false。
// 优先级：显式 whipSignalAddr（-cam-whip-signal）> 旧 whipPort（-cam-whip-port，
// 换算为信令 deviceIP:whipPort、媒体不 munge=macvlan 直连口径）。媒体地址仅在
// 显式配置（-cam-whip-media）时生效——bridge 容器场景把 ICE 候选 munge 成宿主
// 映射口；解析失败（格式非法）按未配置该项处理。
func (cp *CameraPusher) whipAddrs() (sigHost string, sigPort int, mediaHost string, mediaPort int, ok bool) {
	sig := cp.whipSignalAddr
	if sig == "" && cp.whipPort > 0 {
		sig = net.JoinHostPort(cp.deviceIP, strconv.Itoa(cp.whipPort)) // 旧 flag 兼容换算
	}
	if sig == "" {
		return "", 0, "", 0, false
	}
	h, p, err := net.SplitHostPort(sig)
	if err != nil {
		return "", 0, "", 0, false
	}
	port, err := strconv.Atoi(p)
	if err != nil || port <= 0 {
		return "", 0, "", 0, false
	}
	if cp.whipMediaAddr != "" {
		if mh, mp, merr := net.SplitHostPort(cp.whipMediaAddr); merr == nil {
			if mport, aerr := strconv.Atoi(mp); aerr == nil && mport > 0 {
				mediaHost, mediaPort = mh, mport
			}
		}
	}
	return h, port, mediaHost, mediaPort, true
}

// WhipAvailable 侧边栏 WHIP 选项可用性口径：当前平台支持 WHIP（Windows 默认内置）
// 且配置了信令/媒体地址（-cam-whip-signal/-cam-whip-media 或旧 -cam-whip-port）。
// 未满足时返回 false，侧边栏据此置灰 WHIP 选项。
func (cp *CameraPusher) WhipAvailable() bool {
	if !whipEnabled() {
		return false
	}
	_, _, _, _, ok := cp.whipAddrs()
	return ok
}
