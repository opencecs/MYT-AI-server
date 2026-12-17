package taskqueue

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/moyunteng/myt/internal/maintenance"
)

// tebox 全量根除任务（teboxClean，single handler）。
//
// 与 runTeboxUninstall（保守卸载，只删 SDK 本体）并列：根除是机器级清除
// （tebox 基座容器 + tebox-cm-* 云机容器 + 全部镜像 + /mmc/tebox 数据目录 +
// QEMU 残留 + dangling 层），删除决策在客户端算术确认弹窗，handler 直接执行。
// 执行侧复用卸载锁（uninstallUnlockFn 钩子）——同设备「装/卸/根除」互斥语义
// 一致：正在安装时拒绝根除，根除时拒绝安装/卸载。

func init() {
	registerSingle("teboxClean", runTeboxClean)
}

// teboxCleanStepPct 根除步骤（脚本 [N/7] 输出行）→ 进度百分比（单调递增）
func teboxCleanStepPct(line string) int {
	switch {
	case strings.HasPrefix(line, "[1/7]"):
		return 15
	case strings.HasPrefix(line, "[2/7]"):
		return 28
	case strings.HasPrefix(line, "[3/7]"):
		return 45
	case strings.HasPrefix(line, "[4/7]"):
		return 60
	case strings.HasPrefix(line, "[5/7]"):
		return 70
	case strings.HasPrefix(line, "[6/7]"):
		return 80
	case strings.HasPrefix(line, "[7/7]"):
		return 95
	default:
		return 50
	}
}

// runTeboxClean tebox 全量根除（单设备阻塞任务）：上传 clean-tebox.sh →
// sudo 执行 → 输出逐行推进度。锁在提交侧 tryLockTeboxUninstall 获取（与
// 安装锁互查），终态经卸载锁钩子释放。整体兜底 20 分钟（脚本层 10min），
// 挂死强制标失败不占队列。
func runTeboxClean(ctx context.Context, e *Executor, t *Task) {
	t.setStatus(StatusRunning)
	e.emitProgress(t)
	target, deviceIP, ok := firstTarget(t)
	if !ok {
		e.emitProgress(t)
		return
	}
	// 卸载锁释放（提交侧获取；无论成功失败终态都必须释放）
	if uninstallUnlockFn != nil {
		ip := str(target, "deviceIp")
		defer uninstallUnlockFn(ip)
	}

	e.updateDeviceProgress(t, deviceIP, DeviceProgress{Total: 1, Completed: 0, Stage: "准备", CurrentProgress: 5})
	e.emitProgress(t)
	done := make(chan error, 1)
	go func() {
		done <- maintenance.TeboxCleanWithTimeout(deviceIP, func(_, message string) {
			if ctx.Err() != nil {
				return
			}
			msg := message
			if r := []rune(msg); len(r) > 120 {
				msg = string(r[:120])
			}
			e.updateDeviceProgress(t, deviceIP, DeviceProgress{
				Total: 1, Completed: 0,
				Stage: msg, CurrentProgress: teboxCleanStepPct(msg), Error: msg,
			})
			e.emitProgress(t)
		})
	}()
	var err error
	select {
	case err = <-done:
	case <-ctx.Done():
		err = ctx.Err()
	case <-time.After(20 * time.Minute):
		err = fmt.Errorf("tebox 根除整体超时（20 分钟），已中止")
	}
	if err != nil {
		if ctx.Err() != nil || isCancellationErr(err) {
			e.updateDeviceProgress(t, deviceIP, DeviceProgress{Total: 1, Completed: 0, Stage: "canceled", Error: err.Error()})
			e.emitProgress(t)
			return
		}
		finishDevice(t, e, deviceIP, 1, false, "", err)
		return
	}
	finishDevice(t, e, deviceIP, 1, true, "", nil)
}
