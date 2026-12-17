//go:build darwin

package main

// camera_push_darwin.go — macOS 摄像头/麦克风推流真实现。
// 采集编码走 camerapush.dylib（AVFoundation 采集 + VTCompressionSession 硬编
// H264 + AudioToolbox AAC，见 ffdecode/camerapush.m），Go 侧只做：
//   视频路：连接设备 camera TCP → hello 握手 → NALU 回调 → AU 拆分 → TLV 组帧
//   （协议层与 windows 完全共用 camEncoder/auSplitter）；
//   音频路：AAC 帧回调 → sendAudioFrame（audio-only 独立 TCP，与 windows 协议一致）。
//
// 伪源（screenDevice/screenDesktop/screenWindow/screenWindowRect）走屏幕捕获路：
// camerapush.dylib 的 AVCaptureScreenInput（camerapush_screen.m），Go 侧统一调
// CamPush_StartScreen 推指定显示器整屏（旧 dylib 无 Screen* 导出时降级不可用）。
//
// 注意：camerapush.dylib 未 embed（Go embed 只认相对包目录内的文件，dylib 与
// ffmpeg.exe 同走外置查找），部署时随包分发到可执行文件同目录。真机推流效果
// （色彩/延迟/分辨率协商）需在有摄像头/麦克风的 Mac 上验证，开发机无摄像头，
// 仅验证「无设备时优雅失败不崩溃」。

import (
	"fmt"
	"io"
	"net"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"
	"unsafe"

	"github.com/ebitengine/purego"
)

// ─── dylib 加载（模式对齐 decode_darwin.go 的 loadFFDecode） ────────────────

var (
	camInitOnce  sync.Once
	camLoadError error
	camDylibPath string
	camDylibOK   atomic.Bool

	camProcCreate   uintptr
	camProcDestroy  uintptr
	camProcStart    uintptr
	camProcStop     uintptr
	camProcIsRun    uintptr
	camProcDevCount uintptr
	camProcDevName  uintptr
	camProcMicCount uintptr
	camProcMicName  uintptr

	// 屏幕捕获导出（camerapush_screen.m）：旧 dylib 无此符号 → 三个 proc 恒 0，
	// 屏幕伪源降级不可用（枚举不混入/启动报不支持），不影响摄像头路。
	camProcScreenCount uintptr
	camProcScreenName  uintptr
	camProcStartScreen uintptr

	// SCK 窗口捕获导出（camerapush_sck.m）：旧 dylib 无此符号 → proc 恒 0，
	// screenWindow/screenWindowRect 降级走整屏 AVCaptureScreenInput 路。
	camProcWinCount   uintptr
	camProcWinName    uintptr
	camProcStartWin   uintptr
)

func loadCamPush() error {
	camInitOnce.Do(func() {
		dylibName := "camerapush.dylib"
		exePath, _ := os.Executable()
		candidates := []string{filepath.Dir(exePath), os.TempDir()}
		for _, dir := range candidates {
			p := filepath.Join(dir, dylibName)
			// embed 提取（对齐 decode_darwin.go 的 ffdecode.dylib 逻辑）：大小一致则跳过重写
			extract := true
			if info, err := os.Stat(p); err == nil && info.Size() == int64(len(camerapushDLL)) {
				extract = false
			}
			if extract {
				if err := os.WriteFile(p, camerapushDLL, 0o644); err != nil {
					camLoadError = fmt.Errorf("camerapush: write %s: %w", p, err)
					continue
				}
			}
			h, err := purego.Dlopen(p, purego.RTLD_NOW|purego.RTLD_GLOBAL)
			if err != nil {
				camLoadError = fmt.Errorf("camerapush: load %s (GOARCH=%s, 可能是 dylib 架构与进程不匹配): %w", p, runtime.GOARCH, err)
				continue
			}
			var symErr error
			for _, e := range []struct {
				name string
				dst  *uintptr
			}{
				{"CamPush_Create", &camProcCreate},
				{"CamPush_Destroy", &camProcDestroy},
				{"CamPush_Start", &camProcStart},
				{"CamPush_Stop", &camProcStop},
				{"CamPush_IsRunning", &camProcIsRun},
				{"CamPush_DeviceCount", &camProcDevCount},
				{"CamPush_DeviceNameAt", &camProcDevName},
				{"CamPush_MicCount", &camProcMicCount},
				{"CamPush_MicNameAt", &camProcMicName},
			} {
				addr, err := purego.Dlsym(h, e.name)
				if err != nil {
					symErr = fmt.Errorf("camerapush: %s not found: %w", e.name, err)
					break
				}
				*e.dst = addr
			}
			if symErr != nil {
				camLoadError = symErr
				continue
			}
			// 屏幕捕获导出可选（旧 dylib 无符号 → proc 恒 0，屏幕伪源降级不可用）
			for _, e := range []struct {
				name string
				dst  *uintptr
			}{
				{"CamPush_ScreenCount", &camProcScreenCount},
				{"CamPush_ScreenNameAt", &camProcScreenName},
				{"CamPush_StartScreen", &camProcStartScreen},
				{"CamPush_WindowCount", &camProcWinCount},
				{"CamPush_WindowNameAt", &camProcWinName},
				{"CamPush_StartScreenWindow", &camProcStartWin},
			} {
				addr, err := purego.Dlsym(h, e.name)
				if err != nil {
					logf("[cam] optional export %s missing: %v (screen sources disabled)", e.name, err)
					continue
				}
				*e.dst = addr
			}
			camDylibPath = p
			camDylibOK.Store(true)
			return
		}
		if camLoadError == nil {
			camLoadError = fmt.Errorf("camerapush: %s not found (searched exe dir & tmp)", dylibName)
		}
	})
	return camLoadError
}

// ─── CameraPusher darwin 实现（struct 定义在 camera_push_state.go 平台共享） ──

// whipEnabled darwin 端暂未接入 WHIP 传输层（走 TLV TCP）。
func whipEnabled() bool { return false }

// NewCameraPusher 创建推流管理器（camFFmpeg 参数 darwin 未使用，签名与 windows 一致）。
// whipSignalAddr/whipMediaAddr darwin 忽略（WHIP 不参与 darwin 构建，仅保签名一致）。
func NewCameraPusher(camFFmpeg, deviceIP string, tcpPort, vport, whipPort int, whipSignalAddr, whipMediaAddr string) *CameraPusher {
	return &CameraPusher{
		deviceIP:       deviceIP,
		tcpPort:        tcpPort,
		vport:          vport,
		whipPort:       whipPort,
		whipSignalAddr: whipSignalAddr,
		whipMediaAddr:  whipMediaAddr,
	}
}

// Available 推流功能是否可用：端口有效 + camerapush.dylib 加载成功。
// dylib 不在时不 panic（采集后端缺席 = 功能不可用，UI 侧自然隐藏入口）。
func (cp *CameraPusher) Available() bool {
	if cp == nil || cp.tcpPort <= 0 {
		return false
	}
	return loadCamPush() == nil
}

// IsRunning 推流是否正在运行（desired 非空即运行中，与 windows 语义一致）。
func (cp *CameraPusher) IsRunning() bool {
	if cp == nil {
		return false
	}
	cp.mu.Lock()
	defer cp.mu.Unlock()
	return cp.running
}

// SharedState 跨窗口共享状态（状态文件机制仅 windows；darwin 单实例恒查自身）。
func (cp *CameraPusher) SharedState() (isMine bool, isOther bool, info string) {
	if !cp.Available() {
		return false, false, ""
	}
	return cp.IsRunning(), false, ""
}

// Stop 停止推流（关闭窗口时调用）。
func (cp *CameraPusher) Stop() {
	cp.apply(camTarget{})
}

// ListCameras 列出可用摄像头（dylib 枚举）。
// 对齐 windows camera_push.go：不混入伪源——伪源选项由 side_api.js 硬编码
// （updateCameraList 的「扫码源（虚拟相机）」optgroup，value="screen:screenWindowRect"，
// 无平台判断，darwin 侧边栏同样展示），选择时经 cam_start src 字段进伪源分支。
func (cp *CameraPusher) ListCameras() ([]string, error) {
	if !cp.Available() {
		return nil, nil
	}
	var out []string
	n, _, _ := purego.SyscallN(camProcDevCount)
	for i := 0; i < int(n); i++ {
		if name := camDeviceNameAt(camProcDevName, i); name != "" {
			out = append(out, name)
		}
	}
	return out, nil
}

// ─── 屏幕伪源（darwin 单实现：所有伪源统一推指定显示器整屏） ────────────────

// camScreenAvailable dylib 是否带屏幕捕获导出（旧 dylib 降级不可用）。
func camScreenAvailable() bool {
	return camProcScreenCount != 0 && camProcScreenName != 0 && camProcStartScreen != 0
}

// camSckAvailable dylib 是否带 SCK 窗口捕获导出（旧 dylib 降级不可用）。
func camSckAvailable() bool {
	return camProcWinCount != 0 && camProcWinName != 0 && camProcStartWin != 0
}

// camScreenCount 屏幕枚举数（dylib 无屏幕导出时恒 0）。
func camScreenCount() int {
	if !camScreenAvailable() {
		return 0
	}
	n, _, _ := purego.SyscallN(camProcScreenCount)
	return int(n)
}

// camScreenIndexOf 从伪源 src 解析显示器索引：side_api.js 伪源 value 不带
// 显示器序号 → 第一版恒 0（主显示器）；预留 "#N" 后缀（1 起）供后续扩展。
func camScreenIndexOf(src string) int {
	if i := strings.LastIndex(src, "#"); i >= 0 {
		if n, err := strconv.Atoi(src[i+1:]); err == nil && n >= 1 {
			return n - 1
		}
	}
	return 0
}

// ListMics 列出可用麦克风（dylib 枚举）。
func (cp *CameraPusher) ListMics() ([]string, error) {
	if !cp.Available() {
		return nil, nil
	}
	n, _, _ := purego.SyscallN(camProcMicCount)
	var out []string
	for i := 0; i < int(n); i++ {
		if name := camDeviceNameAt(camProcMicName, i); name != "" {
			out = append(out, name)
		}
	}
	return out, nil
}

func camDeviceNameAt(proc uintptr, idx int) string {
	if proc == 0 {
		return ""
	}
	buf := make([]byte, 512)
	n, _, _ := purego.SyscallN(proc, uintptr(idx), uintptr(unsafe.Pointer(&buf[0])), uintptr(len(buf)))
	if int(n) <= 0 {
		return ""
	}
	return string(buf[:n])
}

// cleanupStaleState 冷启动钩子（darwin 无跨进程残留状态，no-op）。
func (cp *CameraPusher) cleanupStaleState() {}

// winRectStop screenWindowRect 会话回收（windows 专属伪源机制，darwin no-op）。
func winRectStop() {}

// syncStateFile 共享状态文件（windows 专属机制，darwin no-op）。
func (cp *CameraPusher) syncStateFile(t camTarget) {}

// camDarwinSession 持有 dylib 句柄与 Go 回调（回调闭包必须保活——purego.NewCallback
// 创建的函数指针由 runtime 持有引用，Go 侧再存一份引用防误回收）。
type camDarwinSession struct {
	cp        *CameraPusher
	handle    uintptr // CamPush_Create 返回的 dylib 侧句柄
	enc       *camEncoder
	keepAlive []uintptr // Go 回调指针引用（防回收；NewCallback 永不释放）
	videoDone chan struct{}
}

// videoLoop darwin 视频路：建 dylib 会话 + 连设备 + 协议握手 + NALU 消费循环。
func (cp *CameraPusher) videoLoop(h *runHandle, target camTarget) {
	intentional := false
	defer func() {
		h.requestStop()
		close(h.done)
		cp.reapVideo(h, intentional)
	}()
	cp.videoLoopDylib(h, target, &intentional)
}

// videoLoopDylib 视频路主体。
func (cp *CameraPusher) videoLoopDylib(h *runHandle, target camTarget, intentional *bool) {
	if loadCamPush() != nil {
		logf("[cam] camerapush.dylib unavailable: %v", camLoadError)
		return
	}
	addr := net.JoinHostPort(cp.deviceIP, fmt.Sprint(cp.tcpPort))
	logf("[cam] connecting to %s (cam=%s mic=%s)", addr, target.cam, target.mic)
	conn, err := net.DialTimeout("tcp", addr, 5*time.Second)
	if err != nil {
		logf("[cam] device connect failed: %v", err)
		return
	}
	defer conn.Close()
	if tcp, ok := conn.(*net.TCPConn); ok {
		tcp.SetNoDelay(true)
	}

	enc := &camEncoder{cp: cp, conn: conn, seq: 1}
	enc.helloCh = make(chan struct{})
	enc.sizeCh = make(chan struct{})
	// chroma 覆盖文件机制是 windows %TEMP% 布局；darwin 默认 legacy 模式。
	enc.chromaMode = "legacy"
	go enc.serveDevice(h.stop)

	if err := cp.sendHandshake(conn); err != nil {
		logf("[cam] handshake failed: %v", err)
		return
	}
	select {
	case <-enc.helloCh:
	case <-time.After(5 * time.Second):
		logf("[cam] hello ack timeout")
		return
	}

	// 建 dylib 会话：回调里做 AU 拆分 → enc.sendSPSPPS / enc.sendFrame
	sess := &camDarwinSession{cp: cp, enc: enc}
	var splitMu sync.Mutex
	sp := &auSplitter{}
	videoCb := purego.NewCallback(func(dataPtr, dataLen, keyframe uintptr) uintptr {
		if dataPtr == 0 || dataLen <= 0 {
			return 0
		}
		buf := make([]byte, dataLen)
		copy(buf, unsafe.Slice((*byte)(unsafe.Pointer(dataPtr)), dataLen))
		splitMu.Lock()
		sp.feed(buf, enc.sendSPSPPS, enc.sendFrame)
		splitMu.Unlock()
		return 0
	})
	audioCb := purego.NewCallback(func(dataPtr, dataLen uintptr) uintptr {
		if dataPtr == 0 || dataLen <= 0 {
			return 0
		}
		buf := make([]byte, dataLen)
		copy(buf, unsafe.Slice((*byte)(unsafe.Pointer(dataPtr)), dataLen))
		// 音频搭视频路注入（对齐 windows audioViaVideo 行为）
		var seq uint32 = 1
		cp.sendAudioFrame(conn, buf, &seq)
		return 0
	})
	errCb := purego.NewCallback(func(code, msgPtr, msgLen uintptr) uintptr {
		msg := ""
		if msgPtr != 0 && msgLen > 0 {
			msg = string(unsafe.Slice((*byte)(unsafe.Pointer(msgPtr)), msgLen))
		}
		logf("[cam] dylib error %d: %s", int(code), msg)
		return 0
	})
	// 闭包保活：NewCallback 返回的指针由 runtime tables 持有，显式存引用防 vet/误回收
	sess.keepAlive = []uintptr{videoCb, audioCb, errCb}

	hh, _, _ := purego.SyscallN(camProcCreate, videoCb, audioCb, errCb)
	if hh == 0 {
		logf("[cam] CamPush_Create failed")
		return
	}
	sess.handle = hh
	defer func() {
		purego.SyscallN(camProcDestroy, hh)
	}()

	// 目标态：cam 恒推（视频路存在的前提），mic 按目标态
	// 伪源（screenDevice/screenDesktop/screenWindow/screenWindowRect）：走屏幕捕获
	// 路（camPush_StartScreenFor）——macOS 单实现统一推显示器整屏，见该函数注释。
	devIdx, micIdx := 0, -1
	if target.mic != "" {
		micIdx = 0 // dylib 侧按索引取首个麦克风（设备名匹配在真机验证阶段完善）
	}
	if isPseudoSrc(target.src) {
		cp.camPushStartScreenFor(h, target, hh, micIdx, enc, intentional)
		return
	}
	ret, _, _ := purego.SyscallN(camProcStart, hh, uintptr(devIdx), uintptr(micIdx))
	if int(ret) != 0 {
		logf("[cam] CamPush_Start failed: %d (no camera on this Mac?)", int(ret))
		return
	}

	// 音频随视频路注入时，设备 RPC 由 serveDevice 读协程统一应答（enc.handleRPC）。

	// 运行直至 stop 或 dylib 侧退出
	tick := time.NewTicker(500 * time.Millisecond)
	defer tick.Stop()
	for {
		select {
		case <-h.stop:
			*intentional = true
			purego.SyscallN(camProcStop, hh)
			return
		case <-tick.C:
			if r, _, _ := purego.SyscallN(camProcIsRun, hh); r == 0 {
				logf("[cam] dylib session ended unexpectedly")
				return
			}
		}
	}
}

// camPushStartScreenFor 伪源屏幕捕获路总入口。
//
// 源分流（B 方案：darwin 复刻 windows 自动选窗语义）：
//   - screenDevice / screenDesktop → 整屏路 CamPush_StartScreen（语义本就整屏，
//     与 windows 语义一致）；
//   - screenWindow（自动选窗）/ screenWindowRect（播放器矩形）→ SCK 路
//     CamPush_StartScreenWindow（camerapush_sck.m）：SCContentFilter 单窗口/
//     显示器裁剪，自动选窗在 dylib 内复刻 windows findOccludedWindow 语义
//     （相交/z 序最高/非本进程/有标题），单窗口抓取天然排除播放器自身；
//     SCK 不可用（旧 dylib 无导出 ret=-10 / macOS<12.3 / 无候选内容）→
//     降级整屏 AVCaptureScreenInput 路（老行为：统一推指定显示器整屏）。
//
// 伪源音频：对齐 windows——windows 伪源（rawvideo 管线）没有系统声音采集，
// micName 仍走麦克风；整屏路 mic 由 dylib 同 session 承载，SCK 路无
// AVCaptureSession 由 dylib 建纯音频 session（camerapush_sck.m sckStartMicSession），
// audioOnlyLoop 独立路不变。
//
// RPC100：两路 dylib 侧都把帧归一化到 1280x720（screenNormalize），与设备端
// 720p 相机注入管线约束一致，enc 预置 camW/camH 并关闭 size 等待（不等解析）。
func (cp *CameraPusher) camPushStartScreenFor(h *runHandle, target camTarget, hh uintptr, micIdx int, enc *camEncoder, intentional *bool) {
	if !camScreenAvailable() && !camSckAvailable() {
		logf("[cam] screen pseudo-source unavailable: dylib lacks CamPush_Screen*/Window* exports")
		return
	}
	// RPC100 分辨率已知（dylib 恒 1280x720）：预置尺寸并关闭 size 等待
	enc.mu.Lock()
	enc.camW, enc.camH = 1280, 720
	enc.mu.Unlock()
	close(enc.sizeCh)

	sckWanted := target.src == camSrcWindow || target.src == camSrcWindowRect
	if sckWanted && camSckAvailable() {
		mode := 1 // screenWindowRect：播放器矩形
		if target.src == camSrcWindow {
			mode = 0 // screenWindow：自动选窗（dylib 内找不到候选自动降级矩形路）
		}
		// 候选窗口诊断日志（仅 screenWindow 有意义；screenWindowRect 无候选概念）
		if mode == 0 {
			if n, _, _ := purego.SyscallN(camProcWinCount); int(n) > 0 {
				if name := camDeviceNameAt(camProcWinName, 0); name != "" {
					logf("[cam] sck candidate window[0]: %q (of %d)", name, int(n))
				}
			} else {
				logf("[cam] sck: no candidate window intersecting player (desktop clean), rect fallback")
			}
		}
		ret, _, _ := purego.SyscallN(camProcStartWin, hh, uintptr(mode), uintptr(micIdx))
		if int(ret) == 0 {
			logf("[cam] sck window capture push started src=%s mode=%d mic=%d",
				srcLabel(target.src), mode, micIdx)
			cp.camScreenGuardLoop(h, hh, intentional, "sck")
			return
		}
		if int(ret) != -10 {
			// 真实失败（TCC 无内容/启动超时等）不降级整屏——避免无授权时黑屏误导
			logf("[cam] CamPush_StartScreenWindow failed: %d (src=%s mode=%d)",
				int(ret), srcLabel(target.src), mode)
			return
		}
		logf("[cam] sck unavailable (ret=-10: old dylib or macOS<12.3), fallback to full-screen path")
	} else if sckWanted {
		logf("[cam] sck exports missing in dylib, fallback to full-screen path")
	}

	// 整屏路（screenDevice/screenDesktop + sckWanted 降级）
	screenIdx := camScreenIndexOf(target.src)
	ret, _, _ := purego.SyscallN(camProcStartScreen, hh, uintptr(screenIdx), uintptr(micIdx))
	if int(ret) != 0 {
		logf("[cam] CamPush_StartScreen failed: %d (screen=%d, TCC screen-recording permission?)", int(ret), screenIdx)
		return
	}
	logf("[cam] screen capture push started src=%s display=%d mic=%d", srcLabel(target.src), screenIdx, micIdx)
	cp.camScreenGuardLoop(h, hh, intentional, "screen")
}

// camScreenGuardLoop 运行守护（与摄像头路同款）：stop 或 dylib 侧退出即收。
func (cp *CameraPusher) camScreenGuardLoop(h *runHandle, hh uintptr, intentional *bool, tag string) {
	tick := time.NewTicker(500 * time.Millisecond)
	defer tick.Stop()
	for {
		select {
		case <-h.stop:
			*intentional = true
			purego.SyscallN(camProcStop, hh)
			return
		case <-tick.C:
			if r, _, _ := purego.SyscallN(camProcIsRun, hh); r == 0 {
				logf("[cam] dylib %s session ended unexpectedly", tag)
				return
			}
		}
	}
}

// audioOnlyLoop darwin audio-only 路：独立 TCP 连设备 + 握手 + dylib 麦克风采集
// AAC 注入（协议与 camera_push_audio.go 的 windows 版一致，采集端换 dylib）。
// 吹一吹哨兵（__blow__）分支：合成 PCM 源替代 dylib 采集，发完即收尾（见 blow_darwin.go）。
func (cp *CameraPusher) audioOnlyLoop(h *runHandle, micName string) {
	defer func() {
		close(h.done)
		cp.reapAudio(h)
		if micName == blowMicSentinel {
			go cp.clearBlowTarget()
		}
	}()
	if micName == "" {
		return
	}
	if micName == blowMicSentinel {
		cp.audioOnlyBlowLoop(h)
		return
	}
	if loadCamPush() != nil {
		logf("[mic] camerapush.dylib unavailable: %v", camLoadError)
		return
	}
	remote, err := net.DialTimeout("tcp", net.JoinHostPort(cp.deviceIP, fmt.Sprint(cp.tcpPort)), 5*time.Second)
	if err != nil {
		logf("[mic] device connect failed: %v", err)
		return
	}
	defer remote.Close()
	if tcp, ok := remote.(*net.TCPConn); ok {
		tcp.SetNoDelay(true)
	}
	if err := cp.sendHandshake(remote); err != nil {
		logf("[mic] handshake failed: %v", err)
		return
	}

	// 设备 RPC 应答（单一读协程），否则音频注入通道不会被 arm。
	var writeMu sync.Mutex
	go cp.serveDeviceRPCOnly(remote, &writeMu, h.stop)

	// dylib 采集麦克风 → AAC → sendAudioFrame
	var seq uint32
	audioCb := purego.NewCallback(func(dataPtr, dataLen uintptr) uintptr {
		if dataPtr == 0 || dataLen <= 0 {
			return 0
		}
		buf := make([]byte, dataLen)
		copy(buf, unsafe.Slice((*byte)(unsafe.Pointer(dataPtr)), dataLen))
		writeMu.Lock()
		cp.sendAudioFrame(remote, buf, &seq)
		writeMu.Unlock()
		return 0
	})
	nopCb := purego.NewCallback(func(a, b, c uintptr) uintptr { return 0 })
	handle, _, _ := purego.SyscallN(camProcCreate, nopCb, audioCb, nopCb)
	if handle == 0 {
		logf("[mic] CamPush_Create failed")
		return
	}
	defer purego.SyscallN(camProcDestroy, handle)

	ret, _, _ := purego.SyscallN(camProcStart, handle, ^uintptr(0), uintptr(0)) // devIdx=-1, micIdx=0
	if int(ret) != 0 {
		logf("[mic] CamPush_Start failed: %d", int(ret))
		return
	}
	logf("[mic] audio injection started (mic=%s)", micName)
	tick := time.NewTicker(500 * time.Millisecond)
	defer tick.Stop()
	for {
		select {
		case <-h.stop:
			purego.SyscallN(camProcStop, handle)
			return
		case <-tick.C:
			if r, _, _ := purego.SyscallN(camProcIsRun, handle); r == 0 {
				logf("[mic] dylib session ended unexpectedly")
				return
			}
		}
	}
}

// serveDeviceRPCOnly audio-only 路的设备 RPC 读协程（复用 camera_push_audio.go
// 的解析与应答逻辑：parseTLVFields/buildTLVResponse 平台共享）。
func (cp *CameraPusher) serveDeviceRPCOnly(remote net.Conn, writeMu *sync.Mutex, stop <-chan struct{}) {
	hdr := make([]byte, 4)
	for {
		select {
		case <-stop:
			return
		default:
		}
		if _, err := io.ReadFull(remote, hdr); err != nil {
			return
		}
		n := int(hdr[0])<<24 | int(hdr[1])<<16 | int(hdr[2])<<8 | int(hdr[3])
		if n == 0 {
			continue
		}
		if n > 65536 {
			logf("[mic] rpc bad frame len=%d, abort reader", n)
			return
		}
		payload := make([]byte, n)
		if _, err := io.ReadFull(remote, payload); err != nil {
			return
		}
		field1, seq, method, ok := parseTLVFields(payload)
		if !ok {
			continue
		}
		if field1 == 1 && (method == 100 || method == 101 || method == 102) {
			resp := buildTLVResponse(seq, method)
			writeMu.Lock()
			_, werr := remote.Write(resp)
			writeMu.Unlock()
			if werr != nil {
				return
			}
			logf("[mic] replied method=%d seq=%d", method, seq)
		}
	}
}
