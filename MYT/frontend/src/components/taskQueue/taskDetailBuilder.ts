import i18n from '../../i18n'
import type { TaskQueueItem, TaskType, TargetProgress, DeviceProgress } from '../../hooks/taskQueue/types'
import { perTargetStatus, targetName, targetIp } from '../../hooks/taskQueue/taskQueueHelpers'
import { computeTaskProgress, displayDeviceId, formatBytes, isTerminal } from './taskQueuePanelUtils'

export type NodeStatus = 'pending' | 'running' | 'done' | 'failed' | 'canceled'

export interface DetailNodeRow {
  key: string
  label: string
  hostIp: string
  rawIp: string
  status: NodeStatus
  progress: number
  fileName?: string
  detailText: string
  statusText: string
  speed?: number
  error?: string
}

export interface HostGroup {
  key: string
  hostIp: string
  rawIp: string
  countLabel: string
  status: NodeStatus
  progress: number
  fileName?: string
  speed?: number
  statusText: string
  children: DetailNodeRow[]
}

export interface TaskDetailModel {
  isGrouped: boolean
  isFileTask: boolean
  hostCount: number
  objectCount: number
  groups: HostGroup[]
  flatRows: DetailNodeRow[]
  counts: {
    all: number
    running: number
    completed: number
    failed: number
    pending: number
  }
}

const FILE_TRANSFER_TYPES = new Set<TaskType>([
  'uploadFile',
  'uploadImage',
  'downloadImage',
  'importAndroid',
  'exportAndroid',
  'romZipPull',
  'romFilePull',
  'romUpload',
  'firmwareFlash',
])

const INSTANCE_LEVEL_TYPES = new Set<TaskType>([
  'uploadFile',
  'restart',
  'start',
  'shutdown',
  'delete',
  'reset',
  'shake',
  'closeS5',
  'switchModel',
  'updateImage',
  'create',
  'deleteDeviceModel',
  'switchAndroid',
])

function baseName(path: string | undefined): string {
  if (!path) return ''
  return path.split(/[\\/]/).pop() || path
}

function findFailedError(task: TaskQueueItem, rawIp: string, machineName?: string, slot?: number, filePath?: string): string {
  const fts = task.failedTargets || []
  const exact = fts.find(f =>
    (f.deviceIp || '') === rawIp
    && (!machineName || !f.machineName || f.machineName === machineName)
    && (slot == null || f.slot == null || f.slot === slot)
    && (!filePath || !f.filePath || String(f.filePath) === filePath)
  )
  if (exact?.error) return String(exact.error)
  const byName = machineName ? fts.find(f => (f.deviceIp || '') === rawIp && f.machineName === machineName) : undefined
  if (byName?.error) return String(byName.error)
  const byIp = fts.find(f => (f.deviceIp || '') === rawIp && !f.machineName)
  return byIp?.error ? String(byIp.error) : ''
}

function countRows(rows: DetailNodeRow[]) {
  let running = 0
  let completed = 0
  let failed = 0
  let pending = 0
  for (const r of rows) {
    if (r.status === 'running') running++
    else if (r.status === 'done') completed++
    else if (r.status === 'failed') failed++
    else if (r.status === 'pending') pending++
  }
  return { all: rows.length, running, completed, failed, pending }
}

/** 将多个子节点聚合为主机父行（用于「按主机展开」层级表格）。 */
function buildHostGroup(rawIp: string, children: DetailNodeRow[], dp: DeviceProgress | undefined, task: TaskQueueItem): HostGroup {
  const t = i18n.t.bind(i18n)
  const hostIp = displayDeviceId(rawIp) || rawIp || '-'
  const total = children.length
  const doneN = children.filter(c => c.status === 'done').length
  const failN = children.filter(c => c.status === 'failed').length
  const runN = children.filter(c => c.status === 'running').length
  const cancelN = children.filter(c => c.status === 'canceled').length

  let status: NodeStatus = 'pending'
  if (runN > 0) status = 'running'
  else if (failN > 0 && doneN + failN >= total) status = 'failed'
  else if (doneN === total && total > 0) status = 'done'
  else if (failN > 0) status = 'failed'
  else if (cancelN > 0 && doneN + cancelN >= total) status = 'canceled'
  else if (task.status === 'canceled') status = 'canceled'

  // 主机进度百分比：优先实时子进度平均，其次 deviceProgress.currentProgress
  let progress = 0
  if (status === 'done') {
    progress = 100
  } else if (total > 0) {
    const childAvg = Math.round(children.reduce((s, c) => s + c.progress, 0) / total)
    const dpPct = dp?.currentProgress ?? 0
    progress = status === 'running' ? Math.max(childAvg, dpPct) : childAvg
  }
  if (status === 'failed' && failN + doneN >= total) {
    progress = 100
  }

  const activeChild = children.find(c => c.status === 'running') || children.find(c => c.fileName) || children[0]
  const fileName = dp?.currentFile || activeChild?.fileName || (typeof task.imageName === 'string' ? task.imageName : undefined)
  const speed = dp?.speed ?? activeChild?.speed

  let statusText = ''
  if (status === 'done') statusText = t('taskQueue.status.completed')
  else if (status === 'failed') statusText = failN > 1 ? `${t('taskQueue.status.failed')} (${failN})` : t('taskQueue.status.failed')
  else if (status === 'canceled') statusText = t('taskQueue.status.canceled')
  else if (status === 'pending') statusText = t('taskQueue.detail.pending')
  else {
    const speedPart = speed != null && speed > 0 ? `${speed.toFixed(1)} MB/s` : ''
    statusText = speedPart ? `${speedPart} · ${progress}%` : `${progress}%`
  }

  return {
    key: `host:${rawIp}`,
    hostIp,
    rawIp,
    countLabel: t('taskQueue.detail.hostInstanceCount', { count: total }),
    status,
    progress,
    fileName,
    speed,
    statusText,
    children,
  }
}

/** 为 uploadFile 构建主机→云机实例层级行。 */
function buildUploadFileModel(task: TaskQueueItem): TaskDetailModel {
  const t = i18n.t.bind(i18n)
  const tpMap = task.targetProgress || {}
  const dpMap = task.deviceProgress || {}
  const targets = (task.targets || []) as Array<Record<string, unknown>>
  const byHost = new Map<string, DetailNodeRow[]>()

  // 展开 targets：每条可能是 { deviceIp, machines: [{ name }], filePath }
  let seq = 0
  for (let i = 0; i < targets.length; i++) {
    const tg = targets[i]
    const rawIp = targetIp(tg)
    const hostIp = displayDeviceId(rawIp) || rawIp || '-'
    const filePath = typeof tg.filePath === 'string' ? tg.filePath : ''
    const fileName = baseName(filePath)
    const machines = Array.isArray(tg.machines) && tg.machines.length > 0
      ? (tg.machines as Array<Record<string, unknown>>)
      : [{ name: targetName(tg) || `#${i + 1}` }]

    for (const m of machines) {
      const name = String(m.name || `#${seq + 1}`)
      const exactTp: TargetProgress | undefined =
        (fileName ? tpMap[`${rawIp}|${name}|${fileName}`] : undefined)
        || tpMap[`${rawIp}|${name}`]
        || tpMap[String(i)]
      const failErr = findFailedError(task, rawIp, name, undefined, filePath)
      const dp = dpMap[rawIp]

      let status: NodeStatus = 'pending'
      let progress = 0
      if (exactTp?.status) {
        status = exactTp.status === 'done' ? 'done' : exactTp.status === 'failed' ? 'failed' : exactTp.status === 'running' ? 'running' : exactTp.status === 'canceled' ? 'canceled' : 'pending'
        progress = exactTp.progress ?? (status === 'done' ? 100 : 0)
      } else if (failErr) {
        status = 'failed'
        progress = 0
      } else if (task.status === 'completed') {
        status = 'done'
        progress = 100
      } else if (task.status === 'canceled') {
        status = 'canceled'
        progress = 0
      } else if (dp && dp.total > 0 && dp.completed >= dp.total && dp.failed === 0) {
        status = 'done'
        progress = 100
      }
      // 终态收敛：任务整体已结束但单云机瞬态仍停在 running/pending 时强制收口，避免详情表残留转圈
      if (isTerminal(task.status) && (status === 'running' || status === 'pending')) {
        if (failErr) {
          status = 'failed'
          progress = 0
        } else if (task.status === 'completed') {
          status = 'done'
          progress = 100
        } else if (task.status === 'failed') {
          status = 'failed'
          progress = 0
        } else {
          status = 'canceled'
          progress = 0
        }
      }

      const displayFile = exactTp?.fileName || fileName || dp?.currentFile || ''
      const errText = exactTp?.error || failErr || ''
      let detailText = ''
      let statusText = ''

      if (status === 'done') {
        detailText = displayFile ? `${displayFile} · ${t('taskQueue.detail.distributedVerified')}` : t('taskQueue.detail.distributedVerified')
        statusText = t('taskQueue.status.completed')
      } else if (status === 'failed') {
        detailText = errText || (displayFile ? `${displayFile} · ${t('taskQueue.status.failed')}` : t('taskQueue.status.failed'))
        statusText = t('taskQueue.status.failed')
      } else if (status === 'canceled') {
        detailText = displayFile ? `${displayFile} · ${t('taskQueue.status.canceled')}` : t('taskQueue.status.canceled')
        statusText = t('taskQueue.status.canceled')
      } else if (status === 'running') {
        const stageHint = exactTp?.stage === 'installing'
          ? (exactTp.message || t('status.installing'))
          : (exactTp?.uploaded != null && exactTp?.totalBytes
            ? `${formatBytes(exactTp.uploaded)} / ${formatBytes(exactTp.totalBytes)}`
            : '')
        detailText = [displayFile, stageHint].filter(Boolean).join(' · ') || t('taskQueue.processing')
        statusText = `${progress}%`
      } else {
        detailText = displayFile ? `${displayFile} · ${t('taskQueue.detail.waitingProcess')}` : t('taskQueue.detail.waitingProcess')
        statusText = t('taskQueue.detail.pending')
      }

      const row: DetailNodeRow = {
        key: `${rawIp}|${name}|${fileName}|${seq++}`,
        label: name,
        hostIp,
        rawIp,
        status,
        progress,
        fileName: displayFile,
        detailText,
        statusText,
        speed: exactTp?.speed,
        error: errText || undefined,
      }
      const list = byHost.get(rawIp) || []
      list.push(row)
      byHost.set(rawIp, list)
    }
  }

  const groups: HostGroup[] = []
  const allChildren: DetailNodeRow[] = []
  for (const [rawIp, children] of byHost.entries()) {
    groups.push(buildHostGroup(rawIp, children, dpMap[rawIp], task))
    allChildren.push(...children)
  }

  return {
    isGrouped: true,
    isFileTask: true,
    hostCount: groups.length || task.deviceIps?.length || 0,
    objectCount: allChildren.length || task.total || 0,
    groups,
    flatRows: allChildren,
    counts: countRows(allChildren),
  }
}

/** 为实例级批量任务（restart/start/shutdown/delete/reset/switchModel/updateImage/create 等）构建主机→实例层级行。 */
function buildInstanceBatchModel(task: TaskQueueItem): TaskDetailModel {
  const t = i18n.t.bind(i18n)
  const dpMap = task.deviceProgress || {}
  const tpMap = task.targetProgress || {}
  const states = perTargetStatus(task)
  const byHost = new Map<string, DetailNodeRow[]>()

  states.forEach(({ target, ip: rawIp, state }, i) => {
    const obj = (target || {}) as Record<string, unknown>
    const hostIp = displayDeviceId(rawIp) || rawIp || '-'
    const name = targetName(target)
    const slot = obj.slot != null ? Number(obj.slot) : undefined
    const label = name
      ? name
      : slot != null
        ? t('taskQueue.progress.slot', { slot })
        : hostIp || `#${i + 1}`

    const tp = tpMap[String(i)] || (name ? tpMap[`${rawIp}|${name}`] : undefined)
    const failErr = tp?.error || findFailedError(task, rawIp, name || undefined, slot)

    let status: NodeStatus = 'pending'
    if (state === 'done') status = 'done'
    else if (state === 'failed') status = 'failed'
    else if (state === 'running' || state === 'interval') status = 'running'
    else if (task.status === 'canceled') status = 'canceled'

    const progress = status === 'done'
      ? 100
      : status === 'running'
        ? (tp?.progress ?? 0)
        : 0

    let detailText = ''
    let statusText = ''
    if (status === 'done') {
      const extra = tp?.message || (typeof obj.label === 'string' ? obj.label : '')
      detailText = extra ? `${extra} · ${t('taskQueue.detail.execDone')}` : t('taskQueue.detail.execDone')
      statusText = t('taskQueue.status.completed')
    } else if (status === 'failed') {
      detailText = failErr || t('taskQueue.status.failed')
      statusText = t('taskQueue.status.failed')
    } else if (status === 'canceled') {
      detailText = t('taskQueue.status.canceled')
      statusText = t('taskQueue.status.canceled')
    } else if (state === 'interval') {
      const remain = Number(task.intervalRemaining) || 0
      detailText = t('taskQueue.targetState.intervalRemaining', { n: remain })
      statusText = `${remain}s`
    } else if (status === 'running') {
      const stageTxt = tp?.message || tp?.stage || (typeof obj.label === 'string' ? obj.label : '') || t('taskQueue.targetState.running')
      detailText = stageTxt
      statusText = progress > 0 ? `${progress}%` : t('taskQueue.targetState.running')
    } else {
      detailText = t('taskQueue.detail.waitingProcess')
      statusText = t('taskQueue.detail.pending')
    }

    const row: DetailNodeRow = {
      key: `${rawIp}|${label}|${i}`,
      label,
      hostIp,
      rawIp,
      status,
      progress,
      fileName: tp?.message || (typeof task.imageName === 'string' ? task.imageName : undefined),
      detailText,
      statusText,
      error: failErr || undefined,
    }
    const list = byHost.get(rawIp) || []
    list.push(row)
    byHost.set(rawIp, list)
  })

  const groups: HostGroup[] = []
  const allChildren: DetailNodeRow[] = []
  for (const [rawIp, children] of byHost.entries()) {
    groups.push(buildHostGroup(rawIp, children, dpMap[rawIp], task))
    allChildren.push(...children)
  }

  return {
    isGrouped: groups.length > 0,
    isFileTask: false,
    hostCount: groups.length || task.deviceIps?.length || 0,
    objectCount: allChildren.length || task.total || 0,
    groups,
    flatRows: allChildren,
    counts: countRows(allChildren),
  }
}

/** 为单机/主节点/文件类任务构建平铺明细行（覆盖所有其余 33 种任务类型）。 */
function buildFlatModel(task: TaskQueueItem): TaskDetailModel {
  const t = i18n.t.bind(i18n)
  const dpMap = task.deviceProgress || {}
  const isFileTask = FILE_TRANSFER_TYPES.has(task.type)
  const rows: DetailNodeRow[] = []
  const taskPct = computeTaskProgress(task)

  // 1. romFilePull：优先按 Details.files 逐文件展示
  if (task.type === 'romFilePull' && Array.isArray(task.files) && (task.files as unknown[]).length > 0) {
    const rawIp = task.deviceIps?.[0] || ''
    const hostIp = displayDeviceId(rawIp) || '-'
    const files = task.files as Array<{ filename?: string; status?: string; downloaded?: number; total?: number; error?: string }>
    files.forEach((f, i) => {
      const st = f.status || ''
      const status: NodeStatus = st === 'done' || st === 'completed' || st === 'ready' ? 'done'
        : st === 'failed' || st === 'error' ? 'failed'
          : st === 'downloading' || st === 'running' ? 'running'
            : st === 'skipped' || task.status === 'canceled' ? 'canceled' : 'pending'
      const pct = status === 'done' ? 100
        : (f.total && f.total > 0 && f.downloaded != null ? Math.min(100, Math.round(f.downloaded / f.total * 100)) : 0)
      const bytesText = f.total && f.total > 0 && f.downloaded != null ? `${formatBytes(f.downloaded)} / ${formatBytes(f.total)}` : ''
      rows.push({
        key: `romfile|${f.filename || i}`,
        label: f.filename || `File #${i + 1}`,
        hostIp,
        rawIp,
        status,
        progress: pct,
        fileName: f.filename,
        detailText: status === 'failed' ? (f.error || t('taskQueue.status.failed'))
          : status === 'done' ? `${f.filename || ''} · ${t('taskQueue.detail.execDone')}`
            : bytesText || (status === 'running' ? t('status.uploading') : t('taskQueue.detail.waitingProcess')),
        statusText: status === 'done' ? t('taskQueue.status.completed')
          : status === 'failed' ? t('taskQueue.status.failed')
            : status === 'running' ? `${pct}%`
              : t('taskQueue.detail.pending'),
        error: f.error,
      })
    })
    return {
      isGrouped: false,
      isFileTask: true,
      hostCount: rawIp ? 1 : 0,
      objectCount: rows.length,
      groups: [],
      flatRows: rows,
      counts: countRows(rows),
    }
  }

  // 2. downloadImage（含文件管理器下载多文件）
  if (task.type === 'downloadImage') {
    const targets = (task.targets || []) as Array<Record<string, unknown>>
    if (targets.length > 0 && task.fileManagerDownload) {
      const tpMap = task.targetProgress || {}
      targets.forEach((tg, i) => {
        const rawIp = targetIp(tg)
        const hostIp = displayDeviceId(rawIp) || '-'
        const fp = typeof tg.filePath === 'string' ? tg.filePath : ''
        const fn = baseName(fp) || `#${i + 1}`
        const tp = tpMap[String(i)]
        const failErr = tp?.error || findFailedError(task, rawIp, undefined, undefined, fp)
        const status: NodeStatus = tp?.status === 'done' ? 'done'
          : tp?.status === 'failed' || failErr ? 'failed'
            : tp?.status === 'running' ? 'running'
              : task.status === 'completed' ? 'done'
                : task.status === 'canceled' ? 'canceled' : 'pending'
        const pct = status === 'done' ? 100 : (tp?.progress ?? 0)
        rows.push({
          key: `fmdl|${i}`,
          label: fn,
          hostIp,
          rawIp,
          status,
          progress: pct,
          fileName: fn,
          detailText: status === 'failed' ? (failErr || t('taskQueue.status.failed'))
            : status === 'done' ? `${fn} · ${t('taskQueue.detail.execDone')}`
              : status === 'running' ? `${fn} · ${pct}%` : t('taskQueue.detail.waitingProcess'),
          statusText: status === 'done' ? t('taskQueue.status.completed')
            : status === 'failed' ? t('taskQueue.status.failed')
              : status === 'running' ? `${pct}%` : t('taskQueue.detail.pending'),
          error: failErr || undefined,
        })
      })
    } else {
      const imgName = typeof task.imageName === 'string' && task.imageName ? task.imageName : t('taskQueue.type.downloadImage')
      const status: NodeStatus = task.status === 'completed' ? 'done'
        : task.status === 'failed' ? 'failed'
          : task.status === 'canceled' ? 'canceled'
            : task.status === 'running' ? 'running' : 'pending'
      const stageTxt = task.downloadStage === 'extracting' ? '正在解压镜像'
        : task.downloadedMB != null && task.downloadedMB > 0 ? `已下载 ${task.downloadedMB.toFixed(1)}MB`
          : status === 'done' ? `${imgName} · ${t('taskQueue.detail.execDone')}`
            : status === 'failed' ? (task.error || t('taskQueue.status.failed'))
              : `${imgName} · ${taskPct}%`
      rows.push({
        key: `dl|${task.id}`,
        label: imgName,
        hostIp: '本机',
        rawIp: '',
        status,
        progress: status === 'done' ? 100 : taskPct,
        fileName: imgName,
        detailText: stageTxt,
        statusText: status === 'done' ? t('taskQueue.status.completed')
          : status === 'failed' ? t('taskQueue.status.failed')
            : status === 'canceled' ? t('taskQueue.status.canceled')
              : status === 'running' ? (task.downloadedMB ? `${task.downloadedMB.toFixed(1)}MB` : `${taskPct}%`)
                : t('taskQueue.detail.pending'),
        error: task.error,
      })
    }
    return {
      isGrouped: false,
      isFileTask: true,
      hostCount: task.deviceIps?.length || 0,
      objectCount: rows.length,
      groups: [],
      flatRows: rows,
      counts: countRows(rows),
    }
  }

  // 3. 主机级 / 单机长任务：收集全部主机 IP（deviceIps ∪ targets ∪ deviceProgress keys）
  const rawIps: string[] = []
  const seen = new Set<string>()
  const addIp = (ip: string) => {
    if (ip && !seen.has(ip)) {
      seen.add(ip)
      rawIps.push(ip)
    }
  }
  for (const ip of task.deviceIps || []) addIp(ip)
  for (const tg of task.targets || []) addIp(targetIp(tg))
  for (const ip of Object.keys(dpMap)) addIp(ip)

  rawIps.forEach((rawIp, i) => {
    const dp = dpMap[rawIp]
    const hostIp = displayDeviceId(rawIp) || rawIp
    const failErr = dp?.failed ? (dp.error || findFailedError(task, rawIp)) : findFailedError(task, rawIp)
    let status: NodeStatus = 'pending'
    if (dp) {
      if (dp.stage === 'canceled') status = 'canceled'
      else if (dp.failed > 0 || dp.stage === 'failed') status = 'failed'
      else if (dp.stage === 'done' || (dp.total > 0 && dp.completed >= dp.total)) status = 'done'
      else if (dp.stage && dp.stage !== 'pending') status = 'running'
    }
    if ((status === 'pending' || status === 'running') && isTerminal(task.status)) {
      if (failErr) status = 'failed'
      else if (task.status === 'completed') status = 'done'
      else if (task.status === 'failed') status = 'failed'
      else if (task.status === 'canceled') status = 'canceled'
    }
    if (status === 'pending' && task.status === 'running' && rawIps.length === 1) {
      status = 'running'
    }

    const pct = status === 'done' ? 100
      : dp?.currentProgress != null && dp.currentProgress > 0 ? Math.min(100, Math.round(dp.currentProgress))
        : (rawIps.length === 1 ? taskPct : 0)

    const fileOrName = dp?.currentFile
      || (typeof task.imageName === 'string' && task.imageName)
      || (typeof task.fwName === 'string' && task.fwName)
      || (typeof task.machineName === 'string' && task.machineName)
      || ''

    const bytesPart = dp?.uploaded != null && dp?.totalBytes && dp.totalBytes > 0
      ? `${formatBytes(dp.uploaded)} / ${formatBytes(dp.totalBytes)}`
      : ''

    let detailText = ''
    if (status === 'failed') {
      detailText = failErr || task.error || t('taskQueue.status.failed')
    } else if (status === 'done') {
      const note = dp?.error ? ` · ${dp.error}` : ''
      detailText = fileOrName ? `${fileOrName} · ${t('taskQueue.detail.execDone')}${note}` : `${t('taskQueue.detail.execDone')}${note}`
    } else if (status === 'canceled') {
      detailText = t('taskQueue.status.canceled')
    } else if (status === 'running') {
      const stagePart = dp?.stage && dp.stage !== 'running' && dp.stage !== 'uploading' ? dp.stage : ''
      const msgPart = dp?.currentMessage || (dp?.error && dp.error !== dp.stage ? dp.error : '')
      detailText = [fileOrName, stagePart, bytesPart, msgPart].filter(Boolean).join(' · ') || t('taskQueue.processing')
    } else {
      detailText = t('taskQueue.detail.waitingProcess')
    }

    let statusText = ''
    if (status === 'done') statusText = t('taskQueue.status.completed')
    else if (status === 'failed') statusText = t('taskQueue.status.failed')
    else if (status === 'canceled') statusText = t('taskQueue.status.canceled')
    else if (status === 'pending') statusText = t('taskQueue.detail.pending')
    else {
      const spd = dp?.speed != null && dp.speed > 0 ? `${dp.speed.toFixed(1)} MB/s` : ''
      statusText = spd ? `${spd} · ${pct}%` : `${pct}%`
    }

    const nodeLabel = (task.type === 'importAndroid' || task.type === 'exportAndroid' || task.type === 'moveAndroid') && typeof task.machineName === 'string'
      ? task.machineName
      : hostIp

    rows.push({
      key: `hostnode|${rawIp}|${i}`,
      label: nodeLabel,
      hostIp,
      rawIp,
      status,
      progress: pct,
      fileName: fileOrName || undefined,
      detailText,
      statusText,
      speed: dp?.speed,
      error: failErr || undefined,
    })
  })

  return {
    isGrouped: false,
    isFileTask,
    hostCount: rawIps.length,
    objectCount: Math.max(task.total || 0, rows.length),
    groups: [],
    flatRows: rows,
    counts: countRows(rows),
  }
}

/** 统一入口：把任意任务类型转换为详情弹窗表格所需的标准数据结构。 */
export function buildTaskDetailModel(task: TaskQueueItem): TaskDetailModel {
  if (task.type === 'uploadFile' && (task.targets?.length ?? 0) > 0) {
    return buildUploadFileModel(task)
  }
  if (INSTANCE_LEVEL_TYPES.has(task.type) && (task.targets?.length ?? 0) > 0) {
    return buildInstanceBatchModel(task)
  }
  return buildFlatModel(task)
}
