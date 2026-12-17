package sdkapi

import (
	"strings"
	"testing"
	"time"

	"github.com/moyunteng/myt/internal/config"
)

func TestGetDevicePasswordAndPublicIPGuard(t *testing.T) {
	cm := config.NewManager(t.TempDir())
	if err := cm.InitDirs(); err != nil {
		t.Fatal(err)
	}
	cm.UpsertDevice(config.DeviceCache{DeviceID: "rccf71e4c5ff", IP: ""})
	cm.UpsertDevice(config.DeviceCache{DeviceID: "localdev1", IP: "192.0.2.165"})

	w := NewSdkApiServiceWrapper(nil)
	w.SetConfigManager(cm)

	// 1. public 模式：设备无 IP，UpdateDevicePassword 按 deviceID 保存，GetDevicePassword(deviceID) 直接命中
	if err := w.UpdateDevicePassword("rccf71e4c5ff", "", "pub-secret-8000"); err != nil {
		t.Fatalf("UpdateDevicePassword failed: %v", err)
	}
	if got := w.GetDevicePassword("rccf71e4c5ff"); got != "pub-secret-8000" {
		t.Fatalf("GetDevicePassword(deviceID) = %q, want %q", got, "pub-secret-8000")
	}
	// 空 IP 不能污染 ipToDeviceID[""]
	if got := w.GetDevicePassword(""); got != "" {
		t.Fatalf("空标识不应命中任何密码，实际 %q", got)
	}

	// 2. local 模式兜底：未建立 ipToDeviceID 映射时，按 IP 查询应回退 cm.GetDeviceByIP 查到密码
	if err := w.UpdateDevicePassword("localdev1", "", "local-secret-8000"); err != nil {
		t.Fatalf("UpdateDevicePassword(localdev1) failed: %v", err)
	}
	if got := w.GetDevicePassword("192.0.2.165"); got != "local-secret-8000" {
		t.Fatalf("ipToDeviceID 未命中时应兜底 cm.GetDeviceByIP，got=%q want=%q", got, "local-secret-8000")
	}

	// 3. public 模式 IPv4 护栏：拦截模式切换残留的 LAN IP，绝不转发到公网网关
	if err := cm.SetDeployMode("public"); err != nil {
		t.Fatal(err)
	}
	if _, err := w.NewClient("192.0.2.165").GetDeviceInfo(); err == nil || !strings.Contains(err.Error(), "公网模式拒绝") {
		t.Fatalf("NewClient(LAN IP) in public mode should be rejected, got err=%v", err)
	}
	if _, err := w.NewClientWithTimeout("192.0.2.165", time.Second).GetDeviceInfo(); err == nil || !strings.Contains(err.Error(), "公网模式拒绝") {
		t.Fatalf("NewClientWithTimeout(LAN IP) in public mode should be rejected, got err=%v", err)
	}

	// 4. public 模式密码操作路由：即便调用方传入 LAN IP 或空 IP，也必须优先走 deviceID
	if got := w.passwordTargetIdent("rccf71e4c5ff", "192.0.2.165"); got != "rccf71e4c5ff" {
		t.Fatalf("public mode passwordTargetIdent = %q, want %q", got, "rccf71e4c5ff")
	}
	if got := w.passwordTargetIdent("rccf71e4c5ff", ""); got != "rccf71e4c5ff" {
		t.Fatalf("public mode passwordTargetIdent(empty ip) = %q, want %q", got, "rccf71e4c5ff")
	}
	if err := cm.SetDeployMode("local"); err != nil {
		t.Fatal(err)
	}
	if got := w.passwordTargetIdent("localdev1", "192.0.2.165"); got != "192.0.2.165" {
		t.Fatalf("local mode passwordTargetIdent = %q, want %q", got, "192.0.2.165")
	}

	// 5. UpdateDevicePasswordForIP 传入 public deviceID（authRetry/AuthDialog 路径）：必须按 deviceID 落盘而非静默丢弃
	if err := w.UpdateDevicePasswordForIP("rccf71e4c5ff", "retry-secret-8000"); err != nil {
		t.Fatalf("UpdateDevicePasswordForIP(deviceID) failed: %v", err)
	}
	if got := w.GetDevicePassword("rccf71e4c5ff"); got != "retry-secret-8000" {
		t.Fatalf("GetDevicePassword after UpdateDevicePasswordForIP(deviceID) = %q, want %q", got, "retry-secret-8000")
	}
	if got := cm.GetDevicePasswordsMap()["rccf71e4c5ff"]; got != "retry-secret-8000" {
		t.Fatalf("config persisted password = %q, want %q", got, "retry-secret-8000")
	}

	// 6. 置空密码应从内存与配置双清
	if err := w.UpdateDevicePassword("rccf71e4c5ff", "", ""); err != nil {
		t.Fatalf("UpdateDevicePassword(empty) failed: %v", err)
	}
	if _, exists := w.GetAllDevicePasswords()["rccf71e4c5ff"]; exists {
		t.Fatalf("置空密码后内存 map 不应保留空键")
	}
	if _, exists := cm.GetDevicePasswordsMap()["rccf71e4c5ff"]; exists {
		t.Fatalf("置空密码后 config 不应保留空键")
	}
}
