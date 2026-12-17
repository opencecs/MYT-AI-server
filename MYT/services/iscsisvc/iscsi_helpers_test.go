package iscsisvc

import (
	"bytes"
	"errors"
	"testing"

	mytsdkapi "github.com/moyunteng/myt/internal/sdkapi"
)

func TestStopTargetThenStartTargetKeepsLUNReadableWritable(t *testing.T) {
	svc, err := NewIscsiTargetServiceWrapper(t.TempDir())
	if err != nil {
		t.Fatalf("NewIscsiTargetServiceWrapper: %v", err)
	}
	defer svc.ShutdownTarget()

	// 测试中使用随机临时端口，避免占用本机 3260/9000
	svc.portal = "127.0.0.1:0"
	svc.apiAddr = "127.0.0.1:0"

	if err := svc.StartTarget(); err != nil {
		t.Fatalf("initial StartTarget: %v", err)
	}

	thinResp, err := svc.CreateDisk("disk_thin", 1, "thin", "")
	if err != nil {
		t.Fatalf("CreateDisk thin: %v", err)
	}
	fixedResp, err := svc.CreateDisk("disk_fixed", 1, "fixed", "")
	if err != nil {
		t.Fatalf("CreateDisk fixed: %v", err)
	}

	thinLun, ok := svc.manager.Get(thinResp.LUN)
	if !ok {
		t.Fatalf("thin LUN %d missing", thinResp.LUN)
	}
	payload1 := bytes.Repeat([]byte("A"), 4096)
	if err := thinLun.Backend.Write(0, payload1); err != nil {
		t.Fatalf("write before StopTarget: %v", err)
	}

	// StopTarget 必须只刷盘不关闭句柄
	svc.StopTarget()
	if st := svc.GetTargetStatus(); st.Running {
		t.Fatal("expected target stopped after StopTarget")
	}

	// 停机态 ListDisks / CreateDisk / ResizeDisk 均应正常可用
	disks := svc.ListDisks()
	if len(disks) != 2 {
		t.Fatalf("expected 2 disks while stopped, got %d", len(disks))
	}
	if _, err := svc.CreateDisk("disk_stopped", 1, "thin", ""); err != nil {
		t.Fatalf("CreateDisk while stopped: %v", err)
	}
	if _, err := svc.ResizeDisk("", "disk_fixed", 2); err != nil {
		t.Fatalf("ResizeDisk while stopped (fixed LUN %d): %v", fixedResp.LUN, err)
	}

	// 重新 StartTarget 后，原有与新建 LUN 句柄仍可正常读写（不报 file already closed）
	if err := svc.StartTarget(); err != nil {
		t.Fatalf("restart StartTarget: %v", err)
	}
	if st := svc.GetTargetStatus(); !st.Running {
		t.Fatal("expected target running after restart")
	}

	got1 := make([]byte, len(payload1))
	if err := thinLun.Backend.Read(0, got1); err != nil {
		t.Fatalf("read after StopTarget->StartTarget failed: %v", err)
	}
	if !bytes.Equal(got1, payload1) {
		t.Fatal("payload mismatch after restart")
	}

	payload2 := bytes.Repeat([]byte("B"), 4096)
	if err := thinLun.Backend.Write(4096, payload2); err != nil {
		t.Fatalf("write after StopTarget->StartTarget failed: %v", err)
	}
	got2 := make([]byte, len(payload2))
	if err := thinLun.Backend.Read(4096, got2); err != nil || !bytes.Equal(got2, payload2) {
		t.Fatalf("verify second write after restart failed: err=%v", err)
	}

	fixedLun, ok := svc.manager.Get(fixedResp.LUN)
	if !ok {
		t.Fatalf("fixed LUN %d missing", fixedResp.LUN)
	}
	if err := fixedLun.Backend.Write(0, payload2); err != nil {
		t.Fatalf("fixed LUN write after StopTarget->StartTarget failed: %v", err)
	}
}

func TestSSHValidationAndTPGT(t *testing.T) {
	if got := stripPortalTPGT("192.168.1.5:3260,1"); got != "192.168.1.5:3260" {
		t.Fatalf("got %q", got)
	}
	if _, err := validateIscsiPortal("192.168.1.5:3260,1"); err != nil {
		t.Fatalf("expected valid portal, got %v", err)
	}
	if _, err := validateIscsiPortal("192.168.1.5:3260;rm -rf /"); err == nil {
		t.Fatal("expected injection portal rejected")
	}
	if _, err := validateIscsiIQN("iqn.2024.com.myt:disk.disk1"); err != nil {
		t.Fatalf("expected valid iqn, got %v", err)
	}
	if _, err := validateIscsiIQN("iqn;whoami"); err == nil {
		t.Fatal("expected injection iqn rejected")
	}
	if _, err := validateBlockDevPath("/dev/sda1"); err != nil {
		t.Fatalf("expected /dev/sda1 valid, got %v", err)
	}
	if _, err := validateBlockDevPath("/dev/nvme0n1p1"); err != nil {
		t.Fatalf("expected /dev/nvme0n1p1 valid, got %v", err)
	}
	if _, err := validateBlockDevPath("/dev/sda1;id"); err == nil {
		t.Fatal("expected injection block dev rejected")
	}
}

func TestIsAuthAndNotFoundError(t *testing.T) {
	if !isAuthError(&mytsdkapi.AuthError{Code: "61", Message: "Authentication Failed"}) {
		t.Fatal("AuthError not detected")
	}
	if !isNotFoundError(errors.New("http 404 not found")) {
		t.Fatal("lowercase not found not detected")
	}
}
