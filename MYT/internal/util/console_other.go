//go:build !windows

package util

import "os/exec"

func attachConsoleWindows() {}

// HideCmdWindow 非 Windows 平台无需隐藏控制台窗口。
func HideCmdWindow(_ *exec.Cmd) {}
