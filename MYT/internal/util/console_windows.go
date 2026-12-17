//go:build windows

package util

import (
	"os/exec"
	"syscall"
)

const createNoWindowFlag = 0x08000000

// HideCmdWindow 隐藏 Windows 控制台子进程（如 arp/reg 等 CLI），防止 GUI 主程序
// 调用系统命令时闪现黑框 cmd 窗口。
func HideCmdWindow(cmd *exec.Cmd) {
	if cmd == nil {
		return
	}
	if cmd.SysProcAttr == nil {
		cmd.SysProcAttr = &syscall.SysProcAttr{}
	}
	cmd.SysProcAttr.HideWindow = true
	cmd.SysProcAttr.CreationFlags |= createNoWindowFlag
}

var (
	kernel32               = syscall.NewLazyDLL("kernel32.dll")
	procSetConsoleOutputCP = kernel32.NewProc("SetConsoleOutputCP")
	procSetConsoleCP       = kernel32.NewProc("SetConsoleCP")
	procGetConsoleWindow   = kernel32.NewProc("GetConsoleWindow")
)

func attachConsoleWindows() {
	// 检查是否已存在控制台窗口
	hwnd, _, _ := procGetConsoleWindow.Call()
	if hwnd != 0 {
		// 已有控制台（dev 模式），设置 UTF-8 编码
		procSetConsoleOutputCP.Call(65001)
		procSetConsoleCP.Call(65001)
		return
	}

	// 正式版（-H windowsgui）无控制台，不主动创建
}
