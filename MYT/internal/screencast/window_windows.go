//go:build windows

package screencast

import (
	"fmt"
	"log"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"sync"
	"sync/atomic"
	"syscall"
	"time"
)

// ProjectionWindow 投屏窗口（Windows 平台，调用 go_legacy.exe）
type ProjectionWindow struct {
	config      ProjectionConfig
	onExit      func(exitCode int, failed bool, cfg *ProjectionConfig)
	cmd         *exec.Cmd
	done        chan struct{}
	mu          sync.Mutex
	startedAt   time.Time
	controlPort int // 播放器本地控制 HTTP 端口（0 = 未分配）
	stopped     atomic.Bool
	exited      bool
	exitCode    int
	exitFailed  bool
}

var (
	playerPath     string
	playerFound    bool
	playerInitOnce sync.Once
)

// NewProjectionWindow 创建投屏播放窗口。
func NewProjectionWindow(cfg ProjectionConfig) (*ProjectionWindow, error) {
	findPlayer()
	if !playerFound {
		return nil, fmt.Errorf("找不到投屏播放器 (go_legacy.exe)")
	}

	w := &ProjectionWindow{
		config: cfg,
		done:   make(chan struct{}),
	}
	go w.run()
	return w, nil
}

func (w *ProjectionWindow) run() {
	if !playerFound {
		w.notifyExit(-1, true)
		return
	}
	if w.stopped.Load() {
		w.notifyExit(0, false)
		return
	}

	// 预取本地回环可用端口给播放器控制接口（Listen→Close，回环可接受微小竞态；
	// 分配失败 controlPort=0 → 不追加 -control-port，工具侧降级 Win32 截屏/报错）
	w.mu.Lock()
	w.controlPort = reserveControlPort()
	w.mu.Unlock()

	args := w.buildArgs()

	var logFile *os.File
	w.mu.Lock()
	if w.stopped.Load() {
		w.mu.Unlock()
		w.notifyExit(0, false)
		return
	}
	w.cmd = exec.Command(playerPath, args...)
	w.cmd.Dir = filepath.Dir(playerPath)
	w.cmd.SysProcAttr = &syscall.SysProcAttr{CreationFlags: 0x08000000}

	if logDir := filepath.Join(filepath.Dir(playerPath), "logs"); os.MkdirAll(logDir, 0o755) == nil {
		if f, err := os.OpenFile(filepath.Join(logDir, "go_legacy.log"), os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o644); err == nil {
			w.cmd.Stderr = f
			logFile = f
		}
	}
	cmd := w.cmd
	w.mu.Unlock()

	log.Printf("[screencast] 启动 %s %v", playerPath, args)

	startErr := cmd.Start()
	// 子进程已继承 stderr 文件句柄，父进程必须立刻关闭，防止每开一次投屏永久泄漏 fd 并锁死 logs 目录
	if logFile != nil {
		_ = logFile.Close()
	}
	if startErr != nil {
		log.Printf("[screencast] 播放器启动失败: %v", startErr)
		w.notifyExit(-1, !w.stopped.Load())
		return
	}
	startedAt := time.Now()
	w.mu.Lock()
	w.startedAt = startedAt
	w.mu.Unlock()

	go func() {
		err := cmd.Wait()
		elapsed := time.Since(startedAt)
		exitCode := -1
		if cmd.ProcessState != nil {
			exitCode = cmd.ProcessState.ExitCode()
		}
		// 主动 Stop() 触发的退出（含 5s 内 Kill）绝不判为异常崩溃，避免 500ms 后自动复活僵尸窗口
		failed := !w.stopped.Load() && elapsed < 5*time.Second && exitCode != ExitCodeRotate
		log.Printf("[screencast] 播放器退出: elapsed=%v exitCode=%d err=%v failed=%v stopped=%v",
			elapsed.Round(time.Millisecond), exitCode, err, failed, w.stopped.Load())
		w.notifyExit(exitCode, failed)
	}()
}

// reserveControlPort 预取一个本地回环可用端口（Listen→Close，回环可接受
// 微小竞态）。失败返回 0（不追加 -control-port）。
func reserveControlPort() int {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return 0
	}
	port := ln.Addr().(*net.TCPAddr).Port
	_ = ln.Close()
	return port
}

// --- 后续方法已按职责拆分到：---
//   - window_windows_args.go    （buildArgs）
//   - window_windows_control.go （Stop/UpdateTitle/BringToFront/SetOnExit/notifyExit + win32 变量）
//   - window_windows_find.go    （findPlayer/findWindowByPID/setWindowText）
//   - window_windows_arrange.go （reveal 系列 + ArrangePlayerWindows + doArrangePlayerWindows）
