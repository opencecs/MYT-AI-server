package taskqueue

// queue_test.go — taskqueue 并发回归测试（锁拷贝修复兜底）。
// 全部用例需在 go test -race 下运行方有意义：
// Task.mu 保护单任务字段，Queue.mu 保护 tasks/running 集合，
// Snapshot() 加锁产出脱锁副本；测试验证并发提交/状态变更/读写混合下
// 无数据竞争、无死锁、快照内容合法。

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/moyunteng/myt/internal/config"
)

// newTestQueue 创建测试用 Queue。withConfig=false 时 cm 为 nil（跳过持久化与事件，纯内存）。
func newTestQueue(t *testing.T, withConfig bool) *Queue {
	t.Helper()
	if !withConfig {
		return NewQueue(nil)
	}
	cm := config.NewManager(t.TempDir())
	if err := cm.InitDirs(); err != nil {
		t.Fatalf("InitDirs: %v", err)
	}
	return NewQueue(cm)
}

// runGuarded 在独立 goroutine 中运行 fn，10s 未完成判为疑似死锁并 dump 全部堆栈。
// （包内已有 executor.go 的 runWithTimeout 单台执行守护，这里改名避撞。）
func runGuarded(t *testing.T, name string, fn func()) {
	t.Helper()
	done := make(chan struct{})
	go func() {
		defer close(done)
		fn()
	}()
	select {
	case <-done:
	case <-time.After(10 * time.Second):
		buf := make([]byte, 1<<16)
		n := runtime.Stack(buf, true)
		t.Fatalf("%s 疑似死锁：10s 未完成\n堆栈：\n%s", name, buf[:n])
	}
}

// TestConcurrentSubmitAndList 并发提交任务：20 个 goroutine 各提交 50 次（execute=false，
// 不触发执行器），验证 List() 返回数量正确、ID 全局唯一、每个快照字段合法、全程无 panic。
func TestConcurrentSubmitAndList(t *testing.T) {
	q := newTestQueue(t, false)
	const goroutines, perG = 20, 50

	runGuarded(t, "并发提交", func() {
		var wg sync.WaitGroup
		for g := 0; g < goroutines; g++ {
			wg.Add(1)
			go func(_ int) {
				defer wg.Done()
				for i := 0; i < perG; i++ {
					_ = q.Submit("testType", []string{"10.0.0.1"},
						[]map[string]any{{"deviceIp": "10.0.0.1", "name": fmt.Sprintf("m%d", i)}},
						1, nil, nil, false)
				}
			}(g)
		}
		wg.Wait()
	})

	tasks := q.List()
	if len(tasks) != goroutines*perG {
		t.Fatalf("List 数量 = %d, 期望 %d", len(tasks), goroutines*perG)
	}
	seen := map[string]bool{}
	for _, ts := range tasks {
		if ts.ID == "" || seen[ts.ID] {
			t.Fatalf("任务 ID 空或重复: %q", ts.ID)
		}
		seen[ts.ID] = true
		if ts.Status != StatusQueued {
			t.Errorf("任务 %s 状态 = %q, 期望 queued", ts.ID, ts.Status)
		}
		if ts.Total != 1 || len(ts.DeviceIps) != 1 {
			t.Errorf("任务 %s 字段不合法: total=%d deviceIps=%v", ts.ID, ts.Total, ts.DeviceIps)
		}
	}
}

// TestConcurrentTaskMutation 并发状态变更：20 个 goroutine 对同一个 Task 各做 100 次混合操作
// （addCompleted/addFailed/setDeviceProgress/setDetail），验证计数精确（无丢失更新）、
// Progress 与 Completed+Failed 一致、Snapshot 内容合法。
func TestConcurrentTaskMutation(t *testing.T) {
	task := &Task{ID: "t1", Type: "testType", Status: StatusRunning, Total: 2000}
	const goroutines, perG = 20, 100
	const totalOps = goroutines * perG // 2000
	// 操作分布：(gid+i)%4 的排列组合均匀 → completed/failed 各占 1/4 = 500，
	// 其余 1/2 是 setDeviceProgress/setDetail（不进 Completed/Failed 计数）。
	const wantCount = totalOps / 4

	runGuarded(t, "并发状态变更", func() {
		var wg sync.WaitGroup
		for g := 0; g < goroutines; g++ {
			wg.Add(1)
			go func(gid int) {
				defer wg.Done()
				ip := fmt.Sprintf("10.0.%d.1", gid)
				for i := 0; i < perG; i++ {
					switch (gid + i) % 4 {
					case 0:
						task.addCompleted()
					case 1:
						task.addFailed(ip, "machine", nil, errors.New("boom"))
					case 2:
						task.setDeviceProgress(ip, DeviceProgress{Total: 10, Completed: i})
					default:
						task.setDetail(fmt.Sprintf("k%d", gid), i)
					}
				}
			}(g)
		}
		wg.Wait()
	})

	if task.Completed != wantCount {
		t.Errorf("Completed = %d, 期望 %d（丢失更新？）", task.Completed, wantCount)
	}
	if task.Failed != wantCount {
		t.Errorf("Failed = %d, 期望 %d", task.Failed, wantCount)
	}
	if len(task.FailedTargets) != wantCount {
		t.Errorf("FailedTargets 数量 = %d, 期望 %d", len(task.FailedTargets), wantCount)
	}
	if len(task.DeviceProgress) != goroutines {
		t.Errorf("DeviceProgress 设备数 = %d, 期望 %d", len(task.DeviceProgress), goroutines)
	}
	if len(task.Details) != goroutines {
		t.Errorf("Details 键数 = %d, 期望 %d", len(task.Details), goroutines)
	}
	if task.EndTime != nil {
		t.Errorf("非终态任务不应有 EndTime, 得到 %v", *task.EndTime)
	}

	// 快照一致性：Progress 与 Completed+Failed 匹配，且为独立副本（不含锁）
	snap := task.Snapshot()
	if want := calcProgress(snap.Completed, snap.Failed, snap.Total); snap.Progress != want {
		t.Errorf("快照 Progress = %d, 期望 %d", snap.Progress, want)
	}
	if snap.Completed+snap.Failed > snap.Total {
		t.Errorf("快照计数越界: completed=%d failed=%d total=%d", snap.Completed, snap.Failed, snap.Total)
	}
}

// TestSnapshotIsolation 快照独立性：修改 Snapshot() 返回的副本切片/map 不得影响原任务
// （锁拷贝修复的核心契约——脱锁副本不能与原任务共享可变引用）。
func TestSnapshotIsolation(t *testing.T) {
	task := &Task{ID: "t1", Type: "testType", Status: StatusRunning, Total: 2,
		DeviceIps:      []string{"10.0.0.1"},
		DeviceProgress: map[string]DeviceProgress{"10.0.0.1": {Total: 5}},
		FailedTargets:  []FailedTarget{{DeviceIp: "10.0.0.1", Error: "e1"}},
		Details:        map[string]any{"stage": "s1"},
	}

	snap := task.Snapshot()
	snap.DeviceIps[0] = "mutated"
	snap.DeviceProgress["10.0.0.1"] = DeviceProgress{Total: 99}
	snap.FailedTargets[0].Error = "mutated"
	snap.Details["stage"] = "mutated"

	if task.DeviceIps[0] != "10.0.0.1" {
		t.Errorf("原任务 DeviceIps 被快照污染: %q", task.DeviceIps[0])
	}
	if task.DeviceProgress["10.0.0.1"].Total != 5 {
		t.Errorf("原任务 DeviceProgress 被快照污染: %+v", task.DeviceProgress["10.0.0.1"])
	}
	if task.FailedTargets[0].Error != "e1" {
		t.Errorf("原任务 FailedTargets 被快照污染: %+v", task.FailedTargets[0])
	}
	if task.Details["stage"] != "s1" {
		t.Errorf("原任务 Details 被快照污染: %v", task.Details["stage"])
	}
}

// TestConcurrentReadersWithWriters 读写混合：写侧 goroutine 经 Queue.Update 推 patch，
// 读侧 goroutine 同时 List()/Get()。验证：无死锁（10s 超时保护）、读到的快照状态合法
// （非半写状态）、计数不越界、Progress 在 [0,100]。
func TestConcurrentReadersWithWriters(t *testing.T) {
	q := newTestQueue(t, false)
	const writers, reads = 5, 8
	id := q.Submit("testType", []string{"10.0.0.1"}, nil, 100, nil, nil, false)
	if id == "" {
		t.Fatal("Submit 返回空 ID")
	}

	// stop 通知读侧退出；读写分两个 WaitGroup：先等写侧结束，再停读侧、等读侧收尾。
	var stop atomic.Bool
	runGuarded(t, "读写混合", func() {
		var writersWG, readersWG sync.WaitGroup
		// 读侧：持续 List/Get，校验快照合法性
		valid := map[string]bool{StatusPending: true, StatusQueued: true, StatusRunning: true,
			StatusDone: true, StatusFailed: true, StatusCanceled: true}
		for g := 0; g < reads; g++ {
			readersWG.Add(1)
			go func() {
				defer readersWG.Done()
				for !stop.Load() {
					for _, ts := range q.List() {
						if !valid[ts.Status] {
							t.Errorf("读到非法状态: %q", ts.Status)
						}
						if ts.Progress < 0 || ts.Progress > 100 {
							t.Errorf("Progress 越界: %d", ts.Progress)
						}
						if ts.Completed+ts.Failed > ts.Total {
							t.Errorf("计数越界: completed=%d failed=%d total=%d", ts.Completed, ts.Failed, ts.Total)
						}
					}
					if ts := q.Get(id); ts != nil && ts.ID != id {
						t.Errorf("Get ID 不匹配: %q", ts.ID)
					}
					runtime.Gosched() // 给写侧让出调度机会
				}
			}()
		}
		// 写侧：交替 running/queued 状态 + 推进度 + 写 details
		for g := 0; g < writers; g++ {
			writersWG.Add(1)
			go func(gid int) {
				defer writersWG.Done()
				for i := 0; i < 200; i++ {
					status := StatusRunning
					if i%2 == 1 {
						status = StatusQueued
					}
					q.Update(id, map[string]any{
						"status":   status,
						"progress": float64(i % 101),
						"details":  map[string]any{fmt.Sprintf("w%d", gid): i},
					})
				}
			}(g)
		}
		writersWG.Wait()
		stop.Store(true)
		readersWG.Wait()
	})
}

// TestConcurrentQueueOps 并发混合队列操作：Submit/Update/Remove/ClearFinished 与 List/Get
// 同时进行，验证无死锁、结束后剩余任务快照全部合法、无 panic（-race 下验证 Queue.mu 覆盖面）。
func TestConcurrentQueueOps(t *testing.T) {
	q := newTestQueue(t, false)
	const workers = 20

	runGuarded(t, "混合队列操作", func() {
		var wg sync.WaitGroup
		for g := 0; g < workers; g++ {
			wg.Add(1)
			go func(gid int) {
				defer wg.Done()
				for i := 0; i < 100; i++ {
					switch (gid + i) % 5 {
					case 0, 1:
						q.Submit("testType", []string{"10.0.0.1"}, nil, 1, nil, nil, false)
					case 2:
						tasks := q.List()
						if len(tasks) > 0 {
							q.Update(tasks[0].ID, map[string]any{"progress": float64(i)})
						}
					case 3:
						tasks := q.List()
						if len(tasks) > 0 {
							q.Remove(tasks[0].ID) // 仅终态生效，非终态应被忽略
						}
					case 4:
						_ = q.Get("nonexistent")
						q.ClearFinished()
					}
				}
			}(g)
		}
		wg.Wait()
	})

	valid := map[string]bool{StatusPending: true, StatusQueued: true, StatusRunning: true,
		StatusDone: true, StatusFailed: true, StatusCanceled: true}
	for _, ts := range q.List() {
		if ts.ID == "" || !valid[ts.Status] {
			t.Errorf("结束后存在非法任务: id=%q status=%q", ts.ID, ts.Status)
		}
	}
}

// TestRestoreFromPersistedFile Restore 持久化恢复：构造磁盘样例（1 个 completed + 1 个 running），
// Restore 后验证 running 被标记 canceled（含 EndTime 与中断错误信息）、completed 原样保留。
func TestRestoreFromPersistedFile(t *testing.T) {
	cm := config.NewManager(t.TempDir())
	if err := cm.InitDirs(); err != nil {
		t.Fatalf("InitDirs: %v", err)
	}
	sample := `[
  {"id":"t1","type":"restart","status":"completed","total":2,"completed":2,"progress":100,"startTime":1000},
  {"id":"t2","type":"download","status":"running","total":10,"completed":3,"progress":30,"startTime":2000}
]`
	if err := os.WriteFile(cm.TaskQueuePath(), []byte(sample), 0644); err != nil {
		t.Fatalf("写样例文件: %v", err)
	}
	q := NewQueue(cm)
	q.Restore()

	tasks := q.List()
	if len(tasks) != 2 {
		t.Fatalf("Restore 后任务数 = %d, 期望 2", len(tasks))
	}
	byID := map[string]*Task{}
	for _, ts := range tasks {
		byID[ts.ID] = ts
	}
	done := byID["t1"]
	if done == nil || done.Status != StatusDone || done.Completed != 2 || done.Progress != 100 {
		t.Errorf("completed 任务恢复不正确: %+v", done)
	}
	canceled := byID["t2"]
	if canceled == nil {
		t.Fatal("running 任务未被恢复")
	}
	if canceled.Status != StatusCanceled {
		t.Errorf("running 任务恢复状态 = %q, 期望 canceled", canceled.Status)
	}
	if canceled.EndTime == nil {
		t.Error("中断任务应补 EndTime")
	}
	if canceled.Error == "" {
		t.Error("中断任务应带错误说明")
	}
}

// TestPersistRestoreRoundTrip 持久化往返：提交任务（含 patch 更新）后由 persist 落盘，
// 新 Queue Restore 后任务仍在且非终态任务被标记 canceled（重启语义）。
func TestPersistRestoreRoundTrip(t *testing.T) {
	cm := config.NewManager(t.TempDir())
	if err := cm.InitDirs(); err != nil {
		t.Fatalf("InitDirs: %v", err)
	}
	q1 := NewQueue(cm)
	id1 := q1.Submit("longTask", []string{"10.0.0.1"}, nil, 5, nil, nil, false)
	q1.Update(id1, map[string]any{"progress": float64(40)})
	q1.Stop() // flush 去抖窗口，确保落盘

	q2 := NewQueue(cm)
	q2.Restore()
	ts := q2.Get(id1)
	if ts == nil {
		t.Fatal("往返后任务丢失")
	}
	if ts.Status != StatusCanceled {
		t.Errorf("非终态任务恢复状态 = %q, 期望 canceled", ts.Status)
	}
	if ts.Progress != 40 {
		t.Errorf("往返后进度 = %d, 期望 40（persist 快照丢失 patch？）", ts.Progress)
	}
	if !filepath.IsAbs(cm.TaskQueuePath()) {
		t.Errorf("TaskQueuePath 应为绝对路径: %q", cm.TaskQueuePath())
	}
}
