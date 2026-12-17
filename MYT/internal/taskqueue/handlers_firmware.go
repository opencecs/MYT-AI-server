package taskqueue

// 固件刷写任务（firmwareFlash，single handler）：固件刷写全走任务队列，替代
// 旧即时刷写链（services/mirrorimg 的 FlashFirmware + firmware:flash-* 事件，
// 已删除）。superSdkInstall 同款 single handler 模式：持久化/恢复/任务面板进度
// 全由队列接管。
//
// 执行体复用 internal/firmware.FlashFirmware（解包定位 FIT → SHA256 → SSH/SFTP
// 推送 → POST kernel/upgrade），单任务内多台 worker 池（上限 5）并发——不用
// registerBatch（其签名无进度回调，无法推字节级上传进度）。
//
// 取消/恢复语义（**无超时兜底**——用户决策不加每台/任务级 watchdog，挂死靠设备
// 侧自身防线与用户取消）：
//   - 任务取消（Queue.Cancel → ctx 级联）→ 关闭每台 cancelCh，FlashFirmware 上传
//     中断自动清理半截远端文件（flash.go uploadWithProgress）；判定看 ctx（本
//     handler 未派生 ctx，ctx 即队列父 ctx——派生 ctx.Err() 判取消的误判陷阱见
//     handlers_supersdk.go 注释，此处无超时分支不适用，纪律同源）。
//   - 已受理（kernel/upgrade code=0）后的取消：刷写指令已发，设备必然重启生效
//     无法撤回——只停确认轮询，dp.Error 注明「已受理刷写，设备将自行生效」，
//     该台按 completed 收口不计失败。
//   - 确认超时（跨模式轮询 5min 未确认）：设备可能仍在重启，按完成收口并注明
//     「请稍后刷新查看」（与旧链 confirmed=false 语义一致）。
//   - 恢复语义：应用重启后非终态任务统一 canceled「应用重启，任务中断」
//     （queue.go Restore 通用逻辑），本类型不续跑；受理后的任务不受影响（设备侧
//     自行生效）。
import (
	"context"
	"fmt"
	"sync"

	"github.com/moyunteng/myt/internal/firmware"
)

// firmwareStagePct 阶段 → 进度百分比（单调递增，任务面板进度条用）
func firmwareStagePct(stage string) int {
	switch stage {
	case "verifyZip":
		return 5
	case "uploading":
		return 10 // 字节级进度在上传段 10→75 线性映射（见 onProgress）
	case "submitting":
		return 80
	case "rebooting":
		return 85
	case "done":
		return 100
	default:
		return 0
	}
}

// firmwareStageLabel 阶段 → 中文标签（任务面板展示；上传中段明确提示大文件耗时）
func firmwareStageLabel(stage string) string {
	switch stage {
	case "verifyZip":
		return "校验解包固件"
	case "uploading":
		return "上传固件包"
	case "submitting":
		return "提交刷写指令"
	case "rebooting":
		return "设备重启中·等待模式确认"
	case "done":
		return "完成"
	default:
		return stage
	}
}

func init() {
	registerSingle("firmwareFlash", runFirmwareFlash)
}

// runFirmwareFlash 固件刷写任务：worker 池（上限 5）并发执行每台
// firmware.FlashFirmware。终态由 executor 统一判定（handler 只推进度与计数，
// 成功台 finishDevice 计 completed，失败台 addFailed 记 failedTargets）。
func runFirmwareFlash(ctx context.Context, e *Executor, t *Task) {
	t.setStatus(StatusRunning)
	e.emitProgress(t)

	localPath, _ := t.Details["localPath"].(string)
	fwVersion, _ := t.Details["version"].(string)
	mode, _ := t.Details["mode"].(string)

	// 收集 targets（SubmitFlashTask 侧已带 deviceIp/name/deviceGen）
	type fwTarget struct {
		ip, name, deviceGen string
	}
	targets := make([]fwTarget, 0, len(t.Targets))
	for _, raw := range t.Targets {
		ip := str(raw, "deviceIp")
		if ip == "" {
			continue
		}
		targets = append(targets, fwTarget{ip: ip, name: str(raw, "name"), deviceGen: str(raw, "deviceGen")})
	}
	if len(targets) == 0 {
		t.setStatus(StatusFailed)
		t.Error = "无有效刷写目标"
		e.emitProgress(t)
		return
	}

	// 每台独立 cancelCh：任务取消 → 全部关闭（上传中断自动清理半截远端文件）。
	// cancelAll 用 once 收口，避免 goroutine 与 defer 双路径重复 close panic。
	cancels := make(map[string]chan struct{}, len(targets))
	for _, tg := range targets {
		cancels[tg.ip] = make(chan struct{})
	}
	var cancelOnce sync.Once
	cancelAll := func() {
		cancelOnce.Do(func() {
			for _, ch := range cancels {
				close(ch)
			}
		})
	}
	doneCh := make(chan struct{})
	defer close(doneCh)
	go func() {
		select {
		case <-ctx.Done():
			cancelAll()
		case <-doneCh:
		}
	}()
	defer cancelAll()

	// worker 池：上限 5 路并发（复刻 executor.go runBatch 结构）
	taskCh := make(chan fwTarget, len(targets))
	for _, tg := range targets {
		taskCh <- tg
	}
	close(taskCh)
	workers := MaxTaskConcurrency
	if workers > len(targets) {
		workers = len(targets)
	}
	var wg sync.WaitGroup
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for tg := range taskCh {
				runFirmwareFlashOne(ctx, e, t, tg.ip, tg.name, tg.deviceGen, fwVersion, mode, localPath, cancels[tg.ip])
			}
		}()
	}
	wg.Wait()
	e.emitProgress(t)
}

// runFirmwareFlashOne 单台刷写执行（worker 内串行调用）：五阶段进度映射 →
// FlashFirmware → 按结果/取消/受理后取消/确认超时收口。
func runFirmwareFlashOne(ctx context.Context, e *Executor, t *Task, ip, name, deviceGen, fwVersion, mode, localPath string, cancelCh chan struct{}) {
	push := func(dp DeviceProgress) {
		e.updateDeviceProgress(t, ip, dp)
		e.emitProgress(t)
	}
	// ① 校验解包（解包定位 FIT + SHA256）
	push(DeviceProgress{Total: 1, Stage: firmwareStageLabel("verifyZip"), CurrentProgress: firmwareStagePct("verifyZip")})

	// ② 上传（SFTP 逐块回调 → 字节级进度；上传段 10→75 线性映射）
	code, message, crossMode, err := firmware.FlashFirmware(ip, localPath, fwVersion, mode, deviceGen,
		func(done, total int64) {
			if done <= 0 || total <= 0 {
				return // 0,0 = 校验/解包阶段占位（阶段①已覆盖）
			}
			pct := firmwareStagePct("uploading") + int(done*65/total)
			push(DeviceProgress{
				Total: 1, Stage: firmwareStageLabel("uploading"),
				CurrentProgress: pct, Uploaded: done, TotalBytes: total,
			})
		},
		cancelCh,
	)

	// 取消判定看 ctx（队列父 ctx，用户取消权威来源）
	if ctx.Err() != nil {
		if err == nil && code == 0 {
			finishAcceptedFlash(t, e, push, ip) // 已受理后的取消：按完成收口
			return
		}
		push(DeviceProgress{Total: 1, Stage: "canceled", Error: "已取消"})
		return
	}
	if err != nil {
		t.addFailed(ip, name, nil, err)
		push(DeviceProgress{Total: 1, Failed: 1, Stage: "failed", Error: err.Error()})
		return
	}
	if code != 0 {
		// 业务码非 0：设备端拒绝（51=参数缺失 1001=镜像打不开 1005=跨模式被拒等）
		err := fmt.Errorf("设备返回错误码 %d: %s", code, message)
		t.addFailed(ip, name, nil, err)
		push(DeviceProgress{Total: 1, Failed: 1, Stage: "failed", Error: err.Error()})
		return
	}

	// ③ 受理成功（kernel/upgrade code=0，设备将重启生效）→ ④ 跨模式轮询确认
	//（同模式跳过，设备也重启但无需确认代际）。⑤ 终态。
	push(DeviceProgress{Total: 1, Stage: firmwareStageLabel("submitting"), CurrentProgress: firmwareStagePct("submitting")})
	if crossMode {
		push(DeviceProgress{Total: 1, Stage: firmwareStageLabel("rebooting"), CurrentProgress: firmwareStagePct("rebooting")})
		confirmed := firmware.PollNewMode(ctx, ip, mode)
		if ctx.Err() != nil {
			finishAcceptedFlash(t, e, push, ip) // 已受理后的取消：设备将自行生效
			return
		}
		if !confirmed {
			// 确认超时：设备可能仍在重启，按完成收口并注明（旧链 confirmed=false 语义）
			t.addCompleted()
			push(DeviceProgress{
				Total: 1, Completed: 1, Stage: firmwareStageLabel("done"),
				CurrentProgress: firmwareStagePct("done"),
				Error:           "模式确认超时（设备可能仍在重启），请稍后刷新查看",
			})
			return
		}
	}
	// 多设备并发任务按设备累计完成数推进总进度（绝不调用单设备专用 finishDevice 将总进度强置 100%）
	t.addCompleted()
	push(DeviceProgress{
		Total:           1,
		Completed:       1,
		Stage:           firmwareStageLabel("done"),
		CurrentProgress: firmwareStagePct("done"),
	})
}

// finishAcceptedFlash 已受理（code=0）后的取消收口：刷写指令已发，设备必然重启
// 生效无法撤回——按 completed 计数，dp.Error 注明设备将自行生效（用户可感知，
// 不算失败）。
func finishAcceptedFlash(t *Task, e *Executor, push func(DeviceProgress), ip string) {
	t.addCompleted()
	push(DeviceProgress{
		Total: 1, Completed: 1, Stage: firmwareStageLabel("done"),
		CurrentProgress: firmwareStagePct("done"),
		Error:           "已受理刷写，设备将自行生效",
	})
}
