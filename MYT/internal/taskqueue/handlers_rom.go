package taskqueue

import (
	"context"
	"fmt"
	"strings"
	"time"
)

// ROM 整包直拉任务（romZipPull，single handler）。
//
// PC 中转两段式：发布站 zip → PC 临时文件（下载 + SHA256 校验）→ 上传主机（服务端
// 解压原子落盘）。执行体是 V4ServiceWrapper.PullRomZipWithProgress（ctx + 进度回调）：
// 任务 ctx 替换原来的 Background（Queue.Cancel → ctx → 下载/上传/校验三处级联中断），
// 进度回调映射为 deviceProgress（Stage: 下载到本机/上传到主机 + pct）。
//
// 互斥/取消表语义保留：PullRomZipWithProgress 内部仍走 v4RomUploadCancels
// （key=ip|variant），同变体并发拉取/上传互斥；目标主机 host 为空时由 Go
// resolveRomHost 回退唯一主机（前端单主机场景可直接提交）。

// RomZipPullProvider ROM 任务提供者接口（避免 taskqueue 直接依赖 main 包，
// setup.go 用适配器包装 V4ServiceWrapper 注入）。
type RomZipPullProvider interface {
	// PullRomZipForTask 整包直拉：ctx 取消即中断任一阶段（下载/校验/上传），
	// onProgress 进度回调（phase: download/upload，pct 0-100）。
	PullRomZipForTask(ctx context.Context, host, variant, url, sha256sum string, onProgress func(phase string, pct int, sentBytes, totalBytes int64, filename string)) error
	// RomFilePullForTask 逐文件拉取编排（romFilePull 任务）：触发设备下载 +
	// 后端轮询进度；onProgress（phase: pull，pct 0-100，当前文件）；
	// onFiles per-file 明细上抛（任务 Details.files 回流前端）。
	RomFilePullForTask(ctx context.Context, host, variant string, files []RomFilePullSpec, onProgress func(phase string, pct int, sentBytes, totalBytes int64, filename string), onFiles func(files []RomFileStatus)) error
	// UploadRomImageForTask 本地上传（romUpload 任务）：ctx 取消即中断在途上传，
	// onProgress 进度回调（phase: upload，pct 0-100）。互斥/取消表语义在
	// v4hostsvc 内部保留（v4RomUploadCancels）。
	UploadRomImageForTask(ctx context.Context, host, variant, filePath, filename string, onProgress func(phase string, pct int, sentBytes, totalBytes int64, filename string)) (ready bool, err error)
}

// RomFilePullSpec 逐文件拉取的单文件参数（v4hostsvc.RomFilePullFile 的 taskqueue 侧镜像）。
type RomFilePullSpec struct {
	Filename string
	URL      string
}

// RomFileStatus 单文件明细（Details.files 数组项，随 task:updated 回流前端）。
type RomFileStatus struct {
	Filename   string `json:"filename"`
	Status     string `json:"status"`
	Downloaded int64  `json:"downloaded"`
	Total      int64  `json:"total"`
	Error      string `json:"error,omitempty"`
}

// romZipStagePct 阶段 → 任务面板整体进度基点（下载段 5→70，校验段保持 70，
// 上传段 70→100）
func romZipStagePct(phase string, pct int) int {
	switch phase {
	case "download":
		return 5 + pct*65/100
	case "verify":
		return 70
	case "upload":
		return 70 + pct*30/100
	default:
		return pct
	}
}

// romZipStageLabel 阶段 → 中文标签（任务面板展示）
func romZipStageLabel(phase string) string {
	switch phase {
	case "download":
		return "下载到本机"
	case "upload":
		return "上传到主机"
	case "verify":
		return "校验完整性…"
	default:
		return phase
	}
}

func init() {
	registerSingle("romZipPull", runRomZipPull)
}

// runRomZipPull 单设备阻塞长任务（与 runSuperSdkInstall 同型）：置 running →
// PullRomZipForTask（进度回调映射 deviceProgress）→ 按结果记完成/失败。
// 整体兜底 2 小时（数 GB ROM 在慢速链路上两段式可能小时级），挂死强制标失败不占
// 队列。终态由 executor 统一判定（handler 只推进度与计数）。
func runRomZipPull(ctx context.Context, e *Executor, t *Task) {
	t.setStatus(StatusRunning)
	e.emitProgress(t)
	target, deviceIP, ok := firstTarget(t)
	if !ok {
		e.emitProgress(t)
		return
	}
	variant := str(target, "variant")
	url := str(target, "url")
	sha256sum := str(target, "sha256")
	// host 留空 → Go resolveRomHost 回退唯一主机（前端单主机场景）
	host := str(target, "host")
	if variant == "" || url == "" {
		err := fmt.Errorf("任务缺少 variant/url")
		t.addFailed(deviceIP, "", nil, err)
		e.updateDeviceProgress(t, deviceIP, DeviceProgress{Total: 1, Completed: 0, Failed: 1, Stage: "failed", Error: err.Error()})
		e.emitProgress(t)
		return
	}

	if e.rom == nil {
		err := fmt.Errorf("ROM 拉取服务未注入")
		t.addFailed(deviceIP, "", nil, err)
		e.updateDeviceProgress(t, deviceIP, DeviceProgress{Total: 1, Completed: 0, Failed: 1, Stage: "failed", Error: err.Error()})
		e.emitProgress(t)
		return
	}

	// 初始进度立即上抛（下载首包到达前的空窗期）：否则前端要等首次 4MB/500ms
	// 进度回调才有 deviceProgress，进度条出现滞后数秒。Stage/基点与 romZipStagePct
	// 的下载段起点一致。
	e.updateDeviceProgress(t, deviceIP, DeviceProgress{
		Total:           1,
		Completed:       0,
		Stage:           romZipStageLabel("download"),
		CurrentProgress: romZipStagePct("download", 0),
	})
	e.emitProgress(t)

	// runCtx 与超时分支联动：绝不遮蔽父 ctx，取消判定严格看外层父 ctx.Err()，避免超时被误判为取消。
	runCtx, cancel := context.WithCancel(ctx)
	defer cancel()
	done := make(chan error, 1)
	go func() {
		done <- e.rom.PullRomZipForTask(runCtx, host, variant, url, sha256sum, func(phase string, pct int, sentBytes, totalBytes int64, filename string) {
			e.updateDeviceProgress(t, deviceIP, DeviceProgress{
				Total:           1,
				Completed:       0,
				Stage:           romZipStageLabel(phase),
				CurrentProgress: romZipStagePct(phase, pct),
				Uploaded:        sentBytes,
				TotalBytes:      totalBytes,
			})
			e.emitProgress(t)
		})
	}()
	var err error
	select {
	case err = <-done:
	case <-ctx.Done():
		cancel()
		err = ctx.Err()
	case <-time.After(2 * time.Hour):
		// 超时中止：立刻掐断在途 HTTP 请求（下载/上传/校验均绑 runCtx）
		cancel()
		err = fmt.Errorf("整包直拉整体超时（2 小时），已中止")
	}
	if err != nil {
		// 取消判定看外层父 ctx（用户取消权威来源），超时不误走 canceled 分支。
		if ctx.Err() != nil || isCancellationErr(err) {
			e.updateDeviceProgress(t, deviceIP, DeviceProgress{Total: 1, Completed: 0, Stage: "canceled", Error: err.Error()})
			e.emitProgress(t)
			return
		}
		// 真实失败：明细进 failedTargets，任务面板可见失败原因
		t.addFailed(deviceIP, "", nil, err)
		e.updateDeviceProgress(t, deviceIP, DeviceProgress{Total: 1, Completed: 0, Failed: 1, Stage: "failed", Error: err.Error()})
		e.emitProgress(t)
		return
	}
	finishDevice(t, e, deviceIP, 1, true, "", nil)
}

// isCancellationErr 识别取消类错误（ctx.Cancelled / Go 侧「已取消」文案），
// 用于把取消的任务标成 canceled 语义而非失败。
func isCancellationErr(err error) bool {
	if err == nil {
		return false
	}
	if err == context.Canceled {
		return true
	}
	msg := err.Error()
	return strings.Contains(msg, "已取消") ||
		strings.Contains(msg, "context canceled") ||
		strings.Contains(msg, "canceled") ||
		strings.Contains(msg, "cancelled")
}

// ── romFilePull：ROM 逐文件拉取（后端编排「触发设备下载 + 1.5s 轮询进度」）──
//
// 一次提交含 N 文件（system/vendor/initramfs）→ 一个任务内顺序拉（对齐原前端
// useRomPullProgress 的串行语义：避免同变体多任务互相覆盖设备端临时目录），进度按
// 「文件序号 + 当前文件百分比」映射 deviceProgress。per-file 明细写 Details.files
// 随 task:updated 回流（前端进度行/发起卡内联进度直接消费）。
//
// 取消语义：设备端 POST /image/pull 无取消接口 → 队列 ctx 取消 = 停止跟踪（当前
// 文件轮询中断、剩余文件标 skipped），设备端可能继续下完在途文件。
func init() { registerSingle("romFilePull", runRomFilePull) }

// runRomFilePull 单设备阻塞长任务（与 runRomZipPull 同型）：进度经回调映射
// deviceProgress，per-file 明细经 Details.files 回流。整体兜底 2 小时（N 文件
// 慢速链路可能小时级）。
func runRomFilePull(ctx context.Context, e *Executor, t *Task) {
	t.setStatus(StatusRunning)
	e.emitProgress(t)
	target, deviceIP, ok := firstTarget(t)
	if !ok {
		e.emitProgress(t)
		return
	}
	variant := str(target, "variant")
	host := str(target, "host")
	files := parseRomFileSpecs(target["files"])
	if variant == "" || len(files) == 0 {
		err := fmt.Errorf("任务缺少 variant/files")
		romTaskFail(t, e, deviceIP, err)
		return
	}
	if e.rom == nil {
		romTaskFail(t, e, deviceIP, fmt.Errorf("ROM 拉取服务未注入"))
		return
	}

	total := len(files)
	e.updateDeviceProgress(t, deviceIP, DeviceProgress{Total: 1, Stage: romFileStageLabel(0, total), CurrentProgress: 0})
	e.emitProgress(t)

	runCtx, cancel := context.WithCancel(ctx)
	defer cancel()
	done := make(chan error, 1)
	go func() {
		done <- e.rom.RomFilePullForTask(runCtx, host, variant, files,
			func(phase string, pct int, sentBytes, totalBytes int64, filename string) {
				idx := romFileIndex(t, filename)
				e.updateDeviceProgress(t, deviceIP, DeviceProgress{
					Total:           1,
					CurrentProgress: romFileStagePct(idx, total, pct),
					Stage:           romFileStageLabel(idx, total),
					Uploaded:        sentBytes,
					TotalBytes:      totalBytes,
				})
				e.emitProgress(t)
			},
			func(list []RomFileStatus) {
				t.setDetail("files", toAnySlice(list))
				e.emitProgress(t)
			},
		)
	}()
	var err error
	select {
	case err = <-done:
	case <-ctx.Done():
		cancel()
		err = ctx.Err()
	case <-time.After(2 * time.Hour):
		cancel()
		err = fmt.Errorf("逐文件下载整体超时（2 小时），已中止")
	}
	if err != nil {
		if ctx.Err() != nil || isCancellationErr(err) {
			// 取消：只标 canceled 进度，不计失败；提示设备端可能继续下载
			e.updateDeviceProgress(t, deviceIP, DeviceProgress{Total: 1, Stage: "canceled", Error: "已取消（设备端可能仍在下载）"})
			e.emitProgress(t)
			return
		}
		romTaskFail(t, e, deviceIP, err)
		return
	}
	finishDevice(t, e, deviceIP, 1, true, "", nil)
}

// romTaskFail ROM 类 single handler 的失败收口：明细进 failedTargets + dp.failed。
func romTaskFail(t *Task, e *Executor, deviceIP string, err error) {
	t.addFailed(deviceIP, "", nil, err)
	e.updateDeviceProgress(t, deviceIP, DeviceProgress{Total: 1, Completed: 0, Failed: 1, Stage: "failed", Error: err.Error()})
	e.emitProgress(t)
}

// parseRomFileSpecs 解析 target.files（前端提交的 [{filename,url}]）。
func parseRomFileSpecs(v any) []RomFilePullSpec {
	arr, ok := v.([]any)
	if !ok {
		return nil
	}
	out := make([]RomFilePullSpec, 0, len(arr))
	for _, x := range arr {
		m, ok := x.(map[string]any)
		if !ok {
			continue
		}
		filename := str(m, "filename")
		url, _ := m["url"].(string)
		if filename == "" || url == "" {
			continue
		}
		out = append(out, RomFilePullSpec{Filename: filename, URL: url})
	}
	return out
}

// toAnySlice []RomFileStatus → []any（Details 存储口径）。
func toAnySlice(list []RomFileStatus) []any {
	out := make([]any, len(list))
	for i, f := range list {
		out[i] = f
	}
	return out
}

// romFileIndex 当前文件序号（0-based；按 Details.files 里 running 态位置推导，
// 找不到退 0）。
func romFileIndex(t *Task, filename string) int {
	t.mu.Lock()
	defer t.mu.Unlock()
	raw, ok := t.Details["files"].([]any)
	if !ok {
		return 0
	}
	for i, x := range raw {
		if fs, ok := x.(RomFileStatus); ok && fs.Filename == filename {
			return i
		}
	}
	return 0
}

// romFileStageLabel 逐文件阶段文案：「文件 N/M：system.img」。
func romFileStageLabel(idx, total int) string {
	if total <= 0 {
		return "下载中"
	}
	return fmt.Sprintf("下载文件 %d/%d", idx+1, total)
}

// romFileStagePct 文件序号+文件内百分比 → 任务整体百分比（分母 = 文件数）。
func romFileStagePct(idx, total, filePct int) int {
	if total <= 0 {
		return filePct
	}
	return (idx*100 + filePct) / total
}

// ── romUpload：ROM 本地上传（UploadRomImage 编排进队列）──
//
// 互斥/取消表语义保留（v4hostsvc 内部 v4RomUploadCancels，key=ip|variant）：
// CancelRomUpload 仍可中断（真中断，上传管道随即断开）。进度走 deviceProgress
// 回流（rom:upload-progress 直调事件路径保留，仅未队列化直调方使用）。
func init() { registerSingle("romUpload", runRomUpload) }

// runRomUpload 单设备阻塞长任务：队列 ctx 替换原 Background（Queue.Cancel → ctx
// → 在途上传 HTTP 中断），进度回调映射 deviceProgress。整体兜底 1 小时（与
// uploadTimeout 一致）。
func runRomUpload(ctx context.Context, e *Executor, t *Task) {
	t.setStatus(StatusRunning)
	e.emitProgress(t)
	target, deviceIP, ok := firstTarget(t)
	if !ok {
		e.emitProgress(t)
		return
	}
	variant := str(target, "variant")
	host := str(target, "host")
	filePath := str(target, "filePath")
	filename := str(target, "filename")
	if variant == "" || filePath == "" {
		romTaskFail(t, e, deviceIP, fmt.Errorf("任务缺少 variant/filePath"))
		return
	}
	if e.rom == nil {
		romTaskFail(t, e, deviceIP, fmt.Errorf("ROM 上传服务未注入"))
		return
	}

	e.updateDeviceProgress(t, deviceIP, DeviceProgress{
		Total:           1,
		Stage:           romZipStageLabel("upload"),
		CurrentProgress: romZipStagePct("upload", 0),
	})
	e.emitProgress(t)

	runCtx, cancel := context.WithCancel(ctx)
	defer cancel()
	done := make(chan error, 1)
	var ready bool
	go func() {
		r, err := e.rom.UploadRomImageForTask(runCtx, host, variant, filePath, filename,
			func(phase string, pct int, sentBytes, totalBytes int64, fn string) {
				e.updateDeviceProgress(t, deviceIP, DeviceProgress{
					Total:           1,
					Stage:           romZipStageLabel(phase),
					CurrentProgress: romZipStagePct(phase, pct),
					Uploaded:        sentBytes,
					TotalBytes:      totalBytes,
				})
				e.emitProgress(t)
			})
		ready = ready || r
		done <- err
	}()
	var err error
	select {
	case err = <-done:
	case <-ctx.Done():
		cancel()
		err = ctx.Err()
	case <-time.After(time.Hour):
		cancel()
		err = fmt.Errorf("上传整体超时（1 小时），已中止")
	}
	if err != nil {
		if ctx.Err() != nil || isCancellationErr(err) {
			e.updateDeviceProgress(t, deviceIP, DeviceProgress{Total: 1, Stage: "canceled", Error: err.Error()})
			e.emitProgress(t)
			return
		}
		romTaskFail(t, e, deviceIP, err)
		return
	}
	_ = ready
	finishDevice(t, e, deviceIP, 1, true, "", nil)
}
