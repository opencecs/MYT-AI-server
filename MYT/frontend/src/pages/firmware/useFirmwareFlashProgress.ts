// 固件刷写进度派生（任务队列驱动）：从 useTaskQueue 的 tasks 里认领本页的
// firmwareFlash 任务，按 设备×固件 还原每台刷写进度视图。
//
// 任务匹配口径：Details.fwId（flattenTask 平铺到顶层）+ targets[].deviceIp。
// 五阶段与 Go 侧 firmwareStagePct/firmwareStageLabel 对齐（校验解包 5 →
// 上传 10-75 → 提交 80 → 重启确认 85 → done 100，字节级 Uploaded/TotalBytes）。

import { useMemo } from 'react'
import { useTranslation } from 'react-i18next'
import type { TFunction } from 'i18next'
import { useTaskQueue } from '../../hooks/taskQueue/useTaskQueue'
import type { DeviceProgress, TaskQueueItem } from '../../hooks/taskQueue/types'
import { isTerminal } from '../../hooks/taskQueue/taskQueueHelpers'

/** 单台刷写进度视图（面板/确认弹窗消费） */
export interface FlashProgressView {
  status: 'running' | 'done' | 'failed' | 'canceled'
  /** 阶段文案（Go dp.stage 直出或终态映射） */
  stage: string
  /** 百分比 0-100 */
  pct: number
  /** 字节级上传进度（上传阶段有值） */
  uploaded?: number
  totalBytes?: number
  /** 错误/提示文案（失败原因、确认超时、已受理取消等） */
  message?: string
  /** 任务 ID（任务面板跳转用） */
  taskId: string
}

/** 阶段 → 上传段内基线百分比（与 Go firmwareStagePct 对齐） */
const STAGE_PCT: Record<string, number> = {
  verifyZip: 5,
  uploading: 10,
  submitting: 80,
  rebooting: 85,
  done: 100,
}

/** 从任务 deviceProgress 还原单台视图（running 态） */
function parseRunning(dp: DeviceProgress, taskId: string): FlashProgressView {
  // 失败态（dp.Failed=1 由 Go 侧失败收口写入）
  if (dp.failed > 0) {
    return { status: 'failed', stage: '', pct: 100, message: dp.error || '', taskId }
  }
  const stage = dp.stage ?? ''
  // Go 侧已维护单调阶段百分比（校验解包 5 → 上传 10-75 → 提交 80 → 重启 85 → 100），
  // 不再用 uploaded/totalBytes 覆盖，避免上传满 100% 后进入 submitting 时倒退回 80%
  const pct = dp.currentProgress ?? STAGE_PCT[stage] ?? 0
  return {
    status: 'running',
    stage, // Go 直出中文阶段原样透传；翻译在渲染层（FirmwareFlashPanel）处理
    pct: Math.max(0, Math.min(100, pct)),
    uploaded: dp.uploaded,
    totalBytes: dp.totalBytes,
    message: dp.error,
    taskId,
  }
}

/**
 * 固件刷写进度派生 hook：fwId（0 = 不限固件，只按设备认领）+ 设备 IP 列表 →
 * 每台最新刷写进度。任务认领优先级：进行中的任务 > 最近终态任务（按 endTime
 * 降序）——同设备重复提交被后端防重拒绝，不会出现双任务并行。
 */
export function useFirmwareFlashProgress(deviceIPs: string[], fwId: number) {
  const { tasks } = useTaskQueue()
  const { t } = useTranslation('firmware')

  return useMemo(() => {
    const result = new Map<string, FlashProgressView>()
    if (deviceIPs.length === 0) return result
    const wantIPs = new Set(deviceIPs)

    // 本页相关的 firmwareFlash 任务：fwId 匹配（0=不限）+ 目标 IP 有交集
    const related = tasks.filter(task => {
      if (task.type !== 'firmwareFlash') return false
      if (fwId && task.fwId !== fwId) return false
      return (task.deviceIps ?? []).some(ip => wantIPs.has(ip))
    })
    if (related.length === 0) return result

    // 每台 IP：进行中任务优先（running/queued），否则取最近终态任务
    const active = related.filter(x => !isTerminal(x.status))
    const finished = related.filter(x => isTerminal(x.status))
    for (const ip of deviceIPs) {
      const task = active.find(x => (x.deviceIps ?? []).includes(ip)) ?? finished.find(x => (x.deviceIps ?? []).includes(ip))
      if (!task) continue
      const view = flashViewOf(task, ip, t)
      if (view) result.set(ip, view)
    }
    return result
  }, [tasks, deviceIPs, fwId, t])
}

/** 从任务还原单台视图；无该台进度记录返回 null */
function flashViewOf(task: TaskQueueItem, ip: string, t: TFunction): FlashProgressView | null {
  const dp = task.deviceProgress?.[ip]
  const taskId = task.id
  switch (task.status) {
    case 'pending':
    case 'queued': {
      return { status: 'running', stage: t('stage.queued'), pct: 0, taskId }
    }
    case 'running':
      return dp ? parseRunning(dp, taskId) : { status: 'running', stage: t('stage.queued'), pct: 0, taskId }
    case 'completed':
      return {
        status: 'done', stage: t('stage.done'), pct: 100,
        // 受理后取消/确认超时收口是 completed + dp.error 注明
        message: dp?.error, taskId,
      }
    case 'failed': {
      const failedTarget = task.failedTargets?.find(ft => ft.deviceIp === ip)
      // 多台部分失败任务中，已成功完成的单台仍应展示为 done，而非误报 failed
      if (dp && dp.completed > 0 && dp.failed === 0 && !failedTarget) {
        return { status: 'done', stage: t('stage.done'), pct: 100, message: dp.error, taskId }
      }
      return {
        status: 'failed', stage: '', pct: 100,
        message: failedTarget?.error || dp?.error || task.error || '', taskId,
      }
    }
    case 'canceled':
      // 已受理后的取消按 completed 收口（不会落到 canceled）；canceled 即受理前取消
      return { status: 'canceled', stage: '', pct: 0, message: t('stage.canceled'), taskId }
    default:
      return null
  }
}
