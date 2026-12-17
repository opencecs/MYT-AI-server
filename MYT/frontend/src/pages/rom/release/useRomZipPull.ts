import { useCallback, useMemo, useState } from 'react'
import { useTaskQueue } from '../../../hooks/taskQueue/useTaskQueue'
import type { TaskQueueItem } from '../../../hooks/taskQueue/types'
import { isTerminal } from '../../../hooks/taskQueue/taskQueueHelpers'

/** 两段式进度视图模型（进度行渲染用） */
export interface RomZipProgressView {
  /** download | upload */
  phase: 'download' | 'upload'
  /** 阶段中文标签（任务 deviceProgress.stage，Go romZipStageLabel 直出） */
  label: string
  filename: string
  sent: number
  total: number
  percent: number
}

/**
 * 从 romZipPull 任务的 deviceProgress[host] 还原两段式进度视图。
 * Go 侧 dp.stage = 「下载到本机/上传到主机」，dp.uploaded/totalBytes = 当前段字节，
 * dp.currentProgress = 两段映射后的整体 pct（下载段 5→70，上传段 70→100）。
 */
function parseZipProgress(task: TaskQueueItem, host: string): RomZipProgressView | null {
  const dp = task.deviceProgress?.[host]
  if (!dp) return null
  if (dp.stage === 'failed' || dp.stage === 'canceled' || dp.stage === 'done') return null
  const phase = dp.stage === '上传到主机' ? 'upload' : 'download'
  // currentProgress 是两段映射后的整体 pct，反推单段 pct 供进度行显示
  const overall = dp.currentProgress ?? 0
  const pct = phase === 'upload'
    ? Math.max(0, Math.min(100, Math.round((overall - 70) * 100 / 30)))
    : Math.max(0, Math.min(100, Math.round((overall - 5) * 100 / 65)))
  return {
    phase,
    label: dp.stage ?? '',
    filename: dp.currentFile ?? '',
    sent: dp.uploaded ?? 0,
    total: dp.totalBytes ?? 0,
    percent: dp.totalBytes ? pct : overall,
  }
}

/**
 * 整包直拉（PC 中转两段式）hook——任务队列化：整包下载走后端 romZipPull 任务
 * （下载→校验→上传三段全部在后端执行，进度经 task:updated 事件回流），本 hook
 * 只负责提交任务与从 tasks 派生进度/状态，不再直调 V4Service.PullRomZip。
 *
 * 进度：从任务 deviceProgress 派生（无事件监听）；取消：走通用 cancelTask
 * （Queue.Cancel → 任务 ctx → 下载/校验/上传三段级联中断），免注册专用处理器。
 */
export function useRomZipPull(host: string) {
  const { tasks, addTask, cancelTask } = useTaskQueue()
  const [submittedId, setSubmittedId] = useState<string | null>(null)

  // 从任务列表派生当前整包任务（submittedId 优先；面板恢复/刷新后按类型兜底）
  const zipTask = useMemo(() => {
    if (submittedId) {
      const t = tasks.find(x => x.id === submittedId)
      if (t) return t
      return null
    }
    // 兜底：只认领最近一个进行中的 romZipPull 任务（页面刷新后 submittedId 丢失；
    // 历史终态任务不认领，避免进入通道页时把旧任务挂上来触发终态提示）
    return tasks.find(x => x.type === 'romZipPull' && !isTerminal(x.status)) ?? null
  }, [tasks, submittedId])

  const running = !!zipTask && (zipTask.status === 'running' || zipTask.status === 'queued' || zipTask.status === 'pending')
  const progress = running && zipTask ? parseZipProgress(zipTask, host) : null

  /**
   * 提交整包直拉任务：url = 发布站 artifact 的下载地址，sha256sum 可空。
   * 返回任务 ID（供调用方 openPanel）；host 为空时 target.host 留空，Go
   * resolveRomHost 回退唯一主机。同任务重复提交由后端互斥（v4RomUploadCancels）。
   * version/channelSlug 写入 target：发起版本卡据此认领任务（URL 兜底兼容旧任务），
   * 完成消费（useRomZipCompletion，RomPage 级）据此记已装记录——channelSlug 必须随
   * 任务持久化，任何视图层级完成时都能还原通道信息。
   */
  const pullZip = useCallback(async (
    variant: string, url: string, sha256sum: string, version = '', channelSlug = '',
  ): Promise<string> => {
    const id = await addTask({
      type: 'romZipPull',
      targets: [{ deviceIp: host, variant, version, url, sha256: sha256sum, host, channelSlug }],
      deviceIps: host ? [host] : [],
      total: 1,
    })
    setSubmittedId(id)
    return id
  }, [addTask, host])

  /** 取消整包直拉任务（通用 cancelTask → 后端 TaskService.Cancel → 队列 ctx） */
  const cancelPull = useCallback(() => {
    if (zipTask) cancelTask(zipTask.id)
  }, [cancelTask, zipTask])

  return { zipTask, running, progress, pullZip, cancelPull }
}
