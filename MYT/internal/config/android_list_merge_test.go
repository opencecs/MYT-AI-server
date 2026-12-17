package config

import (
	"testing"
	"time"
)

// TestMergeAndroidListEmptyResultDebounce REST 空结果防抖：首次空仅保留旧缓存，
// 连续 2 次空才清空（设备端接口瞬时故障返回空会误清列表，2026-11 用户报
// 「列表空一闪」根因之一）。非空结果重置计数。
func TestMergeAndroidListEmptyResultDebounce(t *testing.T) {
	m := newTestManager(t)
	seedAndroids(m, "d1", "c1", "c2")
	seedAndroids(m, "d2", "x1")

	// 第 1 次空结果（REST 路径）：保留旧缓存，其他设备不受影响
	m.MergeAndroidList([]DeviceAndroidResult{
		{DeviceID: "d1", Androids: nil},
	}, time.Now())
	if got := m.GetAndroidsByDevice("d1"); len(got) != 2 {
		t.Fatalf("首次空结果应保留旧缓存，剩 %d 个", len(got))
	}
	if got := m.GetAndroidsByDevice("d2"); len(got) != 1 {
		t.Fatalf("其他设备不受影响，剩 %d 个", len(got))
	}

	// 中间插入非空结果 → 计数清零，后面又要连续 2 次空才清
	m.MergeAndroidList([]DeviceAndroidResult{
		{DeviceID: "d1", Androids: []AndroidInfo{{ID: "c9", DeviceID: "d1", Status: "running"}}},
	}, time.Now())
	if got := m.GetAndroidsByDevice("d1"); len(got) != 1 || got[0].ID != "c9" {
		t.Fatalf("非空结果应正常覆盖: %+v", got)
	}

	// 连续第 1 次空：保留
	m.MergeAndroidList([]DeviceAndroidResult{{DeviceID: "d1", Androids: nil}}, time.Now())
	if got := m.GetAndroidsByDevice("d1"); len(got) != 1 {
		t.Fatalf("非空重置后首次空应保留，剩 %d 个", len(got))
	}

	// 连续第 2 次空：接受清空（真实 0 台落库）
	m.MergeAndroidList([]DeviceAndroidResult{{DeviceID: "d1", Androids: nil}}, time.Now())
	if got := m.GetAndroidsByDevice("d1"); len(got) != 0 {
		t.Fatalf("连续 2 次空应清空该设备缓存，剩 %d 个", len(got))
	}
	if got := m.GetAndroidsByDevice("d2"); len(got) != 1 {
		t.Fatalf("其他设备不受影响，剩 %d 个", len(got))
	}
}

// TestMergeAndroidListZeroTimeEmptyClears 快照/权威全量路径（queryStartedAt 零值）
// 空结果直接清空，不走防抖——WS snapshot 是设备端权威数据，重连后 snapshot 空=真没有。
func TestMergeAndroidListZeroTimeEmptyClears(t *testing.T) {
	m := newTestManager(t)
	seedAndroids(m, "d1", "c1", "c2")

	m.MergeAndroidList([]DeviceAndroidResult{{DeviceID: "d1", Androids: nil}}, time.Time{})
	if got := m.GetAndroidsByDevice("d1"); len(got) != 0 {
		t.Fatalf("零值 queryStartedAt 空结果应直接清空，剩 %d 个", len(got))
	}
}

// TestMergeAndroidListAllEmptyClears 所有设备连续 2 轮空结果 → 列表整体清空。
func TestMergeAndroidListAllEmptyClears(t *testing.T) {
	m := newTestManager(t)
	seedAndroids(m, "d1", "c1")
	seedAndroids(m, "d2", "x1")

	results := []DeviceAndroidResult{
		{DeviceID: "d1", Androids: nil},
		{DeviceID: "d2", Androids: nil},
	}
	m.MergeAndroidList(results, time.Now()) // 首轮：防抖保留
	if got := m.GetAndroidList(); len(got) != 2 {
		t.Fatalf("首轮全空应防抖保留，剩 %d 个", len(got))
	}
	m.MergeAndroidList(results, time.Now()) // 次轮：连续空，接受清空
	if got := m.GetAndroidList(); len(got) != 0 {
		t.Fatalf("连续两轮全空应清空列表，剩 %d 个", len(got))
	}
}

// TestGetRunningAndroidsRunnableSet 修复 2：截图目标口径放宽为可运行集合。
//
// 对齐前端 RUNNABLE_STATUSES（running/starting/restarting/resetting，paused 归一
// starting）；created/exited/dead/removing 排除；无 IP 且无端口映射的纯名称条目
// 不入选（抓不到图）。
func TestGetRunningAndroidsRunnableSet(t *testing.T) {
	m := newTestManager(t)
	list := []AndroidInfo{
		{ID: "a1", DeviceID: "d1", IP: "10.0.0.1", Status: "running"},                                                             // 入选
		{ID: "a2", DeviceID: "d1", IP: "10.0.0.1", Status: "starting"},                                                            // 入选（抖动不再剔除）
		{ID: "a3", DeviceID: "d1", IP: "10.0.0.1", Status: "restarting"},                                                          // 入选
		{ID: "a4", DeviceID: "d1", IP: "10.0.0.1", Status: "resetting"},                                                           // 入选
		{ID: "a5", DeviceID: "d1", IP: "10.0.0.1", Status: "paused"},                                                              // 入选（归一 starting）
		{ID: "a6", DeviceID: "d1", IP: "10.0.0.1", Status: "created"},                                                             // 排除（未开机）
		{ID: "a7", DeviceID: "d1", IP: "10.0.0.1", Status: "exited"},                                                              // 排除（关机）
		{ID: "a8", DeviceID: "d1", IP: "10.0.0.1", Status: "dead"},                                                                // 排除
		{ID: "a9", DeviceID: "d1", IP: "10.0.0.1", Status: "removing"},                                                            // 排除
		{ID: "a10", DeviceID: "d1", Status: "running"},                                                                            // 排除（无 IP/端口，抓不到）
		{ID: "a11", DeviceID: "d1", Status: "running", PortBindings: map[string][]PortBinding{"9082/tcp": {{HostPort: "30001"}}}}, // 入选（有端口映射）
	}
	m.MergeAndroidList([]DeviceAndroidResult{{DeviceID: "d1", Androids: list}}, time.Time{})

	got := m.GetRunningAndroids()
	ids := make(map[string]bool, len(got))
	for _, a := range got {
		ids[a.ID] = true
	}
	for _, id := range []string{"a1", "a2", "a3", "a4", "a5", "a11"} {
		if !ids[id] {
			t.Errorf("%s 应入选（可运行口径）", id)
		}
	}
	for _, id := range []string{"a6", "a7", "a8", "a9", "a10"} {
		if ids[id] {
			t.Errorf("%s 不应入选", id)
		}
	}
}

// TestMergeAndroidListSkippedDeviceOldKept WS 补丁竞态跳过的设备：旧条目保留。
// （原实现合并前先丢弃已查设备的全部旧条目，跳过即整批消失——回归防护。）
func TestMergeAndroidListSkippedDeviceOldKept(t *testing.T) {
	m := newTestManager(t)
	seedAndroids(m, "d1", "c1", "c2")
	start := time.Now()
	m.androidState.lastPatchAt["d1"] = start.Add(time.Second) // 查询发起后被补丁

	m.MergeAndroidList([]DeviceAndroidResult{{DeviceID: "d1", Androids: nil}}, start)
	if got := m.GetAndroidsByDevice("d1"); len(got) != 2 {
		t.Fatalf("跳过设备应保留旧条目，剩 %d 个: %+v", len(got), got)
	}
}

// TestMergeAndroidListMixedResults 混合批次：空结果走防抖（首轮保留）、非空结果正常覆盖。
func TestMergeAndroidListMixedResults(t *testing.T) {
	m := newTestManager(t)
	seedAndroids(m, "d1", "c1", "c2")
	seedAndroids(m, "d2", "x1")

	m.MergeAndroidList([]DeviceAndroidResult{
		{DeviceID: "d1", Androids: nil}, // 空结果 → 首轮防抖保留
		{DeviceID: "d2", Androids: []AndroidInfo{{ID: "x9", DeviceID: "d2", Status: "running"}}},
	}, time.Now())

	if got := m.GetAndroidsByDevice("d1"); len(got) != 2 {
		t.Fatalf("d1 首轮空结果应防抖保留，剩 %d 个", len(got))
	}
	if got := m.GetAndroidsByDevice("d2"); len(got) != 1 || got[0].ID != "x9" {
		t.Fatalf("d2 非空结果应正常覆盖: %+v", got)
	}

	// 次轮再空 → 连续 2 次，接受清空
	m.MergeAndroidList([]DeviceAndroidResult{
		{DeviceID: "d1", Androids: nil},
	}, time.Now())
	if got := m.GetAndroidsByDevice("d1"); len(got) != 0 {
		t.Fatalf("d1 连续 2 次空应清空，剩 %d 个", len(got))
	}
}

// TestMergeAndroidListSkipKeepsOld 竞态跳过保留旧条目：设备在查询发起后被 WS 补丁过
// 时跳过替换，旧缓存条目必须保留（原实现先丢旧条目再跳过，导致该设备整批消失）。
func TestMergeAndroidListSkipKeepsOld(t *testing.T) {
	m := newTestManager(t)
	seedAndroids(m, "d1", "c1", "c2")

	start := time.Now()
	m.mu.Lock()
	m.androidState.lastPatchAt["d1"] = start.Add(time.Second) // 查询发起后补丁
	m.mu.Unlock()

	m.MergeAndroidList([]DeviceAndroidResult{
		{DeviceID: "d1", Androids: []AndroidInfo{{ID: "stale", DeviceID: "d1", Status: "running"}}},
	}, start)
	got := m.GetAndroidsByDevice("d1")
	if len(got) != 2 {
		t.Fatalf("竞态跳过应保留旧条目（%d 个），不应引入旧快照也不应清空: %+v", len(got), got)
	}
	if got[0].ID != "c1" {
		t.Fatalf("保留的应是旧条目: %+v", got)
	}
}
