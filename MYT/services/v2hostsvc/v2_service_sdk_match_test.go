package v2hostsvc

import (
	"testing"

	"github.com/moyunteng/myt/internal/config"
	"github.com/moyunteng/myt/internal/v2host"
)

// TestMatchSuperSdkContainer 超级 SDK 容器匹配：
// 实测主机（192.0.2.164）上 myt_vpc_plugin 与 myt_sdk 都带 myt_plugin_name
// label 且容器顺序不定，「取第一个带 label 的」会错拿 vpc 插件的版本。
func TestMatchSuperSdkContainer(t *testing.T) {
	containers := []v2host.ContainerInfo{
		{Names: []string{"/myt_vpc_plugin"}, Labels: map[string]string{"myt_plugin_name": "myt_vpc_plugin", "myt_plugin_ver": "1.1.4"}},
		{Names: []string{"/myt_sdk"}, Labels: map[string]string{"myt_plugin_name": "myt_sdk", "myt_plugin_ver": "1.0"}},
		{Names: []string{"/1791883529625_8_1"}, Labels: map[string]string{"idx": "8"}},
	}

	t.Run("云端插件名精确匹配优先", func(t *testing.T) {
		c := matchSuperSdkContainer(containers, "myt_sdk")
		if c == nil || c.Labels["myt_plugin_ver"] != "1.0" {
			t.Fatalf("应匹配 myt_sdk（1.0），得到 %+v", c)
		}
	})

	t.Run("云端缺失时按myt_sdk容器名兜底", func(t *testing.T) {
		c := matchSuperSdkContainer(containers, "")
		if c == nil || c.Labels["myt_plugin_ver"] != "1.0" {
			t.Fatalf("应跳过 vpc 插件匹配 myt_sdk（1.0），得到 %+v", c)
		}
	})

	t.Run("云端匹配不到时不落回其他插件", func(t *testing.T) {
		if c := matchSuperSdkContainer(containers, "myt_not_exist"); c != nil {
			t.Fatalf("精确匹配失败应返回 nil，得到 %+v", c)
		}
	})

	t.Run("未装超级SDK时返回nil", func(t *testing.T) {
		if c := matchSuperSdkContainer(containers[:1], ""); c != nil {
			t.Fatalf("只有 vpc 插件时应返回 nil，得到 %+v", c)
		}
	})

	t.Run("无label但容器名为myt_sdk时兜底识别", func(t *testing.T) {
		c := matchSuperSdkContainer([]v2host.ContainerInfo{{ID: "id1", Names: []string{"/myt_sdk"}}}, "")
		if c == nil || c.ID != "id1" {
			t.Fatalf("应按固定容器名兜底命中 myt_sdk，得到 %+v", c)
		}
	})
}

func TestIsV2BoxHost(t *testing.T) {
	cases := []struct {
		name string
		dev  *config.DeviceCache
		want bool
	}{
		{"v2型号", &config.DeviceCache{IP: "192.0.2.10", Version: "v2"}, true},
		{"裸名空版本", &config.DeviceCache{IP: "192.0.2.11", Version: ""}, true},
		{"v1老型号", &config.DeviceCache{IP: "192.0.2.12", Version: "v1"}, true},
		{"v0型号", &config.DeviceCache{IP: "192.0.2.13", Version: "v0"}, true},
		{"v3主机排除", &config.DeviceCache{IP: "192.0.2.14", Version: "v3"}, false},
		{"无IP排除", &config.DeviceCache{IP: "", Version: "v2"}, false},
	}
	for _, tc := range cases {
		if got := isV2BoxHost(tc.dev); got != tc.want {
			t.Errorf("%s: isV2BoxHost=%v want=%v", tc.name, got, tc.want)
		}
	}
}

func TestMaybeAutoInstallV2Sdk_ImmediateFirstDeployCheck(t *testing.T) {
	cm := config.NewManager(t.TempDir())
	_ = cm.InitDirs()
	svc := NewV2ServiceWrapper(cm, nil)
	// 锁直接返回 false，确保不真正发起网络/SSH，同时可验证状态机确实进入了第 1 轮安装决策
	svc.SetDeviceInstallLocker(func(string) bool { return false }, func(string) {})

	svc.MaybeAutoInstallV2Sdk("127.0.0.1", "deploy-check")
	svc.sdkAutoMu.Lock()
	st := svc.sdkAuto["127.0.0.1"]
	round := 0
	if st != nil {
		round = st.round
	}
	svc.sdkAutoMu.Unlock()
	if round != 1 {
		t.Fatalf("deploy-check 首次应立即进入 round=1 安装决策，实际 round=%d", round)
	}
}
