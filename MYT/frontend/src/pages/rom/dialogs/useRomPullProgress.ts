import { useCallback, useMemo, useState } from 'react'
import { useTaskQueue } from '../../../hooks/taskQueue/useTaskQueue'
import { isTerminal } from '../../../hooks/taskQueue/taskQueueHelpers'
import type { TaskQueueItem } from '../../../hooks/taskQueue/types'

/** 单文件下载任务状态（前端视图模型，RomPullDialog / PackageTimeline 共用） */
export interface RomFileTask {
  filename: string
  /** 所属任务 ID（romFilePull 队列任务；'' = 尚未提交） */
  taskId: string
  status: 'idle' | 'pending' | 'running' | 'completed' | 'failed' | 'skipped'
  downloaded: number
  total: number
  error: string
}

/** 后端 Details.files 单文件明细（Go RomFileStatus，flattenTask 平铺到 task.files） */
interface RomFileStatusDetail {
  filename: string
  status: string
  downloaded: number
  total: number
  error?: string
}

/** RomFileTask 的合法状态集合（Details.files.status 越界防御） */
const ROM_FILE_STATUSES = ['pending', 'running', 'completed', 'failed', 'skipped'] as const

/** 从任务 Details.files 派生 per-file 视图（任务不存在返回 []） */
export function romFileTasksOf(task: TaskQueueItem | null | undefined): RomFileTask[] {
  const files = task?.files as RomFileStatusDetail[] | undefined
  if (!task || !Array.isArray(files)) return []
  return files.map(f => ({
    filename: f.filename,
    taskId: task.id,
    status: (ROM_FILE_STATUSES as readonly string[]).includes(f.status)
      ? (f.status as RomFileTask['status'])
      : 'pending',
    downloaded: f.downloaded ?? 0,
    total: f.total ?? 0,
    error: f.error ?? '',
  }))
}

/**
 * ROM 逐文件下载 hook——任务队列化（自组件级 1.5s 轮询改造）：
 *
 * 逐文件下载走后端 romFilePull 任务（触发设备 POST /image/pull + 1.5s 轮询
 * /image/status 全部在后端执行，进度经 task:updated 事件回流），本 hook 只负责
 * 提交任务与从 tasks 派生 per-file 进度/状态，不再直调 V4Service。
 *
 * 队列化收益：切模式/切 tab/切页面不断链（RomPage 在 App mountedTabs 模型下
 * 常驻）；取消走通用 cancelTask（设备端无取消接口 → 后端停止跟踪并提示设备端
 * 可能继续下载）。终态消费（toast/刷新）在 RomPage 级 useRomPullCompletion。
 */
export function useRomPullProgress(host: string) {
  const { tasks, addTask, cancelTask } = useTaskQueue()
  const [submittedId, setSubmittedId] = useState<string | null>(null)
  // 弹窗表单的待下载文件名（提交前 idle 占位行）
  const [preRows, setPreRows] = useState<string[]>([])

  // 认领当前任务：submittedId 优先；面板恢复/刷新后按类型兜底（只认领进行中的，
  // 历史终态任务不认领，避免打开弹窗把旧任务挂上来）
  const task = useMemo(() => {
    if (submittedId) return tasks.find(x => x.id === submittedId) ?? null
    return tasks.find(x => x.type === 'romFilePull' && !isTerminal(x.status) && (!host || (x.deviceIps ?? []).includes(host))) ?? null
  }, [tasks, submittedId, host])

  const running = !!task && !isTerminal(task.status)

  const fileTasks = useMemo<RomFileTask[]>(() => {
    const derived = romFileTasksOf(task)
    if (derived.length > 0) return derived
    // 未提交：预置 idle 占位行（RomPullDialog 表单行内进度提示用）
    return preRows.map(f => ({ filename: f, taskId: '', status: 'idle' as const, downloaded: 0, total: 0, error: '' }))
  }, [task, preRows])

  /** 预置任务行（弹窗打开时调用，重置认领） */
  const initTasks = useCallback((filenames: string[]) => {
    setSubmittedId(null)
    setPreRows(filenames)
  }, [])

  /**
   * 提交逐文件下载任务（一个任务内顺序拉 N 文件，后端编排）。返回任务 ID。
   * variant 为目标变体名；files 按 {filename → url} 携带；meta（channelSlug/
   * version，发布站路径）随 target 持久化——终态消费（useRomTaskCompletion）
   * 据此还原已装记录；RomPullDialog 手填 URL 场景 meta 为空，不写记录。
   */
  const pullFiles = useCallback(async (
    variant: string,
    files: { filename: string; url: string }[],
    meta?: { channelSlug?: string; version?: string },
  ) => {
    const id = await addTask({
      type: 'romFilePull',
      targets: [{ deviceIp: host, host, variant, files, ...meta }],
      deviceIps: host ? [host] : [],
      total: 1,
    })
    setSubmittedId(id)
    setPreRows([])
    return id
  }, [addTask, host])

  /** 取消当前任务（通用 cancelTask → 后端队列 ctx → 停止跟踪） */
  const cancelPull = useCallback(() => {
    if (task) cancelTask(task.id)
  }, [cancelTask, task])

  return { task, tasks: fileTasks, running, initTasks, pullFiles, cancelPull }
}
