package taskqueue

import (
	"context"
	"errors"
	"testing"
	"time"
)

// TestFlattenTaskDoesNotAllowDetailsOverrideSystemFields 回归测试：
// Details 中的 id/type/status 等同名键不得覆盖系统顶层字段。
func TestFlattenTaskDoesNotAllowDetailsOverrideSystemFields(t *testing.T) {
	task := &Task{
		ID:     "task_real_123",
		Type:   "downloadImage",
		Status: StatusRunning,
		Total:  1,
		Details: map[string]any{
			"id":       "mirror-evil-override",
			"type":     "hijacked",
			"status":   "completed",
			"mirrorId": "mirror-1",
		},
	}
	flat := flattenTask(task)
	if flat["id"] != "task_real_123" {
		t.Fatalf("expected system id preserved, got %v", flat["id"])
	}
	if flat["type"] != "downloadImage" {
		t.Fatalf("expected system type preserved, got %v", flat["type"])
	}
	if flat["status"] != StatusRunning {
		t.Fatalf("expected system status preserved, got %v", flat["status"])
	}
	if flat["mirrorId"] != "mirror-1" {
		t.Fatalf("expected custom detail mirrorId preserved, got %v", flat["mirrorId"])
	}
}

// TestCreateSingleNotPickedUpByOnTaskDone 回归测试：
// CreateSingle 创建的前端编排长任务（backendExec=false）即使处于 StatusQueued，
// 也不得在后端任务收口 onTaskDone 时被误捞起执行。
func TestCreateSingleNotPickedUpByOnTaskDone(t *testing.T) {
	q := NewQueue(nil)
	svc := NewService(q)

	singleID, err := svc.CreateSingle("downloadImage", `{"mirrorId":"m1"}`)
	if err != nil {
		t.Fatalf("CreateSingle failed: %v", err)
	}
	// 强行模拟前端任务仍停留在排队态
	q.mu.Lock()
	var singleTask *Task
	for _, tk := range q.tasks {
		if tk.ID == singleID {
			tk.Status = StatusQueued
			singleTask = tk
		}
	}
	q.mu.Unlock()
	if singleTask == nil || singleTask.backendExec {
		t.Fatalf("expected CreateSingle task to have backendExec=false")
	}

	// 触发一个模拟后端任务收口：onTaskDone 不应捞起 singleTask（否则会将其置入 q.running）
	dummy := &Task{ID: "dummy_done", Type: "restart", Status: StatusDone, backendExec: true}
	q.onTaskDone(dummy)

	q.mu.Lock()
	_, inRunning := q.running[singleID]
	status := singleTask.getStatus()
	q.mu.Unlock()
	if inRunning || status != StatusQueued {
		t.Fatalf("frontend CreateSingle task must not be scheduled by onTaskDone (inRunning=%v status=%s)", inRunning, status)
	}
}

// TestHasActiveTaskForDevices 回归测试：强类型防重查询应精准匹配活跃任务并忽略终态任务。
func TestHasActiveTaskForDevices(t *testing.T) {
	q := NewQueue(nil)
	svc := NewService(q)

	id1, err := svc.CreateSingle("firmwareFlash", `{"deviceIps":["10.0.0.10","10.0.0.11"]}`)
	if err != nil {
		t.Fatalf("CreateSingle failed: %v", err)
	}
	if got := svc.HasActiveTaskForDevices("firmwareFlash", []string{"10.0.0.11"}); got != "10.0.0.11" {
		t.Fatalf("expected active conflict 10.0.0.11, got %q", got)
	}
	if got := svc.HasActiveTaskForDevices("firmwareFlash", []string{"10.0.0.99"}); got != "" {
		t.Fatalf("expected no conflict for 10.0.0.99, got %q", got)
	}
	if got := svc.HasActiveTaskForDevices("otherType", []string{"10.0.0.10"}); got != "" {
		t.Fatalf("expected no conflict for otherType, got %q", got)
	}
	svc.Update(id1, `{"status":"completed"}`)
	if got := svc.HasActiveTaskForDevices("firmwareFlash", []string{"10.0.0.10"}); got != "" {
		t.Fatalf("expected no conflict after completed, got %q", got)
	}
}

// TestCancelRunningFrontendTaskTransitionsAndPersists 回归测试：
// 前端编排长任务（backendExec=false，cancelFn=nil）进入 running 后调用 Queue.Cancel
// 必须立即落 StatusCanceled、写 EndTime、触发 task:updated 广播、释放设备占用，
// 且拒绝后续晚到的 running patch 回滚。
func TestCancelRunningFrontendTaskTransitionsAndPersists(t *testing.T) {
	q := newTestQueue(t, true)
	svc := NewService(q)

	var emitted []*Task
	q.emitHook = func(snap *Task) {
		emitted = append(emitted, snap)
	}

	id, err := svc.CreateSingle("create", `{"deviceIps":["10.0.0.21"],"total":2}`)
	if err != nil {
		t.Fatalf("CreateSingle failed: %v", err)
	}
	svc.Update(id, `{"status":"running","progress":40}`)
	emitted = nil

	// 取消 running 态的前端编排任务
	svc.Cancel(id)

	got := q.Get(id)
	if got == nil || got.Status != StatusCanceled {
		t.Fatalf("expected status=canceled after Cancel, got %+v", got)
	}
	if got.EndTime == nil {
		t.Fatalf("expected EndTime to be set on canceled frontend task")
	}
	if len(emitted) != 1 || emitted[0].Status != StatusCanceled {
		t.Fatalf("expected one canceled emit, got %+v", emitted)
	}
	if conflict := svc.HasActiveTaskForDevices("create", []string{"10.0.0.21"}); conflict != "" {
		t.Fatalf("canceled task must not block HasActiveTaskForDevices, got %q", conflict)
	}

	// 晚到的 running 更新不得把 canceled 覆盖回 running
	svc.Update(id, `{"status":"running","progress":80}`)
	if after := q.Get(id); after.Status != StatusCanceled {
		t.Fatalf("stale running update must not override canceled, got %q", after.Status)
	}

	// 终态已落盘，且 ClearFinished 能清掉它
	svc.ClearFinished()
	if afterClear := q.Get(id); afterClear != nil {
		t.Fatalf("expected ClearFinished to remove canceled frontend task, still got %+v", afterClear)
	}
}

// TestCancelBlockedBatchTaskUnblocksImmediately 回归测试：
// 批量任务中某个 target 长时间阻塞时，取消 ctx 必须立即释放 worker 并落 StatusCanceled + EndTime，
// 不等待挂死的 handler 返回。
func TestCancelBlockedBatchTaskUnblocksImmediately(t *testing.T) {
	q := NewQueue(nil)
	task := &Task{
		ID:        "t-blocked-batch",
		Type:      "restart",
		Status:    StatusQueued,
		Total:     2,
		DeviceIps: []string{"10.0.0.31"},
		Targets: []map[string]any{
			{"deviceIp": "10.0.0.31", "name": "c-1"},
			{"deviceIp": "10.0.0.31", "name": "c-2"},
		},
	}

	entered := make(chan struct{}, 2)
	release := make(chan struct{})
	defer close(release)

	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() {
		defer close(done)
		q.executor.runBatch(ctx, task, func(_ SdkApiProvider, _ map[string]any) error {
			entered <- struct{}{}
			<-release
			return nil
		})
	}()

	select {
	case <-entered:
	case <-time.After(2 * time.Second):
		t.Fatal("handler did not start in time")
	}
	cancel()

	select {
	case <-done:
	case <-time.After(2 * time.Second):
		t.Fatal("runBatch did not return promptly after ctx cancel")
	}

	snap := task.Snapshot()
	if snap.Status != StatusCanceled {
		t.Fatalf("expected StatusCanceled, got %q", snap.Status)
	}
	if snap.EndTime == nil {
		t.Fatalf("expected EndTime set on canceled batch task")
	}
}

// TestRunBatchSetsEndTimeOnDoneAndFailed 回归测试：
// 批量任务正常完成与失败终态都必须补齐 EndTime，避免详情页耗时一直跳动。
func TestRunBatchSetsEndTimeOnDoneAndFailed(t *testing.T) {
	q := NewQueue(nil)

	okTask := &Task{
		ID:      "t-done-end",
		Type:    "restart",
		Total:   1,
		Targets: []map[string]any{{"deviceIp": "10.0.0.41", "name": "c-1"}},
	}
	q.executor.runBatch(context.Background(), okTask, func(_ SdkApiProvider, _ map[string]any) error { return nil })
	if okTask.Snapshot().Status != StatusDone || okTask.Snapshot().EndTime == nil {
		t.Fatalf("expected StatusDone with EndTime, got status=%q endTime=%v", okTask.Status, okTask.EndTime)
	}

	failTask := &Task{
		ID:      "t-fail-end",
		Type:    "restart",
		Total:   1,
		Targets: []map[string]any{{"deviceIp": "10.0.0.42", "name": "c-2"}},
	}
	q.executor.runBatch(context.Background(), failTask, func(_ SdkApiProvider, _ map[string]any) error { return errors.New("fail") })
	if failTask.Snapshot().Status != StatusFailed || failTask.Snapshot().EndTime == nil {
		t.Fatalf("expected StatusFailed with EndTime, got status=%q endTime=%v", failTask.Status, failTask.EndTime)
	}
}

// TestCancelBlockedMaintenanceSingleUnblocksImmediately 回归测试：
// 阻塞型 single handler（如 runMaintenanceSingle）在 ctx 取消后必须立即返回，
// 不卡住队列并发槽。
func TestCancelBlockedMaintenanceSingleUnblocksImmediately(t *testing.T) {
	q := NewQueue(nil)
	task := &Task{
		ID:        "t-blocked-maint",
		Type:      "installMytPanel",
		Total:     1,
		DeviceIps: []string{"10.0.0.51"},
		Targets:   []map[string]any{{"deviceIp": "10.0.0.51"}},
	}

	entered := make(chan struct{}, 1)
	release := make(chan struct{})
	defer close(release)

	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() {
		defer close(done)
		runMaintenanceSingle(ctx, q.executor, task, "installing", func(_ string) (bool, string, error) {
			entered <- struct{}{}
			<-release
			return true, "", nil
		})
	}()

	select {
	case <-entered:
	case <-time.After(2 * time.Second):
		t.Fatal("maintenance fn did not start in time")
	}
	cancel()

	select {
	case <-done:
	case <-time.After(2 * time.Second):
		t.Fatal("runMaintenanceSingle did not return promptly after ctx cancel")
	}

	dp := task.Snapshot().DeviceProgress["10.0.0.51"]
	if dp.Stage != "canceled" {
		t.Fatalf("expected deviceProgress stage=canceled, got %+v", dp)
	}
}
