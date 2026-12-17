package taskqueue

import (
	"context"
	"fmt"
	"time"

	"github.com/moyunteng/myt/internal/maintenance"
)

// tebox SDK 更新任务（teboxSdkUpgrade，single handler）——v4 基座重建升级（D-5）。
//
// 旧语义（POST /self/upgrade：设备端从 newapi tebox_sdk 拉包热替换自身）已退役。
// 新语义：发布站 version 比对在前端 TeboxSdkVersionCheck（D-2：版本只看发布站）；
// 任务执行重放安装编排（maintenance.InstallTeboxSdk）：SSH → 解析发布站基座
// 镜像（/hosts/latest）→ docker pull 新镜像 → docker rm -f tebox 清基座容器 +
// compose/转换 run 重建 → 8088 /health 验证。发布站未配置/不可达直接
// 报错终止（无内置兜底）。
//
// 进度经 deviceProgress 流式推送（stage: prepare/pull/base/verify，与
// teboxInstall 共用 teboxStagePct/teboxStageLabel 映射）。

func init() {
	registerSingle("teboxSdkUpgrade", runTeboxSdkUpgrade)
	registerSingle("teboxUninstall", runTeboxUninstall)
}

// runTeboxSdkUpgrade v4 基座重建升级（单设备阻塞任务，与 runTeboxInstall 同型）。
// 整体兜底 20 分钟（内层：镜像 pull 10min + 基座启动 2min + verify 轮询
// health 60s），挂死强制标失败不占队列。
func runTeboxSdkUpgrade(ctx context.Context, e *Executor, t *Task) {
	t.setStatus(StatusRunning)
	e.emitProgress(t)
	_, deviceIP, ok := firstTarget(t)
	if !ok {
		e.emitProgress(t)
		return
	}

	e.updateDeviceProgress(t, deviceIP, DeviceProgress{Total: 1, Completed: 0, Stage: "准备", CurrentProgress: 5})
	e.emitProgress(t)
	done := make(chan error, 1)
	go func() {
		done <- maintenance.InstallTeboxSdk(deviceIP, func(stage, message string) {
			if ctx.Err() != nil {
				return
			}
			msg := truncateRunes(message, 120)
			e.updateDeviceProgress(t, deviceIP, DeviceProgress{
				Total: 1, Completed: 0,
				Stage: teboxStageLabel(stage), CurrentProgress: teboxStagePct(stage), Error: msg,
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
		err = fmt.Errorf("tebox SDK 更新整体超时（20 分钟），已中止")
	}
	if err != nil {
		// 取消（用户取消 → 队列 ctx 级联中断）：只标 canceled 进度，不计失败、
		// 不进 failedTargets，终态由 executor 判为 StatusCanceled。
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

// teboxUninstallStepPct 卸载步骤 → 进度百分比（单调递增，任务面板进度条用）
func teboxUninstallStepPct(step string) int {
	switch step {
	case "cron":
		return 20
	case "kill":
		return 55
	case "dir":
		return 85
	default:
		return 50
	}
}

// teboxUninstallStepLabel 卸载步骤 → 中文标签（任务面板展示）
func teboxUninstallStepLabel(step string) string {
	switch step {
	case "cron":
		return "清理自启配置"
	case "kill":
		return "停止进程"
	case "dir":
		return "删除安装目录"
	default:
		return step
	}
}

// runTeboxUninstall tebox_player SDK 卸载（单设备阻塞任务，与 runTeboxInstall
// 同型）：crontab 清理 → 杀进程（player + run.sh 守护）→ rm -rf 安装目录
// （存在性确认防误删）。不删基座容器。锁在提交侧 tryLockTeboxUninstall 获取
// （与安装锁互查），终态经卸载锁钩子释放。
// 整体兜底 20 分钟（内层卸载 2min），挂死强制标失败不占队列。
func runTeboxUninstall(ctx context.Context, e *Executor, t *Task) {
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
		done <- maintenance.UninstallTeboxSdkWithTimeout(deviceIP, func(step, message string) {
			if ctx.Err() != nil {
				return
			}
			msg := truncateRunes(message, 120)
			e.updateDeviceProgress(t, deviceIP, DeviceProgress{
				Total: 1, Completed: 0,
				Stage: teboxUninstallStepLabel(step), CurrentProgress: teboxUninstallStepPct(step), Error: msg,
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
		err = fmt.Errorf("tebox SDK 卸载整体超时（20 分钟），已中止")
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
