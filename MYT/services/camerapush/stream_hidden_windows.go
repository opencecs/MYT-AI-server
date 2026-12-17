//go:build windows

package camerapush

import (
	"os/exec"
	"syscall"
)

// ConfigureHiddenCmd 隐藏子进程窗口（Windows）
func ConfigureHiddenCmd(cmd *exec.Cmd) {
	cmd.SysProcAttr = &syscall.SysProcAttr{CreationFlags: 0x08000000}
}
