package config

import (
	"testing"
	"time"
)

func TestPatchAndroidStatus_MatchesByIDOrName(t *testing.T) {
	m := newTestManager(t)
	m.SetAndroidList([]AndroidInfo{
		{ID: "e55611a4e2f593ad", Name: "1796621766753_1_1", DeviceID: "d1", IP: "192.0.2.201", IndexNum: 1, Status: "starting"},
	})

	// 老 SDK boot 事件携带容器名时也能命中
	if hit, _ := m.PatchAndroidStatus("d1", "1796621766753_1_1", "running"); !hit {
		t.Fatal("应兼容按容器名匹配 PatchAndroidStatus")
	}
	if got := m.GetAndroidsByDevice("d1")[0].Status; got != "running" {
		t.Fatalf("状态应更新为 running，实际 %q", got)
	}
}

func TestPatchAndroidName_AndStatsFallbackGuard(t *testing.T) {
	m := newTestManager(t)
	m.SetAndroidList([]AndroidInfo{
		{ID: "c1", Name: "old_name", DeviceID: "d1", IP: "192.0.2.201", IndexNum: 1, Status: "starting"},
	})

	// 1. 原地改名
	if !m.PatchAndroidName("d1", "c1", "new_name") {
		t.Fatal("PatchAndroidName 应命中并更新")
	}
	if got := m.GetAndroidsByDevice("d1")[0].Name; got != "new_name" {
		t.Fatalf("改名后应为 new_name，实际 %q", got)
	}

	// 2. 刚收到实时补丁（3 秒保护窗内），stats.Status 不得覆盖实时状态
	hit, changed := m.PatchAndroidStats("d1", []AndroidStatsPatch{
		{ContainerID: "c1", Name: "new_name", Status: "running", CPUUsage: 10},
	})
	if hit != 1 || changed {
		t.Fatalf("3 秒保护窗内 stats.Status 不应覆盖: hit=%d changed=%v", hit, changed)
	}
	if got := m.GetAndroidsByDevice("d1")[0].Status; got != "starting" {
		t.Fatalf("保护窗内状态应保持 starting，实际 %q", got)
	}

	// 3. 超过 3 秒保护窗后，stats.Status 权威兜底纠偏生效
	m.mu.Lock()
	m.androidState.lastPatchAt["d1"] = time.Now().Add(-4 * time.Second)
	m.mu.Unlock()
	hit, changed = m.PatchAndroidStats("d1", []AndroidStatsPatch{
		{ContainerID: "c1", Name: "renamed_via_stats", Status: "running", CPUUsage: 20},
	})
	if hit != 1 || !changed {
		t.Fatalf("超过保护窗后 stats 应兜底同步状态和名称: hit=%d changed=%v", hit, changed)
	}
	got := m.GetAndroidsByDevice("d1")[0]
	if got.Status != "running" || got.Name != "renamed_via_stats" {
		t.Fatalf("期望 running/renamed_via_stats，实际 %s/%s", got.Status, got.Name)
	}
}
