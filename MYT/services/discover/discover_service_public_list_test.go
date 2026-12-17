package discover

import (
	"fmt"
	"testing"
	"time"

	"github.com/moyunteng/myt/internal/cloudapi"
	"github.com/moyunteng/myt/internal/config"
)

func newPublicEmptyTestService(t *testing.T) *DiscoverServiceWrapper {
	t.Helper()
	cm := config.NewManager(t.TempDir())
	if err := cm.InitDirs(); err != nil {
		t.Fatalf("初始化配置目录失败: %v", err)
	}
	if err := cm.SetDeployMode("public"); err != nil {
		t.Fatalf("设置公网模式失败: %v", err)
	}
	cm.SetDeviceList([]config.DeviceCache{{DeviceID: "pub1"}})
	return NewDiscoverServiceWrapper(nil, cm)
}

func TestPublicEmptyResultGuard(t *testing.T) {
	svc := newPublicEmptyTestService(t)
	if svc.applyPublicEmptyResult(0) || len(svc.configManager.GetDeviceList()) != 1 {
		t.Fatal("单次空结果应保留旧列表")
	}
	if !svc.applyPublicEmptyResult(0) || len(svc.configManager.GetDeviceList()) != 0 {
		t.Fatal("同代际连续两次空结果应清空列表")
	}
}

func TestPublicEmptyResultResets(t *testing.T) {
	t.Run("非空结果重置", func(t *testing.T) {
		svc := newPublicEmptyTestService(t)
		responses := fakePublicGatewayResponses(t, `{"devices":[],"total":0}`,
			`{"devices":[{"device_id":"pub1","online":false}],"total":1}`,
			`{"devices":[],"total":0}`)
		discoverPublicFromCloud(t, svc, responses)
		if len(svc.configManager.GetDeviceList()) != 1 {
			t.Fatal("首次空结果应保留旧列表")
		}
		discoverPublicFromCloud(t, svc, responses)
		discoverPublicFromCloud(t, svc, responses)
		if svc.configManager.GetDevice("pub1") == nil || len(svc.configManager.GetDeviceList()) != 1 {
			t.Fatal("非空结果后的首次空结果不应清空列表")
		}
	})
	t.Run("失败结果重置", func(t *testing.T) {
		svc := newPublicEmptyTestService(t)
		responses := fakePublicGatewayResponses(t, `{"devices":[],"total":0}`, "", `{"devices":[],"total":0}`)
		discoverPublicFromCloud(t, svc, responses)
		if err := svc.discoverFromCloud(time.Now(), 0); err == nil {
			t.Fatal("网关错误响应应返回失败")
		}
		discoverPublicFromCloud(t, svc, responses)
		if svc.configManager.GetDevice("pub1") == nil || len(svc.configManager.GetDeviceList()) != 1 {
			t.Fatal("失败后的首次空结果不应清空列表")
		}
	})
	t.Run("模式切换重置", func(t *testing.T) {
		svc := newPublicEmptyTestService(t)
		svc.applyPublicEmptyResult(0)
		svc.BumpGeneration()
		if err := svc.configManager.SetDeployMode("local"); err != nil {
			t.Fatal(err)
		}
		svc.configManager.SetDeviceList([]config.DeviceCache{{DeviceID: "local1"}})
		if svc.applyPublicEmptyResult(0) || svc.configManager.GetDevice("local1") == nil {
			t.Fatal("旧代际空结果不应删除新模式设备")
		}
	})
}

func TestDiscoverFromCloudConsecutiveEmptyResults(t *testing.T) {
	svc := newPublicEmptyTestService(t)
	responses := fakePublicGatewayResponses(t, `{"devices":[],"total":0}`, `{"devices":[],"total":0}`)
	discoverPublicFromCloud(t, svc, responses)
	if len(svc.configManager.GetDeviceList()) != 1 {
		t.Fatal("真实发现入口的首次空结果应保留旧列表")
	}
	discoverPublicFromCloud(t, svc, responses)
	if len(svc.configManager.GetDeviceList()) != 0 {
		t.Fatal("真实发现入口的连续第二次空结果应清空列表")
	}
}

type fakePublicGateway struct {
	t         *testing.T
	responses []string
	index     int
}

func (f *fakePublicGateway) list() ([]cloudapi.GatewayDevice, int, error) {
	f.t.Helper()
	if f.index >= len(f.responses) {
		f.t.Fatalf("公网网关请求次数超出预设响应数 %d", len(f.responses))
	}
	body := f.responses[f.index]
	f.index++
	switch body {
	case `{"devices":[],"total":0}`:
		return nil, 0, nil
	case `{"devices":[{"device_id":"pub1","online":false}],"total":1}`:
		return []cloudapi.GatewayDevice{{DeviceID: "pub1"}}, 1, nil
	default:
		return nil, 0, fmt.Errorf("临时网关故障")
	}
}

func fakePublicGatewayResponses(t *testing.T, responses ...string) *fakePublicGateway {
	t.Helper()
	return &fakePublicGateway{t: t, responses: responses}
}

func discoverPublicFromCloud(t *testing.T, svc *DiscoverServiceWrapper, gateway *fakePublicGateway) {
	t.Helper()
	sdkSvc := newStubCloudAccess()
	client := sdkSvc.CloudClient()
	client.SetTokenFn(func() (string, error) { return "test-token", nil })
	svc.SetSdkApiService(sdkSvc)
	restore := client.SetListDevicesForTest(gateway.list)
	t.Cleanup(restore)
	before := gateway.index
	if err := svc.discoverFromCloud(time.Now(), 0); err != nil {
		t.Fatalf("公网发现入口应成功: %v", err)
	}
	if gateway.index != before+1 {
		t.Fatalf("每轮应请求一次公网列表，实际请求 %d 次", gateway.index-before)
	}
}

// TestBuildPublicDeviceListPreservesMetrics 阶段1 全量替换必须保留旧条目的指标字段。
// 30s 轮询 SetDeviceList 裸替换若抹掉磁盘/内存（WS system/stats 20s 写回），
// 存储条会在「替换清零 ↔ stats 回填」间循环闪烁（公网模式实测现象）。
func TestBuildPublicDeviceListPreservesMetrics(t *testing.T) {
	old := []config.DeviceCache{
		{
			DeviceID: "pub1", DeviceType: "r1q", State: 1, Order: 3,
			DiskUsed: 100, DiskTotal: 400, MemUsed: 5, MemTotal: 16, BindStatus: 1,
		},
	}
	candidates := []cloudapi.GatewayDevice{{DeviceID: "pub1", Online: true}, {DeviceID: "pub2", Online: true}}

	got := buildPublicDeviceList(candidates, old)

	if len(got) != 2 {
		t.Fatalf("应返回 2 台，实际 %d", len(got))
	}
	byID := map[string]config.DeviceCache{}
	for _, d := range got {
		byID[d.DeviceID] = d
	}

	// pub1：指标/型号/勾选/状态全部保留，身份字段按公网约定覆盖
	p1 := byID["pub1"]
	if p1.DiskUsed != 100 || p1.DiskTotal != 400 || p1.MemUsed != 5 || p1.MemTotal != 16 || p1.BindStatus != 1 {
		t.Errorf("pub1 指标字段被抹掉：disk=%d/%d mem=%d/%d bind=%d", p1.DiskUsed, p1.DiskTotal, p1.MemUsed, p1.MemTotal, p1.BindStatus)
	}
	if p1.DeviceType != "r1q" || p1.Order != 3 || p1.State != 1 {
		t.Errorf("pub1 型号/勾选/状态未保留：type=%s order=%d state=%d", p1.DeviceType, p1.Order, p1.State)
	}
	if p1.IP != "" || p1.DeviceName != "pub1" || p1.Version != "" {
		t.Errorf("pub1 身份字段未按公网约定覆盖：ip=%q name=%q ver=%q", p1.IP, p1.DeviceName, p1.Version)
	}

	// pub2：新设备零值起步（型号留空由阶段2补全），不得带出旧值
	p2 := byID["pub2"]
	if p2.DeviceType != "" || p2.DiskUsed != 0 || p2.MemUsed != 0 || p2.Order != 0 {
		t.Errorf("pub2 新设备应零值起步：type=%q disk=%d mem=%d order=%d", p2.DeviceType, p2.DiskUsed, p2.MemUsed, p2.Order)
	}
}

// TestBuildPublicDeviceListDropsRemoved 网关列表中已不存在的设备不保留（下架设备不出现在新列表）。
func TestBuildPublicDeviceListDropsRemoved(t *testing.T) {
	old := []config.DeviceCache{
		{DeviceID: "pub1", DiskUsed: 100},
		{DeviceID: "gone", DiskUsed: 50},
	}
	got := buildPublicDeviceList([]cloudapi.GatewayDevice{{DeviceID: "pub1", Online: true}}, old)
	if len(got) != 1 || got[0].DeviceID != "pub1" {
		t.Fatalf("已下架设备应被移除，实际 %v", got)
	}
}

// TestBuildPublicDeviceListKeepsOfflineKnownDevice 网关 online=false 只表示设备侧此刻断连，
// 不等于下架：已在列表中的设备必须保留（State 置离线），否则一次网关抖动就把设备从列表抹掉，
// 5s 后落档写盘，用户看到设备消失。
func TestBuildPublicDeviceListKeepsOfflineKnownDevice(t *testing.T) {
	old := []config.DeviceCache{
		{DeviceID: "pub1", State: 0, DeviceType: "r1q", DiskUsed: 100, Order: 2},
	}
	got := buildPublicDeviceList([]cloudapi.GatewayDevice{{DeviceID: "pub1", Online: false}}, old)

	if len(got) != 1 || got[0].DeviceID != "pub1" {
		t.Fatalf("网关标记离线的已知设备应保留，实际 %v", got)
	}
	if got[0].State != 1 {
		t.Errorf("离线设备 State 应置 1，实际 %d", got[0].State)
	}
	// 型号/勾选/指标不因离线丢失
	if got[0].DeviceType != "r1q" || got[0].Order != 2 || got[0].DiskUsed != 100 {
		t.Errorf("离线设备的型号/勾选/指标不应丢失：type=%q order=%d disk=%d",
			got[0].DeviceType, got[0].Order, got[0].DiskUsed)
	}
}

// TestBuildPublicDeviceListSkipsOfflineUnknownDevice 从未进过列表的设备即使网关返回
// online=false 也不新增（避免把账号下长期离线设备灌进列表）。
func TestBuildPublicDeviceListSkipsOfflineUnknownDevice(t *testing.T) {
	got := buildPublicDeviceList([]cloudapi.GatewayDevice{
		{DeviceID: "online-new", Online: true},
		{DeviceID: "offline-new", Online: false},
	}, nil)

	if len(got) != 1 || got[0].DeviceID != "online-new" {
		t.Fatalf("离线新设备不应入列，实际 %v", got)
	}
}

// stubCloudAccess 测试桩：单一 Client 实例（CloudClient 重复调用须返回同一份，
// 与生产 SdkApiServiceWrapper.cloudClient 语义一致，否则 SetListDevicesForTest
// 注入的测试替身会丢失）。
type stubCloudAccess struct{ client *cloudapi.Client }

func newStubCloudAccess() *stubCloudAccess {
	c := cloudapi.NewClient()
	c.SetTokenFn(func() (string, error) { return "test-token", nil })
	return &stubCloudAccess{client: c}
}

func (s *stubCloudAccess) EnsureCloudLogin() error                  { return nil }
func (s *stubCloudAccess) CloudClient() *cloudapi.Client            { return s.client }
func (s *stubCloudAccess) GetDevicePassword(deviceID string) string { return "" }

func TestPublicListDeterministicOrderAndGatewayOffline(t *testing.T) {
	old := []config.DeviceCache{
		{DeviceID: "dev-b", DeviceType: "r1q", Version: "v244", State: 0},
	}
	gw := []cloudapi.GatewayDevice{
		{DeviceID: "dev-c", Online: true},
		{DeviceID: "dev-b", Online: false},
		{DeviceID: "dev-a", Online: true},
	}
	got := buildPublicDeviceList(gw, old)
	if len(got) != 3 {
		t.Fatalf("期望 3 台，实际 %d", len(got))
	}
	if got[0].DeviceID != "dev-a" || got[1].DeviceID != "dev-b" || got[2].DeviceID != "dev-c" {
		t.Fatalf("公网列表应按 DeviceID 稳定升序，实际顺序: %s, %s, %s", got[0].DeviceID, got[1].DeviceID, got[2].DeviceID)
	}
	if got[0].GatewayOffline || !got[1].GatewayOffline || got[2].GatewayOffline {
		t.Fatalf("GatewayOffline 标记错误: a=%v b=%v c=%v", got[0].GatewayOffline, got[1].GatewayOffline, got[2].GatewayOffline)
	}
	if got[1].Version != "v244" {
		t.Fatalf("已有公网设备的 Version 不应被轮询清空，实际 %q", got[1].Version)
	}
}

func TestPublicNoChangeAutoPollSkipsNotify(t *testing.T) {
	svc := newPublicEmptyTestService(t)
	svc.configManager.SetDeviceList([]config.DeviceCache{{DeviceID: "pub1", DeviceName: "pub1", DeviceType: "r1q", State: 0}})
	sdkSvc := newStubCloudAccess()
	restore := sdkSvc.CloudClient().SetListDevicesForTest(func() ([]cloudapi.GatewayDevice, int, error) {
		return []cloudapi.GatewayDevice{{DeviceID: "pub1", Online: true}}, 1, nil
	})
	t.Cleanup(restore)
	svc.SetSdkApiService(sdkSvc)

	notifyCount := 0
	svc.SetOnDeviceListUpdated(func() { notifyCount++ })

	// 同代际第 1 轮（firstForGen=true）：必须触发一次推送以解除切模式加载态
	if err := svc.discoverFromCloudWithOpts(time.Now(), 0, false); err != nil {
		t.Fatal(err)
	}
	if notifyCount != 1 {
		t.Fatalf("代际首轮应通知 1 次，实际 %d", notifyCount)
	}
	// 同代际第 2 轮自动轮询且列表无任何变化：跳过冗余推送与容器刷新
	if err := svc.discoverFromCloudWithOpts(time.Now(), 0, false); err != nil {
		t.Fatal(err)
	}
	if notifyCount != 1 {
		t.Fatalf("无变化自动轮询不应重复通知，实际 %d", notifyCount)
	}
	// 手动刷新：强制通知一次
	if err := svc.discoverFromCloudWithOpts(time.Now(), 0, true); err != nil {
		t.Fatal(err)
	}
	if notifyCount != 2 {
		t.Fatalf("手动刷新应通知（计数=2），实际 %d", notifyCount)
	}
}
