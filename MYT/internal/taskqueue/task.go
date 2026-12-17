package taskqueue

import (
	"context"
	"sync"
	"sync/atomic"
	"time"

	"github.com/moyunteng/myt/internal/config"
	"github.com/wailsapp/wails/v3/pkg/application"
)

const (
	MaxGlobalConcurrency = 3 // 同时最多运行 3 个任务
	MaxTaskConcurrency   = 5 // 单任务内最多 5 路并发
)

// Status 任务状态
const (
	StatusPending  = "pending"
	StatusQueued   = "queued"
	StatusRunning  = "running"
	StatusDone     = "completed"
	StatusFailed   = "failed"
	StatusCanceled = "canceled"
)

func isTerminal(status string) bool {
	return status == StatusDone || status == StatusFailed || status == StatusCanceled
}

// FailedTarget 失败目标详情
type FailedTarget struct {
	DeviceIp    string `json:"deviceIp,omitempty"`
	MachineName string `json:"machineName,omitempty"`
	Slot        *int   `json:"slot,omitempty"`
	// FilePath 涉及的文件路径（批量上传等文件类任务失败明细展示用，如「xx.apk」）
	FilePath string `json:"filePath,omitempty"`
	Error    string `json:"error"`
}

// Task 任务条目（对齐前端 TaskQueueItem）
type Task struct {
	ID             string                    `json:"id"`
	Type           string                    `json:"type"`
	Status         string                    `json:"status"`
	Total          int                       `json:"total"`
	Completed      int                       `json:"completed"`
	Failed         int                       `json:"failed"`
	Progress       int                       `json:"progress"`
	DeviceIps      []string                  `json:"deviceIps"`
	Targets        []map[string]any          `json:"targets"`
	DeviceProgress map[string]DeviceProgress `json:"deviceProgress"`
	FailedTargets  []FailedTarget            `json:"failedTargets"`
	StartTime      *int64                    `json:"startTime"`
	EndTime        *int64                    `json:"endTime"`
	Error          string                    `json:"error,omitempty"`
	// FailedAck 已确认的失败数（用户点开过任务详情后记录当时的 Failed），
	// 角标 failedCount = Failed > FailedAck 的任务数（未读提醒语义）。
	// 持久化在任务上——重启后任务从磁盘恢复，确认状态不丢（本地 state 方案重启即失效）。
	FailedAck int `json:"failedAck"`
	// 各类型特有字段（copyLogs/agentSteps/steps/stage 等）
	Details map[string]any `json:"details,omitempty"`

	mu          sync.Mutex
	backendExec bool // true=由后端 Executor 调度执行；false=由前端编排（仅存状态，onTaskDone 绝不误捞）
	cancelCtx   context.Context
	cancelFn    context.CancelFunc
}

func (t *Task) getStatus() string {
	t.mu.Lock()
	defer t.mu.Unlock()
	return t.Status
}

func (t *Task) setError(msg string) {
	t.mu.Lock()
	t.Error = msg
	t.mu.Unlock()
}

// DeviceProgress 设备维度进度
type DeviceProgress struct {
	Total           int    `json:"total"`
	Completed       int    `json:"completed"`
	Failed          int    `json:"failed"`
	CurrentProgress int    `json:"currentProgress,omitempty"`
	Stage           string `json:"stage,omitempty"`
	Error           string `json:"error,omitempty"`
	// Uploaded/TotalBytes 字节级进度（ROM 整包直拉等大文件传输用，前端展示
	// 已传/总量与速率）
	Uploaded   int64 `json:"uploaded,omitempty"`
	TotalBytes int64 `json:"totalBytes,omitempty"`
}

// Snapshot 返回线程安全的任务快照（用于事件推送/前端展示）。
// 返回 *Task 而非 Task 值——Task 内嵌 sync.Mutex，按值拷贝会复制锁（go vet 报错）。
func (t *Task) Snapshot() *Task {
	t.mu.Lock()
	defer t.mu.Unlock()
	cp := Task{
		ID:             t.ID,
		Type:           t.Type,
		Status:         t.Status,
		Total:          t.Total,
		Completed:      t.Completed,
		Failed:         t.Failed,
		Progress:       t.Progress,
		DeviceIps:      append([]string(nil), t.DeviceIps...),
		Targets:        t.Targets,
		DeviceProgress: copyDeviceProgress(t.DeviceProgress),
		FailedTargets:  append([]FailedTarget(nil), t.FailedTargets...),
		StartTime:      t.StartTime,
		EndTime:        t.EndTime,
		Error:          t.Error,
		FailedAck:      t.FailedAck,
		Details:        copyDetails(t.Details),
	}
	return &cp
}

func copyDeviceProgress(dp map[string]DeviceProgress) map[string]DeviceProgress {
	if dp == nil {
		return nil
	}
	out := make(map[string]DeviceProgress, len(dp))
	for k, v := range dp {
		out[k] = v
	}
	return out
}

// copyDetails 深拷贝 Details map（含一层嵌套 map，如 targetStates/targetProgress），
// 避免 emitTask 迭代或 JSON 序列化时与并发写入触发 concurrent map read/write。
func copyDetails(d map[string]any) map[string]any {
	if d == nil {
		return nil
	}
	out := make(map[string]any, len(d))
	for k, v := range d {
		switch m := v.(type) {
		case map[string]string:
			cp := make(map[string]string, len(m))
			for mk, mv := range m {
				cp[mk] = mv
			}
			out[k] = cp
		case map[string]any:
			cp := make(map[string]any, len(m))
			for mk, mv := range m {
				cp[mk] = mv
			}
			out[k] = cp
		default:
			out[k] = v
		}
	}
	return out
}

func (t *Task) setStatus(status string) {
	t.mu.Lock()
	t.Status = status
	if isTerminal(status) && t.EndTime == nil {
		now := time.Now().UnixMilli()
		t.EndTime = &now
	}
	t.mu.Unlock()
}

func (t *Task) addCompleted() {
	t.mu.Lock()
	t.Completed++
	t.Progress = calcProgress(t.Completed, t.Failed, t.Total)
	t.mu.Unlock()
}

func (t *Task) addFailed(deviceIp, name string, slot *int, err error) {
	t.mu.Lock()
	t.Failed++
	t.FailedTargets = append(t.FailedTargets, FailedTarget{
		DeviceIp: deviceIp, MachineName: name, Slot: slot, Error: err.Error(),
	})
	t.Progress = calcProgress(t.Completed, t.Failed, t.Total)
	t.mu.Unlock()
}

func (t *Task) setDeviceProgress(ip string, dp DeviceProgress) {
	t.mu.Lock()
	if t.DeviceProgress == nil {
		t.DeviceProgress = make(map[string]DeviceProgress)
	}
	t.DeviceProgress[ip] = dp
	t.mu.Unlock()
}

// bumpDeviceProgress 原子累加同 IP 的设备进度（worker 池下同 IP 多 target 并发，
// 读-改-写必须在锁内）。写法：不存在则按零值起算；Total 取 max（>=0），其余按
// 传入增量累加，保证 per-target 语义下同 IP 的 dp 计数只增不减。
func (t *Task) bumpDeviceProgress(ip string, bump DeviceProgress) {
	t.mu.Lock()
	if t.DeviceProgress == nil {
		t.DeviceProgress = make(map[string]DeviceProgress)
	}
	dp := t.DeviceProgress[ip]
	if bump.Total >= 0 && bump.Total > dp.Total {
		dp.Total = bump.Total
	}
	dp.Completed += bump.Completed
	dp.Failed += bump.Failed
	t.DeviceProgress[ip] = dp
	t.mu.Unlock()
}

func (t *Task) setDetail(key string, val any) {
	t.mu.Lock()
	if t.Details == nil {
		t.Details = make(map[string]any)
	}
	t.Details[key] = val
	t.mu.Unlock()
}

// setTargetState 记录批量任务单个 target（按 Targets 索引）的精确运行状态
// （pending/running/done/failed），消除并发执行时前端按索引猜测状态导致的串台。
func (t *Task) setTargetState(idx int, state string) {
	t.mu.Lock()
	if t.Details == nil {
		t.Details = make(map[string]any)
	}
	states, ok := t.Details["targetStates"].(map[string]string)
	if !ok {
		states = make(map[string]string)
		t.Details["targetStates"] = states
	}
	states[itoa(idx)] = state
	t.mu.Unlock()
}

// recomputeProgressFromDevices 按各设备 DeviceProgress 汇总重算任务总进度 t.Progress（0-100）。
// 供 single handler 与多设备进度推送路径自动同步顶层 progress，避免任务面板/详情页停在 0%。
func (t *Task) recomputeProgressFromDevices() {
	t.mu.Lock()
	defer t.mu.Unlock()
	if len(t.DeviceProgress) == 0 {
		return
	}
	// 单设备任务：直接映射该设备当前百分比（兼容 iscsiMount 等 dp.Total=阶段数、t.Total=1 的场景）
	if len(t.DeviceIps) <= 1 && len(t.DeviceProgress) == 1 {
		for _, dp := range t.DeviceProgress {
			pct := deviceProgressPct(dp)
			if pct > t.Progress || t.Progress == 0 {
				t.Progress = pct
			} else if pct < t.Progress && !isTerminal(t.Status) {
				t.Progress = pct
			}
		}
		return
	}
	// 多设备任务：按每设备 total 加权平均，分母至少覆盖任务总数（未启动的设备按 0% 计）
	var weightedSum int
	var knownWeight int
	for _, dp := range t.DeviceProgress {
		w := dp.Total
		if w <= 0 {
			w = 1
		}
		knownWeight += w
		weightedSum += deviceProgressPct(dp) * w
	}
	denom := knownWeight
	if t.Total > denom {
		denom = t.Total
	}
	if len(t.DeviceIps) > denom {
		denom = len(t.DeviceIps)
	}
	if denom <= 0 {
		return
	}
	p := weightedSum / denom
	if p < 0 {
		p = 0
	}
	if p > 100 {
		p = 100
	}
	t.Progress = p
}

func deviceProgressPct(dp DeviceProgress) int {
	if dp.Total > 0 && dp.Completed+dp.Failed >= dp.Total {
		return 100
	}
	if dp.CurrentProgress > 0 {
		if dp.CurrentProgress > 100 {
			return 100
		}
		return dp.CurrentProgress
	}
	if dp.Total > 0 {
		p := (dp.Completed + dp.Failed) * 100 / dp.Total
		if p > 100 {
			return 100
		}
		return p
	}
	return 0
}

func calcProgress(completed, failed, total int) int {
	if total <= 0 {
		return 0
	}
	p := (completed + failed) * 100 / total
	if p > 100 {
		p = 100
	}
	return p
}

// setProgress 直接设置任务总进度（供 single handler 按 category 等细分推进度）。
func (t *Task) setProgress(p int) {
	if p < 0 {
		p = 0
	}
	if p > 100 {
		p = 100
	}
	t.mu.Lock()
	t.Progress = p
	t.mu.Unlock()
}

// applyPatch 合并前端推进的 patch（仅允许安全字段：状态/进度/详情/失败目标/设备进度）
// 不允许改 ID/Type/Targets/DeviceIps/StartTime 等关键字段。
// 终态单调保护：一旦任务已进入终态（completed/failed/canceled），拒绝被乱序到达的
// 非终态 patch（如并发 IPC 晚到的 running 100%）回滚状态或覆盖字段，仅放行 failedAck。
// 返回 true 表示任务状态有变更（需广播与落盘），false 表示忽略了过期 patch。
func (t *Task) applyPatch(patch map[string]any) bool {
	t.mu.Lock()
	defer t.mu.Unlock()
	if isTerminal(t.Status) {
		// 终态任务仅允许推进未读失败确认计数 failedAck，严禁回退状态或被旧进度覆盖
		if v, ok := patch["failedAck"].(float64); ok {
			nextAck := int(v)
			if nextAck > t.FailedAck {
				t.FailedAck = nextAck
				return true
			}
		}
		return false
	}
	if v, ok := patch["status"].(string); ok && v != "" {
		t.Status = v
		if isTerminal(v) {
			if t.EndTime == nil {
				now := millisNow()
				t.EndTime = &now
			}
			if v == StatusDone && t.Progress < 100 {
				t.Progress = 100
			}
		}
	}
	if v, ok := patch["progress"].(float64); ok {
		p := int(v)
		if p < 0 {
			p = 0
		}
		if p > 100 {
			p = 100
		}
		// 同阶段进度不倒退（除非终态已固定）
		if p > t.Progress || !isTerminal(t.Status) {
			t.Progress = p
		}
		if t.Status == StatusDone && t.Progress < 100 {
			t.Progress = 100
		}
	}
	if v, ok := patch["completed"].(float64); ok {
		t.Completed = int(v)
	}
	if v, ok := patch["failed"].(float64); ok {
		t.Failed = int(v)
	}
	// 已确认失败数（角标未读提醒语义）：前端点开任务详情时推进
	if v, ok := patch["failedAck"].(float64); ok {
		t.FailedAck = int(v)
	}
	if v, ok := patch["error"].(string); ok {
		t.Error = v
	}
	// 设备进度
	if dp, ok := patch["deviceProgress"].(map[string]any); ok {
		if t.DeviceProgress == nil {
			t.DeviceProgress = make(map[string]DeviceProgress)
		}
		for ip, raw := range dp {
			if m, ok := raw.(map[string]any); ok {
				t.DeviceProgress[ip] = parseDeviceProgress(m)
			}
		}
	}
	// 失败目标
	if fts, ok := patch["failedTargets"].([]any); ok {
		t.FailedTargets = parseFailedTargets(fts)
	}
	// Details：合并子字段（各类型特有字段，如 copyLogs/agentSteps/stage 等）
	if details, ok := patch["details"].(map[string]any); ok {
		if t.Details == nil {
			t.Details = make(map[string]any)
		}
		for k, v := range details {
			t.Details[k] = v
		}
	}
	// 允许顶层直接写类型特有字段（前端习惯平铺，如 copyLogs/agentSteps 直接在 patch 顶层）
	for _, key := range []string{
		"copyLogs", "agentSteps", "agentAction", "steps", "totalSteps", "currentStepIndex", "currentStep",
		"imageProgress", "exportStage", "exportProgress", "exportDownloaded", "exportTotal", "exportSpeed",
		"importStage", "importMsg", "importUploaded", "importTotal", "importSpeed",
		"downloadStage", "downloadedMB", "stageMessage",
		"moveStage", "moveMessage", "savedPath", "currentSlot", "currentName",
		"targetStates", "targetProgress",
	} {
		if v, ok := patch[key]; ok {
			if t.Details == nil {
				t.Details = make(map[string]any)
			}
			t.Details[key] = v
		}
	}
	return true
}

// Queue 任务调度器
type Queue struct {
	mu       sync.Mutex
	tasks    []*Task
	running  map[string]*Task
	app      *application.App
	cm       *config.Manager
	executor *Executor

	// 测试钩子：非空时 emitTask 改为调用它（记录/断言推送，不依赖 Wails app）。
	// 生产路径恒为 nil，零开销。
	emitHook func(t *Task)

	// persist 去抖状态：进度路径 500ms 滚动落盘，关键节点立即写
	persistMu    sync.Mutex
	persistTimer *time.Timer
	persistDirty atomic.Bool
}

// NewQueue 创建调度器
func NewQueue(cm *config.Manager) *Queue {
	q := &Queue{
		cm:      cm,
		running: make(map[string]*Task),
	}
	q.executor = NewExecutor(q)
	return q
}

// SetApp 注入 Wails app（用于事件推送）
func (q *Queue) SetApp(app *application.App) {
	q.app = app
}

// Start 启动调度器
func (q *Queue) Start() {}

// Stop 停止调度器，取消所有运行中任务；退出前 flush 去抖窗口内未落盘的进度
func (q *Queue) Stop() {
	q.mu.Lock()
	for _, t := range q.running {
		if t.cancelFn != nil {
			t.cancelFn()
		}
	}
	q.mu.Unlock()
	q.flushPersist()
}

// parseDeviceProgress 从 map[string]any 解析设备进度
func parseDeviceProgress(m map[string]any) DeviceProgress {
	dp := DeviceProgress{}
	if v, ok := m["total"].(float64); ok {
		dp.Total = int(v)
	}
	if v, ok := m["completed"].(float64); ok {
		dp.Completed = int(v)
	}
	if v, ok := m["failed"].(float64); ok {
		dp.Failed = int(v)
	}
	if v, ok := m["currentProgress"].(float64); ok {
		dp.CurrentProgress = int(v)
	}
	if v, ok := m["stage"].(string); ok {
		dp.Stage = v
	}
	if v, ok := m["error"].(string); ok {
		dp.Error = v
	}
	if v, ok := m["uploaded"].(float64); ok {
		dp.Uploaded = int64(v)
	}
	if v, ok := m["totalBytes"].(float64); ok {
		dp.TotalBytes = int64(v)
	}
	return dp
}

// parseDeviceProgressAny 从 any（前端 details.deviceProgress）解析整个设备进度表
func parseDeviceProgressAny(v any) map[string]DeviceProgress {
	m, ok := v.(map[string]any)
	if !ok {
		return nil
	}
	out := make(map[string]DeviceProgress, len(m))
	for ip, raw := range m {
		if mm, ok := raw.(map[string]any); ok {
			out[ip] = parseDeviceProgress(mm)
		}
	}
	return out
}

// parseFailedTargets 解析失败目标列表
func parseFailedTargets(list []any) []FailedTarget {
	result := make([]FailedTarget, 0, len(list))
	for _, raw := range list {
		m, ok := raw.(map[string]any)
		if !ok {
			continue
		}
		ft := FailedTarget{
			Error: getStr(m, "error"),
		}
		ft.DeviceIp = getStr(m, "deviceIp")
		ft.MachineName = getStr(m, "machineName")
		ft.FilePath = getStr(m, "filePath")
		if v, ok := m["slot"].(float64); ok {
			s := int(v)
			ft.Slot = &s
		}
		result = append(result, ft)
	}
	return result
}

func getStr(m map[string]any, key string) string {
	if v, ok := m[key].(string); ok {
		return v
	}
	return ""
}
