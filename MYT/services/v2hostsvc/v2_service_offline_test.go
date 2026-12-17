package v2hostsvc

import (
	"github.com/moyunteng/myt/services/containerdomain"
	"testing"
	"time"

	"github.com/moyunteng/myt/internal/config"
)

func TestV2HostOfflineClearsContainerDomainsAndScreenshot(t *testing.T) {
	cm := config.NewManager(t.TempDir())
	if err := cm.InitDirs(); err != nil {
		t.Fatalf("初始化配置目录失败: %v", err)
	}
	if err := cm.SetDeployMode("v2"); err != nil {
		t.Fatalf("设置 V2 模式失败: %v", err)
	}
	cm.SetDeviceList([]config.DeviceCache{{DeviceID: "host-1", IP: "192.168.1.10", State: 0}})
	domains := containerdomain.NewContainerDomains(cm)
	var notifications []string
	domains.SetEmitForTest(func(event string, _ any) { notifications = append(notifications, event) })
	domains.ReplaceAndroidListForDevice("host-1", []config.AndroidInfo{{DeviceID: "host-1", ID: "phone-1"}})

	invalidated := make(chan string, 1)
	svc := NewV2ServiceWrapper(cm, nil)
	svc.containers = domains
	svc.SetScreenshotInvalidator(func(ip string) { invalidated <- ip })
	svc.onHostOffline("192.168.1.10")

	if got := len(cm.GetAndroidsByDevice("host-1")); got != 0 {
		t.Errorf("shared 容器未清理，剩余 %d", got)
	}
	for _, owner := range []string{containerdomain.OwnerHost, containerdomain.OwnerMaintenance} {
		if got := len(domains.GetAndroidsByDeviceForOwner(owner, "host-1")); got != 0 {
			t.Errorf("%s 容器未清理，剩余 %d", owner, got)
		}
	}
	if dev := cm.GetDevice("host-1"); dev == nil || dev.State != 0 {
		t.Fatal("离线清理不应改写设备在线状态")
	}
	// 单一事实源收敛后只发单条 androidlist:updated，不再重复广播 3 份全量容器列表
	wantEvents := []string{"androidlist:updated"}
	if len(notifications) != len(wantEvents) {
		t.Fatalf("容器通知次数错误: %v", notifications)
	}
	for i, event := range wantEvents {
		if notifications[i] != event {
			t.Errorf("通知 %d 应为 %s，实际 %s", i, event, notifications[i])
		}
	}
	select {
	case ip := <-invalidated:
		if ip != "192.168.1.10" {
			t.Fatalf("截图失效 IP 错误: %s", ip)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("未触发截图失效")
	}
}
