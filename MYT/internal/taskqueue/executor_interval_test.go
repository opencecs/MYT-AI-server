package taskqueue

import (
	"context"
	"errors"
	"sync"
	"testing"
	"time"

	"github.com/moyunteng/myt/internal/config"
)

// newIntervalTestExecutor 构造带 config.Manager 与可控 SDK 的执行器。
// 记录每台执行时刻，用于断言相邻 target 之间的间隔。
type intervalRecorder struct {
	mu    sync.Mutex // 保护 times/names：handler 在 worker goroutine 写，取消轮询 goroutine 读
	times []time.Time
	names []string
}

func (r *intervalRecorder) handler(sdk SdkApiProvider, t map[string]any) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.times = append(r.times, time.Now())
	r.names = append(r.names, str(t, "name"))
	return nil
}

// countTimes 返回已执行台数（加锁读取，供取消轮询 goroutine 用）。
func (r *intervalRecorder) countTimes() int {
	r.mu.Lock()
	defer r.mu.Unlock()
	return len(r.times)
}

// TestRunBatchSerialInterval 配置间隔>0 时 start 任务串行执行且相邻 target 有间隔。
func TestRunBatchSerialInterval(t *testing.T) {
	cm := config.NewManager(t.TempDir())
	if err := cm.InitDirs(); err != nil {
		t.Fatalf("InitDirs: %v", err)
	}
	if err := cm.SetStartAndroidIntervalSec(1); err != nil {
		t.Fatalf("SetStartAndroidIntervalSec: %v", err)
	}
	q := NewQueue(cm)
	e := NewExecutor(q)
	rec := &intervalRecorder{}

	t.Run("workers1_and_interval", func(t *testing.T) {
		// 注册临时 batch handler 走真实 runBatch 路径
		restore := captureBatchHandler("start")
		registerBatch("start", rec.handler)
		defer restore()

		task := &Task{
			ID:      "t-interval",
			Type:    "start",
			Status:  StatusPending,
			Total:   3,
			Targets: []map[string]any{{"deviceIp": "10.0.0.1", "name": "a"}, {"deviceIp": "10.0.0.1", "name": "b"}, {"deviceIp": "10.0.0.1", "name": "c"}},
		}
		ctx, cancel := context.WithCancel(context.Background())
		defer cancel()
		start := time.Now()
		e.runBatch(ctx, task, rec.handler)

		if task.Status != StatusDone {
			t.Fatalf("状态 = %v, 期望 done", task.Status)
		}
		if len(rec.times) != 3 {
			t.Fatalf("执行次数 = %d, 期望 3", len(rec.times))
		}
		// gap1、gap2 均应 ≥ 间隔 1s（sleep 在相邻 target 之间，末台之后不睡）
		gap1 := rec.times[1].Sub(rec.times[0])
		gap2 := rec.times[2].Sub(rec.times[1])
		if gap1 < 900*time.Millisecond || gap2 < 900*time.Millisecond {
			t.Errorf("相邻间隔不足: gap1=%v gap2=%v, 期望各 ≥1s", gap1, gap2)
		}
		if elapsed := time.Since(start); elapsed > 3*time.Second {
			t.Errorf("总耗时 %v 异常（末台之后不应再 sleep）", elapsed)
		}
		// FIFO 顺序 = targets 顺序（确定性串行）
		for i, want := range []string{"a", "b", "c"} {
			if rec.names[i] != want {
				t.Errorf("第 %d 台 name = %q, 期望 %q", i, rec.names[i], want)
			}
		}
		// 串行进度标记：终态 currentIndex=3（末台）、intervalWaiting 已清理
		task.mu.Lock()
		curIdx, _ := task.Details["currentIndex"].(int)
		_, waiting := task.Details["intervalWaiting"]
		_, remaining := task.Details["intervalRemaining"]
		task.mu.Unlock()
		if curIdx != 3 {
			t.Errorf("终态 currentIndex = %v, 期望 3", task.Details["currentIndex"])
		}
		if waiting {
			t.Errorf("终态 intervalWaiting 应已清理，不应残留")
		}
		if remaining {
			t.Errorf("终态 intervalRemaining 应已清理，不应残留")
		}
	})
}

// TestRunBatchSerialIntervalCountdown interval 期间后端按秒分段推送
// Details.intervalRemaining（倒计时递减），并断言推送次数与递减序列；
// 整段睡眠（不推送）会让本测试失败。
func TestRunBatchSerialIntervalCountdown(t *testing.T) {
	cm := config.NewManager(t.TempDir())
	if err := cm.InitDirs(); err != nil {
		t.Fatalf("InitDirs: %v", err)
	}
	// 3s 间隔：2 个间隔段（3 台任务相邻两段），每段 3 次 1s 分段推送
	if err := cm.SetStartAndroidIntervalSec(3); err != nil {
		t.Fatalf("SetStartAndroidIntervalSec: %v", err)
	}
	q := NewQueue(cm)
	e := NewExecutor(q)
	rec := &intervalRecorder{}
	restore := captureBatchHandler("start")
	registerBatch("start", rec.handler)
	defer restore()

	task := &Task{
		ID:      "t-countdown",
		Type:    "start",
		Status:  StatusPending,
		Total:   3,
		Targets: []map[string]any{{"deviceIp": "10.0.0.1", "name": "a"}, {"deviceIp": "10.0.0.1", "name": "b"}, {"deviceIp": "10.0.0.1", "name": "c"}},
	}

	var mu sync.Mutex
	var remaining []int // 按推送顺序记录每次 emit 的 intervalRemaining
	q.emitHook = func(t2 *Task) {
		t2.mu.Lock()
		v, ok := t2.Details["intervalRemaining"].(int)
		t2.mu.Unlock()
		if ok {
			mu.Lock()
			remaining = append(remaining, v)
			mu.Unlock()
		}
	}

	e.runBatch(context.Background(), task, rec.handler)

	if task.Status != StatusDone {
		t.Fatalf("状态 = %v, 期望 done", task.Status)
	}
	if len(rec.times) != 3 {
		t.Fatalf("执行次数 = %d, 期望 3", len(rec.times))
	}
	// 每段间隔：等待开始帧推 3（intervalSec），随后每秒递减推 2、1（剩 0
	// 不推），2 段 × 3 = 6 次。首帧带满秒数保证前端倒计时无「0s」闪现。
	mu.Lock()
	defer mu.Unlock()
	if len(remaining) != 6 {
		t.Fatalf("intervalRemaining 推送次数 = %d, 期望 6（3s 间隔 × 2 段：开始帧 1 次 + 递减 2 次，整段睡眠则为 0）", len(remaining))
	}
	// 每段序列 3,2,1（进入等待即推满值，睡 1s 后显示还剩 2s、睡 2s 后显示还剩 1s）
	want := []int{3, 2, 1, 3, 2, 1}
	for i, w := range want {
		if remaining[i] != w {
			t.Errorf("第 %d 次推送 intervalRemaining = %d, 期望 %d", i, remaining[i], w)
		}
	}
}

// TestRunBatchSerialCancelDuringInterval interval 等待期间取消：
// 睡眠立即中断、Details 不残留 intervalWaiting/intervalRemaining。
func TestRunBatchSerialCancelDuringInterval(t *testing.T) {
	cm := config.NewManager(t.TempDir())
	if err := cm.InitDirs(); err != nil {
		t.Fatalf("InitDirs: %v", err)
	}
	if err := cm.SetStartAndroidIntervalSec(5); err != nil {
		t.Fatalf("SetStartAndroidIntervalSec: %v", err)
	}
	q := NewQueue(cm)
	e := NewExecutor(q)
	rec := &intervalRecorder{}
	restore := captureBatchHandler("start")
	registerBatch("start", rec.handler)
	defer restore()

	task := &Task{
		ID:      "t-cancel-during-interval",
		Type:    "start",
		Status:  StatusPending,
		Total:   3,
		Targets: []map[string]any{{"deviceIp": "10.0.0.1", "name": "a"}, {"deviceIp": "10.0.0.1", "name": "b"}, {"deviceIp": "10.0.0.1", "name": "c"}},
	}
	ctx, cancel := context.WithCancel(context.Background())
	go func() {
		// 等第一台执行完进入 5s 等待（首次 intervalRemaining 推送出现）后取消
		deadline := time.Now().Add(5 * time.Second)
		for {
			task.mu.Lock()
			_, inWait := task.Details["intervalRemaining"]
			task.mu.Unlock()
			if inWait || time.Now().After(deadline) {
				break
			}
			time.Sleep(10 * time.Millisecond)
		}
		cancel()
	}()
	done := make(chan struct{})
	go func() {
		e.runBatch(ctx, task, rec.handler)
		close(done)
	}()
	select {
	case <-done:
	case <-time.After(10 * time.Second):
		t.Fatal("runBatch 未在取消后及时返回（分段睡眠未被中断）")
	}
	if task.Status != StatusCanceled {
		t.Fatalf("状态 = %v, 期望 canceled", task.Status)
	}
	if len(rec.times) != 1 {
		t.Errorf("执行次数 = %d, 期望 1（等待被取消中断，第二台不应执行）", len(rec.times))
	}
	// 取消后终态不残留等待字段
	task.mu.Lock()
	_, hasWaiting := task.Details["intervalWaiting"]
	_, hasRemaining := task.Details["intervalRemaining"]
	task.mu.Unlock()
	if hasWaiting {
		t.Errorf("取消后 intervalWaiting 应已清理，不应残留")
	}
	if hasRemaining {
		t.Errorf("取消后 intervalRemaining 应已清理，不应残留")
	}
}

// TestRunBatchSerialIntervalRestart restart 类型同样进入串行集合：配置间隔时单 worker + 相邻间隔。
func TestRunBatchSerialIntervalRestart(t *testing.T) {
	cm := config.NewManager(t.TempDir())
	if err := cm.InitDirs(); err != nil {
		t.Fatalf("InitDirs: %v", err)
	}
	if err := cm.SetStartAndroidIntervalSec(1); err != nil {
		t.Fatalf("SetStartAndroidIntervalSec: %v", err)
	}
	q := NewQueue(cm)
	e := NewExecutor(q)
	rec := &intervalRecorder{}
	restore := captureBatchHandler("restart")
	registerBatch("restart", rec.handler)
	defer restore()

	task := &Task{
		ID:      "t-interval-restart",
		Type:    "restart",
		Status:  StatusPending,
		Total:   2,
		Targets: []map[string]any{{"deviceIp": "10.0.0.1", "name": "a"}, {"deviceIp": "10.0.0.1", "name": "b"}},
	}
	e.runBatch(context.Background(), task, rec.handler)

	if task.Status != StatusDone {
		t.Fatalf("状态 = %v, 期望 done", task.Status)
	}
	if len(rec.times) != 2 {
		t.Fatalf("执行次数 = %d, 期望 2", len(rec.times))
	}
	// restart 命中 serialStartTasks → 单 worker 串行，相邻间隔 ≥ 1s
	if gap := rec.times[1].Sub(rec.times[0]); gap < 900*time.Millisecond {
		t.Errorf("restart 相邻间隔不足: %v, 期望 ≥1s", gap)
	}
}

// TestRunBatchSerialCancel 取消可中断串行间隔睡眠：第二台之后取消，第三台不执行。
func TestRunBatchSerialCancel(t *testing.T) {
	cm := config.NewManager(t.TempDir())
	if err := cm.InitDirs(); err != nil {
		t.Fatalf("InitDirs: %v", err)
	}
	if err := cm.SetStartAndroidIntervalSec(30); err != nil {
		t.Fatalf("SetStartAndroidIntervalSec: %v", err)
	}
	q := NewQueue(cm)
	e := NewExecutor(q)
	rec := &intervalRecorder{}
	restore := captureBatchHandler("start")
	registerBatch("start", rec.handler)
	defer restore()

	task := &Task{
		ID:      "t-cancel",
		Type:    "start",
		Status:  StatusPending,
		Total:   3,
		Targets: []map[string]any{{"deviceIp": "10.0.0.1", "name": "a"}, {"deviceIp": "10.0.0.1", "name": "b"}, {"deviceIp": "10.0.0.1", "name": "c"}},
	}
	ctx, cancel := context.WithCancel(context.Background())
	go func() {
		// 第一台执行完（进入 30s 间隔睡眠）后立即取消
		for rec.countTimes() < 1 {
			time.Sleep(5 * time.Millisecond)
		}
		time.Sleep(50 * time.Millisecond)
		cancel()
	}()
	done := make(chan struct{})
	go func() {
		e.runBatch(ctx, task, rec.handler)
		close(done)
	}()
	select {
	case <-done:
	case <-time.After(10 * time.Second):
		t.Fatal("runBatch 未在取消后及时返回（睡眠未被中断）")
	}
	if task.Status != StatusCanceled {
		t.Fatalf("状态 = %v, 期望 canceled", task.Status)
	}
	if len(rec.times) != 1 {
		t.Errorf("执行次数 = %d, 期望 1（间隔睡眠被取消中断，第二台不应执行）", len(rec.times))
	}
}

// TestRunBatchNoIntervalWhenDisabled 未配置间隔（=0）时保持多路并发语义（无串行间隔等待）。
func TestRunBatchNoIntervalWhenDisabled(t *testing.T) {
	cm := config.NewManager(t.TempDir())
	if err := cm.InitDirs(); err != nil {
		t.Fatalf("InitDirs: %v", err)
	}
	q := NewQueue(cm)
	e := NewExecutor(q)
	rec := &intervalRecorder{}
	restore := captureBatchHandler("start")
	registerBatch("start", rec.handler)
	defer restore()

	task := &Task{
		ID:      "t-parallel",
		Type:    "start",
		Status:  StatusPending,
		Total:   3,
		Targets: []map[string]any{{"deviceIp": "10.0.0.1", "name": "a"}, {"deviceIp": "10.0.0.1", "name": "b"}, {"deviceIp": "10.0.0.1", "name": "c"}},
	}
	start := time.Now()
	e.runBatch(context.Background(), task, rec.handler)
	if task.Status != StatusDone {
		t.Fatalf("状态 = %v, 期望 done", task.Status)
	}
	if elapsed := time.Since(start); elapsed > 500*time.Millisecond {
		t.Errorf("未配置间隔时不应有串行等待，实际耗时 %v", elapsed)
	}
}

// TestRunBatchDeviceProgressPerIp 同 IP 多台（一台 ARM 服务器多个云机容器）的
// 设备进度累加语义：dp[ip].Total = 该 IP 的 target 台数，completed/failed 逐台
// 累加、全部收口才落尾态——修复旧「单台覆盖」语义下终态 dp[ip].completed 恒为 1
// （前端第二台永远显示「排队中」）的回归。
func TestRunBatchDeviceProgressPerIp(t *testing.T) {
	q := NewQueue(nil)
	e := NewExecutor(q)
	rec := &intervalRecorder{}
	restore := captureBatchHandler("start")
	registerBatch("start", rec.handler)
	defer restore()

	task := &Task{
		ID:      "t-dp-per-ip",
		Type:    "start",
		Status:  StatusPending,
		Total:   2,
		Targets: []map[string]any{{"deviceIp": "10.0.0.1", "name": "a"}, {"deviceIp": "10.0.0.1", "name": "b"}},
	}
	e.runBatch(context.Background(), task, rec.handler)

	if task.Status != StatusDone {
		t.Fatalf("状态 = %v, 期望 done", task.Status)
	}
	task.mu.Lock()
	dp, ok := task.DeviceProgress["10.0.0.1"]
	task.mu.Unlock()
	if !ok {
		t.Fatal("缺少 10.0.0.1 的设备进度条目")
	}
	if dp.Total != 2 {
		t.Errorf("dp.Total = %d, 期望 2（该 IP 的 target 台数）", dp.Total)
	}
	if dp.Completed != 2 {
		t.Errorf("dp.Completed = %d, 期望 2（逐台累加，而非旧语义的 1）", dp.Completed)
	}
	if dp.Failed != 0 {
		t.Errorf("dp.Failed = %d, 期望 0", dp.Failed)
	}
	if dp.Stage != "done" {
		t.Errorf("dp.Stage = %q, 期望 done（全部收口才落尾态）", dp.Stage)
	}
}

// TestRunBatchDeviceProgressPerIpMixed 同 IP 两台一成一败：completed=1 + failed=1
// 累加并存，尾态 failed（有失败台）。
func TestRunBatchDeviceProgressPerIpMixed(t *testing.T) {
	q := NewQueue(nil)
	e := NewExecutor(q)
	handler := func(sdk SdkApiProvider, target map[string]any) error {
		if str(target, "name") == "a" {
			return errors.New("boom")
		}
		return nil
	}

	task := &Task{
		ID:      "t-dp-per-ip-mixed",
		Type:    "delete",
		Status:  StatusPending,
		Total:   2,
		Targets: []map[string]any{{"deviceIp": "10.0.0.1", "name": "a"}, {"deviceIp": "10.0.0.1", "name": "b"}},
	}
	e.runBatch(context.Background(), task, handler)

	task.mu.Lock()
	dp := task.DeviceProgress["10.0.0.1"]
	task.mu.Unlock()
	if dp.Completed != 1 || dp.Failed != 1 {
		t.Errorf("dp.Completed/Failed = %d/%d, 期望 1/1（累加并存）", dp.Completed, dp.Failed)
	}
	if dp.Stage != "failed" {
		t.Errorf("dp.Stage = %q, 期望 failed", dp.Stage)
	}
}

// captureBatchHandler 保存指定类型的现有 handler，返回恢复函数（测试临时替换用）。
func captureBatchHandler(taskType string) func() {
	orig, existed := batchHandlers[taskType]
	return func() {
		delete(batchHandlers, taskType)
		if existed {
			batchHandlers[taskType] = orig
		}
	}
}
