package discover

import (
	"errors"
	"sync"
	"testing"
	"time"

	"github.com/moyunteng/myt/internal/config"
	"github.com/moyunteng/myt/internal/sdkapi"
)

type stubRemarkClient struct {
	mu          sync.Mutex
	getFn       func() (string, error)
	setFn       func(remark string) (string, error)
	getCalls    int
	setCalls    int
	lastSetText string
}

func (c *stubRemarkClient) GetDeviceRemark() (string, error) {
	c.mu.Lock()
	c.getCalls++
	fn := c.getFn
	c.mu.Unlock()
	if fn != nil {
		return fn()
	}
	return "", nil
}

func (c *stubRemarkClient) SetDeviceRemark(remark string) (string, error) {
	c.mu.Lock()
	c.setCalls++
	c.lastSetText = remark
	fn := c.setFn
	c.mu.Unlock()
	if fn != nil {
		return fn(remark)
	}
	return remark, nil
}

// TestDeviceNotePriorityLocalOverSDK 验证展示优先级：
// 客户端本地备注优先；本地未设置时回退展示设备 SDK 备注。
func TestDeviceNotePriorityLocalOverSDK(t *testing.T) {
	svc := newDiscoverSvcForTest(t, []config.DeviceCache{
		{DeviceID: "dev-local", IP: "192.0.2.1"},
		{DeviceID: "dev-sdk", IP: "192.0.2.2"},
		{DeviceID: "dev-empty", IP: "192.0.2.3"},
	})
	svc.configManager.SetDeviceNote("dev-local", "客户端旧备注")
	svc.configManager.SetSDKDeviceRemark("dev-local", "SDK备注")
	svc.configManager.SetSDKDeviceRemark("dev-sdk", "仅SDK备注")

	if got := svc.GetDeviceNote("dev-local"); got != "客户端旧备注" {
		t.Fatalf("dev-local 应优先展示客户端本地备注，got=%q", got)
	}
	if got := svc.GetDeviceNote("dev-sdk"); got != "仅SDK备注" {
		t.Fatalf("dev-sdk 应回退展示 SDK 备注，got=%q", got)
	}
	if got := svc.GetDeviceNote("dev-empty"); got != "" {
		t.Fatalf("dev-empty 应为空，got=%q", got)
	}

	all := svc.GetAllDeviceNotes()
	if all["dev-local"] != "客户端旧备注" || all["dev-sdk"] != "仅SDK备注" {
		t.Fatalf("GetAllDeviceNotes 合并优先级错误: %+v", all)
	}
	if _, ok := all["dev-empty"]; ok {
		t.Fatalf("GetAllDeviceNotes 不应包含空备注条目: %+v", all)
	}
}

// TestSetDeviceNoteWritesSDKAndClearsShadowingLocalNote 验证客户端写入备注走 SDK：
// 写入成功后同步更新 SDK 备注缓存，并清除该设备旧的本地备注避免继续遮挡新备注；
// 其他未编辑设备的本地备注不受影响。
func TestSetDeviceNoteWritesSDKAndClearsShadowingLocalNote(t *testing.T) {
	svc := newDiscoverSvcForTest(t, []config.DeviceCache{
		{DeviceID: "dev-1", IP: "192.0.2.202"},
		{DeviceID: "dev-2", IP: "192.0.2.203"},
	})
	svc.configManager.SetDeviceNote("dev-1", "旧本地备注")
	svc.configManager.SetDeviceNote("dev-2", "另一台本地备注")

	stub := &stubRemarkClient{}
	var gotTarget string
	svc.SetRemarkClientFactory(func(target string, _ time.Duration) DeviceRemarkClient {
		gotTarget = target
		return stub
	})

	if err := svc.SetDeviceNote("dev-1", "  新SDK备注  "); err != nil {
		t.Fatalf("SetDeviceNote failed: %v", err)
	}
	if gotTarget != "192.0.2.202" {
		t.Fatalf("local 模式应按设备 IP 调用 SDK，got=%q", gotTarget)
	}
	if stub.setCalls != 1 || stub.lastSetText != "新SDK备注" {
		t.Fatalf("SDK 调用不符: calls=%d text=%q", stub.setCalls, stub.lastSetText)
	}
	if got := svc.configManager.GetDeviceNote("dev-1"); got != "" {
		t.Fatalf("写入 SDK 成功后旧本地备注应被清空，got=%q", got)
	}
	if got := svc.GetDeviceNote("dev-1"); got != "新SDK备注" {
		t.Fatalf("写入后展示应为新 SDK 备注，got=%q", got)
	}
	if got := svc.GetDeviceNote("dev-2"); got != "另一台本地备注" {
		t.Fatalf("未编辑设备的本地备注不应受影响，got=%q", got)
	}

	// 清空备注同样走 SDK 并清空展示
	if err := svc.SetDeviceNote("dev-1", ""); err != nil {
		t.Fatalf("SetDeviceNote clear failed: %v", err)
	}
	if got := svc.GetDeviceNote("dev-1"); got != "" {
		t.Fatalf("清空后展示应为空，got=%q", got)
	}
}

// TestSetDeviceNoteFallbackLocalOnOldSDK404 验证老 SDK（无 /info/remark，返回 404）回退保存本地。
func TestSetDeviceNoteFallbackLocalOnOldSDK404(t *testing.T) {
	svc := newDiscoverSvcForTest(t, []config.DeviceCache{
		{DeviceID: "old-dev", IP: "192.0.2.100"},
	})
	svc.SetRemarkClientFactory(func(_ string, _ time.Duration) DeviceRemarkClient {
		return &stubRemarkClient{
			setFn: func(string) (string, error) {
				return "", sdkapi.ErrDeviceRemarkUnsupported
			},
		}
	})

	if err := svc.SetDeviceNote("old-dev", "老设备备注"); err != nil {
		t.Fatalf("老 SDK 404 应回退本地且不报错，got=%v", err)
	}
	if got := svc.configManager.GetDeviceNote("old-dev"); got != "老设备备注" {
		t.Fatalf("老 SDK 404 应落客户端本地备注，got=%q", got)
	}
	if got := svc.GetDeviceNote("old-dev"); got != "老设备备注" {
		t.Fatalf("回退后展示不符，got=%q", got)
	}
}

// TestSetDeviceNoteReturnsAuthOrNetworkError 验证非 404 错误（如鉴权失败/离线）原样返回且不误清旧本地备注。
func TestSetDeviceNoteReturnsAuthOrNetworkError(t *testing.T) {
	svc := newDiscoverSvcForTest(t, []config.DeviceCache{
		{DeviceID: "dev-auth", IP: "192.0.2.205"},
	})
	svc.configManager.SetDeviceNote("dev-auth", "原本地备注")
	wantErr := errors.New("设备认证失败，请先检查设备密码")
	svc.SetRemarkClientFactory(func(_ string, _ time.Duration) DeviceRemarkClient {
		return &stubRemarkClient{
			setFn: func(string) (string, error) {
				return "", wantErr
			},
		}
	})

	err := svc.SetDeviceNote("dev-auth", "新备注")
	if !errors.Is(err, wantErr) {
		t.Fatalf("应返回 SDK 错误，got=%v", err)
	}
	if got := svc.GetDeviceNote("dev-auth"); got != "原本地备注" {
		t.Fatalf("写入失败时不应覆盖原有备注，got=%q", got)
	}
}

// TestSyncDeviceRemarksAsyncPopulatesSDKRemarks 验证异步同步从 SDK 拉取备注且遵守本地优先。
func TestSyncDeviceRemarksAsyncPopulatesSDKRemarks(t *testing.T) {
	svc := newDiscoverSvcForTest(t, []config.DeviceCache{
		{DeviceID: "d1", IP: "192.0.2.201"},
		{DeviceID: "d2", IP: "192.0.2.202"},
	})
	svc.configManager.SetDeviceNote("d1", "用户本地备注")

	done := make(chan struct{}, 2)
	svc.SetRemarkClientFactory(func(target string, _ time.Duration) DeviceRemarkClient {
		return &stubRemarkClient{
			getFn: func() (string, error) {
				defer func() { done <- struct{}{} }()
				if target == "192.0.2.201" {
					return "SDK备注1", nil
				}
				return "SDK备注2", nil
			},
		}
	})

	svc.SyncDeviceRemarksAsync(true)
	for i := 0; i < 2; i++ {
		select {
		case <-done:
		case <-time.After(2 * time.Second):
			t.Fatal("等待异步同步 SDK 备注超时")
		}
	}

	// 等 goroutine 落入 configManager
	deadline := time.Now().Add(time.Second)
	for time.Now().Before(deadline) {
		if svc.GetDeviceNote("d2") == "SDK备注2" && svc.configManager.GetSDKDeviceRemark("d1") == "SDK备注1" {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}

	if got := svc.GetDeviceNote("d1"); got != "用户本地备注" {
		t.Fatalf("d1 应保持客户端本地优先，got=%q", got)
	}
	if got := svc.GetDeviceNote("d2"); got != "SDK备注2" {
		t.Fatalf("d2 未设本地备注应展示 SDK 备注，got=%q", got)
	}
}

// TestSyncDeviceRemarksAsyncDiscardsStaleResponseAfterWrite 验证异步拉取与手动写入并发竞态：
// 异步拉取发起 GET /info/remark 后、响应返回前，用户保存了新备注；陈旧拉取响应必须被丢弃，不得回覆盖新备注。
func TestSyncDeviceRemarksAsyncDiscardsStaleResponseAfterWrite(t *testing.T) {
	svc := newDiscoverSvcForTest(t, []config.DeviceCache{
		{DeviceID: "d1", IP: "192.0.2.210"},
	})

	getStarted := make(chan struct{})
	releaseGet := make(chan struct{})
	svc.SetRemarkClientFactory(func(_ string, _ time.Duration) DeviceRemarkClient {
		return &stubRemarkClient{
			getFn: func() (string, error) {
				close(getStarted)
				<-releaseGet
				return "旧SDK备注", nil
			},
			setFn: func(remark string) (string, error) {
				return remark, nil
			},
		}
	})

	// 1. 启动异步拉取，等待其进入 GetDeviceRemark（已记录旧 writeSeq）
	svc.SyncDeviceRemarksAsync(true)
	select {
	case <-getStarted:
	case <-time.After(2 * time.Second):
		t.Fatal("等待异步 GetDeviceRemark 启动超时")
	}

	// 2. 在拉取返回前保存新备注
	if err := svc.SetDeviceNote("d1", "新保存备注"); err != nil {
		t.Fatalf("SetDeviceNote failed: %v", err)
	}

	// 3. 放行陈旧的 GetDeviceRemark 响应，等待异步 worker 退出 inFlight
	close(releaseGet)
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		svc.remarkSyncMu.Lock()
		inFlight := svc.remarkInFlight["d1"]
		svc.remarkSyncMu.Unlock()
		if !inFlight {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}

	if got := svc.GetDeviceNote("d1"); got != "新保存备注" {
		t.Fatalf("陈旧异步响应回覆盖了新保存备注: got=%q, want=%q", got, "新保存备注")
	}
	if got := svc.configManager.GetSDKDeviceRemark("d1"); got != "新保存备注" {
		t.Fatalf("SDK 备注缓存被陈旧响应覆盖: got=%q, want=%q", got, "新保存备注")
	}
}
