package config

import (
	"testing"
	"time"
)

func newTestManager(t *testing.T) *Manager {
	t.Helper()
	dir := t.TempDir()
	m := NewManager(dir)
	if err := m.InitDirs(); err != nil {
		t.Fatal(err)
	}
	return m
}

func seedAndroids(m *Manager, deviceID string, ids ...string) {
	list := make([]AndroidInfo, 0, len(ids))
	for _, id := range ids {
		list = append(list, AndroidInfo{ID: id, DeviceID: deviceID, Status: "running", CPUUsage: 1})
	}
	m.MergeAndroidList([]DeviceAndroidResult{{DeviceID: deviceID, Androids: list}}, time.Time{})
}

func TestPatchAndroidStatus(t *testing.T) {
	m := newTestManager(t)
	seedAndroids(m, "d1", "c1", "c2")

	// seedAndroids 构造的是纯名称条目（无 IP/端口）：命中且应标记缺地址
	hit, missingAddr := m.PatchAndroidStatus("d1", "c1", "stopped")
	if !hit || !missingAddr {
		t.Fatalf("c1 应命中且缺地址: hit=%v missingAddr=%v", hit, missingAddr)
	}
	got := m.GetAndroidsByDevice("d1")
	if len(got) != 2 || got[0].Status != "stopped" || got[1].Status != "running" {
		t.Fatalf("补丁后状态错误: %+v", got)
	}

	// 有地址条目：missingAddr=false
	m.MergeAndroidList([]DeviceAndroidResult{{DeviceID: "d0", Androids: []AndroidInfo{
		{ID: "c0", DeviceID: "d0", Status: "running", IP: "10.0.0.9"},
	}}}, time.Time{})
	if hit, missingAddr := m.PatchAndroidStatus("d0", "c0", "running"); !hit || missingAddr {
		t.Fatalf("有地址条目不应标记 missingAddr: hit=%v missingAddr=%v", hit, missingAddr)
	}

	// 未命中：容器 ID 不存在
	if hit, _ := m.PatchAndroidStatus("d1", "c999", "stopped"); hit {
		t.Fatal("c999 不应命中")
	}
	// 未命中：设备 ID 不匹配
	if hit, _ := m.PatchAndroidStatus("d2", "c1", "stopped"); hit {
		t.Fatal("其他设备的 c1 不应命中")
	}

	// 缺地址条目（纯名称+状态入缓存）：missingAddr=true
	m.MergeAndroidList([]DeviceAndroidResult{{DeviceID: "d3", Androids: []AndroidInfo{
		{ID: "c3", DeviceID: "d3", Status: "running"}, // 无 IP/PortBindings/ContainerIP
	}}}, time.Time{})
	if hit, missingAddr := m.PatchAndroidStatus("d3", "c3", "running"); !hit || !missingAddr {
		t.Fatalf("缺地址条目应标记 missingAddr: hit=%v missingAddr=%v", hit, missingAddr)
	}

	// 其他设备的数据不受影响
	seedAndroids(m, "d2", "x1")
	m.PatchAndroidStatus("d1", "c1", "starting")
	if m.GetAndroidsByDevice("d2")[0].Status != "running" {
		t.Fatal("d2 数据不应被 d1 的补丁影响")
	}
}

func TestPatchAndroidStats(t *testing.T) {
	m := newTestManager(t)
	seedAndroids(m, "d1", "c1", "c2")

	patches := []AndroidStatsPatch{
		{ContainerID: "c1", CPUUsage: 12.5, MemUsage: 100, DiskUsage: 200},
		{ContainerID: "c999", CPUUsage: 9}, // 不存在：忽略
	}
	hit, tagsChanged := m.PatchAndroidStats("d1", patches)
	if hit != 1 {
		t.Fatalf("应命中 1 个，得到 %d", hit)
	}
	if tagsChanged {
		t.Fatal("未带 tags 的补丁不应报告标签变化")
	}
	got := m.GetAndroidsByDevice("d1")
	if got[0].CPUUsage != 12.5 || got[0].MemUsage != 100 || got[0].DiskUsage != 200 {
		t.Fatalf("c1 stats 未更新: %+v", got[0])
	}
	if got[1].CPUUsage != 1 {
		t.Fatalf("c2 不应被更新: %+v", got[1])
	}

	// 空补丁
	if hit, tagsChanged := m.PatchAndroidStats("d1", nil); hit != 0 || tagsChanged {
		t.Fatal("空补丁应返回 0, false")
	}
}

// TestPatchAndroidStatsTagsChanged 验证 tagsChanged 判定：
// 仅数值变化不报告标签变化（静默更新，缓存照写）；
// 标签从无到有 / 内容变化 / 与缓存相同，分别对应 true / true / false。
func TestPatchAndroidStatsTagsChanged(t *testing.T) {
	m := newTestManager(t)
	seedAndroids(m, "d1", "c1", "c2")

	// 1) 首次带标签（缓存 tags 为 nil）：数值变化 + 标签从无到有 → tagsChanged=true
	hit, tagsChanged := m.PatchAndroidStats("d1", []AndroidStatsPatch{
		{ContainerID: "c1", CPUUsage: 30, Tags: []string{"游戏"}},
	})
	if hit != 1 || !tagsChanged {
		t.Fatalf("标签从 nil 到有应报告变化: hit=%d tagsChanged=%v", hit, tagsChanged)
	}
	if got := m.GetAndroidsByDevice("d1"); got[0].CPUUsage != 30 || len(got[0].Tags) != 1 || got[0].Tags[0] != "游戏" {
		t.Fatalf("c1 数值+标签未更新: %+v", got[0])
	}

	// 2) 标签与缓存相同、仅数值变化：静默更新（tagsChanged=false，数值照写）
	hit, tagsChanged = m.PatchAndroidStats("d1", []AndroidStatsPatch{
		{ContainerID: "c1", CPUUsage: 40, MemUsage: 500, Tags: []string{"游戏"}},
	})
	if hit != 1 || tagsChanged {
		t.Fatalf("相同标签不应报告变化: hit=%d tagsChanged=%v", hit, tagsChanged)
	}
	if got := m.GetAndroidsByDevice("d1"); got[0].CPUUsage != 40 || got[0].MemUsage != 500 {
		t.Fatalf("数值未静默更新: %+v", got[0])
	}

	// 3) 标签内容变化（增删项/改项）→ tagsChanged=true
	hit, tagsChanged = m.PatchAndroidStats("d1", []AndroidStatsPatch{
		{ContainerID: "c1", CPUUsage: 50, Tags: []string{"游戏", "测试"}},
	})
	if hit != 1 || !tagsChanged {
		t.Fatalf("标签内容变化应报告变化: hit=%d tagsChanged=%v", hit, tagsChanged)
	}

	// 4) 权威覆盖为空数组（该容器无标签）→ 与非空缓存不同 → tagsChanged=true
	hit, tagsChanged = m.PatchAndroidStats("d1", []AndroidStatsPatch{
		{ContainerID: "c1", CPUUsage: 60, Tags: []string{}},
	})
	if hit != 1 || !tagsChanged {
		t.Fatalf("标签清空应报告变化: hit=%d tagsChanged=%v", hit, tagsChanged)
	}

	// 5) 空数组且缓存也为空数组：语义一致（都是「无标签」）→ 不报告变化
	hit, tagsChanged = m.PatchAndroidStats("d1", []AndroidStatsPatch{
		{ContainerID: "c1", CPUUsage: 70, Tags: []string{}},
	})
	if hit != 1 || tagsChanged {
		t.Fatalf("空数组与空数组应视为未变化: hit=%d tagsChanged=%v", hit, tagsChanged)
	}

	// 6) nil tags：本帧未带，不覆盖缓存、不报告变化（老设备帧语义）
	hit, tagsChanged = m.PatchAndroidStats("d1", []AndroidStatsPatch{
		{ContainerID: "c1", CPUUsage: 80},
	})
	if hit != 1 || tagsChanged {
		t.Fatalf("nil tags 不应覆盖/报告变化: hit=%d tagsChanged=%v", hit, tagsChanged)
	}
	if got := m.GetAndroidsByDevice("d1"); got[0].Tags == nil || len(got[0].Tags) != 0 {
		t.Fatalf("nil tags 不应把缓存的空数组覆盖回 nil: %+v", got[0].Tags)
	}

	// 7) 不同容器的标签变化不影响整体判定之外的其他容器
	seedAndroids(m, "d1", "c1", "c2")
	hit, tagsChanged = m.PatchAndroidStats("d1", []AndroidStatsPatch{
		{ContainerID: "c2", CPUUsage: 5, Tags: []string{"新标签"}},
	})
	if hit != 1 || !tagsChanged {
		t.Fatalf("c2 标签变化应报告: hit=%d tagsChanged=%v", hit, tagsChanged)
	}
}

func TestRemoveAndroidByContainer(t *testing.T) {
	m := newTestManager(t)
	seedAndroids(m, "d1", "c1", "c2", "c3")

	if !m.RemoveAndroidByContainer("d1", "c2") {
		t.Fatal("c2 应命中移除")
	}
	got := m.GetAndroidsByDevice("d1")
	if len(got) != 2 {
		t.Fatalf("移除后应剩 2 个，得到 %d", len(got))
	}
	for _, a := range got {
		if a.ID == "c2" {
			t.Fatal("c2 不应存在")
		}
	}

	// 二次移除：不命中
	if m.RemoveAndroidByContainer("d1", "c2") {
		t.Fatal("已移除的容器不应再命中")
	}
	// 其他设备不受影响
	seedAndroids(m, "d2", "c2")
	m.RemoveAndroidByContainer("d1", "c2")
	if len(m.GetAndroidsByDevice("d2")) != 1 {
		t.Fatal("d2 的 c2 不应被 d1 的移除影响")
	}
}

func TestRemoveAndroidsByDevice(t *testing.T) {
	m := newTestManager(t)
	seedAndroids(m, "d1", "c1", "c2")
	seedAndroids(m, "d2", "x1")

	// 多设备场景：只清 d1，d2 保留
	if n := m.RemoveAndroidsByDevice("d1"); n != 2 {
		t.Fatalf("应移除 2 个，得到 %d", n)
	}
	if got := m.GetAndroidsByDevice("d1"); len(got) != 0 {
		t.Fatalf("d1 应被清空，剩 %d 个", len(got))
	}
	if got := m.GetAndroidsByDevice("d2"); len(got) != 1 {
		t.Fatalf("d2 不应被影响，剩 %d 个", len(got))
	}

	// 幂等：重复清已空的设备返回 0
	if n := m.RemoveAndroidsByDevice("d1"); n != 0 {
		t.Fatalf("重复清应返回 0，得到 %d", n)
	}
	// 未存在过的设备：返回 0
	if n := m.RemoveAndroidsByDevice("nope"); n != 0 {
		t.Fatalf("不存在设备应返回 0，得到 %d", n)
	}

	// 清最后一个设备：列表允许变空（显式移除路径）
	if n := m.RemoveAndroidsByDevice("d2"); n != 1 {
		t.Fatalf("应移除 1 个，得到 %d", n)
	}
	if all := m.GetAndroidList(); len(all) != 0 {
		t.Fatalf("清空后列表应为空，剩 %d 个", len(all))
	}
}
