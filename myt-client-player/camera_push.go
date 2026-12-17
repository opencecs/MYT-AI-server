//go:build windows

package main

import (
	"bytes"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"time"

	"golang.org/x/sys/windows"
)

// camPushState 共享状态文件结构
type camPushState struct {
	DeviceIP  string `json:"deviceIP"`
	TCPPort   int    `json:"tcpPort"`
	CamName   string `json:"camName"`
	MicName   string `json:"micName"`
	VPort     int    `json:"vport"`
	PID       int    `json:"pid"`
	StartedAt int64  `json:"startedAt"`
}

// NewCameraPusher 创建推流管理器（camFFmpeg = 摄像头推流用 ffmpeg.exe 路径）。
// whipSignalAddr/whipMediaAddr 为 WHIP 信令/媒体目标（-cam-whip-signal/-cam-whip-media，
// host:port，空=未配置；与旧 whipPort 的兼容换算见 camera_push_state.go whipAddrs）。
func NewCameraPusher(camFFmpeg, deviceIP string, tcpPort, vport, whipPort int, whipSignalAddr, whipMediaAddr string) *CameraPusher {
	return &CameraPusher{
		ffmpegPath:     camFFmpeg,
		deviceIP:       deviceIP,
		tcpPort:        tcpPort,
		vport:          vport,
		whipPort:       whipPort,
		whipSignalAddr: whipSignalAddr,
		whipMediaAddr:  whipMediaAddr,
		statePath:      filepath.Join(os.TempDir(), "myt-cam-push-state.json"),
	}
}

// SetApp / Source → 平台共享（camera_push_state.go；darwin 也用）。

// Available 检查推流功能是否可用（ffmpeg 就绪 + 至少一条推流通道有效）
func (cp *CameraPusher) Available() bool {
	if cp == nil || (cp.tcpPort <= 0 && !cp.WhipAvailable()) {
		return false
	}
	ff := cp.ffmpegExe()
	if ff == "" {
		return false
	}
	_, err := os.Stat(ff)
	return err == nil
}

// ListCameras 列出可用摄像头（与 ListMics 共用单次 dshow 枚举 + 2s 短缓存）
func (cp *CameraPusher) ListCameras() ([]string, error) {
	if !cp.Available() {
		return nil, nil
	}
	cams, _ := cp.listDshowDevices()
	return cams, nil
}

// ListMics 列出可用麦克风（与 ListCameras 共用单次 dshow 枚举 + 2s 短缓存，统一走 ffmpegExe）
func (cp *CameraPusher) ListMics() ([]string, error) {
	if !cp.Available() {
		return nil, nil
	}
	_, mics := cp.listDshowDevices()
	return mics, nil
}

// listDshowDevices 单次拉起 ffmpeg -list_devices 同时解析视频与音频设备（2s 短缓存）。
func (cp *CameraPusher) listDshowDevices() (cams, mics []string) {
	cp.devCacheMu.Lock()
	defer cp.devCacheMu.Unlock()
	if !cp.devCacheAt.IsZero() && time.Since(cp.devCacheAt) < 2*time.Second {
		return append([]string(nil), cp.cachedCams...), append([]string(nil), cp.cachedMics...)
	}
	ff := cp.ffmpegExe()
	cmd := exec.Command(ff, "-list_devices", "true", "-f", "dshow", "-i", "dummy")
	cmd.Dir = filepath.Dir(ff)
	cmd.SysProcAttr = &syscall.SysProcAttr{HideWindow: true}
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	_ = cmd.Run()
	for _, line := range strings.Split(stderr.String(), "\n") {
		idx := strings.Index(line, "\"")
		if idx < 0 {
			continue
		}
		rest := line[idx+1:]
		end := strings.Index(rest, "\"")
		if end < 0 {
			continue
		}
		name := rest[:end]
		if name == "" {
			continue
		}
		if strings.Contains(line, "(video)") {
			cams = append(cams, name)
		} else if strings.Contains(line, "(audio)") {
			mics = append(mics, name)
		}
	}
	cp.cachedCams = append([]string(nil), cams...)
	cp.cachedMics = append([]string(nil), mics...)
	cp.devCacheAt = time.Now()
	return cams, mics
}

// IsRunning 推流是否正在运行
func (cp *CameraPusher) IsRunning() bool {
	cp.mu.Lock()
	defer cp.mu.Unlock()
	return cp.running
}

// Source → 平台共享（camera_push_state.go）。

// SharedState 返回全局共享推流状态
func (cp *CameraPusher) SharedState() (isMine bool, isOther bool, info string) {
	if !cp.Available() {
		return false, false, ""
	}
	st := cp.readState()
	if st == nil {
		return false, false, ""
	}
	if st.VPort == cp.vport {
		return true, false, ""
	}
	return false, true, fmt.Sprintf("%s:%d", st.DeviceIP, st.TCPPort)
}

// ffmpegExe 获取 ffmpeg.exe 路径
func (cp *CameraPusher) ffmpegExe() string {
	p := cp.ffmpegPath
	if strings.HasSuffix(strings.ToLower(p), "ffmpeg.exe") {
		return p
	}
	return filepath.Join(os.TempDir(), "myt-ffmpeg", "ffmpeg.exe")
}

// ─── 状态文件读写 ───

func (cp *CameraPusher) readState() *camPushState {
	data, err := os.ReadFile(cp.statePath)
	if err != nil {
		return nil
	}
	var st camPushState
	if json.Unmarshal(data, &st) != nil {
		return nil
	}
	if st.PID > 0 && !processAlive(st.PID) {
		return nil
	}
	return &st
}

func (cp *CameraPusher) writeState(st *camPushState) {
	data, _ := json.Marshal(st)
	tmp := cp.statePath + ".tmp"
	if os.WriteFile(tmp, data, 0644) == nil {
		os.Rename(tmp, cp.statePath)
	}
}

func (cp *CameraPusher) clearState() {
	os.Remove(cp.statePath)
}

// ─── 进程工具 ───

func processAlive(pid int) bool {
	h, err := windows.OpenProcess(windows.PROCESS_QUERY_LIMITED_INFORMATION, false, uint32(pid))
	if err != nil {
		return false
	}
	windows.CloseHandle(h)
	return true
}

func killByPID(pid int) error {
	h, err := windows.OpenProcess(windows.PROCESS_TERMINATE, false, uint32(pid))
	if err != nil {
		return err
	}
	defer windows.CloseHandle(h)
	return windows.TerminateProcess(h, 1)
}

// ─── TLV 工具（视频和音频推流共用）→ 已拆至 camera_push_tlv.go（平台共享） ───

// Stop 停止推流（关闭窗口时调用）
func (cp *CameraPusher) Stop() {
	cp.apply(camTarget{})
	winRectStop() // screenWindowRect 会话（WDA 恢复 + WGC 关闭），其他源为 no-op
}
