import { TaskQueueItem, TaskStatus, CreateTaskInput, DeviceProgress, TaskType } from './types'

/** 生成任务 ID（时间戳36进制 + 随机后缀，进程内唯一）。 */
export function genId(): string {
  return Date.now().toString(36) + Math.random().toString(36).slice(2, 8)
}

/** 兼容提取 Wails 事件载荷（ev.data 存在取 data，否则整事件对象）。 */
export function eventData<T>(evt: unknown): T {
  return ((evt as { data?: T })?.data || evt) as T
}

/** 任务是否已到终态（完成/失败/取消）。 */
export function isTerminal(status: TaskStatus): boolean {
  return status === 'completed' || status === 'failed' || status === 'canceled'
}

// ====== 辅助函数 ======

export function extractDeviceIps(targets: unknown[]): string[] {
  const ips = new Set<string>()
  for (const t of targets) {
    const obj = t as Record<string, unknown>
    const ip = obj.deviceIp || obj.deviceIP || obj.ip || (obj.device as Record<string, unknown>)?.ip
    if (typeof ip === 'string') ips.add(ip)
  }
  return Array.from(ips)
}

/** 按任务类型初始化各设备进度条目（上传镜像单条，批量创建按坑位数计）。 */
export function initDeviceProgress(input: CreateTaskInput, deviceIps: string[]): Record<string, DeviceProgress> {
  const dp: Record<string, DeviceProgress> = {}
  if (input.type === 'uploadImage') {
    for (const ip of deviceIps) dp[ip] = { total: 1, completed: 0, failed: 0 }
  } else if (input.type === 'uploadFile') {
    // 按设备统计云机数
    const targets = input.targets || []
    for (const t of targets) {
      const obj = t as Record<string, unknown>
      const ip = (obj.deviceIp || obj.deviceIP || obj.ip || '') as string
      const machines = (obj.machines as unknown[]) || []
      if (ip && machines.length > 0) {
        dp[ip] = dp[ip] || { total: 0, completed: 0, failed: 0 }
        dp[ip].total += machines.length
      }
    }
  }
  return dp
}

// ====== 后端任务合并辅助 ======

// 后端任务 ID 格式："0102150405_1"（时间戳_序号）；本地任务 ID 是 Date.now().toString(36)+random
export function isBackendTaskId(id: string): boolean {
  return /^\d{10}_\d+$/.test(id)
}

// upsertBackendTask：用后端任务更新或插入列表（后端任务为唯一来源；
// 终态单调保护：本地已进入终态时，严禁被晚到/乱序的非终态快照（如 running 100%）回滚成转圈；
// 运行中保留高频前端事件写入的瞬态字段如 speed / targetProgress，防快照到达时进度条闪回 0）
export function upsertBackendTask(prev: TaskQueueItem[], t: TaskQueueItem): TaskQueueItem[] {
  const idx = prev.findIndex(x => x.id === t.id)
  if (idx < 0) return [t, ...prev].slice(0, 200)
  const existing = prev[idx]
  if (existing && isTerminal(existing.status) && !isTerminal(t.status)) {
    return prev
  }
  const next = [...prev]
  if (!isTerminal(t.status) && existing) {
    const mergedDp: Record<string, DeviceProgress> = { ...(t.deviceProgress || {}) }
    for (const [ip, oldDp] of Object.entries(existing.deviceProgress || {})) {
      const newDp = mergedDp[ip]
      if (newDp) {
        const sameCount = newDp.completed === oldDp.completed && newDp.failed === oldDp.failed
        mergedDp[ip] = {
          ...newDp,
          speed: newDp.speed ?? oldDp.speed,
          currentFile: newDp.currentFile ?? oldDp.currentFile,
          currentMessage: newDp.currentMessage ?? oldDp.currentMessage,
          uploaded: newDp.uploaded ?? oldDp.uploaded,
          totalBytes: newDp.totalBytes ?? oldDp.totalBytes,
          currentProgress: sameCount
            ? Math.max(newDp.currentProgress ?? 0, oldDp.currentProgress ?? 0)
            : (newDp.currentProgress ?? oldDp.currentProgress),
        }
      } else {
        mergedDp[ip] = oldDp
      }
    }
    const mergedTp = { ...(existing.targetProgress || {}), ...(t.targetProgress || {}) }
    const progress = t.type === 'uploadFile'
      ? Math.max(t.progress ?? 0, existing.progress ?? 0)
      : (t.progress > 0 ? t.progress : (existing.progress ?? 0))
    next[idx] = {
      ...t,
      deviceProgress: mergedDp,
      targetProgress: Object.keys(mergedTp).length > 0 ? mergedTp : t.targetProgress,
      progress,
      downloadStage: t.downloadStage ?? existing.downloadStage,
      downloadedMB: t.downloadedMB ?? existing.downloadedMB,
      importUploaded: t.importUploaded ?? existing.importUploaded,
      importTotal: t.importTotal ?? existing.importTotal,
      importSpeed: t.importSpeed ?? existing.importSpeed,
      exportDownloaded: t.exportDownloaded ?? existing.exportDownloaded,
      exportTotal: t.exportTotal ?? existing.exportTotal,
      exportSpeed: t.exportSpeed ?? existing.exportSpeed,
    }
  } else {
    next[idx] = {
      ...t,
      targetProgress: t.targetProgress || existing?.targetProgress,
    }
  }
  return next
}

// mergeBackendTasks：初始化合并后端任务与本地任务（按 ID 去重，后端优先）
export function mergeBackendTasks(local: TaskQueueItem[], backend: TaskQueueItem[]): TaskQueueItem[] {
  const ids = new Set(backend.map(t => t.id))
  const kept = local.filter(t => !ids.has(t.id))
  return [...backend, ...kept].slice(0, 200)
}

// ====== per-target 状态推导（串行进度/详情明细共用） ======

/** 串行任务类型（后端 serialStartTasks 对齐）：配置了开机间隔时按台串行执行。 */
export const SERIAL_START_TYPES: TaskType[] = ['start', 'reset', 'restart']

/** 单台 target 状态（pending/running/interval/done/failed，interval 表示间隔等待中）。 */
export type TargetState = 'pending' | 'running' | 'interval' | 'done' | 'failed'

/** 提取 target 的设备标识（兼容 deviceIp/deviceIP 两种 key，与后端 executor 一致）。 */
export function targetIp(target: unknown): string {
  const obj = (target || {}) as Record<string, unknown>
  const ip = obj.deviceIp || obj.deviceIP || obj.ip
  return typeof ip === 'string' ? ip : ''
}

/** target 的机型名（无则空串）。 */
export function targetName(target: unknown): string {
  const name = (target as Record<string, unknown> | null)?.name
  return typeof name === 'string' ? name : ''
}

/**
 * 按任务 targets 顺序逐台推导状态（target 粒度，同一设备 IP 挂多台容器时逐台区分）：
 * - 串行任务 running（start/reset/restart，后端 dp 累加语义）：currentIndex 那台
 *   running/interval（intervalWaiting=true 时），已完成台按 dp 计数分配终态，其余 pending
 * - 等待间隔（非串行分支）：任务级 intervalWaiting=true 时 currentIndex（1-based，即「即将
 *   执行」的那台）标为 interval（后端不写 stage:"interval"，等待态只由任务级标记推导）
 * - 执行中（非串行任务）：deviceProgress[deviceIp].stage=running（后端开跑前写单台 rec）标为 running
 * - 终态分配：同一 IP 的 targets 按顺序分配 dp 计数——前 completed 台标 done、
 *   接下来 failed 台标 failed（与后端 targets 顺序串行/并发的完成次序对应）
 * - 无 dp 记录（尚未轮到）→ pending
 * 用于串行任务进度行与详情弹窗 per-target 明细区。
 */
/**
 * 终态任务 per-target 兜底：历史存量任务的 dp 是旧「单台覆盖」语义（终态
 * dp[ip].completed 恒为 1），逐台消耗完 dp 计数后剩余 target 会落成假
 * 「排队中」。任务已到终态时按任务级 completed/failed 与已分配数的差值补齐。
 * - completed/failed 任务：补不完的标 done（计数对不上时不显示假排队中）；
 * - canceled 任务：剩余 pending 保持真实「未执行」语义，不兜底。
 */
function backfillTerminalStates(task: TaskQueueItem, states: Array<{ target: unknown; ip: string; state: TargetState }>): void {
  if (task.status === 'canceled') {
    for (const s of states) {
      if (s.state === 'running' || s.state === 'interval') s.state = 'pending'
    }
    return
  }
  let doneLeft = task.completed
  let failedLeft = task.failed
  for (const s of states) {
    if (s.state === 'done') doneLeft--
    else if (s.state === 'failed') failedLeft--
  }
  for (const s of states) {
    if (s.state !== 'pending' && s.state !== 'running' && s.state !== 'interval') continue
    if (doneLeft > 0) {
      s.state = 'done'
      doneLeft--
    } else if (failedLeft > 0) {
      s.state = 'failed'
      failedLeft--
    } else {
      s.state = 'done'
    }
  }
}

/** 同一 IP 的 targets 按序消耗 dp.completed/failed 计数，分配 done/failed，用尽则 pending。 */
function allocTerminal(ip: string, rec: DeviceProgress | undefined, allocated: Record<string, { done: number; failed: number }>): TargetState {
  if (!rec) return 'pending'
  const a = (allocated[ip] = allocated[ip] || { done: 0, failed: 0 })
  if (a.done < rec.completed) {
    a.done++
    return 'done'
  }
  if (a.failed < rec.failed) {
    a.failed++
    return 'failed'
  }
  return 'pending'
}

export function perTargetStatus(task: TaskQueueItem): Array<{ target: unknown; ip: string; state: TargetState }> {
  const dp = task.deviceProgress || {}
  const targets = task.targets || []
  const explicitStates = task.targetStates || {}
  const targetProg = task.targetProgress || {}
  // 同一 IP 已分配的 done/failed 台数（dp 计数按 targets 顺序逐台消耗）
  const allocated: Record<string, { done: number; failed: number }> = {}
  // 等待间隔中的 target 序号（1-based；currentIndex 即将执行的那台）
  const waiting = task.intervalWaiting === true
  // currentIndex 缺省时按已完成数推导（与 SerialProgress 口径一致）
  const curIdx = Math.min(
    Math.max(Math.round(Number(task.currentIndex) || task.completed + task.failed + 1), 1),
    Math.max(targets.length, 1)
  )
  // 串行任务（start/reset/restart）：后端 dp 为累加语义，同 IP dp 整个执行期
  // stage=running，不能按 rec.stage 推断哪台在跑——只有 currentIndex 那台
  // running/interval，已完成台按 dp 计数分配终态，其余全部「排队中」
  const serialRunning = task.status === 'running' && SERIAL_START_TYPES.includes(task.type)
  const hasExplicit = Object.keys(explicitStates).length > 0 || Object.keys(targetProg).length > 0
  const states = targets.map((target, i) => {
    const ip = targetIp(target)
    const name = targetName(target)
    // 1. 优先消费精确 per-target 状态（后端 runBatch targetStates / 前端编排 targetProgress）
    if (hasExplicit) {
      if (waiting && i + 1 === curIdx) return { target, ip, state: 'interval' as TargetState }
      const raw = explicitStates[String(i)] || targetProg[String(i)]?.status || (name ? targetProg[`${ip}|${name}`]?.status : undefined)
      if (raw === 'done' || raw === 'failed' || raw === 'running' || raw === 'pending') {
        return { target, ip, state: raw as TargetState }
      }
      if (Object.keys(explicitStates).length > 0) {
        return { target, ip, state: 'pending' as TargetState }
      }
    }
    const rec = dp[ip]
    if (serialRunning) {
      return { target, ip, state: i + 1 === curIdx ? (waiting ? 'interval' : 'running') : allocTerminal(ip, rec, allocated) }
    }
    let state: TargetState = 'pending'
    if (waiting && i + 1 === curIdx) {
      state = 'interval'
    } else if (rec && rec.stage === 'running') {
      // 优先消耗已终态计数，避免同 IP 并发时已完成的容器仍被误标为 running
      const term = allocTerminal(ip, rec, allocated)
      state = term !== 'pending' ? term : 'running'
    } else {
      state = allocTerminal(ip, rec, allocated)
    }
    return { target, ip, state }
  })
  // 终态任务兜底：不让存量旧数据的假「排队中」透出到详情/计数
  if (isTerminal(task.status)) backfillTerminalStates(task, states)
  return states
}

/** per-target 状态计数（pending 计数即「排队中 n 台」）。 */
export function countTargetStates(states: Array<{ state: TargetState }>): Record<TargetState, number> {
  const counts: Record<TargetState, number> = { pending: 0, running: 0, interval: 0, done: 0, failed: 0 }
  for (const s of states) counts[s.state]++
  return counts
}
