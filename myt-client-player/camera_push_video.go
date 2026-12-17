//go:build windows

package main

import (
	"os"
	"time"
)

// 视频路（windows）：Start/apply/reapVideo 状态机在 camera_push_state.go（平台共享），
// 此文件仅提供 windows 采集实现的平台钩子。

// cleanupStaleState 冷启动视频路时清理残留：杀掉上次异常退出可能遗留的旧推流进程（按状态文件 PID）。
func (cp *CameraPusher) cleanupStaleState() {
	if st := cp.readState(); st != nil && st.PID > 0 && st.VPort != cp.vport {
		_ = killByPID(st.PID)
		time.Sleep(300 * time.Millisecond)
	}
}

// syncStateFile 依据 desired 更新跨窗口共享状态文件（保持原语义：非空写、空清）。
func (cp *CameraPusher) syncStateFile(t camTarget) {
	if t.empty() {
		if st := cp.readState(); st != nil && st.VPort == cp.vport {
			cp.clearState()
		}
		return
	}
	cp.writeState(&camPushState{
		DeviceIP: cp.deviceIP, TCPPort: cp.tcpPort,
		CamName: t.cam, MicName: t.mic, VPort: cp.vport,
		PID: os.Getpid(), StartedAt: time.Now().Unix(),
	})
}

// videoLoop 视频路子循环：自研 ffmpeg 推流（唯一路径）。
// 结束时清理自己的 handle，并在「非主动停止 + desired 仍需音频」时降级起 audio-only。
func (cp *CameraPusher) videoLoop(h *runHandle, target camTarget) {
	intentional := false
	defer func() {
		h.requestStop()
		h.cmd = nil
		close(h.done)
		cp.reapVideo(h, intentional)
	}()
	cp.videoLoopEncoder(h, target, &intentional)
}
