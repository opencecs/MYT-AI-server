package taskqueue

import (
	"context"
	"encoding/json"
	"log"
	"os"
	"sync/atomic"
	"time"
)

// maxFinishedTasks 历史终态任务最大保留数：防止长期运行后 q.tasks 内存与持久化文件无限膨胀。
// 进行中/排队中任务不受此限制，永远保留。
const maxFinishedTasks = 200

// Submit 提交任务，返回任务 ID。execute=true 启动执行器（批量任务），false 只存状态（长任务由前端编排）
// deviceProgress 为可选的设备进度预填（前端编排任务在创建时即可确定分母，如批量上传按设备×文件数）
func (q *Queue) Submit(taskType string, deviceIps []string, targets []map[string]any, total int, details map[string]any, deviceProgress map[string]DeviceProgress, execute bool) string {
	id := genID()
	now := time.Now().UnixMilli()
	t := &Task{
		ID:             id,
		Type:           taskType,
		Status:         StatusQueued,
		Total:          total,
		DeviceIps:      deviceIps,
		Targets:        targets,
		DeviceProgress: deviceProgress,
		Details:        details,
		StartTime:      &now,
		backendExec:    execute,
	}
	if total == 0 {
		t.Total = len(targets)
	}
	q.mu.Lock()
	q.tasks = append(q.tasks, t)
	if execute && len(q.running) < MaxGlobalConcurrency {
		q.startTaskLocked(t)
	} else {
		t.setStatus(StatusQueued)
	}
	q.pruneFinishedLocked()
	q.mu.Unlock()
	q.emitTask(t.Snapshot())
	q.persist()
	return id
}

// startTaskLocked 启动任务（调用方持锁）
func (q *Queue) startTaskLocked(t *Task) {
	ctx, cancel := context.WithCancel(context.Background())
	t.cancelCtx = ctx
	t.cancelFn = cancel
	t.setStatus(StatusRunning)
	q.running[t.ID] = t
	go q.executor.Run(ctx, t)
}

// onTaskDone 任务执行完成回调（由 Executor 调用）
func (q *Queue) onTaskDone(t *Task) {
	q.mu.Lock()
	delete(q.running, t.ID)
	cancelFn := t.cancelFn
	t.cancelFn = nil
	// 仅调度需要后端执行的排队任务，绝不误捞前端编排的长任务（execute=false）
	if len(q.running) < MaxGlobalConcurrency {
		for _, nt := range q.tasks {
			if nt.backendExec && nt.getStatus() == StatusQueued {
				q.startTaskLocked(nt)
				break
			}
		}
	}
	q.pruneFinishedLocked()
	q.mu.Unlock()
	if cancelFn != nil {
		cancelFn()
	}
	q.emitTask(t.Snapshot())
	q.persist()
}

// Cancel 取消任务。
// - 已终态任务直接幂等返回；
// - 排队中任务、或前端编排长任务（backendExec=false，无后端 cancelFn）：直接标记 StatusCanceled、广播并落盘；
// - 运行中的后端执行任务（backendExec=true）：通过 context 取消通知 handler/worker 立即中断并收口。
func (q *Queue) Cancel(taskID string) {
	q.mu.Lock()
	t, ok := q.findTaskLocked(taskID)
	if !ok {
		q.mu.Unlock()
		return
	}
	curStatus := t.getStatus()
	if isTerminal(curStatus) {
		q.mu.Unlock()
		return
	}
	if curStatus == StatusQueued || !t.backendExec {
		wasQueuedBackend := curStatus == StatusQueued && t.backendExec
		t.setStatus(StatusCanceled)
		delete(q.running, t.ID)
		cancelFn := t.cancelFn
		t.cancelFn = nil
		taskType := t.Type
		ips := append([]string(nil), t.DeviceIps...)
		q.pruneFinishedLocked()
		snap := t.Snapshot()
		q.mu.Unlock()
		if cancelFn != nil {
			cancelFn()
		}
		// 排队中直接取消的后端任务不会进入 handler，必须在此释放提交侧获取的设备互斥锁，防止永久漏锁
		if wasQueuedBackend {
			switch taskType {
			case "teboxInstall":
				if unlockFn != nil {
					for _, ip := range ips {
						unlockFn(ip)
					}
				}
			case "teboxUninstall", "teboxClean":
				if uninstallUnlockFn != nil {
					for _, ip := range ips {
						uninstallUnlockFn(ip)
					}
				}
			}
		}
		q.emitTask(snap)
		q.persist()
		return
	}
	cancelFn := t.cancelFn
	q.mu.Unlock()
	if cancelFn != nil {
		cancelFn()
	}
}

// Remove 从列表移除任务（仅终态可移除）
func (q *Queue) Remove(taskID string) {
	q.mu.Lock()
	t, ok := q.findTaskLocked(taskID)
	if !ok || !isTerminal(t.getStatus()) {
		q.mu.Unlock()
		return
	}
	for i, tt := range q.tasks {
		if tt.ID == taskID {
			q.tasks = append(q.tasks[:i], q.tasks[i+1:]...)
			break
		}
	}
	q.mu.Unlock()
	q.persist()
}

// ClearFinished 清除所有终态任务
func (q *Queue) ClearFinished() {
	q.mu.Lock()
	remaining := q.tasks[:0]
	for _, t := range q.tasks {
		if !isTerminal(t.getStatus()) {
			remaining = append(remaining, t)
		}
	}
	q.tasks = remaining
	q.mu.Unlock()
	q.persist()
}

// List 返回所有任务快照（按状态排序：running/queued → failed → completed）
func (q *Queue) List() []*Task {
	q.mu.Lock()
	defer q.mu.Unlock()
	result := make([]*Task, 0, len(q.tasks))
	for _, t := range q.tasks {
		result = append(result, t.Snapshot())
	}
	sortTasks(result)
	return result
}

// Get 获取单个任务快照
func (q *Queue) Get(taskID string) *Task {
	q.mu.Lock()
	defer q.mu.Unlock()
	t, ok := q.findTaskLocked(taskID)
	if !ok {
		return nil
	}
	return t.Snapshot()
}

// Update 前端推进度：合并 patch 到任务，emit task:updated + 持久化（终态立即落盘，过程去抖）。
// 若 patch 命中终态单调保护被忽略，则不广播多余事件。
func (q *Queue) Update(taskID string, patch map[string]any) {
	q.mu.Lock()
	t, ok := q.findTaskLocked(taskID)
	if !ok {
		q.mu.Unlock()
		return
	}
	changed := t.applyPatch(patch)
	if !changed {
		q.mu.Unlock()
		return
	}
	snap := t.Snapshot()
	terminal := isTerminal(snap.Status)
	if terminal {
		q.pruneFinishedLocked()
	}
	q.mu.Unlock()
	q.emitTask(snap)
	if terminal {
		q.persist()
	} else {
		q.persistDebounced()
	}
}

func (q *Queue) findTaskLocked(taskID string) (*Task, bool) {
	for _, t := range q.tasks {
		if t.ID == taskID {
			return t, true
		}
	}
	return nil, false
}

// emitTask 推送任务更新事件给前端。Details 平铺到顶层，前端可直接读 imageProgress/copyLogs 等
func (q *Queue) emitTask(t *Task) {
	if q.emitHook != nil {
		q.emitHook(t)
		return
	}
	if q.app == nil || q.app.Event == nil {
		return
	}
	q.app.Event.Emit("task:updated", flattenTask(t))
}

// flattenTask 把 Task + Details 平铺成 map[string]any，前端顶层字段直接可读。
// 先合并 Details 再写入系统核心字段，严禁 Details 中的同名键（如历史前端传的 id/status）覆盖系统字段。
func flattenTask(t *Task) map[string]any {
	out := make(map[string]any, len(t.Details)+16)
	for k, v := range t.Details {
		out[k] = v
	}
	out["id"] = t.ID
	out["type"] = t.Type
	out["status"] = t.Status
	out["total"] = t.Total
	out["completed"] = t.Completed
	out["failed"] = t.Failed
	out["progress"] = t.Progress
	out["deviceIps"] = t.DeviceIps
	out["targets"] = t.Targets
	out["deviceProgress"] = t.DeviceProgress
	out["failedTargets"] = t.FailedTargets
	out["startTime"] = t.StartTime
	out["endTime"] = t.EndTime
	out["error"] = t.Error
	out["failedAck"] = t.FailedAck
	return out
}

// HasActiveTaskForDevices 强类型检查指定类型任务中是否有活跃（running/queued/pending）任务包含任一目标 IP。
// 返回冲突的第一个设备 IP，无冲突返回空串。
func (q *Queue) HasActiveTaskForDevices(taskType string, ips []string) string {
	if len(ips) == 0 {
		return ""
	}
	want := make(map[string]struct{}, len(ips))
	for _, ip := range ips {
		if ip != "" {
			want[ip] = struct{}{}
		}
	}
	if len(want) == 0 {
		return ""
	}
	q.mu.Lock()
	defer q.mu.Unlock()
	for _, t := range q.tasks {
		if t.Type != taskType {
			continue
		}
		if isTerminal(t.getStatus()) {
			continue
		}
		for _, dip := range t.DeviceIps {
			if _, hit := want[dip]; hit {
				return dip
			}
		}
	}
	return ""
}

// persistDebounced 进度路径的去抖持久化：500ms 滚动窗口内高频更新（每实例创建、
// 上传进度等）只落盘一次。脏标记 + time.AfterFunc 实现，无额外 goroutine。
// 关键节点（Submit/onTaskDone/Cancel/Remove/ClearFinished/Stop 前）仍走 persist() 立即写。
func (q *Queue) persistDebounced() {
	if q.cm == nil {
		return
	}
	q.persistMu.Lock()
	defer q.persistMu.Unlock()
	q.persistDirty.Store(true)
	if q.persistTimer != nil {
		return // 已有待触发的定时器，滚动窗口无需重建
	}
	q.persistTimer = time.AfterFunc(500*time.Millisecond, func() {
		q.persistMu.Lock()
		q.persistTimer = nil
		if !q.persistDirty.Swap(false) {
			q.persistMu.Unlock()
			return
		}
		q.persistMu.Unlock()
		q.persist()
	})
}

// flushPersist 停机前把去抖窗口内未落盘的进度补写（Stop 调用）
func (q *Queue) flushPersist() {
	q.persistMu.Lock()
	timer := q.persistTimer
	q.persistTimer = nil
	q.persistMu.Unlock()
	if timer != nil {
		timer.Stop()
	}
	if q.persistDirty.Swap(false) {
		q.persist()
	}
}

// persist 持久化任务列表（落档）
func (q *Queue) persist() {
	if q.cm == nil {
		return
	}
	q.mu.Lock()
	snapshot := make([]*Task, 0, len(q.tasks))
	for _, t := range q.tasks {
		snapshot = append(snapshot, t.Snapshot())
	}
	q.mu.Unlock()
	snapshot = sanitizeSnapshot(snapshot)
	data, err := json.MarshalIndent(snapshot, "", "  ")
	if err != nil {
		// 序列化失败（正常不应发生，Task 字段全可序列化）——落档失败意味着重启丢任务
		log.Printf("[taskqueue] 任务落档序列化失败: %v", err)
		return
	}
	if err := os.WriteFile(q.cm.TaskQueuePath(), data, 0644); err != nil {
		// 磁盘满/权限是真实场景：一条日志把「重启丢任务」从无头案变一行定位
		log.Printf("[taskqueue] 任务落档写入失败 %s: %v", q.cm.TaskQueuePath(), err)
	}
}

// secretKeys 落档时需要抹掉的 payload 字段：任务可能携带第三方服务器 SSH 密码
// （公网穿透安装/卸载）。内存中的任务保留原值供 handler 执行，只在此处抹成空串——
// 重启后未完成任务一律标记 canceled，不再需要凭据。
var secretKeys = map[string]bool{"serverSSHPassword": true, "sshPassword": true, "password": true}

// sanitizeSnapshot 返回落档用的副本：Targets/Details 里的凭据字段抹为空串
func sanitizeSnapshot(tasks []*Task) []*Task {
	out := make([]*Task, len(tasks))
	copy(out, tasks)
	for _, t := range out {
		if len(t.Targets) > 0 {
			targets := make([]map[string]any, len(t.Targets))
			for j, tg := range t.Targets {
				targets[j] = redactSecrets(tg)
			}
			t.Targets = targets
		}
		t.Details = redactSecrets(t.Details)
	}
	return out
}

// redactSecrets 抹掉 map 里的凭据字段（无凭据字段时原样返回，避免多余分配）
func redactSecrets(m map[string]any) map[string]any {
	if m == nil {
		return nil
	}
	hit := false
	for k := range m {
		if secretKeys[k] {
			hit = true
			break
		}
	}
	if !hit {
		return m
	}
	out := make(map[string]any, len(m))
	for k, v := range m {
		if secretKeys[k] {
			out[k] = ""
			continue
		}
		out[k] = v
	}
	return out
}

// Restore 从磁盘恢复任务列表（启动时调用）
// 运行中的任务标记为 canceled（无法恢复执行）
func (q *Queue) Restore() {
	if q.cm == nil {
		return
	}
	data, err := os.ReadFile(q.cm.TaskQueuePath())
	if err != nil || len(data) == 0 {
		return
	}
	var saved []Task
	if err := json.Unmarshal(data, &saved); err != nil {
		return
	}
	q.mu.Lock()
	for i := range saved {
		t := &saved[i]
		if !isTerminal(t.Status) {
			t.Status = StatusCanceled
			now := time.Now().UnixMilli()
			t.EndTime = &now
			t.Error = "应用重启，任务中断"
		}
		q.tasks = append(q.tasks, t)
	}
	q.pruneFinishedLocked()
	q.mu.Unlock()
	log.Printf("[taskqueue] 恢复 %d 个任务", len(saved))
}

// pruneFinishedLocked 保留所有活跃任务 + 最近 maxFinishedTasks 条终态任务（按 StartTime/顺序淘汰最老终态）。
func (q *Queue) pruneFinishedLocked() {
	finished := 0
	for _, t := range q.tasks {
		if isTerminal(t.getStatus()) {
			finished++
		}
	}
	if finished <= maxFinishedTasks {
		return
	}
	toDrop := finished - maxFinishedTasks
	kept := q.tasks[:0]
	for _, t := range q.tasks {
		if toDrop > 0 && isTerminal(t.getStatus()) {
			toDrop--
			continue
		}
		kept = append(kept, t)
	}
	// 清空尾部指针防止已淘汰 Task 被底层数组继续引用（便于 GC 回收）
	for i := len(kept); i < len(q.tasks); i++ {
		q.tasks[i] = nil
	}
	q.tasks = kept
}

func sortTasks(tasks []*Task) {
	rank := func(s string) int {
		if s == StatusRunning || s == StatusQueued || s == StatusPending {
			return 0
		}
		if s == StatusFailed {
			return 1
		}
		return 2
	}
	for i := 0; i < len(tasks); i++ {
		for j := i + 1; j < len(tasks); j++ {
			ri, rj := rank(tasks[i].Status), rank(tasks[j].Status)
			if ri > rj || (ri == rj && (tasks[i].StartTime != nil && tasks[j].StartTime != nil && *tasks[i].StartTime < *tasks[j].StartTime)) {
				tasks[i], tasks[j] = tasks[j], tasks[i]
			}
		}
	}
}

var idCounter atomic.Int64

func genID() string {
	return time.Now().Format("0102150405") + "_" + itoa(int(idCounter.Add(1)))
}

func itoa(n int) string {
	if n == 0 {
		return "0"
	}
	var b [20]byte
	i := len(b)
	for n > 0 {
		i--
		b[i] = byte('0' + n%10)
		n /= 10
	}
	return string(b[i:])
}
