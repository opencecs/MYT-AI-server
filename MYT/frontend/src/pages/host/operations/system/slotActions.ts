import * as SdkApiService from '../../../../../bindings/github.com/moyunteng/myt/services/sdkapi/sdkapiservicewrapper'
import * as ScreenshotService from '../../../../../bindings/github.com/moyunteng/myt/services/devicesvc/screenshotservicewrapper'
import * as ScreencastService from '../../../../../bindings/github.com/moyunteng/myt/services/screencastsvc/screencastservicewrapper'
import { AndroidInfo } from '../../../../types/index'
import { getDeviceId } from '../../../../utils/device/deviceId'
import { emitSlotStatus } from '../../../../utils/net/wailsEvent'
import { useDeployMode } from '../../../../hooks/ui/useDeployMode'
import { useTaskQueue, waitForTaskEnd, registerTaskAbort, unregisterTaskAbort } from '../../../../hooks/taskQueue/useTaskQueue'

/** 开机/切换云机走任务队列。
 *  - 仅开机（type='start'）：有后端 handler，由后端 executor 执行，前端只提交并等待结果
 *    （⚠️ 前端再直调 StartAndroid 会与后端执行双发）
 *  - 切换（type='switchAndroid'）：无后端 handler，前端编排执行——先停当前运行中云机，再启选中云机
 *  返回 true 表示成功提交并执行完毕。 */
export async function runSwitchOrStartTask(
  mode: ReturnType<typeof useDeployMode>['mode'],
  addTask: ReturnType<typeof useTaskQueue>['addTask'],
  updateTask: ReturnType<typeof useTaskQueue>['updateTask'],
  target: AndroidInfo,
  running?: AndroidInfo,
  labels: { start?: string; stop?: string } = {},
): Promise<boolean> {
  const targetIP = getDeviceId(target, mode)

  // 空标识符防护：设备信息未就绪（ip/device_id 尚未填充）时不执行，避免"设备标识符为空"失败
  if (!targetIP) {
    return false
  }

  const steps: { label: string; fn: () => Promise<unknown>; deviceIp: string; name: string }[] = []
  if (running && running.name !== target.name) {
    const runningIP = getDeviceId(running, mode)
    steps.push({
      label: labels.stop || `Stop ${running.name}`,
      fn: () => SdkApiService.StopAndroid(runningIP, running.name),
      deviceIp: runningIP, name: running.name,
    })
  }
  if (target.status !== 'running') {
    steps.push({
      label: labels.start || `Start ${target.name}`,
      fn: () => SdkApiService.StartAndroid(targetIP, target.name),
      deviceIp: targetIP, name: target.name,
    })
  }
  if (steps.length === 0) return true // 已是目标运行中

  const deviceIps = [targetIP]
  const type = running && running.name !== target.name ? 'switchAndroid' : 'start'
  const taskId = await addTask({
    type,
    targets: steps.map(s => ({ deviceIp: s.deviceIp, name: s.name, label: s.label })),
    deviceIps,
    total: steps.length,
  })

  // 乐观状态（与 useBatchActions.runSdkBatch 对齐）：提交后立即置过渡状态 + 清旧截图，
  // 不等后端执行+查询链——公网模式该链秒级延迟，期间 UI 停留旧状态表现为"点了没反应"。
  // 意图保护（statusIntent 30s）防执行期间的旧状态回灌。
  if (running && running.name !== target.name) {
    const runningIP = getDeviceId(running, mode)
    ScreenshotService.InvalidateSlot(runningIP, running.indexNum).catch(() => {})
    emitSlotStatus(`${runningIP}_${running.indexNum}`, 'stopped')
  }
  if (target.status !== 'running') {
    ScreenshotService.InvalidateSlot(targetIP, target.indexNum).catch(() => {})
    emitSlotStatus(`${targetIP}_${target.indexNum}`, 'starting')
  }

  // start 有后端 handler（后端 executor 执行）；switchAndroid 无 handler（前端编排执行）
  if (type === 'switchAndroid') {
    const ac = new AbortController()
    registerTaskAbort(taskId, ac)
    updateTask(taskId, { status: 'running', startTime: Date.now() })
    let completed = 0, failed = 0
    const failedTargets: Array<{ deviceIp: string; machineName: string; error: string }> = []
    const targetProgress: Record<string, { status: 'pending' | 'running' | 'done' | 'failed'; progress: number; stage?: string; error?: string }> = {}
    try {
      for (const [idx, s] of steps.entries()) {
        if (ac.signal.aborted) break
        targetProgress[String(idx)] = { status: 'running', progress: 20, stage: s.label }
        updateTask(taskId, { targetProgress: { ...targetProgress } })
        try {
          await s.fn()
          completed++
          targetProgress[String(idx)] = { status: 'done', progress: 100, stage: 'done' }
        } catch (err) {
          if (ac.signal.aborted) break
          failed++
          const msg = err instanceof Error ? err.message : String(err)
          failedTargets.push({ deviceIp: s.deviceIp, machineName: s.name, error: msg })
          targetProgress[String(idx)] = { status: 'failed', progress: 0, stage: 'failed', error: msg }
        }
        if (failed > 0 || ac.signal.aborted) break
        if (idx + 1 < steps.length) {
          const progress = Math.min(99, Math.round((completed + failed) / steps.length * 100))
          updateTask(taskId, { progress, completed, failed, failedTargets: [...failedTargets], targetProgress: { ...targetProgress }, status: 'running' })
        }
      }
      if (ac.signal.aborted) {
        updateTask(taskId, { status: 'canceled', completed, failed, failedTargets: [...failedTargets], targetProgress: { ...targetProgress }, endTime: Date.now() })
        return false
      }
      const ok = failed === 0
      updateTask(taskId, {
        status: ok ? 'completed' : 'failed',
        progress: 100,
        completed,
        failed,
        failedTargets: [...failedTargets],
        targetProgress: { ...targetProgress },
        ...(ok ? {} : { error: failedTargets[0]?.error || '' }),
        endTime: Date.now(),
      })
      if (ok) refreshProjectionTitle(targetIP, target)
      return ok
    } catch (err) {
      if (ac.signal.aborted) {
        updateTask(taskId, { status: 'canceled', completed, failed, failedTargets: [...failedTargets], targetProgress: { ...targetProgress }, endTime: Date.now() })
      } else {
        updateTask(taskId, { status: 'failed', error: err instanceof Error ? err.message : String(err), endTime: Date.now() })
      }
      return false
    } finally {
      unregisterTaskAbort(taskId)
    }
  }

  // 后端执行：等待终态
  const task = await waitForTaskEnd(taskId)
  const ok = !!task && task.status === 'completed'
  if (ok) refreshProjectionTitle(targetIP, target)
  return ok
}

/** 切换/开机成功后刷新投屏窗口标题：窗口按「设备_坑位」复用（不重建），
 *  标题只在启动时算一次，不刷新会停留在旧实例的名称/备注。 */
function refreshProjectionTitle(deviceIP: string, target: AndroidInfo) {
  ScreencastService.UpdateProjectionTitleByInstanceID(deviceIP, target.indexNum, target.id).catch(() => {})
}
