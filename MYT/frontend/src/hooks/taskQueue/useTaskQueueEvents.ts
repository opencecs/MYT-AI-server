import { useEffect, useRef, Dispatch, SetStateAction } from 'react'
import { Events } from '@wailsio/runtime'
import { TaskQueueItem, DeviceProgress, TargetProgress, CopyLog, AgentStep } from './types'
import i18n from '../../i18n'
import * as TaskService from '../../../bindings/github.com/moyunteng/myt/internal/taskqueue/service'
import { eventData, isTerminal, isBackendTaskId } from './taskQueueHelpers'

/** 订阅所有 Wails 任务进度事件，更新 tasks 状态 */
export function useTaskQueueEvents(
  setTasks: Dispatch<SetStateAction<TaskQueueItem[]>>,
  enqueueBackendUpdate?: (id: string, patch: Partial<TaskQueueItem>) => void,
) {
  const speedCache = useRef<Map<string, { t: number; bytes: number; speed?: number }>>(new Map())
  const enqueueRef = useRef(enqueueBackendUpdate)
  enqueueRef.current = enqueueBackendUpdate

  /** 终态同步到后端持久化（复用 useTaskQueue 的按 taskId 串行队列，避免与 updateTask 竞态）。 */
  const syncBackendTaskPatch = (id: string, patch: Partial<TaskQueueItem>) => {
    if (!isBackendTaskId(id)) return
    queueMicrotask(() => {
      if (enqueueRef.current) {
        enqueueRef.current(id, patch)
      } else {
        TaskService.Update(id, JSON.stringify(patch)).catch(() => {})
      }
    })
  }

  const calcSpeedMBs = (key: string, bytes: number): number | undefined => {
    const now = Date.now()
    const last = speedCache.current.get(key)
    let speed = last?.speed
    if (last && now - last.t >= 200) {
      const dt = (now - last.t) / 1000
      const db = bytes - last.bytes
      if (dt > 0 && db >= 0) {
        const inst = db / 1024 / 1024 / dt
        speed = last.speed != null ? last.speed * 0.4 + inst * 0.6 : inst
      }
      speedCache.current.set(key, { t: now, bytes, speed })
    } else if (!last) {
      speedCache.current.set(key, { t: now, bytes })
    }
    return speed
  }

  // ====== 镜像下载 ======
  useEffect(() => {
    const off1 = Events.On('download-progress', (evt: unknown) => {
      const { mirrorId, stage, progress } = eventData<{ mirrorId: string; stage: string; progress: number }>(evt)
      setTasks(prev => prev.map(t => {
        if (t.type !== 'downloadImage' || t.fileManagerDownload || (t.mirrorId !== mirrorId && t.id !== mirrorId) || isTerminal(t.status)) return t
        // 负数表示服务端无 Content-Length 时已下载的 MB 数，避免把负数直接写入 0-100 进度条；
        // 运行中封顶 99%，100% 留给 download-complete 终态，避免出现「100% 转圈」
        const isUnknownSize = progress < 0
        const pct = isUnknownSize ? 0 : Math.min(99, Math.max(0, Math.round(progress)))
        const downloadedMB = isUnknownSize ? Math.abs(progress) : undefined
        return {
          ...t,
          status: 'running',
          progress: pct,
          downloadStage: stage || t.downloadStage,
          downloadedMB,
          startTime: t.startTime || Date.now(),
        }
      }))
    })
    const off2 = Events.On('download-complete', (evt: unknown) => {
      const { mirrorId, success, error } = eventData<{ mirrorId: string; success: boolean; error?: string }>(evt)
      setTasks(prev => prev.map(t => {
        if (t.type !== 'downloadImage' || t.fileManagerDownload || (t.mirrorId !== mirrorId && t.id !== mirrorId) || isTerminal(t.status)) return t
        const patch: Partial<TaskQueueItem> = {
          status: success ? 'completed' : 'failed',
          progress: success ? 100 : t.progress,
          completed: success ? Math.max(t.total || 1, 1) : t.completed,
          failed: success ? t.failed : Math.max(t.failed, 1),
          error,
          endTime: Date.now(),
        }
        syncBackendTaskPatch(t.id, patch)
        return { ...t, ...patch }
      }))
    })
    return () => { off1(); off2() }
  }, [])

  // ====== 镜像上传 ======
  useEffect(() => {
    const off1 = Events.On('upload-progress', (evt: unknown) => {
      const { mirrorId, deviceIP, progress } = eventData<{ mirrorId: string; deviceIP: string; progress: number }>(evt)
      setTasks(prev => prev.map(t => {
        if (t.type !== 'uploadImage' || (t.mirrorId !== mirrorId && t.id !== mirrorId) || isTerminal(t.status)) return t
        const dp = { ...(t.deviceProgress || {}) } as Record<string, DeviceProgress>
        const pctVal = Math.min(100, Math.max(0, Math.round(progress)))
        dp[deviceIP] = {
          ...(dp[deviceIP] || { total: 1, completed: 0, failed: 0 }),
          currentProgress: pctVal,
          stage: 'uploading',
        }
        const totalDevs = Math.max(t.deviceIps?.length || 0, Object.keys(dp).length, 1)
        const sumPct = Object.values(dp).reduce((s, d) => {
          const done = d.total > 0 && d.completed + d.failed >= d.total
          return s + (done ? 100 : (d.currentProgress ?? 0))
        }, 0)
        const p = Math.min(99, Math.round(sumPct / totalDevs))
        return { ...t, status: 'running', deviceProgress: dp, progress: p, startTime: t.startTime || Date.now() }
      }))
    })
    const off2 = Events.On('upload-complete', (evt: unknown) => {
      const { mirrorId, deviceIP, success, error } = eventData<{ mirrorId: string; deviceIP: string; success: boolean; error?: string }>(evt)
      setTasks(prev => prev.map(t => {
        if (t.type !== 'uploadImage' || (t.mirrorId !== mirrorId && t.id !== mirrorId) || isTerminal(t.status)) return t
        const dp = { ...(t.deviceProgress || {}) } as Record<string, DeviceProgress>
        const dpItem = dp[deviceIP] || { total: 1, completed: 0, failed: 0 }
        dp[deviceIP] = {
          ...dpItem,
          completed: success ? dpItem.total : dpItem.completed,
          failed: success ? dpItem.failed : Math.max(dpItem.failed, 1),
          stage: success ? 'done' : 'failed',
          error: error || '',
          currentProgress: success ? 100 : dpItem.currentProgress,
        }
        const devs = Object.values(dp)
        const totalDevs = Math.max(t.deviceIps?.length || 0, devs.length, 1)
        const completedCount = devs.filter(d => d.completed >= d.total && d.failed === 0).length
        const failedCount = devs.filter(d => d.failed > 0).length
        const allDone = completedCount + failedCount >= totalDevs
        const hasFailed = failedCount > 0
        const sumPct = devs.reduce((s, d) => s + (d.completed + d.failed >= d.total ? 100 : (d.currentProgress ?? 0)), 0)
        const failedTargets = [...(t.failedTargets || [])]
        if (!success && !failedTargets.some(ft => ft.deviceIp === deviceIP)) {
          failedTargets.push({ deviceIp: deviceIP, error: error || i18n.t('taskQueue.failure.unknownError') })
        }
        const patch: Partial<TaskQueueItem> = {
          deviceProgress: dp,
          completed: completedCount,
          failed: failedCount,
          failedTargets,
          status: allDone ? (hasFailed ? 'failed' : 'completed') : 'running',
          progress: allDone ? 100 : Math.min(99, Math.round(sumPct / totalDevs)),
          endTime: allDone ? Date.now() : null,
        }
        if (allDone) syncBackendTaskPatch(t.id, patch)
        return { ...t, ...patch }
      }))
    })
    return () => { off1(); off2() }
  }, [])

  // ====== 复制云机 ======
  useEffect(() => {
    const off = Events.On('android:copy-progress', (evt: unknown) => {
      const d = eventData<{ deviceIP: string; current: number; total: number; status: string; message: string }>(evt)
      setTasks(prev => prev.map(t => {
        if (t.type !== 'copy' || !t.deviceIps.includes(d.deviceIP) || isTerminal(t.status)) return t
        const progress = d.total > 0 ? Math.round(d.current / d.total * 100) : t.progress
        const logs: CopyLog[] = [...(t.copyLogs || [])]
        if (d.message) {
          const existing = logs.find(l => l.current === d.current && l.total === d.total)
          if (existing) {
            existing.status = d.status === 'done' ? 'success' : d.status === 'error' ? 'failed' : 'running'
            existing.message = d.message
          } else {
            logs.push({ current: d.current, total: d.total, name: d.message, status: d.status === 'done' ? 'success' : d.status === 'error' ? 'failed' : 'running', message: d.message })
          }
        }
        const dp = { ...(t.deviceProgress || {}) } as Record<string, DeviceProgress>
        dp[d.deviceIP] = {
          total: d.total || t.total || 1,
          completed: d.status === 'done' ? (d.total || t.total || 1) : Math.max(0, d.current - (d.status === 'running' ? 1 : 0)),
          failed: d.status === 'error' ? 1 : 0,
          currentProgress: d.status === 'done' ? 100 : progress,
          stage: d.message || d.status,
        }
        if (d.status === 'done') {
          const patch: Partial<TaskQueueItem> = {
            progress: 100,
            completed: d.total || t.total || 1,
            status: 'completed',
            endTime: Date.now(),
            copyLogs: logs,
            deviceProgress: dp,
          }
          syncBackendTaskPatch(t.id, patch)
          return { ...t, ...patch }
        }
        if (d.status === 'error') {
          const patch: Partial<TaskQueueItem> = {
            progress,
            failed: Math.max(t.failed, 1),
            status: 'failed',
            error: d.message,
            endTime: Date.now(),
            copyLogs: logs,
            deviceProgress: dp,
          }
          syncBackendTaskPatch(t.id, patch)
          return { ...t, ...patch }
        }
        return { ...t, status: 'running', progress, completed: Math.max(0, d.current - 1), copyLogs: logs, deviceProgress: dp }
      }))
    })
    return () => { off() }
  }, [])

  // ====== 安卓导入 ======
  useEffect(() => {
    const off = Events.On('android:import-progress', (evt: unknown) => {
      const d = eventData<{ taskId?: string; deviceIP: string; machineName: string; uploaded?: number; total?: number; progress: number; stage?: string; msg?: string }>(evt)
      if (!d.deviceIP && !d.taskId) return
      setTasks(prev => prev.map(t => {
        const matched = d.taskId ? t.id === d.taskId : t.deviceIps.includes(d.deviceIP)
        if (t.type !== 'importAndroid' || !matched || isTerminal(t.status)) return t
        // 运行中进度单调递增且封顶 99%（100% 留给调用方落 completed 终态，避免出现「100% 转圈」）
        const rawPct = Math.min(99, Math.max(0, Math.round(d.progress)))
        const pct = Math.max(t.progress ?? 0, rawPct)
        let importSpeed = t.importSpeed
        const key = `import|${t.id}|${d.deviceIP}`
        if (d.uploaded != null && d.total != null && d.total > 0 && d.stage === 'upload') {
          importSpeed = calcSpeedMBs(key, d.uploaded)
        } else if (d.stage && d.stage !== 'upload') {
          speedCache.current.delete(key)
          importSpeed = undefined
        }
        const dpKey = d.deviceIP || t.deviceIps?.[0] || ''
        const dp = { ...(t.deviceProgress || {}) } as Record<string, DeviceProgress>
        if (dpKey) {
          const isUpload = d.stage === 'upload'
          dp[dpKey] = {
            total: 1,
            completed: 0,
            failed: 0,
            currentProgress: pct,
            stage: d.msg || d.stage || 'uploading',
            uploaded: isUpload ? d.uploaded : undefined,
            totalBytes: isUpload ? d.total : undefined,
            speed: isUpload ? importSpeed : undefined,
            currentFile: t.machineName as string | undefined,
          }
        }
        return {
          ...t,
          status: 'running',
          progress: pct,
          importStage: d.stage,
          importMsg: d.msg,
          importUploaded: d.stage === 'upload' ? (d.uploaded ?? t.importUploaded) : undefined,
          importTotal: d.stage === 'upload' ? (d.total ?? t.importTotal) : undefined,
          importSpeed,
          deviceProgress: dp,
          startTime: t.startTime || Date.now(),
        }
      }))
    })
    return () => { off() }
  }, [])

  // ====== 安卓导出 ======
  useEffect(() => {
    const off = Events.On('android:export-progress', (evt: unknown) => {
      const d = eventData<{ deviceIP: string; stage: string; progress: number; downloaded?: number; total?: number; msg?: string; error?: string }>(evt)
      if (!d.deviceIP) return
      setTasks(prev => prev.map(t => {
        if (t.type !== 'exportAndroid' || !t.deviceIps.includes(d.deviceIP) || isTerminal(t.status)) return t
        const key = `export|${t.id}|${d.deviceIP}`
        if (d.stage === 'error') {
          speedCache.current.delete(key)
          const patch: Partial<TaskQueueItem> = { status: 'failed', failed: 1, error: d.error || i18n.t('host:toast.exportFailed'), endTime: Date.now() }
          syncBackendTaskPatch(t.id, patch)
          return { ...t, ...patch }
        }
        // 运行中封顶 99%，100% 留给调用方落 completed 终态，避免出现「100% 转圈」
        const pct = Math.min(99, Math.max(0, Math.round(d.progress)))
        const dp = { ...(t.deviceProgress || {}) } as Record<string, DeviceProgress>
        if (d.stage === 'downloading') {
          let exportSpeed = t.exportSpeed
          if (d.downloaded != null && d.total != null && d.total > 0) {
            exportSpeed = calcSpeedMBs(key, d.downloaded)
          }
          dp[d.deviceIP] = {
            total: 1,
            completed: 0,
            failed: 0,
            currentProgress: pct,
            stage: 'downloading',
            uploaded: d.downloaded,
            totalBytes: d.total,
            speed: exportSpeed,
            currentFile: t.machineName as string | undefined,
          }
          return {
            ...t,
            status: 'running',
            progress: pct,
            exportStage: 'downloading',
            exportMsg: undefined,
            exportProgress: pct,
            exportDownloaded: d.downloaded ?? t.exportDownloaded,
            exportTotal: d.total ?? t.exportTotal,
            exportSpeed,
            deviceProgress: dp,
          }
        }
        // 设备端导出 SSE 阶段（config/snapshot/pause/sync/unpause/e2fsck/resize2fs/gzip/tar/collect/pack/complete）
        dp[d.deviceIP] = {
          total: 1,
          completed: 0,
          failed: 0,
          currentProgress: pct,
          stage: d.msg || d.stage,
          currentFile: t.machineName as string | undefined,
        }
        return { ...t, status: 'running', exportStage: d.stage, exportMsg: d.msg, progress: pct, deviceProgress: dp, startTime: t.startTime || Date.now() }
      }))
    })
    return () => { off() }
  }, [])

  // ====== 安卓跨设备移动 ======
  useEffect(() => {
    const stageProgress: Record<string, number> = { preparing: 10, exporting: 30, transferring: 70, cleanup: 90 }
    const off = Events.On('android:move-progress', (evt: unknown) => {
      const d = eventData<{ srcIP: string; dstIP: string; stage: string; message: string }>(evt)
      if (!d.srcIP) return
      setTasks(prev => prev.map(t => {
        if (t.type !== 'moveAndroid' || !t.deviceIps.includes(d.srcIP) || isTerminal(t.status)) return t
        const progress = stageProgress[d.stage] ?? t.progress
        const dp = { ...(t.deviceProgress || {}) } as Record<string, DeviceProgress>
        dp[d.srcIP] = { total: 1, completed: 0, failed: 0, currentProgress: progress, stage: d.message || d.stage }
        return { ...t, status: 'running', moveStage: d.stage, moveMessage: d.message, progress, deviceProgress: dp, startTime: t.startTime || Date.now() }
      }))
    })
    return () => { off() }
  }, [])

  // ====== 文件上传进度 ======
  useEffect(() => {
    const off = Events.On('file:upload-progress', (evt: unknown) => {
      const d = eventData<{ deviceIP: string; androidName: string; fileName: string; progress: number; stage: string; uploaded?: number; totalBytes?: number; message?: string }>(evt)
      if (!d.deviceIP) return
      setTasks(prev => prev.map(t => {
        if (t.type !== 'uploadFile' || !t.deviceIps.includes(d.deviceIP) || isTerminal(t.status)) return t
        const dp = { ...(t.deviceProgress || {}) } as Record<string, DeviceProgress>
        const cur = dp[d.deviceIP] || { total: 1, completed: 0, failed: 0 }
        // 算速度（仅上传阶段）
        let speed: number | undefined
        let uploaded = cur.uploaded
        let totalBytes = cur.totalBytes
        const speedKey = `file|${d.deviceIP}|${d.fileName}`
        if (d.stage === 'uploading' && d.uploaded != null && d.totalBytes != null) {
          uploaded = d.uploaded
          totalBytes = d.totalBytes
          speed = calcSpeedMBs(speedKey, d.uploaded)
        } else if (d.stage === 'done' || d.stage === 'installing' || d.stage === 'failed') {
          speed = undefined
          speedCache.current.delete(speedKey)
        }
        // 更新单实例/云机粒度进度（供详情弹窗按主机→云机展开展示）
        const tp: Record<string, TargetProgress> = { ...(t.targetProgress || {}) }
        if (d.androidName) {
          const instKey = `${d.deviceIP}|${d.androidName}`
          const instFileKey = d.fileName ? `${d.deviceIP}|${d.androidName}|${d.fileName}` : ''
          const prevInst = tp[instKey] || {}
          const instStatus: TargetProgress['status'] =
            d.stage === 'done' ? 'done'
              : d.stage === 'failed' ? 'failed'
                : 'running'
          const instEntry: TargetProgress = {
            ...prevInst,
            status: instStatus,
            progress: d.stage === 'done' ? 100 : Math.min(100, Math.max(0, Math.round(d.progress))),
            stage: d.stage,
            fileName: d.fileName || prevInst.fileName,
            uploaded: d.uploaded ?? prevInst.uploaded,
            totalBytes: d.totalBytes ?? prevInst.totalBytes,
            speed,
            message: d.message ?? (d.stage === 'done' ? undefined : prevInst.message),
          }
          tp[instKey] = instEntry
          if (instFileKey) tp[instFileKey] = instEntry
        }
        // done/failed 阶段：该设备完成/失败一个文件，计数累计（云机粒度）
        const newCompleted = d.stage === 'done' ? Math.min(cur.total, cur.completed + 1) : cur.completed
        const newFailed = d.stage === 'failed' ? Math.min(cur.total, cur.failed + 1) : cur.failed
        const denom = Math.max(cur.total, 1)
        const doneCount = Math.min(denom, newCompleted + newFailed)
        const countPct = Math.round(doneCount / denom * 100)
        const blendedPct = Math.min(100, Math.round((doneCount + Math.min(100, Math.max(0, d.progress)) / 100) / denom * 100))
        dp[d.deviceIP] = {
          ...cur,
          completed: newCompleted,
          failed: newFailed,
          currentProgress: d.stage === 'done' || d.stage === 'failed' ? countPct : Math.max(cur.currentProgress ?? 0, blendedPct),
          stage: d.stage,
          uploaded,
          totalBytes,
          speed,
          currentFile: d.fileName,
          currentMessage: d.message,
        }
        // 总进度平滑加权平均（含正在上传的字节进度，避免大文件传输时总进度一直停在 0%）
        const devs = Object.values(dp)
        const totalSum = devs.reduce((s, x) => s + Math.max(x.total, 1), 0)
        const weightedPct = devs.reduce((s, x) => {
          const w = Math.max(x.total, 1)
          const done = x.completed + x.failed >= w
          const devPct = done ? 100 : (x.currentProgress ?? Math.round((x.completed + x.failed) / w * 100))
          return s + devPct * w
        }, 0)
        const p = totalSum > 0 ? Math.min(99, Math.round(weightedPct / totalSum)) : 0
        return {
          ...t,
          status: 'running',
          deviceProgress: dp,
          targetProgress: tp,
          progress: Math.max(t.progress ?? 0, p),
          startTime: t.startTime || Date.now(),
        }
      }))
    })
    return () => { off() }
  }, [])

  // ====== 智能体卸载 ======
  useEffect(() => {
    const off = Events.On('agent:install-progress', (evt: unknown) => {
      const d = eventData<{ deviceIP: string; action: string; steps: AgentStep[]; current: number; total: number; done: boolean; success: boolean; error?: string }>(evt)
      if (!d.deviceIP) return
      setTasks(prev => prev.map(t => {
        const isMatch = t.type === 'uninstallAgent' && t.deviceIps.includes(d.deviceIP) && !isTerminal(t.status)
        if (!isMatch) return t
        const progress = d.total > 0 ? Math.round(d.current / d.total * 100) : t.progress
        if (d.done) {
          const patch: Partial<TaskQueueItem> = {
            progress: d.success ? 100 : progress,
            status: d.success ? 'completed' : 'failed',
            completed: d.success ? Math.max(t.total || 1, 1) : t.completed,
            failed: d.success ? t.failed : Math.max(t.failed, 1),
            error: d.error,
            endTime: Date.now(),
            agentSteps: d.steps || t.agentSteps,
          }
          syncBackendTaskPatch(t.id, patch)
          return { ...t, ...patch }
        }
        return { ...t, progress, status: 'running', agentSteps: d.steps || t.agentSteps, startTime: t.startTime || Date.now() }
      }))
    })
    return () => { off() }
  }, [])
}
