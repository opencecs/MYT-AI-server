// 镜像下载/上传进度订阅与任务队列桥接。

import { useState, useEffect, useCallback } from 'react'
import { Events } from '@wailsio/runtime'
import * as ImageService from '../../../bindings/github.com/moyunteng/myt/services/mirrorimg/imageservicewrapper'
import type { MirrorItem } from '../../types/index'
import { useTaskQueueActions, registerTaskAbort, unregisterTaskAbort } from '../taskQueue/useTaskQueue'

interface DownloadState {
  stage: 'downloading' | 'extracting'
  progress: number // 正数=百分比(0-100)，负数=已下载MB的负值
}

interface UploadDeviceState {
  progress: number
  done: boolean
  success: boolean
  error: string
}

// 下载完成回调类型
type DownloadCompleteCallback = (mirrorId: string, success: boolean) => void

// 模块级状态：切页面不丢失
let downloadCompleteCallback: DownloadCompleteCallback | null = null
const _downloads: Record<string, DownloadState> = {}
let _downloadsListeners: Array<(d: Record<string, DownloadState>) => void> = []
// mirrorId -> 任务队列真实 taskId（与后端生成的 task_xxx 解耦）
const _mirrorDownloadTaskIds = new Map<string, string>()

/** 广播镜像下载进度快照给订阅方（模块级 store，避免多实例重复订阅 IPC）。 */
function _notifyDownloadsListeners() {
  const snapshot = { ..._downloads }
  _downloadsListeners.forEach(fn => fn(snapshot))
}

/** 注册「镜像下载完成」回调（升级流程在完成后触发安装确认）。 */
export function onDownloadComplete(cb: DownloadCompleteCallback) {
  downloadCompleteCallback = cb
}

// 获取当前下载中状态（不依赖 hook）
export function getActiveDownloads(): Record<string, DownloadState> {
  return { ..._downloads }
}

/** 订阅镜像下载进度（download-progress/complete 事件）并桥接任务队列条目。 */
export function useDownloadProgress() {
  const [downloads, setDownloads] = useState<Record<string, DownloadState>>({ ..._downloads })
  const { addTask, updateTask } = useTaskQueueActions()

  useEffect(() => {
    // 注册监听，模块级事件更新时同步到组件 state
    _downloadsListeners.push(setDownloads)
    // 首次挂载时同步已有数据
    setDownloads({ ..._downloads })
    return () => {
      _downloadsListeners = _downloadsListeners.filter(fn => fn !== setDownloads)
    }
  }, [])

  useEffect(() => {
    const off1 = Events.On('download-progress', (evt: unknown) => {
      const e = evt as { data?: unknown }
      const { mirrorId, stage, progress } = (e?.data || e) as { mirrorId: string; stage: 'downloading' | 'extracting'; progress: number }
      _downloads[mirrorId] = { stage, progress }
      _notifyDownloadsListeners()
    })
    const off2 = Events.On('download-complete', (evt: unknown) => {
      const e = evt as { data?: unknown }
      const { mirrorId, success } = (e?.data || e) as { mirrorId: string; success: boolean }
      delete _downloads[mirrorId]
      _mirrorDownloadTaskIds.delete(mirrorId)
      _notifyDownloadsListeners()
      if (downloadCompleteCallback) {
        downloadCompleteCallback(mirrorId, success)
      }
    })
    return () => { off1(); off2() }
  }, [])

  const startDownload = useCallback(async (mirror: MirrorItem) => {
    _downloads[mirror.id] = { stage: 'downloading', progress: 0 }
    _notifyDownloadsListeners()
    const ac = new AbortController()
    // 通过 mirrorId 关联镜像事件，不覆写后端生成的任务主键 id
    const taskId = await addTask({ type: 'downloadImage', mirrorId: mirror.id, targets: [], deviceIps: [], total: 1, imageName: mirror.name, imageUrl: mirror.url, startTime: Date.now() })
    _mirrorDownloadTaskIds.set(mirror.id, taskId)
    registerTaskAbort(taskId, ac)
    try {
      await ImageService.DownloadMirror(mirror.id, mirror.name, mirror.url, mirror.ttype2.join(','), mirror.os_ver, mirror.sys_ver, mirror.sys_ver_des, mirror.udesc)
      if (ac.signal.aborted) return
    } catch (err) {
      if (ac.signal.aborted) {
        updateTask(taskId, { status: 'canceled', endTime: Date.now() })
        return
      }
      console.error('Download failed:', err)
      delete _downloads[mirror.id]
      _mirrorDownloadTaskIds.delete(mirror.id)
      _notifyDownloadsListeners()
      updateTask(taskId, { status: 'failed', endTime: Date.now() })
    } finally {
      unregisterTaskAbort(taskId)
    }
  }, [addTask, updateTask])

  const cancelDownload = useCallback((mirrorId: string) => {
    ImageService.CancelDownload(mirrorId)
    const taskId = _mirrorDownloadTaskIds.get(mirrorId) || mirrorId
    _mirrorDownloadTaskIds.delete(mirrorId)
    updateTask(taskId, { status: 'canceled', endTime: Date.now() })
  }, [updateTask])

  return { downloads, startDownload, cancelDownload }
}

/** 订阅固件上传进度（upload-progress/complete 事件），按 设备×文件 索引。 */
export function useUploadProgress() {
  const [uploads, setUploads] = useState<Record<string, Record<string, UploadDeviceState>>>({})

  useEffect(() => {
    const off1 = Events.On('upload-progress', (evt: unknown) => {
      const e = evt as { data?: unknown }
      const { mirrorId, deviceIP, progress } = (e?.data || e) as { mirrorId: string; deviceIP: string; progress: number }
      setUploads(prev => ({
        ...prev,
        [mirrorId]: {
          ...prev[mirrorId],
          [deviceIP]: { ...(prev[mirrorId]?.[deviceIP]), progress, done: false, success: false, error: '' }
        }
      }))
    })
    const off2 = Events.On('upload-complete', (evt: unknown) => {
      const e = evt as { data?: unknown }
      const { mirrorId, deviceIP, success, error } = (e?.data || e) as { mirrorId: string; deviceIP: string; success: boolean; error: string }
      setUploads(prev => ({
        ...prev,
        [mirrorId]: {
          ...prev[mirrorId],
          [deviceIP]: { ...(prev[mirrorId]?.[deviceIP]), progress: 100, done: true, success, error: error || '' }
        }
      }))
    })
    return () => { off1(); off2() }
  }, [])

  const clearUpload = useCallback((mirrorId: string) => {
    setUploads(prev => {
      const next = { ...prev }
      delete next[mirrorId]
      return next
    })
  }, [])

  const cancelDevice = useCallback((mirrorId: string, deviceIP: string) => {
    ImageService.CancelUpload(mirrorId, deviceIP)
  }, [])

  const cancelAll = useCallback((mirrorID: string) => {
    ImageService.CancelAllUploads(mirrorID)
  }, [])

  return { uploads, clearUpload, cancelDevice, cancelAll }
}

// downloadImage / uploadImage 的取消处理器已统一在 hooks/taskQueue/registerCancels.ts 全局注册，
// 避免未打开过镜像管理页时任务面板点击取消找不到处理器。
