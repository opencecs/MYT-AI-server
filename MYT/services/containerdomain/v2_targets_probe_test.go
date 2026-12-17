package containerdomain

import (
	"testing"

	"github.com/moyunteng/myt/internal/config"
)

// TestV2ScreenshotTargetsProbe 回归排查（v2「全部加载中」）：v2 完整数据链——
// 设备表 v2 条目（DeviceID=序列号, IP=主机 IP, State=0）+ owner host 域容器
// （DeviceID=序列号, IP=主机 IP, PortBindings 含 9082/tcp）→ ScreenshotTargets
// 断言产出非空目标（target 层断链会让截图全部「加载中」）。
// 第二段：负场景对照——设备离线（State=1）时目标被剔除（预期行为，非 bug）。
func TestV2ScreenshotTargetsProbe(t *testing.T) {
	cm := config.NewManager(t.TempDir())
	_ = cm.InitDirs()
	if err := cm.SetDeployMode("v2"); err != nil {
		t.Fatalf("SetDeployMode: %v", err)
	}
	cm.SetDeviceList([]config.DeviceCache{{
		DeviceID: "sn-8l617abc", IP: "192.168.50.10", Version: "v2", State: 0,
	}})

	domains := NewContainerDomains(cm)
	containers := []config.AndroidInfo{{
		ID: "ctr1", DeviceID: "sn-8l617abc", IP: "192.168.50.10",
		Status: "running", IndexNum: 3,
		PortBindings: map[string][]config.PortBinding{
			"9082/tcp": {{HostIP: "192.168.50.10", HostPort: "30201"}},
		},
	}}
	domains.ReplaceAndroidListForDevice("sn-8l617abc", containers)

	store, _ := domains.ownerStore(OwnerHost)
	targets := ScreenshotTargets(cm, store)
	if len(targets) != 1 {
		t.Fatalf("targets=%d, want=1（v2 在线设备截图目标被过滤光）", len(targets))
	}
	got := targets[0]
	if got.DeviceID != "sn-8l617abc" || got.DeviceIP != "192.168.50.10" || got.IndexNum != 3 {
		t.Fatalf("目标字段不对: %+v", got)
	}
}

// TestV2ScreenshotTargetsOfflinePruned 负场景：设备离线 → 目标剔除（预期）。
func TestV2ScreenshotTargetsOfflinePruned(t *testing.T) {
	cm := config.NewManager(t.TempDir())
	_ = cm.InitDirs()
	if err := cm.SetDeployMode("v2"); err != nil {
		t.Fatalf("SetDeployMode: %v", err)
	}
	cm.SetDeviceList([]config.DeviceCache{{
		DeviceID: "sn-off", IP: "192.168.50.11", Version: "v2", State: 1,
	}})
	domains := NewContainerDomains(cm)
	domains.ReplaceAndroidListForDevice("sn-off", []config.AndroidInfo{{
		ID: "ctr2", DeviceID: "sn-off", IP: "192.168.50.11", Status: "running", IndexNum: 1,
		PortBindings: map[string][]config.PortBinding{
			"9082/tcp": {{HostIP: "192.168.50.11", HostPort: "30001"}},
		},
	}})
	store, _ := domains.ownerStore(OwnerHost)
	targets := ScreenshotTargets(cm, store)
	if len(targets) != 0 {
		t.Fatalf("离线设备应被剔除, got=%d", len(targets))
	}
}

// TestV2ScreenshotTargetsEmptyDeviceID 旧数据场景：设备表条目 DeviceID 为空
// （IP 键旧数据）。replaceDevice 对空 deviceID 是 no-op（防全库清空的既有纪律，
// HEAD 行为一致）→ owner store 无该设备容器 → 目标为空。修复路径在扫描回填
// （FillDeviceIDByIP 补序列号），本测试固化该现状防未来漂移。
func TestV2ScreenshotTargetsEmptyDeviceID(t *testing.T) {
	cm := config.NewManager(t.TempDir())
	_ = cm.InitDirs()
	if err := cm.SetDeployMode("v2"); err != nil {
		t.Fatalf("SetDeployMode: %v", err)
	}
	cm.SetDeviceList([]config.DeviceCache{{
		DeviceID: "", IP: "192.168.50.12", Version: "v2", State: 0,
	}})
	domains := NewContainerDomains(cm)
	domains.ReplaceAndroidListForDevice("", []config.AndroidInfo{{
		ID: "ctr3", DeviceID: "", IP: "192.168.50.12", Status: "running", IndexNum: 2,
		PortBindings: map[string][]config.PortBinding{
			"9082/tcp": {{HostIP: "192.168.50.12", HostPort: "30202"}},
		},
	}})
	store, _ := domains.ownerStore(OwnerHost)
	targets := ScreenshotTargets(cm, store)
	if len(targets) != 0 {
		t.Fatalf("旧数据（DeviceID 空）Replace 是 no-op，目标应为空, got=%d", len(targets))
	}
}

// TestV2ScreenshotTargetsMacvlanDirect v2 macvlan（myt 网络 + ContainerIP）容器即使无
// PortBindings 也必须进入截图目标集；非 macvlan 且无端口映射的容器仍应跳过。
func TestV2ScreenshotTargetsMacvlanDirect(t *testing.T) {
	cm := config.NewManager(t.TempDir())
	_ = cm.InitDirs()
	if err := cm.SetDeployMode("v2"); err != nil {
		t.Fatalf("SetDeployMode: %v", err)
	}
	cm.SetDeviceList([]config.DeviceCache{{
		DeviceID: "sn-mv", IP: "192.168.50.20", Version: "v2", State: 0,
	}})
	domains := NewContainerDomains(cm)
	domains.ReplaceAndroidListForDevice("sn-mv", []config.AndroidInfo{
		{
			ID: "ctr-mv", DeviceID: "sn-mv", IP: "192.168.50.20", Status: "running", IndexNum: 2,
			NetworkName: "myt", ContainerIP: "192.168.50.99",
		},
		{
			ID: "ctr-noports", DeviceID: "sn-mv", IP: "192.168.50.20", Status: "running", IndexNum: 3,
			NetworkName: "bridge", ContainerIP: "172.17.0.5",
		},
	})
	store, _ := domains.ownerStore(OwnerHost)
	targets := ScreenshotTargets(cm, store)
	if len(targets) != 1 {
		t.Fatalf("targets=%d want=1（macvlan 直连保留、bridge 无映射跳过）", len(targets))
	}
	if targets[0].IndexNum != 2 || targets[0].ContainerIP != "192.168.50.99" || targets[0].NetworkName != "myt" {
		t.Fatalf("macvlan 目标字段异常: %+v", targets[0])
	}
}
