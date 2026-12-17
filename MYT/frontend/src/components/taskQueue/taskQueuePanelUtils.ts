import i18n from '../../i18n'
import type { TaskQueueItem, TaskStatus } from '../../hooks/taskQueue/types'

/** 字节数转 B/KB/MB/GB 可读文本（1024 进制）。 */
export function formatBytes(bytes: number): string {
  if (bytes < 1024) return `${bytes}B`
  if (bytes < 1024 * 1024) return `${(bytes / 1024).toFixed(1)}KB`
  if (bytes < 1024 * 1024 * 1024) return `${(bytes / 1024 / 1024).toFixed(1)}MB`
  return `${(bytes / 1024 / 1024 / 1024).toFixed(2)}GB`
}

/** 时间戳转本地时分秒文本（任务行右侧时间列）。 */
export function timeText(ts: number | null | undefined) {
  if (!ts) return ''
  return new Date(ts).toLocaleTimeString(i18n.language, { hour12: false })
}

// v2 设备标识显示映射（device_id 序列号 → IP）：任务创建时存的是操作标识
// （v2=序列号，本地=IP），显示时若命中设备表则换算为 IP——序列号对用户无意义。
// 映射由 TaskQueueProvider 挂载时建立并随 devicelist:updated 刷新。
let deviceIdToIP: Map<string, string> | null = null

/** 填充 deviceId→IP 映射（任务面板展示 IP 而非设备序列号）。 */
export function setDeviceIdToIPMap(entries: { device_id: string; ip: string }[]) {
  const m = new Map<string, string>()
  for (const d of entries) {
    if (d.device_id && d.ip) m.set(d.device_id, d.ip)
  }
  deviceIdToIP = m
}

/** deviceId 转显示文本：有映射显示 IP，否则原样返回。 */
export function displayDeviceId(id: string): string {
  if (!deviceIdToIP || !id) return id
  return deviceIdToIP.get(id) ?? id
}

/** 任务目标摘要文本（上传文件显示文件名，其余显示设备/坑位列表，超长截断）。 */
export function targetDisplay(task: TaskQueueItem) {
  const t = i18n.t.bind(i18n)
  if (task.type === 'uploadFile' && task.targets?.length) {
    const names: string[] = []
    for (const tg of task.targets as Record<string, unknown>[]) {
      for (const m of ((tg.machines || []) as Record<string, unknown>[])) {
        if (m.name) names.push(String(m.name))
      }
    }
    const u = [...new Set(names)]
    return u.length > 1 ? `${u[0]}${t('taskQueue.truncation.andMoreParen', { count: u.length })}` : u[0] || ''
  }
  if (task.type === 'uploadImage' && task.targets?.length) {
    const ips = (task.targets as Record<string, unknown>[]).map(tg => displayDeviceId(String(tg.deviceIP || '')))
    const u = [...new Set(ips)]
    return u.length > 1 ? `${u[0]}${t('taskQueue.truncation.andMoreDevices', { count: u.length })}` : u[0] || ''
  }
  if (task.type === 'importAndroid' && task.machineName) {
    const slot = task.slotIndex != null ? ` → ${t('taskQueue.progress.slot', { slot: task.slotIndex })}` : ''
    return `${task.machineName}${slot}`
  }
  if (task.type === 'exportAndroid' && task.machineName) {
    return task.machineName as string
  }
  if (task.type === 'moveAndroid' && task.machineName) {
    const dst = task.dstIP ? ` → ${displayDeviceId(String(task.dstIP))}` : ''
    const slot = task.targetSlot != null ? ` ${t('taskQueue.progress.slot', { slot: task.targetSlot })}` : ''
    return `${task.machineName}${dst}${slot}`
  }
  // create 的坑位列表优先于 deviceIps 分支：收起态一行摘要 = 设备 IP · 坑位（多坑位只列首个 + 数量）
  if (task.type === 'create' && task.targets?.length) {
    const slots = (task.targets as Record<string, unknown>[]).map(tg => t('taskQueue.progress.slot', { slot: tg.slot }))
    const ip = displayDeviceId(String((task.targets[0] as Record<string, unknown>)?.deviceIp ?? task.deviceIps?.[0] ?? ''))
    const slotText = slots.length > 1 ? `${slots[0]}${t('taskQueue.truncation.andMoreParen', { count: slots.length })}` : slots[0] || ''
    return ip ? `${ip} · ${slotText}` : slotText
  }
  if (task.deviceIps?.length > 1) return `${displayDeviceId(task.deviceIps[0])}${t('taskQueue.truncation.andMoreDevices', { count: task.deviceIps.length })}`
  if (task.deviceIps?.length === 1) return displayDeviceId(task.deviceIps[0])
  if (task.type === 'copy' && task.sourceName) return task.sourceName as string
  return ''
}

/** 任务目标完整列表文本（详情弹窗用，不截断）。 */
export function targetFullList(task: TaskQueueItem): string[] {
  const t = i18n.t.bind(i18n)
  if (task.type === 'uploadFile' && task.targets?.length) {
    const items: string[] = []
    for (const tg of task.targets as Record<string, unknown>[]) {
      for (const m of ((tg.machines || []) as Record<string, unknown>[])) {
        if (m.name) items.push(String(m.name))
      }
    }
    return items
  }
  if (task.type === 'uploadImage' && task.targets?.length) {
    return (task.targets as Record<string, unknown>[]).map(tg => displayDeviceId(String(tg.deviceIP || '')))
  }
  // create 的坑位列表优先于 deviceIps 分支（与 targetDisplay 对齐）：详情/tooltip 带设备 IP 上下文
  if (task.type === 'create' && task.targets?.length) {
    return (task.targets as Record<string, unknown>[]).map(tg => {
      const ip = displayDeviceId(String(tg.deviceIp || task.deviceIps?.[0] || ''))
      const slot = t('taskQueue.progress.slot', { slot: tg.slot })
      return ip ? `${ip} · ${slot}` : slot
    })
  }
  if (task.deviceIps?.length) return task.deviceIps.map(displayDeviceId)
  return []
}

/** 任务是否已到终态（完成/失败/取消）：终态行不再轮询更新。 */
export function isTerminal(status: TaskStatus) {
  return status === 'completed' || status === 'failed' || status === 'canceled'
}

/** 任务是否处于活跃态（运行/排队/等待）。 */
export function isActiveTask(status: TaskStatus) {
  return status === 'running' || status === 'pending' || status === 'queued'
}

/** 计算任务实时显示进度百分比（0-100），综合 task.progress / deviceProgress / create imageProgress / exportProgress。 */
export function computeTaskProgress(task: TaskQueueItem): number {
  if (task.status === 'completed') return 100
  if (task.status === 'queued' || task.status === 'pending') return 0
  if (task.type === 'create' && task.currentStep === 'image' && task.imageProgress != null) {
    return Math.min(100, Math.max(0, Math.round(task.imageProgress)))
  }
  if (task.type === 'exportAndroid' && task.exportStage === 'downloading' && task.exportProgress != null) {
    return Math.min(100, Math.max(0, Math.round(task.exportProgress)))
  }
  if (typeof task.progress === 'number' && task.progress > 0) {
    return Math.min(100, Math.round(task.progress))
  }
  const dps = Object.values(task.deviceProgress || {})
  if (dps.length > 0) {
    const sumW = dps.reduce((s, d) => s + Math.max(d.total || 1, 1), 0)
    const sumP = dps.reduce((s, d) => {
      const w = Math.max(d.total || 1, 1)
      const done = d.total > 0 && d.completed + d.failed >= d.total
      const p = done ? 100 : (d.currentProgress ?? (d.total > 0 ? Math.round((d.completed + d.failed) / d.total * 100) : 0))
      return s + Math.min(100, Math.max(0, p)) * w
    }, 0)
    if (sumW > 0) return Math.min(100, Math.round(sumP / sumW))
  }
  if (task.total > 0 && task.completed + task.failed > 0) {
    return Math.min(100, Math.round((task.completed + task.failed) / task.total * 100))
  }
  return 0
}

/** 提取任务当前正在传输的字节/速度聚合信息（供面板行与详情页顶部 Hero 共用）。 */
export function getActiveTransferMetrics(task: TaskQueueItem): { fileName?: string; uploaded?: number; totalBytes?: number; speed?: number; stage?: string; message?: string } | null {
  const dps = Object.values(task.deviceProgress || {})
  // 优先找正在上传/下载且有字节进度的设备
  let totalUploaded = 0
  let totalBytes = 0
  let totalSpeed = 0
  let activeFile: string | undefined
  let activeStage: string | undefined
  let activeMessage: string | undefined
  for (const dp of dps) {
    if (!dp) continue
    const done = dp.total > 0 && dp.completed + dp.failed >= dp.total
    if (!done) {
      if (dp.currentFile && !activeFile) activeFile = dp.currentFile
      if (dp.stage && dp.stage !== 'pending' && dp.stage !== 'done' && !activeStage) activeStage = dp.stage
      if (dp.currentMessage && !activeMessage) activeMessage = dp.currentMessage
      if (dp.uploaded != null && dp.totalBytes != null && dp.totalBytes > 0) {
        totalUploaded += dp.uploaded
        totalBytes += dp.totalBytes
      }
      if (dp.speed != null && dp.speed > 0) {
        totalSpeed += dp.speed
      }
    }
  }
  if (totalBytes > 0) {
    return {
      fileName: activeFile || (typeof task.machineName === 'string' ? task.machineName : undefined),
      uploaded: totalUploaded,
      totalBytes,
      speed: totalSpeed > 0 ? totalSpeed : undefined,
      stage: activeStage,
      message: activeMessage,
    }
  }
  if (task.type === 'importAndroid' && task.importTotal && task.importTotal > 0 && task.importUploaded != null) {
    return {
      fileName: typeof task.machineName === 'string' ? task.machineName : undefined,
      uploaded: task.importUploaded,
      totalBytes: task.importTotal,
      speed: task.importSpeed,
      stage: task.importStage,
      message: task.importMsg,
    }
  }
  if (task.type === 'exportAndroid' && task.exportTotal && task.exportTotal > 0 && task.exportDownloaded != null) {
    return {
      fileName: typeof task.machineName === 'string' ? task.machineName : undefined,
      uploaded: task.exportDownloaded,
      totalBytes: task.exportTotal,
      speed: task.exportSpeed,
      stage: task.exportStage,
      message: task.exportMsg,
    }
  }
  if (activeStage || activeFile || activeMessage) {
    return { fileName: activeFile, stage: activeStage, message: activeMessage }
  }
  return null
}

/** 单行摘要文案（面板行副文本与详情弹窗 Hero 副标题共用，保证口径完全一致）。 */
export function buildTaskSummary(task: TaskQueueItem, mode: 'row' | 'hero' = 'row'): { text: string; isError?: boolean } {
  const t = i18n.t.bind(i18n)
  const pct = computeTaskProgress(task)

  if (task.status === 'queued' || task.status === 'pending') {
    return { text: t('taskQueue.row.queued') }
  }

  if (task.status === 'canceled') {
    if (task.total > 1) {
      return { text: `${t('taskQueue.status.canceled')}（${t('taskQueue.status.completed')} ${task.completed}/${task.total}）` }
    }
    return { text: t('taskQueue.status.canceled') }
  }

  if (task.status === 'failed') {
    const firstErr = task.failedTargets?.[0]?.error
      || task.error
      || Object.values(task.deviceProgress || {}).find(d => d.failed > 0 && d.error)?.error
      || ''
    if (task.total > 1) {
      const counts = `${t('taskQueue.row.success', { count: task.completed })}，${t('taskQueue.row.failed', { count: task.failed })}`
      return { text: firstErr ? `${counts} · ${firstErr}` : counts, isError: true }
    }
    return { text: firstErr ? `${t('taskQueue.status.failed')} · ${firstErr}` : t('taskQueue.status.failed'), isError: true }
  }

  if (task.status === 'completed') {
    const meta = (typeof task.imageName === 'string' && task.imageName)
      || (typeof task.fwName === 'string' && task.fwName)
      || (typeof task.machineName === 'string' && task.machineName)
      || (task.total > 1 ? t('taskQueue.detail.hostItemCount', { count: task.total }) : '')
    return { text: meta ? `${t('taskQueue.status.completed')} · ${meta}` : t('taskQueue.status.completed') }
  }

  // ===== 运行中 =====
  const transfer = getActiveTransferMetrics(task)
  if (transfer && transfer.totalBytes && transfer.totalBytes > 0 && transfer.uploaded != null) {
    const prefix = mode === 'hero'
      ? (transfer.fileName ? `正在分发 ${transfer.fileName}` : (transfer.stage && transfer.stage !== 'uploading' ? transfer.stage : t('status.uploading')))
      : (transfer.fileName || (transfer.stage && transfer.stage !== 'uploading' ? transfer.stage : ''))
    const bytePart = `${formatBytes(transfer.uploaded)} / ${formatBytes(transfer.totalBytes)}`
    const speedPart = transfer.speed != null && transfer.speed > 0 ? `${transfer.speed.toFixed(1)} MB/s` : ''
    return { text: [prefix, bytePart, speedPart].filter(Boolean).join(' · ') }
  }

  // 下载镜像
  if (task.type === 'downloadImage') {
    const name = typeof task.imageName === 'string' ? task.imageName : ''
    if (task.downloadedMB != null && task.downloadedMB > 0) {
      return { text: `${name ? `${name} · ` : ''}${task.downloadedMB.toFixed(1)}MB` }
    }
    const stageTxt = task.downloadStage === 'extracting' ? '正在解压' : '正在下载'
    return { text: `${stageTxt}${name ? ` ${name}` : ''} · ${pct}%` }
  }

  // 创建云机
  if (task.type === 'create') {
    if (task.currentStep === 'image') {
      const stageMsg = typeof task.stageMessage === 'string' && task.stageMessage ? ` · ${task.stageMessage}` : ''
      return { text: `${t('taskQueue.progress.pushImage', { progress: Math.round(task.imageProgress ?? 0) })}${stageMsg}` }
    }
    if (task.currentSlot != null) {
      const inst = t('taskQueue.progress.currentInstance', { slot: task.currentSlot, name: task.currentName || '' })
      return { text: `正在创建 ${inst} · ${task.completed + task.failed}/${task.total} · ${pct}%` }
    }
    return { text: `${t('taskQueue.progress.createMachine', { completed: task.completed + task.failed, total: task.total })} · ${pct}%` }
  }

  // 串行等待间隔
  if (task.intervalWaiting === true) {
    const remain = Number(task.intervalRemaining) || 0
    return { text: `${t('taskQueue.targetState.intervalRemaining', { n: remain })} · ${pct}%` }
  }

  // 文件上传安装中/准备中
  if (task.type === 'uploadFile' && transfer) {
    if (transfer.stage === 'installing') {
      return { text: `${transfer.fileName ? `${transfer.fileName} · ` : ''}${t('status.installing')}${transfer.message ? ` · ${transfer.message}` : ''}` }
    }
    if (transfer.fileName) {
      return { text: `${mode === 'hero' ? '正在分发 ' : ''}${transfer.fileName} · ${pct}%` }
    }
  }

  // 导入/导出/移动阶段
  if (task.type === 'importAndroid' && (task.importMsg || task.importStage)) {
    return { text: `${task.importMsg || task.importStage} · ${pct}%` }
  }
  if (task.type === 'exportAndroid' && (task.exportMsg || task.exportStage)) {
    const txt = task.exportStage === 'downloading'
      ? t('status.downloading', { progress: task.exportProgress ?? pct })
      : (task.exportMsg || t('status.exporting'))
    return { text: txt }
  }
  if (task.type === 'moveAndroid' && (task.moveMessage || task.moveStage)) {
    return { text: `${task.moveMessage || task.moveStage} · ${pct}%` }
  }

  // 单设备带中文阶段信息的长任务（superSdkInstall / teboxInstall / romFilePull / iscsiMount / firmwareFlash 等）
  if (transfer?.stage && transfer.stage !== 'running' && transfer.stage !== 'uploading') {
    const extra = transfer.message || Object.values(task.deviceProgress || {}).find(d => d.error)?.error
    const base = extra && extra !== transfer.stage ? `${transfer.stage} · ${extra}` : transfer.stage
    return { text: `${base} · ${pct}%` }
  }

  // 批量多目标任务（批量重启 / 开机 / 关机 / 切换机型 / 更新镜像等）
  if (task.total > 1) {
    const cur = Math.min(Math.max(Number(task.currentIndex) || task.completed + task.failed + 1, 1), task.total)
    return { text: `正在执行第 ${cur} / ${task.total} 台 · ${pct}%` }
  }

  // 兜底阶段提示
  if (typeof task.stageMessage === 'string' && task.stageMessage) {
    return { text: `${task.stageMessage} · ${pct}%` }
  }
  return { text: `${t('taskQueue.processing')}… · ${pct}%` }
}
