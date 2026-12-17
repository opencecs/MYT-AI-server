package devicesvc

// device_service_test.go — RefreshDeviceInfo（设备详情弹窗主动拉取）的行为测试：
// 标识解析（deviceID/IP 双键）、local 模式直连路径、public/v2 降级路径。

import (
	"errors"
	"testing"

	"github.com/moyunteng/myt/internal/config"
	"github.com/moyunteng/myt/internal/sdkapi"
)

func newDetailWrapperForTest(t *testing.T) *DeviceDetailServiceWrapper {
	t.Helper()
	cm := config.NewManager(t.TempDir())
	if err := cm.InitDirs(); err != nil {
		t.Fatal(err)
	}
	cm.UpsertDevice(config.DeviceCache{DeviceID: "dev1", IP: "10.0.0.1"})
	w := &DeviceDetailServiceWrapper{cm: cm}
	return w
}

func TestResolveDeviceIdent(t *testing.T) {
	w := newDetailWrapperForTest(t)

	// 按 deviceID 查
	if id, ip := w.resolveDeviceIdent("dev1"); id != "dev1" || ip != "10.0.0.1" {
		t.Fatalf("deviceID 解析错误: id=%s ip=%s", id, ip)
	}
	// 按 IP 查
	if id, ip := w.resolveDeviceIdent("10.0.0.1"); id != "dev1" || ip != "10.0.0.1" {
		t.Fatalf("IP 解析错误: id=%s ip=%s", id, ip)
	}
	// 未入库：原样作为 IP 处理（未入库设备直连场景）
	if id, ip := w.resolveDeviceIdent("10.9.9.9"); id != "" || ip != "10.9.9.9" {
		t.Fatalf("未知标识应原样作为 IP: id=%s ip=%s", id, ip)
	}
}

func TestRefreshDeviceInfoNonLocalFallsBackToSDK(t *testing.T) {
	// public 模式：不走 FetchDeviceInfo（无局域网直连），降级 SDK 网关查询。
	// sdkApiSvc 未注入时返回明确错误（防御性）；注入后的查询路径由
	// SdkApiServiceWrapper.GetDeviceInfo 自测覆盖，这里只验证分流决策。
	w := newDetailWrapperForTest(t)
	if err := w.cm.SetDeployMode("public"); err != nil {
		t.Fatal(err)
	}
	if _, err := w.RefreshDeviceInfo("dev1"); err == nil {
		t.Fatal("public 模式且未注入 SDK 服务应返回错误")
	}
}

type fakePublicDeviceInfoSource struct {
	savedID  string
	savedIP  string
	savedPwd string
	validPwd string
	gotIdent string
}

func (f *fakePublicDeviceInfoSource) GetDeviceInfo(ident string) (*sdkapi.DeviceInfo, error) {
	f.gotIdent = ident
	if f.savedPwd != f.validPwd {
		return nil, errors.New("HTTP 401: Authentication Failed")
	}
	return &sdkapi.DeviceInfo{DeviceID: ident}, nil
}

func (f *fakePublicDeviceInfoSource) GetDevicePassword(ident string) string {
	return f.savedPwd
}

func (f *fakePublicDeviceInfoSource) UpdateDevicePassword(deviceID, deviceIP, password string) error {
	f.savedID = deviceID
	f.savedIP = deviceIP
	f.savedPwd = password
	return nil
}

func (f *fakePublicDeviceInfoSource) UpdateDevicePasswordForIP(deviceIP, password string) error {
	return f.UpdateDevicePassword("", deviceIP, password)
}

func TestVerifyDeviceAuthPublicMode(t *testing.T) {
	cm := config.NewManager(t.TempDir())
	if err := cm.InitDirs(); err != nil {
		t.Fatal(err)
	}
	if err := cm.SetDeployMode("public"); err != nil {
		t.Fatal(err)
	}
	cm.UpsertDevice(config.DeviceCache{DeviceID: "rccf71e4c5ff", IP: "", State: 2})

	fakeSDK := &fakePublicDeviceInfoSource{validPwd: "correct-8000-pwd"}
	var resolvedID, resolvedIP string
	w := &DeviceDetailServiceWrapper{
		cm:        cm,
		sdkApiSvc: fakeSDK,
		onAuthResolved: func(deviceID, deviceIP string) {
			resolvedID = deviceID
			resolvedIP = deviceIP
		},
	}

	// 1. 密码错误：返回 false，保持 State=2，且回滚已保存密码（不把错误密码落盘）
	if ok := w.VerifyDeviceAuth("rccf71e4c5ff", "", "wrong-pwd"); ok {
		t.Fatal("密码错误时 VerifyDeviceAuth 应返回 false")
	}
	if fakeSDK.savedID != "rccf71e4c5ff" || fakeSDK.gotIdent != "rccf71e4c5ff" {
		t.Fatalf("应按 deviceID 保存并查询，实际 savedID=%q gotIdent=%q", fakeSDK.savedID, fakeSDK.gotIdent)
	}
	if fakeSDK.savedPwd != "" {
		t.Fatalf("密码错误后应回滚到原密码（空），实际 savedPwd=%q", fakeSDK.savedPwd)
	}
	if dev := cm.GetDevice("rccf71e4c5ff"); dev == nil || dev.State != 2 {
		t.Fatalf("认证失败应保持 State=2，实际 %+v", dev)
	}

	// 2. 密码正确：返回 true，State 恢复 0，并触发 onAuthResolved
	if ok := w.VerifyDeviceAuth("rccf71e4c5ff", "", "correct-8000-pwd"); !ok {
		t.Fatal("密码正确时 VerifyDeviceAuth 应返回 true")
	}
	if dev := cm.GetDevice("rccf71e4c5ff"); dev == nil || dev.State != 0 {
		t.Fatalf("认证成功应恢复 State=0，实际 %+v", dev)
	}
	if resolvedID != "rccf71e4c5ff" || resolvedIP != "" {
		t.Fatalf("onAuthResolved 参数错误: id=%q ip=%q", resolvedID, resolvedIP)
	}
}
