//go:build windows

package util

import (
	"os/exec"
	"testing"
)

func TestHideCmdWindow(t *testing.T) {
	HideCmdWindow(nil) // nil 安全

	cmd := exec.Command("arp", "-a")
	HideCmdWindow(cmd)
	if cmd.SysProcAttr == nil {
		t.Fatal("SysProcAttr should be initialized")
	}
	if !cmd.SysProcAttr.HideWindow {
		t.Fatal("expected HideWindow=true")
	}
	if cmd.SysProcAttr.CreationFlags&createNoWindowFlag == 0 {
		t.Fatalf("expected CREATE_NO_WINDOW flag, got 0x%x", cmd.SysProcAttr.CreationFlags)
	}
}
