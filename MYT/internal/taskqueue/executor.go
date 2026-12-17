// Package taskqueue 批量设备操作任务队列：任务持久化 + 后台执行 + 进度事件推送。
// 任务类型（restart/install/romZipPull 等）注册见 handlers_*.go。
package taskqueue

import (
	"context"
	"fmt"
	"log"
	"sync"
	"time"
)

// Executor 任务执行器：单任务内 5 路并发，context 取消
type Executor struct {
	queue *Queue
	sdk   SdkApiProvider
	rom   RomZipPullProvider
}

// SdkApiProvider SDK API 提供者接口（避免直接依赖 main 包）
type SdkApiProvider interface {
	RestartAndroid(deviceIP, name string) error
	StartAndroid(deviceIP, name string) error
	StopAndroid(deviceIP, name string) error
	DeleteAndroid(deviceIP, name string) error
	ResetAndroid(deviceIP, name string, start bool) error
	Shake(deviceIP, androidName string) error
	StopProxy(deviceIP, androidName string) error
	SdkUpgradeDevice(deviceIP string) (bool, error)
	// InstallSdkVersion 安装指定版本 SDK：客户端下载 zip → 上传设备 → 轮询确认版本变化
	InstallSdkVersion(deviceIP string, version int) error
	// InstallSdkVersionAny 按部署模式分流安装：v2 → InstallV2SdkVersion（string 版本），
	// 其他 → InstallSdkVersion（V3，string 版本 Atoi 转 int）。任务队列统一入口。
	InstallSdkVersionAny(deviceIP, version string) error
	// 维护类清理（单设备任务，返回 success/message，success=false 时记为失败）
	CleanLogs(deviceIP, androidName string, categories []string) (bool, string, error)
	CleanAndroidCache(deviceIP, androidName string, categories []string) (bool, string, error)
	PruneImages(deviceIP string) (int, string, error)
	// 带进度回调的清理（任务队列用，按 category 推进度）
	CleanLogsWithProgress(deviceIP, androidName string, categories []string, cb func(done, total int, stage string)) (bool, string, error)
	CleanAndroidCacheWithProgress(deviceIP, androidName string, categories []string, cb func(done, total int, stage string)) (bool, string, error)
	// iSCSI 无盘挂载/卸载（单设备长任务）
	MountIscsi(deviceIP, portal, iqn string, autoInit bool, localIP string) (bool, string, error)
	UmountIscsi(deviceIP, portal, iqn string, force bool) (bool, string, error)
	// IscsiDeviceState 返回设备 iSCSI 原始状态（有无 session / 是否已挂载 / 查询是否成功），供挂载/卸载进度推断
	IscsiDeviceState(deviceIP string) (hasSession, isMounted, ok bool)
	// ResetDevice 格式化设备磁盘（设备级清盘，设备随后自动重启）
	ResetDevice(deviceIP string) (bool, string, error)
}

// NewExecutor 创建执行器
func NewExecutor(q *Queue) *Executor {
	return &Executor{queue: q}
}

// SetSdkApi 注入 SDK API 提供者
func (e *Executor) SetSdkApi(sdk SdkApiProvider) {
	e.sdk = sdk
}

// SetRomZipPull 注入 ROM 整包直拉提供者（handlers_rom.go 的 romZipPull 任务用）
func (e *Executor) SetRomZipPull(p RomZipPullProvider) {
	e.rom = p
}

// perIpTargetCount 统计同一 deviceIp 挂几个 target（一台 ARM 服务器多个云机容器）。
// dp key 是 IP（DeviceProgress map），批量任务的 dp.Total 需按 IP 台数而非单台 1，
// 否则前端 per-target 明细的计数分配会串台。
func perIpTargetCount(targets []map[string]any) map[string]int {
	counts := make(map[string]int, len(targets))
	for _, target := range targets {
		if ip := targetIpOf(target); ip != "" {
			counts[ip]++
		}
	}
	return counts
}

// targetIpOf 提取 target 的设备 IP（兼容 deviceIp/deviceIP 两种 key，与前端 targetIp 一致）。
func targetIpOf(target map[string]any) string {
	ip, _ := target["deviceIp"].(string)
	if ip == "" {
		ip, _ = target["deviceIP"].(string)
	}
	return ip
}

// Run 执行任务：5 路并发消费 targets，context 取消则停止
func (e *Executor) Run(ctx context.Context, t *Task) {
	defer e.queue.onTaskDone(t)

	if e.sdk == nil {
		t.setError("SDK API 未注入")
		t.setStatus(StatusFailed)
		return
	}

	// 批量操作类：按 target 逐个执行，5 路并发
	if handler, ok := batchHandlers[t.Type]; ok {
		e.runBatch(ctx, t, handler)
		return
	}

	// 非批量类（下载/上传/复制等长任务）：单线程执行，由具体 handler 推进度
	if handler, ok := singleHandlers[t.Type]; ok {
		handler(ctx, e, t)
		// single handler 执行完，根据结果设置终态（handler 自己只推进度，不设状态）
		t.mu.Lock()
		canceled := ctx.Err() != nil
		failed := t.Failed
		completed := t.Completed
		if canceled {
			t.Status = StatusCanceled
		} else if failed > 0 || completed == 0 {
			t.Status = StatusFailed
			if failed == 0 {
				t.Error = "任务未完成"
			}
		} else {
			t.Status = StatusDone
		}
		if t.EndTime == nil {
			now := millisNow()
			t.EndTime = &now
		}
		t.mu.Unlock()
		return
	}

	t.setError("未知任务类型: " + t.Type)
	t.setStatus(StatusFailed)
}

// runBatch 批量任务：5 路并发执行
func (e *Executor) runBatch(ctx context.Context, t *Task, handler BatchHandler) {
	t.setStatus(StatusRunning)
	e.queue.emitTask(t.Snapshot()) // 立即推送 running 状态，让前端进度条进入进行中视觉
	total := len(t.Targets)
	if total == 0 {
		t.setStatus(StatusDone)
		return
	}

	type indexedTarget struct {
		idx    int
		target map[string]any
	}
	taskCh := make(chan indexedTarget, total)
	for i, target := range t.Targets {
		taskCh <- indexedTarget{idx: i, target: target}
	}
	close(taskCh)

	// 开机/重启类任务串行化：开机会瞬时占满设备算力，N 台同时开容易把设备
	// 打挂。配置了间隔（>0）时强制单 worker——channel FIFO 顺序 = targets
	// 顺序 = 确定性串行；执行时读配置，改设置对后续任务即时生效。
	intervalSec := 0
	if serialStartTasks[t.Type] && e.queue.cm != nil {
		intervalSec = e.queue.cm.GetStartAndroidIntervalSec()
	}
	workers := MaxTaskConcurrency
	if intervalSec > 0 && workers > 1 {
		workers = 1
	}
	if workers > total {
		workers = total
	}
	// 每个 IP 的 target 台数：dp.Total 按 IP 台数写（同 IP 多台共用一个 dp 条目）
	ipCounts := perIpTargetCount(t.Targets)
	var wg sync.WaitGroup
	var stopOnce sync.Once

	// 串行进度标记（Details.currentIndex 1-based + Details.intervalWaiting）：
	// 供前端展示「第 N / M 台」与「等待间隔中…」。并发模式不写 currentIndex。
	serial := intervalSec > 0 && workers == 1
	// setSerialDetails 写串行进度标记并推送。intervalWaiting=true 表示正在等待
	// 间隔（即将开跑第 N+1 台）；终态清理见 runBatch 尾部。
	setSerialDetails := func(currentIndex int, waiting bool) {
		t.mu.Lock()
		if t.Details == nil {
			t.Details = make(map[string]any)
		}
		t.Details["currentIndex"] = currentIndex
		t.Details["intervalWaiting"] = waiting
		t.mu.Unlock()
		e.queue.emitTask(t.Snapshot())
	}

	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			first := true
			for item := range taskCh {
				idx := item.idx
				target := item.target
				// 串行间隔：相邻 target 之间等待 N 秒（首台不等待、末台之后
				// 循环自然结束不等待）；分段睡眠保证任务取消可立即中断，且
				// 等待期间每秒推送剩余秒数（intervalRemaining）供前端倒计时。
				if !first && intervalSec > 0 {
					// 等待标记挂任务级 Details（intervalWaiting），前端读
					// currentIndex+1 推导「即将开跑第几台」
					if serial {
						t.mu.Lock()
						n := t.Completed + t.Failed + 1
						// 进入等待即写入完整剩余秒数，首帧推送就带倒计时——
						// 否则首个 1s 分段心跳到达前前端读不到
						// intervalRemaining，会先显示「剩余 0s」闪一秒。
						if t.Details == nil {
							t.Details = make(map[string]any)
						}
						t.Details["intervalRemaining"] = intervalSec
						t.mu.Unlock()
						setSerialDetails(n, true)
					}
					// 分段睡眠：每睡 1s 推一次「还剩几秒」（倒计时语义，
					// 整段睡眠则等待期零推送前端无倒计时）。剩 0 不推——
					// 最后一秒显示「剩余 1s」即为准确值，睡完直接开跑下一台。
					for elapsed := 0; elapsed < intervalSec; elapsed++ {
						select {
						case <-ctx.Done():
							stopOnce.Do(func() {
								log.Printf("[taskqueue] 任务 %s 被取消", t.ID)
							})
							return
						case <-time.After(time.Second):
						}
						remain := intervalSec - elapsed - 1
						if remain <= 0 {
							break
						}
						t.mu.Lock()
						if t.Details == nil {
							t.Details = make(map[string]any)
						}
						t.Details["intervalRemaining"] = remain
						t.mu.Unlock()
						e.queue.emitTask(t.Snapshot())
					}
					// 睡完进入下一台：清剩余秒数（intervalWaiting 由下方
					// setSerialDetails(n, false) 随开跑一起清）
					t.mu.Lock()
					delete(t.Details, "intervalRemaining")
					t.mu.Unlock()
				}
				first = false
				select {
				case <-ctx.Done():
					// 取消：停止接收新任务
					stopOnce.Do(func() {
						log.Printf("[taskqueue] 任务 %s 被取消", t.ID)
					})
					return
				default:
				}
				deviceIp := targetIpOf(target)
				name, _ := target["name"].(string)
				// 串行任务：开跑即更新 currentIndex（1-based）并清等待标记
				if serial {
					setSerialDetails(idx+1, false)
				}
				// 标记单台 target 与设备运行中（精确 per-target 状态，避免并发串台）
				t.setTargetState(idx, "running")
				e.bumpDeviceProgress(t, deviceIp, DeviceProgress{Total: ipCounts[deviceIp]})
				// 安装类任务加单台兜底超时；全部批量任务均监听 ctx.Done()，
				// 确保用户取消时立即释放 worker 与队列并发槽，不被挂死的底层调用永久卡住
				var timeout time.Duration
				if installLikeTasks[t.Type] {
					timeout = installTaskTimeout
				}
				err := runBatchTarget(ctx, handler, e.sdk, target, timeout)
				if ctx.Err() != nil {
					stopOnce.Do(func() {
						log.Printf("[taskqueue] 任务 %s 被取消", t.ID)
					})
					return
				}
				// 收口（累加语义）：同 IP 多台共用一个 dp 条目，completed/failed
				// 逐台原子累加，全部收口才落 done/failed 尾态——避免第二台完成时
				// 把已有计数整条覆盖回单台结构（旧 bug：终态 dp[ip].completed 恒为 1）
				if err != nil {
					t.setTargetState(idx, "failed")
					t.addFailed(deviceIp, name, nil, err)
					e.bumpDeviceProgress(t, deviceIp, DeviceProgress{Total: ipCounts[deviceIp], Failed: 1})
				} else {
					t.setTargetState(idx, "done")
					t.addCompleted()
					e.bumpDeviceProgress(t, deviceIp, DeviceProgress{Total: ipCounts[deviceIp], Completed: 1})
				}
				e.queue.emitTask(t.Snapshot())
			}
		}()
	}
	wg.Wait()

	// 清理 serial 细节并设置终态（所有终态统一补齐 EndTime，避免详情耗时持续跳动）
	t.mu.Lock()
	failed := t.Failed
	canceled := ctx.Err() != nil
	if canceled {
		t.Status = StatusCanceled
	} else if failed > 0 {
		t.Status = StatusFailed
		t.Error = fmt.Sprintf("%d/%d 台失败", failed, t.Total)
	} else {
		t.Status = StatusDone
	}
	if t.EndTime == nil {
		now := millisNow()
		t.EndTime = &now
	}
	delete(t.Details, "intervalWaiting")   // 等待标记不残留到终态（currentIndex 保留供展示）
	delete(t.Details, "intervalRemaining") // 剩余秒数同理（取消/失败/完成均不残留）
	t.mu.Unlock()
	e.queue.emitTask(t.Snapshot())
}

// nextTargetIndex 返回 target 在任务 targets 里的位置（1-based）：串行进度
// 行「第 N / M 台」的 N。找不到（防御）时退回 completed+failed+1。
func (e *Executor) nextTargetIndex(t *Task, target map[string]any) int {
	t.mu.Lock()
	defer t.mu.Unlock()
	for i, tg := range t.Targets {
		if len(tg) == len(target) {
			same := true
			for k, v := range target {
				if tg[k] != v {
					same = false
					break
				}
			}
			if same {
				return i + 1
			}
		}
	}
	return t.Completed + t.Failed + 1
}

// emitProgress 推送进度更新（供 singleHandler 调用）
func (e *Executor) emitProgress(t *Task) {
	e.queue.emitTask(t.Snapshot())
}

// updateDeviceProgress 更新设备维度进度（绝对值覆盖：子步骤进度路径用），
// 同时按各设备进度自动重算任务级 Progress，确保任务面板与详情页实时展示百分比。
func (e *Executor) updateDeviceProgress(t *Task, ip string, dp DeviceProgress) {
	t.setDeviceProgress(ip, dp)
	t.recomputeProgressFromDevices()
	e.queue.emitTask(t.Snapshot())
}

// bumpDeviceProgress 原子累加设备维度进度（批量 per-target 路径用）：
// Total 取 max、completed/failed 累加；同 IP 多台共用一个 dp 条目，全部收口
// 才落尾态——stage 判定读加锁后的最新计数，避免锁外 read-modify-write。
func (e *Executor) bumpDeviceProgress(t *Task, ip string, bump DeviceProgress) {
	t.bumpDeviceProgress(ip, bump)
	t.mu.Lock()
	dp := t.DeviceProgress[ip]
	stage := "running"
	if dp.Total > 0 {
		dp.CurrentProgress = (dp.Completed + dp.Failed) * 100 / dp.Total
		if dp.CurrentProgress > 100 {
			dp.CurrentProgress = 100
		}
	}
	if dp.Completed+dp.Failed >= dp.Total && dp.Total > 0 {
		if dp.Failed > 0 {
			stage = "failed"
		} else {
			stage = "done"
		}
	}
	dp.Stage = stage
	t.DeviceProgress[ip] = dp
	t.mu.Unlock()
	e.queue.emitTask(t.Snapshot())
}

// installTaskTimeout SDK 安装类任务的单台兜底超时：handler 内部虽有整体
// 超时守护（InstallSdkVersion/InstallV2SdkVersion 10min），但 SSH/SFTP 挂死
// 可能绕过所有内层超时（goroutine 泄漏不返回）——worker 层再兜一道，超时把
// 该台标失败继续跑其他 target，不让一台挂死设备占住任务永远「处理中」。
const installTaskTimeout = 15 * time.Minute

// BatchHandler 批量任务单设备执行函数
type BatchHandler func(sdk SdkApiProvider, target map[string]any) error

// runBatchTarget 单台 target 执行守护：同时监听 ctx 取消与可选超时（timeout>0 时生效）。
// 取消或超时后立即返回，不阻塞 worker 循环与队列并发槽。
func runBatchTarget(ctx context.Context, h BatchHandler, sdk SdkApiProvider, target map[string]any, timeout time.Duration) error {
	done := make(chan error, 1)
	go func() {
		done <- h(sdk, target)
	}()
	if timeout > 0 {
		timer := time.NewTimer(timeout)
		defer timer.Stop()
		select {
		case err := <-done:
			return err
		case <-ctx.Done():
			return ctx.Err()
		case <-timer.C:
			return fmt.Errorf("单台执行超时（%d 分钟），已跳过", int(timeout.Minutes()))
		}
	}
	select {
	case err := <-done:
		return err
	case <-ctx.Done():
		return ctx.Err()
	}
}

// installLikeTasks 需要单台兜底超时的任务类型（安装类：内层有锁互斥，一台
// 挂死会占住锁挡住所有安装任务——worker 层强制标失败保住队列吞吐）
var installLikeTasks = map[string]bool{
	"sdkInstall":      true,
	"superSdkInstall": true,
}

// serialStartTasks 配置了开机间隔时需要串行执行的任务类型：start（批量开机）、
// restart（批量重启，重启同样瞬时占满算力）与 reset（重置，start 默认/可选为 true
// 时重置后开机——统一按开机排队）。
var serialStartTasks = map[string]bool{
	"start":   true,
	"reset":   true,
	"restart": true,
}

// SingleHandler 长任务执行函数（自己推进度）
type SingleHandler func(ctx context.Context, e *Executor, t *Task)

var batchHandlers = map[string]BatchHandler{}
var singleHandlers = map[string]SingleHandler{}

func registerBatch(taskType string, h BatchHandler) {
	batchHandlers[taskType] = h
}

func registerSingle(taskType string, h SingleHandler) {
	singleHandlers[taskType] = h
}

// hasHandler 判断任务类型是否注册了后端 handler（batch 或 single）。
// 有则由后端执行，无则视为前端编排的长任务（仅存状态）。
func hasHandler(taskType string) bool {
	_, ok1 := batchHandlers[taskType]
	_, ok2 := singleHandlers[taskType]
	return ok1 || ok2
}
