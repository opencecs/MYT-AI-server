//go:build !windows

package camerapush

import "os/exec"

// ConfigureHiddenCmd 非 Windows 平台空实现
func ConfigureHiddenCmd(cmd *exec.Cmd) {}
