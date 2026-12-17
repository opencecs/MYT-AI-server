import { useEffect, useRef } from 'react'
import { useTaskQueue } from '../../../hooks/taskQueue/useTaskQueue'
import { isTerminal } from '../../../hooks/taskQueue/taskQueueHelpers'
import type { TaskStatus, TaskQueueItem } from '../../../hooks/taskQueue/types'
import { recordRomUploaded, recordRomInstalled } from '../lists/romInstalled'
import { showToast } from '../../../components/ui/Toast'
import i18n from '../../../i18n/index'

/**
 * romFilePull / romUpload 任务终态消费（RomPage 级，不依赖任何子视图挂载）：
 *
 * 逐文件拉取（romFilePull）与本地上传（romUpload）在后端执行，进度经 task:updated
 * 回流——但终态的「toast + 本机列表刷新 + 上传已装记录」原来由 RomPullDialog /
 * RomUploadDialog 组件级消费，用户关闭弹窗 / 切 tab 时组件卸载，终态断链（文件
 * 实际下载完成了，toast/列表却不更新）。
 *
 * 本 hook 挂在 RomPage 顶层，对全部 romFilePull/romUpload 任务监听终态迁移：
 * - completed → 成功 toast + 刷新本机列表（onCompleted）；romUpload 另按
 *   target 还原 {host, variant} 记本地上传事实（recordRomUploaded）；
 * - failed → 错误 toast（romFilePull 失败数随之提示）；canceled → 提示 toast。
 *
 * 防重复/防历史重放：终态迁移判定（ref 级 prev-status 表）+ module 级已消费
 * Set，与 useRomZipCompletion 同型。
 */

/** 已消费过终态的任务 ID（module 级：与组件生命周期解耦） */
const settledTaskIds = new Set<string>()

/** 各任务上一状态（防重放） */
const prevStatuses = new Map<string, TaskStatus>()

/** romFilePull / romUpload target 中还原已装记录所需字段 */
interface RomTaskTarget {
  host?: string
  variant?: string
  /** 发布站路径携带（RomPullDialog 手填 URL 场景为空，不写记录） */
  channelSlug?: string
  version?: string
}

/** ROM 逐文件拉取/本地上传完成监听 hook：终态消费（toast/已装记录/列表刷新）。 */
export function useRomTaskCompletion(currentHost: string, onCompleted: () => void) {
  const { tasks } = useTaskQueue()
  const onCompletedRef = useRef(onCompleted)
  onCompletedRef.current = onCompleted

  useEffect(() => {
    for (const task of tasks) {
      if (task.type !== 'romFilePull' && task.type !== 'romUpload') continue
      const prev = observeStatus(prevStatuses, task)
      if (!isTerminal(task.status) || settledTaskIds.has(task.id)) continue
      // 只消费「非终态 → 终态」迁移：首次见到即终态（历史任务/刷新重放）静默跳过
      if (prev === undefined || isTerminal(prev)) continue
      settledTaskIds.add(task.id)
      const target = (task.targets?.[0] ?? {}) as RomTaskTarget
      if (task.status === 'completed') {
        if (task.type === 'romUpload' && target.variant) {
          // 记本地上传事实（覆盖该变体旧的发布站「已装/可更新」标记）；
          // 记录按 target.host 写入（发起主机，可能与当前选中主机不同）
          recordRomUploaded(target.host || currentHost, target.variant)
        }
        if (task.type === 'romFilePull' && target.variant && target.channelSlug && target.version) {
          // 发布站路径：记已装（原 onPulled 语义，来源 release）；手填 URL 场景
          // 缺 channelSlug/version，无法还原通道信息，不写记录（避免脏数据）
          recordRomInstalled(target.host || currentHost, target.variant, target.channelSlug, target.version)
        }
        showToast(i18n.t(task.type === 'romUpload' ? 'rom:upload.taskDone' : 'rom:pull.taskDone', {
          variant: target.variant ?? '',
        }), 'success')
        onCompletedRef.current()
      } else if (task.status === 'failed') {
        const firstErr = task.failedTargets?.[0]?.error || task.error || ''
        const key = task.type === 'romUpload' ? 'rom:upload.taskFailed' : 'rom:pull.taskFailed'
        showToast(i18n.t(key, { message: firstErr }), 'error')
      } else {
        // 区分上传取消与逐文件拉取取消（后者设备端无取消接口，需提示可能仍在下载）
        const key = task.type === 'romUpload' ? 'rom:upload.taskCancelled' : 'rom:pull.taskCancelled'
        showToast(i18n.t(key), 'warning')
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
