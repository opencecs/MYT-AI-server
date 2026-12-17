package sdkapi

import (
	"errors"
	"testing"

	"github.com/moyunteng/myt/internal/config"
)

// TestIsUploadUnsupportedErr 上传失败降级判定：老版本 SDK（404/405/501）或
// 8000 未启动（connection refused）降级 SSH 部署；认证失败/超时不降级。
func TestIsUploadUnsupportedErr(t *testing.T) {
	cases := []struct {
		name string
		err  error
		want bool
	}{
		{"nil", nil, false},
		{"404不支持", errors.New("设备不支持上传接口(HTTP 404)，可能为老版本 SDK: Not Found"), true},
		{"纯404", errors.New("上传SDK失败: 404 page not found"), true},
		{"405", errors.New("设备不支持上传接口(HTTP 405)"), true},
		{"8000拒绝连接", errors.New("上传SDK失败: dial tcp 192.0.2.164:8000: connect: connection refused"), true},
		{"Windows拒绝连接", errors.New("connectex: No connection could be made because the target machine actively refused it."), true},
		{"认证失败", errors.New("认证失败，请检查设备密码"), false},
		{"超时", errors.New("上传SDK失败: context deadline exceeded"), false},
	}
	for _, c := range cases {
		if got := isUploadUnsupportedErr(c.err); got != c.want {
			t.Errorf("%s: isUploadUnsupportedErr = %v, want %v", c.name, got, c.want)
		}
	}
}

func TestPerDeviceInstallLock(t *testing.T) {
	cm := config.NewManager(t.TempDir())
	_ = cm.InitDirs()
	_ = cm.SetDeployMode("v2")
	cm.SetDeviceList([]config.DeviceCache{
		{DeviceID: "sn-1", IP: "192.0.2.101", Version: "v2", State: 0},
		{DeviceID: "sn-2", IP: "192.0.2.102", Version: "v2", State: 0},
	})
	svc := NewSdkApiServiceWrapper(nil)
	svc.SetConfigManager(cm)

	if !svc.TryLockDeviceInstall("192.0.2.101") {
		t.Fatal("首台设备加锁应成功")
	}
	// 同机按序列号再次加锁必须互斥
	if svc.TryLockDeviceInstall("sn-1") {
		t.Fatal("同台设备（IP 与序列号）应互斥")
	}
	// 不同设备应可并发加锁（支持 batch 5 路并发）
	if !svc.TryLockDeviceInstall("192.0.2.102") {
		t.Fatal("不同设备应支持并发加锁")
	}
	if !svc.HasAnyDeviceInstalling([]string{"sn-1"}) {
		t.Fatal("HasAnyDeviceInstalling 应识别正在安装的设备")
	}
	svc.UnlockDeviceInstall("sn-1")
	if svc.HasAnyDeviceInstalling([]string{"192.0.2.101"}) {
		t.Fatal("解锁后不应再处于安装中")
	}
	svc.UnlockDeviceInstall("192.0.2.102")
}
