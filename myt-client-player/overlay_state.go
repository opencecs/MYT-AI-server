package main

import "sync"

const overlayWaitingFrameText = "▶ 已连接，等待画面..."

type overlayHideAction int

const (
	overlayHideNone overlayHideAction = iota
	overlayHideImmediate
	overlayHideDelayed
)

// overlayState 统一维护投屏状态浮窗（连接中/已连接等待画面/重连/被踢）的并发安全状态机：
//  1. 解决 tebox 瞬断重连不走 Disconnect() 时 firstFramePresented 仍为 true 导致浮窗永不消失的问题；
//  2. 解决 RTSP/重连首帧与 ConnConnected 事件乱序到达时，滞后 ConnConnected 重新弹出等待提示的问题；
//  3. 为 500ms 延迟隐藏加代际校验，防止闪断后旧定时器误隐"重连中"提示。
type overlayState struct {
	mu                 sync.Mutex
	gen                uint64
	connState          int
	waitingFrame       bool
	waitBaseline       uint64
	presentedSeq       uint64
	coldFirstFrameDone bool
	pendingHideGen     uint64
	text               string
	clickable          bool
}

// OnConnState 在连接状态变更时同步更新浮窗状态。
func (s *overlayState) OnConnState(state int, retry int, quiet bool) (text string, clickable bool) {
	s.mu.Lock()
	defer s.mu.Unlock()

	s.gen++
	s.connState = state
	s.pendingHideGen = 0
	s.clickable = state == ConnKicked

	if state == ConnConnected {
		if !quiet && s.presentedSeq <= s.waitBaseline {
			s.waitingFrame = true
			s.text = overlayWaitingFrameText
		} else {
			s.waitingFrame = false
			s.text = ""
		}
	} else {
		s.waitingFrame = false
		s.waitBaseline = s.presentedSeq
		if t := connStateText(state, retry); t != "" {
			s.text = t
		}
	}
	return s.text, s.clickable
}

// MarkWaitingNewStream 在不断开全量连接的内部流重连前调用，记录新流基线。
func (s *overlayState) MarkWaitingNewStream() {
	s.mu.Lock()
	defer s.mu.Unlock()

	s.waitBaseline = s.presentedSeq
	s.pendingHideGen = 0
}

// OnDisconnect 在全量断连清理时重置冷启动与等待基线。
func (s *overlayState) OnDisconnect() {
	s.mu.Lock()
	defer s.mu.Unlock()

	s.waitBaseline = s.presentedSeq
	s.coldFirstFrameDone = false
	s.waitingFrame = false
	s.pendingHideGen = 0
}

// OnPipelineRebuild 在 D3D11 设备丢失重建解码渲染管线时重置冷启动标志（不主动弹浮窗）。
func (s *overlayState) OnPipelineRebuild() {
	s.mu.Lock()
	defer s.mu.Unlock()

	s.waitBaseline = s.presentedSeq
	s.coldFirstFrameDone = false
	s.pendingHideGen = 0
}

// OnFramePresented 在 UI 线程真实渲染上屏一帧新画面时调用。
// 返回是否需要立即隐藏或带代际延迟隐藏等待浮窗（非连接/连接中态的错误提示不被旧帧误清）。
func (s *overlayState) OnFramePresented(allowDelay bool) (overlayHideAction, uint64) {
	s.mu.Lock()
	defer s.mu.Unlock()

	s.presentedSeq++
	wasCold := !s.coldFirstFrameDone
	s.coldFirstFrameDone = true

	switch s.connState {
	case ConnConnected, ConnConnecting, 0:
	default:
		return overlayHideNone, 0
	}

	if s.pendingHideGen != 0 && s.pendingHideGen == s.gen {
		return overlayHideNone, 0
	}

	if s.waitingFrame || s.text != "" {
		s.waitingFrame = false
		if allowDelay && wasCold {
			s.pendingHideGen = s.gen
			return overlayHideDelayed, s.gen
		}
		s.text = ""
		s.pendingHideGen = 0
		return overlayHideImmediate, s.gen
	}
	return overlayHideNone, 0
}

// CommitDelayedHide 在冷启动首帧 500ms 延迟到期后提交隐藏：仅当代际未变且未进入断连/错误态时生效。
func (s *overlayState) CommitDelayedHide(gen uint64) bool {
	s.mu.Lock()
	defer s.mu.Unlock()

	if gen == 0 || s.gen != gen || s.pendingHideGen != gen {
		return false
	}
	switch s.connState {
	case ConnConnected, ConnConnecting, 0:
		s.text = ""
		s.waitingFrame = false
		s.pendingHideGen = 0
		return true
	default:
		return false
	}
}

// CurrentText 返回当前最新应展示的浮窗文案（空串表示应隐藏）。
func (s *overlayState) CurrentText() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.text
}

// CurrentSnapshot 返回当前最新浮窗文案及是否可点击重连。
func (s *overlayState) CurrentSnapshot() (string, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.text, s.clickable
}
