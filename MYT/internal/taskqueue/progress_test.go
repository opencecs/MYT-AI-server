package taskqueue

import (
	"context"
	"errors"
	"testing"
)

func TestRecomputeProgressFromDevicesSingleAndMulti(t *testing.T) {
	// 单设备（如 romZipPull / superSdkInstall / iscsiMount）：CurrentProgress 自动同步到任务 Progress
	single := &Task{
		ID:        "t-single",
		Type:      "superSdkInstall",
		Status:    StatusRunning,
		Total:     1,
		DeviceIps: []string{"192.168.1.101"},
	}
	q := NewQueue(nil)
	q.executor.updateDeviceProgress(single, "192.168.1.101", DeviceProgress{
		Total:           1,
		Stage:           "拉取镜像",
		CurrentProgress: 55,
	})
	if single.Progress != 55 {
		t.Fatalf("expected single-device task progress 55, got %d", single.Progress)
	}

	// 多设备（如 firmwareFlash，共 4 台，2 台已推 60%，2 台未启动）：任务 Progress 应为 (60+60+0+0)/4 = 30
	multi := &Task{
		ID:        "t-multi",
		Type:      "firmwareFlash",
		Status:    StatusRunning,
		Total:     4,
		DeviceIps: []string{"10.0.0.1", "10.0.0.2", "10.0.0.3", "10.0.0.4"},
	}
	q.executor.updateDeviceProgress(multi, "10.0.0.1", DeviceProgress{Total: 1, Stage: "上传固件包", CurrentProgress: 60})
	q.executor.updateDeviceProgress(multi, "10.0.0.2", DeviceProgress{Total: 1, Stage: "上传固件包", CurrentProgress: 60})
	if multi.Progress != 30 {
		t.Fatalf("expected multi-device task progress 30, got %d", multi.Progress)
	}
}

func TestRunBatchRecordsExactTargetStates(t *testing.T) {
	q := NewQueue(nil)
	q.executor.SetSdkApi(nil) // runBatch 直接调传入 handler，不走 e.sdk
	task := &Task{
		ID:        "t-batch-states",
		Type:      "restart",
		Status:    StatusQueued,
		Total:     3,
		DeviceIps: []string{"192.168.1.10"},
		Targets: []map[string]any{
			{"deviceIp": "192.168.1.10", "name": "c-1"},
			{"deviceIp": "192.168.1.10", "name": "c-2"},
			{"deviceIp": "192.168.1.10", "name": "c-3"},
		},
	}
	q.executor.runBatch(context.Background(), task, func(_ SdkApiProvider, target map[string]any) error {
		if target["name"] == "c-2" {
			return errors.New("boom")
		}
		return nil
	})

	snap := task.Snapshot()
	states, ok := snap.Details["targetStates"].(map[string]string)
	if !ok {
		t.Fatalf("expected targetStates map in Details, got %T", snap.Details["targetStates"])
	}
	if states["0"] != "done" || states["1"] != "failed" || states["2"] != "done" {
		t.Fatalf("unexpected targetStates: %+v", states)
	}
	dp := snap.DeviceProgress["192.168.1.10"]
	if dp.CurrentProgress != 100 || dp.Completed != 2 || dp.Failed != 1 {
		t.Fatalf("unexpected deviceProgress: %+v", dp)
	}
}

func TestApplyPatchPersistsTargetProgress(t *testing.T) {
	task := &Task{ID: "t-patch", Type: "uploadFile", Status: StatusRunning}
	task.applyPatch(map[string]any{
		"progress": 64.0,
		"targetProgress": map[string]any{
			"10.0.0.1|c-1": map[string]any{"status": "done", "progress": 100.0},
		},
	})
	snap := task.Snapshot()
	if snap.Progress != 64 {
		t.Fatalf("expected progress 64, got %d", snap.Progress)
	}
	tp, ok := snap.Details["targetProgress"].(map[string]any)
	if !ok || tp["10.0.0.1|c-1"] == nil {
		t.Fatalf("expected targetProgress persisted in Details, got %+v", snap.Details)
	}
}

func TestApplyPatchTerminalMonotonicGuard(t *testing.T) {
	q := NewQueue(nil)
	var emitted []*Task
	q.emitHook = func(snap *Task) {
		emitted = append(emitted, snap)
	}

	id := q.Submit("uploadFile", []string{"10.0.0.1"}, nil, 1, nil, nil, false)
	emitted = nil

	// 1. 终态先到达（模拟并发 Wails IPC 乱序：completed 先落库）
	q.Update(id, map[string]any{
		"status":    StatusDone,
		"progress":  100.0,
		"completed": 1.0,
	})
	if len(emitted) != 1 || emitted[0].Status != StatusDone || emitted[0].Progress != 100 {
		t.Fatalf("expected completed emit, got %+v", emitted)
	}

	// 2. 晚到的 running 100% patch 必须被拒绝（不得覆盖回 running 导致 100% 永久转圈，也不得广播）
	q.Update(id, map[string]any{
		"status":    StatusRunning,
		"progress":  100.0,
		"completed": 1.0,
	})
	if len(emitted) != 1 {
		t.Fatalf("expected stale running patch not to emit, got %d emits", len(emitted))
	}
	got := q.Get(id)
	if got.Status != StatusDone {
		t.Fatalf("expected status to remain completed, got %q", got.Status)
	}

	// 3. 终态任务上的 failedAck（未读失败角标确认）仍应放行
	idFail := q.Submit("importAndroid", []string{"10.0.0.2"}, nil, 1, nil, nil, false)
	q.Update(idFail, map[string]any{
		"status": StatusFailed,
		"failed": 1.0,
		"error":  "boom",
	})
	q.Update(idFail, map[string]any{
		"failedAck": 1.0,
	})
	if gotFail := q.Get(idFail); gotFail.Status != StatusFailed || gotFail.FailedAck != 1 {
		t.Fatalf("expected failedAck=1 on failed task, got status=%q failedAck=%d", gotFail.Status, gotFail.FailedAck)
	}
}
