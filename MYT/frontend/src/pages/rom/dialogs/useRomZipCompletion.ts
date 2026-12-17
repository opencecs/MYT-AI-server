import { useEffect, useRef } from 'react'
import { useTaskQueue } from '../../../hooks/taskQueue/useTaskQueue'
import { isTerminal } from '../../../hooks/taskQueue/taskQueueHelpers'
import type { TaskStatus, TaskQueueItem } from '../../../hooks/taskQueue/types'
import { recordRomInstalled } from '../lists/romInstalled'
import { showToast } from '../../../components/ui/Toast'
import i18n from '../../../i18n/index'

/**
 * romZipPull 任务终态消费（RomPage 级，不依赖任何子视图挂载）：
 *
 * 整包直拉（romZipPull）在后端执行，进度经 task:updated 回流——但终态（completed/
 * failed/canceled）的「已装记录写入 + toast + 本机列表刷新」原来由 PackageTimeline
 * 的终态 effect 消费，用户切到本机 tab / 退回通道网格时该组件卸载，终态断链（下载
 * 实际完成了，已装记录/徽标/已装标记却不更新）。
 *
 * 本 hook 挂在 RomPage 顶层（App mountedTabs 模型下 RomPage 挂载后不卸载），对全部
 * romZipPull 任务监听终态迁移：
 * - completed → 按 target 还原 {host, variant, channelSlug, version} 记已装 +
 *   成功 toast + 刷新本机列表（onCompleted 回调）；
 * - failed → 错误 toast；canceled → 提示 toast。
 *
 * 防重复/防历史重放（两层）：
 * - 终态迁移判定（ref 级 prev-status 表）：只消费「本会话内观察到的 running→终态
 *   迁移」——首次见到即终态（页面刷新后 List()/事件重放的历史任务）静默跳过，不弹
 *   toast 不写记录（沿用原 PackageTimeline 的 prev===null 语义）；
 * - module 级 Set：已消费任务 ID 跨重挂载/HMR 去重，消费过的一次性登记，绝不重复
 *   写记录/弹提示。
 */

/** 已消费过终态的任务 ID（module 级：与组件生命周期解耦） */
const settledTaskIds = new Set<string>()

/** romZipPull target 中完成消费所需字段（旧任务可能缺 channelSlug） */
interface RomZipTarget {
  host?: string
  variant?: string
  channelSlug?: string
  version?: string
}

/** ROM 整包拉取完成监听 hook：终态消费（已装标记/toast/列表刷新）。 */
export function useRomZipCompletion(
  currentHost: string,
  onCompleted: (channelSlug: string, variant: string, version: string) => void,
) {
  const { tasks } = useTaskQueue()
  // onCompleted 经 ref 透传：回调身份变化（host/refresh/t 依赖）不重跑 effect，
  // 终态迁移判定只看 tasks
  const onCompletedRef = useRef(onCompleted)
  onCompletedRef.current = onCompleted
  // 本会话观察到的各任务上一状态（ref 级：跨渲染保持，重挂载即重置——重挂载后
  // 首见即终态的任务按历史任务跳过）
  const prevStatusRef = useRef(new Map<string, TaskStatus>())

  useEffect(() => {
    for (const task of tasks) {
      if (task.type !== 'romZipPull') continue
      const prev = observeStatus(prevStatusRef.current, task)
      if (!isTerminal(task.status) || settledTaskIds.has(task.id)) continue
      // 只消费「非终态 → 终态」迁移：首次见到即终态（历史任务/刷新重放）或上一状态
      // 已是终态（重复渲染）→ 静默跳过
      if (prev === undefined || isTerminal(prev)) continue
      settledTaskIds.add(task.id)
      const target = (task.targets?.[0] ?? {}) as RomZipTarget
      if (task.status === 'completed') {
        // 记录写入按 target.host：记录归属发起主机（target.host 为空 = 旧任务「回退
        // 唯一主机」语义，用当前选中主机兜底）；channelSlug/version 缺失 = 加固前
        // 旧任务，无法还原通道信息，不写记录（避免写脏数据），仅提示完成
        const host = target.host || currentHost
        if (target.variant && target.version && target.channelSlug) {
          recordRomInstalled(host, target.variant, target.channelSlug, target.version)
        }
        onCompletedRef.current(target.channelSlug ?? '', target.variant ?? '', target.version ?? '')
      } else if (task.status === 'failed') {
        showToast(i18n.t('rom:release.zipPullTaskFailed', { message: task.error || task.failedTargets?.[0]?.error || '' }), 'error')
      } else {
        showToast(i18n.t('rom:release.zipCancelled'), 'warning')
      }
    }
  }, [tasks, currentHost])
}

/** 登记任务当前状态并返回上一状态（每个任务每次渲染恰好观察一次） */
function observeStatus(map: Map<string, TaskStatus>, task: TaskQueueItem): TaskStatus | undefined {
  const prev = map.get(task.id)
  map.set(task.id, task.status)
  return prev
}
