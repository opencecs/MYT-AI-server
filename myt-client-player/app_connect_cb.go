package main

import (
	"sync/atomic"
	"time"
)

// h264IsKeyFrame 判断一帧 NALU 是否含 IDR（关键帧）。
// H264 nal_unit_type 在低 5 位：5=IDR，7=SPS，8=PPS。一帧可含多个 NALU（SPS+PPS+IDR）。
func h264IsKeyFrame(nalus [][]byte) bool {
	for _, n := range nalus {
		if len(n) == 0 {
			continue
		}
		t := n[0] & 0x1F
		if t == 5 { // IDR
			return true
		}
	}
	return false
}

// connectStart is captured by RTSP callbacks to measure first-frame latency.
type connectStartTime struct{ val time.Time }

// naluJob holds pooled Annex-B bytes and PTS for async decoding.
type naluJob struct {
	annexB []byte // 来自 annexBPool，消费或丢弃后必须归还 putAnnexB
	pts    time.Duration
	isKey  bool // 是否关键帧（IDR），用于智能丢帧（满时优先丢 P/B 保留 IDR）
}

// drainNonKey 从 channel 清空所有非关键帧（P/B），保序保留 IDR。返回清出的帧数。
// 用于 IDR 到来时清理过时的 P/B（IDR 重新开始解码序列，旧 P/B 无用）。
func drainNonKey(ch chan naluJob) int {
	if ch == nil {
		return 0
	}
	cleared := 0
	keep := make([]naluJob, 0, cap(ch))
	for {
		select {
		case job, ok := <-ch:
			if !ok {
				goto putBack
			}
			if job.isKey {
				keep = append(keep, job)
			} else {
				putAnnexB(job.annexB)
				cleared++
			}
		default:
			goto putBack
		}
	}
putBack:
	for _, job := range keep {
		select {
		case ch <- job:
		default:
			putAnnexB(job.annexB)
		}
	}
	return cleared
}

// drainAllNalu 清空 channel 中所有待解码帧（含旧流 IDR）并归还 Annex-B 缓冲。
// 用于清晰度切换/断线重连清旧流残留，防止新旧流帧混入同一解码器。
func drainAllNalu(ch chan naluJob) int {
	if ch == nil {
		return 0
	}
	cleared := 0
	for {
		select {
		case job, ok := <-ch:
			if !ok {
				return cleared
			}
			putAnnexB(job.annexB)
			cleared++
		default:
			return cleared
		}
	}
}

// setupRTSPCallbacks registers H264/AAC/Close/Kicked callbacks on the RTSP client.
func (a *App) setupRTSPCallbacks(start time.Time) {
	// H264 帧管线（NALU 智能丢帧 → 异步解码）为 RTSP/tebox 共用，见 startDecodePipeline。
	a.RTSP.OnH264Frame = a.startDecodePipeline(start)

	// 音频异步解码管线：将 FF_DecodeAAC / a.mu 从 gortsplib TCP 读循环移出，
	// 避免音频解码抖动拖慢同连接上的 H.264 读取、诱发服务端 TCP 发送拥塞。
	if !a.NoAudio {
		audioCh := make(chan []byte, 32)
		audioDone := make(chan struct{})
		a.pipeMu.Lock()
		if a.audioDone != nil {
			close(a.audioDone)
		}
		a.audioCh = audioCh
		a.audioDone = audioDone
		a.pipeMu.Unlock()
		go a.audioLoop(audioCh, audioDone)

		a.RTSP.OnAACFrame = func(data []byte) {
			if a.NoAudio || a.SpeakerOff.Load() || len(data) == 0 {
				return
			}
			// 拷贝一份独立切片（gortsplib 后续会复用 RTP 缓冲），再非阻塞投递。
			cp := make([]byte, len(data))
			copy(cp, data)
			select {
			case audioCh <- cp:
			default:
				// 队列满时丢弃最老 1 帧再投新帧，永不阻塞 RTSP 读循环
				select {
				case <-audioCh:
				default:
				}
				select {
				case audioCh <- cp:
				default:
				}
			}
		}
	} else {
		a.RTSP.OnAACFrame = nil
	}
	a.RTSP.SkipAudio = a.NoAudio

	a.RTSP.OnClose = func() {
		a.setConnState(ConnDisconnected, 0)
	}

	// DESCRIBE 完成（SDP 解析出 H264 参数集、SETUP/PLAY 之前）：与上次会话的
	// SPS/PPS 一致时预灌解码器，首个 IDR 无需先等参数集即可立即解码（缩短
	// 重连后首帧延迟）；不一致（切分辨率/换流）则等码流自带参数集自然重建。
	a.RTSP.OnDescribeH264 = a.onDescribeSPSPPS

	a.RTSP.OnLgcmdData = func(data []byte) {
		if len(data) > 4 && data[0] == 'C' && data[1] == 'M' && data[2] == 'D' {
			cmdType := data[3]
			val := data[4]
			switch cmdType {
			case lgcmdRotateEvent:
				a.handleLgcmdRotate(val)
			default:
				logf("[lgcmd] device command: type=%d val=%d\n", cmdType, val)
			}
		}
	}

	a.RTSP.OnKicked = func() {
		if a.kicked.CompareAndSwap(false, true) {
			logf("[conn] session kicked by another client (454 in heartbeat)\n")
			a.setConnState(ConnKicked, 0)
		}
	}
	a.RTSP.Playarg = a.Playarg
}

const (
	lgcmdRotateEvent = 1 // 采集端 tx.h CMD_ROTATE_EVENT
	lgcmdIMEEvent    = 2 // 采集端 tx.h CMD_IME_EVENT
)

// rtspWantRotated 根据采集端上报的 Android Surface.ROTATION_*(0/1/2/3)
// 与当前视频源尺寸计算渲染器 Rotated 开关：
//   - 标准 hwcodec 横帧流（srcW >= srcH，如 1280x720，或首帧未到 srcW==0）：
//     竖屏(rot=0/2) 需要旋转 90° 显示(Rotated=true)，横屏(rot=1/3) 直通(Rotated=false)。
//   - 竖帧直通流（srcW > 0 && srcW < srcH，如 720x1280）：
//     竖屏(rot=0/2) 直通(Rotated=false)，横屏(rot=1/3) 旋转(Rotated=true)。
func rtspWantRotated(rot byte, srcW, srcH int32) bool {
	isLandscape := rot == 1 || rot == 3
	if srcW > 0 && srcH > 0 && srcW < srcH {
		return isLandscape
	}
	return !isLandscape
}

// handleLgcmdRotate 处理采集端推送的屏幕旋转事件（CMD_ROTATE_EVENT）：
//   - 采集端在每次 PLAY 和手机横竖屏切换时均会推送（多客户端时会重复发当前角度）。
//   - 若用户手动点过侧边栏旋转覆盖，且设备方向未再变化，则尊重用户手动覆盖；
//   - 一旦设备自身发生新的方向变化（rot != lastDeviceRot），自动解除覆盖并跟随设备。
func (a *App) handleLgcmdRotate(rot byte) {
	if rot > 3 {
		return
	}
	prev := a.rtspLastDeviceRot.Swap(int32(rot))
	if prev == int32(rot) && a.rtspUserRotOverride.Load() {
		return
	}
	if prev >= 0 && prev != int32(rot) {
		a.rtspUserRotOverride.Store(false)
	}
	var srcW, srcH int32
	if s := a.activeScaler(); s != nil {
		srcW, srcH = s.SourceSize()
	}
	wantRot := rtspWantRotated(rot, srcW, srcH)
	if a.Rotated.Swap(wantRot) == wantRot {
		return
	}
	a.setRendererRotation(wantRot)
	logf("[lgcmd] auto rotate: device rot=%d src=%dx%d -> rotated=%v\n", rot, srcW, srcH, wantRot)
	if a.OnAutoRotate != nil {
		a.OnAutoRotate()
	}
}

// audioLoop 在独立 goroutine 中懒初始化 AudioDecoder 并串行解码 AAC 帧，
// 与 gortsplib TCP 读循环彻底解耦。
func (a *App) audioLoop(ch <-chan []byte, done <-chan struct{}) {
	for {
		select {
		case <-done:
			return
		case data := <-ch:
			if a.NoAudio || a.SpeakerOff.Load() || len(data) == 0 {
				continue
			}
			aud := a.Audio.Load()
			if aud == nil {
				if a.audioInitFailed.Load() {
					continue
				}
				sr := a.RTSP.aacSampleRate
				chCnt := a.RTSP.aacChannels
				if sr == 0 {
					sr = 44100
				}
				if chCnt == 0 {
					chCnt = 2
				}
				newAud := NewAudioDecoder()
				if err := newAud.Initialize(sr, chCnt); err != nil {
					logf("[app] audio init failed: %v (no audio)\n", err)
					a.audioInitFailed.Store(true)
					continue
				}
				select {
				case <-done:
					newAud.Close()
					return
				default:
				}
				if atomic.LoadInt32(&a.disconnected) != 0 {
					newAud.Close()
					return
				}
				a.Audio.Store(newAud)
				aud = newAud
			}
			aud.DecodeAndPlay(data)
		}
	}
}

// stopPipelines 线程安全地停止音频与视频解码管线，并归还队列中残留的 Annex-B 缓冲。
// 不关闭 naluCh/audioCh，改为关闭 done 信号通道，避免与视频源回调并发写入产生 panic。
func (a *App) stopPipelines() {
	a.pipeMu.Lock()
	audioDone := a.audioDone
	a.audioDone = nil
	a.audioCh = nil
	naluDone := a.naluDone
	naluCh := a.naluCh
	a.naluDone = nil
	a.naluCh = nil
	a.pipeMu.Unlock()

	if audioDone != nil {
		close(audioDone)
	}
	if naluDone != nil {
		close(naluDone)
	}
	if naluCh != nil {
		drainAllNalu(naluCh)
	}
}

// drainAudioQueue 线程安全地排空当前音频队列（听筒静音切换时调用）。
func (a *App) drainAudioQueue() {
	a.pipeMu.Lock()
	ch := a.audioCh
	a.pipeMu.Unlock()
	if ch == nil {
		return
	}
	for {
		select {
		case <-ch:
		default:
			return
		}
	}
}

// decodeLoop runs in a dedicated goroutine, consuming NALU jobs from the channel
// and decoding + rendering them. This decouples the RTSP read loop from decoding.
func (a *App) decodeLoop(naluCh chan naluJob, done <-chan struct{}, start time.Time) {
	defer drainAllNalu(naluCh)
	for {
		select {
		case <-done:
			return
		default:
		}
		var job naluJob
		select {
		case <-done:
			return
		case job = <-naluCh:
		}
		dec := a.Decoder.Load()
		if dec == nil {
			putAnnexB(job.annexB)
			continue
		}
		// DecodeAnnexB 接管 job.annexB 的池化内存所有权并负责归还（避免超时后 Use-After-Put）
		res, ok := dec.DecodeAnnexB(job.annexB)
		if !ok {
			continue
		}
		// 空帧过滤：无参考帧的 P 帧在 FFmpeg 层被拒（receive_frame 报错返回 0）→
		// 空帧（w=0 h=0 BGRA=0）。渲染空帧会上传空纹理/空 DIB，瞬间绿屏。
		// 直接丢弃，窗口保持 D3D11/GDI 初始化黑色，直到首个有效帧（IDR）到达。
		if res.Width <= 0 || res.Height <= 0 || res.BGRA == 0 {
			continue
		}
		videoStats.FramesDecoded.Add(1)
		videoStats.SrcW.Store(res.Width)
		videoStats.SrcH.Store(res.Height)
		videoStats.IsTexture.Store(res.IsTexture)
		// 损坏帧丢弃（硬解 UV=0 半帧）：FF_DecodeTexture 返回 3，不渲染保留最后一帧。
		// 跟软解一致——软解遇损坏帧内部丢弃停上一帧。硬解吐半帧不报错，C 侧检测后丢弃。
		if res.Width > 0 && res.Height > 0 {
			if c := a.gpuFrameLogCount.Add(1); c <= 5 {
				logf("[app] frame: w=%d h=%d gpu=%v\n", res.Width, res.Height, res.IsTexture)
			}
		}
		frame := &VideoFrame{
			Width:  res.Width,
			Height: res.Height,
			Format: PixelFormatBGRA,
			BGRA:   res,
			PTS:    job.pts,
		}
		if r := a.activeRenderer(); r != nil {
			// 纹理帧释放：槽位路径在 SendFrame 内 CopyTexture 提交后延迟到 Present 后 unref（mpv 时序）
			if d3d, ok := r.(*D3D11Renderer); ok && res.IsTexture && res.BGRA != 0 {
				// 按解码帧 VUI 色彩空间同步 NV12 Shader（1=AVCOL_SPC_BT709，其余按 BT.601）
				d3d.SetColorMatrix(res.Colorspace == 1)
				frame.releaseRef = func() { dec.UnrefFrame(res.FrameHandle) }
			}

			// 纹理拷贝管线损坏（设备不一致/SRV 创建失败）：降级 BGRA 输出（只执行一次）
			if d3d, ok := r.(*D3D11Renderer); ok && d3d.TexBroken() && a.texFallbackDone.CompareAndSwap(false, true) {
				dec.SetTextureOutput(false)
			}

			// tebox 方向自适应：按解码分辨率更新 Rotated（必须先于 SendFrame，
			// 帧渲染/lbGeo/鼠标映射三者一致，无过渡帧）。2026-11 起方向切换不再
			// 触发窗口 refit（用户要求窗口不自动变尺寸），画面在现有窗口内
			// letterbox 自适应（tebox_orientation.go）。
			a.ApplyTeboxOrientation(res.Width, res.Height)

			// 首帧已解码标记（含过渡期被丢弃的首帧）：触发 OnFirstFrame → fitWindowToVideo + UI。
			// 放在过渡期丢弃之前，确保过渡期首帧也触发 fit（Bug1 修复依赖此）。
			if !a.firstFrameSent.Load() && res.BGRA != 0 && res.Width > 0 && res.Height > 0 {
				a.firstFrameSent.Store(true)
				logf("[perf] first frame decoded: %dms (%dx%d, gpu=%v)\n", time.Since(start).Milliseconds(), res.Width, res.Height, res.IsTexture)
				a.notifyReady() // 通知父进程首帧就绪（错开批量启动 GPU 峰值）
				if a.OnFirstFrame != nil {
					a.OnFirstFrame()
				}
			}

			// 有帧就渲染（业界做法：GPU 硬解零拷贝直渲染，绿帧由 shader 逐像素
			// UV<0.01→中性128 灰度修复，零 CPU Map 回读）。

			r.SendFrame(frame)
		}
		videoStats.MaybeLogSummary()
		// For BGRA CPU path (non-texture), release immediately
		if res.BGRA != 0 && !res.IsTexture {
			// BGRA data is owned by the decoder's buffer; no explicit release needed
		}
	}
}

// startDecodePipeline 创建异步解码管线（缓冲 channel + decodeLoop），返回 H264 帧入口回调。
// RTSP 与 tebox 两种视频源共用，解码渲染管线零改动。
func (a *App) startDecodePipeline(start time.Time) func(nalus [][]byte, pts time.Duration) {
	// Create a buffered channel for async NALU decoding.
	// Buffer size 8: allows RTSP reader to stay ahead of the decoder
	// without blocking (at 30fps, ~260ms of buffered frames).
	naluCh := make(chan naluJob, 8)
	naluDone := make(chan struct{})
	a.pipeMu.Lock()
	prevDone := a.naluDone
	prevCh := a.naluCh
	a.naluCh = naluCh
	a.naluDone = naluDone
	a.pipeMu.Unlock()
	if prevDone != nil {
		close(prevDone)
	}
	if prevCh != nil {
		drainAllNalu(prevCh)
	}

	// Start the async decode goroutine.
	go a.decodeLoop(naluCh, naluDone, start)

	return func(nalus [][]byte, pts time.Duration) {
		select {
		case <-naluDone:
			return
		default:
		}
		if a.StallTimeout > 0 {
			a.lastFrame.Store(time.Now().UnixNano())
		}
		videoStats.FramesReceived.Add(1)
		a.captureSpsPps(nalus)

		// 丢包感知帧门控：仅真正 IDR（isKey==true）才可清污染/停看门狗/排空旧 P/B；
		// 参考链污染期间的 P/B 帧在拷贝前直接拦截丢弃——省掉整帧拷贝且画面保留最后一帧，
		// 等 IDR 重同步，消除「解码成功但内容损坏」花屏帧上屏（见 frame_gate.go）。
		isKey := h264IsKeyFrame(nalus)
		if isKey {
			if gateOnIDR() {
				drainNonKey(naluCh) // 清空污染期间可能积压的旧 P/B（IDR 重同步）
				a.resetRendererProbeWindow()
			}
		}
		if gatePoll(isKey) {
			videoStats.GateDropped.Add(1)
			n := gate.droppedCount.Add(1)
			if n <= 3 || n%50 == 0 {
				logf("[gate] 冻结中，丢弃 P/B 帧 #%d\n", n)
			}
			return
		}

		// 一次性从 annexBPool 拼装连续 Annex-B 块：替代原先每帧 2~3 次整帧 make+copy，
		// 解码线程消费（或满队列/drain 丢弃）后立即归还池中。
		annexB := packAnnexB(nalus)
		if annexB == nil {
			return
		}

		// Submit Annex-B frame for async decoding.
		// 智能丢帧策略：解码跟不上（channel 满）时，
		// - P/B 帧：丢弃新帧并触发参考链污染门控（等下个 IDR 重同步，防止后续 P 帧无参考花屏）
		// - IDR 关键帧：不能丢，清空 channel 中过时的 P/B 帧后投 IDR。
		job := naluJob{annexB: annexB, pts: pts, isKey: isKey}
		for {
			select {
			case <-naluDone:
				putAnnexB(annexB)
				return
			case naluCh <- job:
				videoStats.ObserveQueueDepth(int32(len(naluCh)))
				return
			default:
			}
			// channel 满
			if !isKey {
				putAnnexB(annexB)
				videoStats.NaluDropped.Add(1)
				// 丢掉 P/B 帧后参考链已断，必须联动门控等 IDR，避免后续 P 帧持续花屏
				gateOnNaluDrop()
				n := a.droppedFrames.Add(1)
				if n <= 5 || n%100 == 0 {
					logf("[rtsp] 解码跟不上，丢弃 P/B 帧 #%d（channel 满，已冻结等 IDR）\n", n)
				}
				return
			}
			// IDR：清空 channel 中过时的 P/B 帧（IDR 重新开始解码序列，旧帧无用）
			cleared := drainNonKey(naluCh)
			if cleared == 0 {
				// 极端情况队列里全是 IDR：弹出最老 1 帧 IDR 给新 IDR 让位，
				// 绝不阻塞 gortsplib 读循环（防 TCP 反压引发采集端流错位断连）。
				select {
				case old, ok := <-naluCh:
					if ok {
						putAnnexB(old.annexB)
						a.droppedKeys.Add(1)
					}
				default:
				}
				select {
				case <-naluDone:
					putAnnexB(annexB)
				case naluCh <- job:
					videoStats.ObserveQueueDepth(int32(len(naluCh)))
				default:
					putAnnexB(annexB)
				}
				return
			}
			a.droppedKeys.Add(int32(cleared)) // 记账：为 IDR 让位清理了 P/B
			logf("[rtsp] IDR 到来 channel 满，清理 %d 个过时 P/B 帧后投递\n", cleared)
		}
	}
}

// h264NaluType 取 NALU 类型（低 5 位）。
func h264NaluType(nalu []byte) int {
	if len(nalu) == 0 {
		return 0
	}
	return int(nalu[0] & 0x1F)
}

// onDescribeSPSPPS RTSP DESCRIBE 回调：SDP 带参数集且与上次会话一致 → 预灌
// 解码器（解码器已建好 codec 上下文，首个 IDR 立即可解）。SDP 不带参数集
// （sps/pps 为 nil）或参数集变化时不动作——码流里的 SPS/PPS 会正常触发建上下文。
func (a *App) onDescribeSPSPPS(sps, pps []byte) {
	if len(sps) == 0 || len(pps) == 0 {
		return
	}
	a.spsMu.Lock()
	lastSPS, lastPPS := a.lastSPS, a.lastPPS
	a.spsMu.Unlock()
	if len(lastSPS) == 0 || len(lastPPS) == 0 {
		logf("[rtsp] SDP sprop-parameter-sets present, no cached params (first session)\n")
		return
	}
	if string(sps) != string(lastSPS) || string(pps) != string(lastPPS) {
		logf("[rtsp] SDP SPS/PPS differ from last session, skip prefill (stream params will rebuild)\n")
		return
	}
	a.prefillDecoder()
}

// captureSpsPps 从码流里捕获最近的 SPS/PPS（重连预灌用，见 prefillDecoder）。
func (a *App) captureSpsPps(nalus [][]byte) {
	for _, n := range nalus {
		switch h264NaluType(n) {
		case 7: // SPS
			cp := make([]byte, len(n))
			copy(cp, n)
			a.spsMu.Lock()
			a.lastSPS = cp
			a.spsMu.Unlock()
		case 8: // PPS
			cp := make([]byte, len(n))
			copy(cp, n)
			a.spsMu.Lock()
			a.lastPPS = cp
			a.spsMu.Unlock()
		}
	}
}

// prefillDecoder 若缓存了上次的 SPS/PPS 且解码器已就绪，灌一遍参数集让解码器
// 提前建好 codec 上下文：正常链路首个 IDR 前必带 SPS/PPS（N=1 无预灌收益），
// 但 SDP/码流不带参数集的链路上，这一步让首个 IDR 无需先等参数集即可立即解码，
// 缩短首帧延迟。Decode 非阻塞（内部 2s 超时兜底），失败无副作用——首个 IDR 自带
// 参数集时会正常重建上下文。
func (a *App) prefillDecoder() {
	a.spsMu.Lock()
	sps, pps := a.lastSPS, a.lastPPS
	a.spsMu.Unlock()
	if len(sps) == 0 || len(pps) == 0 {
		return
	}
	dec := a.Decoder.Load()
	if dec == nil {
		return
	}
	if res, ok := dec.Decode([][]byte{sps, pps}); ok {
		// 预灌无 IDR 不会产出可渲染帧，正常返回空结果；只记日志便于诊断
		logf("[app] decoder prefilled with cached SPS/PPS (w=%d h=%d)\n", res.Width, res.Height)
	} else {
		logf("[app] decoder prefill skipped (decoder busy/empty result)\n")
	}
}
