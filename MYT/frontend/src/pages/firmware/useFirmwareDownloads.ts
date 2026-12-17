import { useCallback, useEffect, useRef, useState } from 'react'
import { Events } from '@wailsio/runtime'
import * as FirmwareService from '../../../bindings/github.com/moyunteng/myt/services/mirrorimg/firmwareservicewrapper'
import { cast } from '../../utils/screencast/cast'
import type { FirmwareItem } from '../../api/firmwareApi'
/** 下载状态（对应 Go downloadState） */
export interface DownloadState {
  fwId: number
  status: 'downloading' | 'done' | 'error' | 'canceled'
  bytesDone: number
  bytesTotal: number
  localPath?: string
  error?: string
}

/** 刷写目标（提交 firmwareFlash 任务用；deviceGen=设备当前运行代际） */
export interface FlashTargetDevice {
  deviceIp: string
  name?: string
  deviceGen?: string
}

/**
 * FirmwareItem → Go Firmware bindings 类的兼容对象：
 * FirmwareItem 与 bindings 类字段一致（subcategory_id 是 Go 侧 json:"-"
 * 回填字段不序列化，前端类型已删除），直接传即可——保留此函数仅为调用点
 * 语义明确（未来字段差异在此收敛）。
 */
function toBindingFw(fw: FirmwareItem) {
  return { ...fw }
}

/**
 * 固件下载管理：发起下载（Go 侧 goroutine 拉包，绕开 CDN hotlink）+ 进度事件
 * 订阅 + 下载中禁重复 + 已缓存标记。
 *
 * 事件流：firmware:download-progress（进度）→ firmware:download-done（完成，
 * localPath 可用） / firmware:download-error（失败或取消）。终态事件后前端
 * 清本地状态，重新查 GetCachedFirmwarePath 决定「已缓存」标记。
 *
 * 刷写已全走任务队列（submitFlash → SubmitFlashTask 提交 firmwareFlash 任务），
 * 进度经 task:updated 事件回流——由 FirmwarePage 从 useTaskQueue 派生（见
 * useFirmwareFlashProgress），本 hook 不再持有刷写状态。
 */
export function useFirmwareDownloads(firmwares: FirmwareItem[]) {
  const [dlStates, setDlStates] = useState<Record<number, DownloadState>>({})
  const [cachedIds, setCachedIds] = useState<Set<number>>(new Set())
  // 下载中固件集合的 ref（回调里禁重复点击判断用，避免闭包过期）
  const downloadingRef = useRef<Set<number>>(new Set())
  const firmwaresRef = useRef(firmwares)
  firmwaresRef.current = firmwares
  // 设备状态/版本变化会重建 matches 与固件数组，但固件集合本身没变。
  // 只对去重排序后的 ID 集合做缓存对齐，避免每次设备事件都全量 stat。
  const firmwareIdsSignature = Array.from(new Set(firmwares.map(fw => fw.id))).sort((a, b) => a - b).join(',')

  // 初始对齐：哪些固件已本地缓存（固件 ID 集合变化后逐个查，轻量 stat）
  useEffect(() => {
    const uniqueFirmwares = Array.from(new Map(firmwaresRef.current.map(fw => [fw.id, fw])).values())
    if (uniqueFirmwares.length === 0) return
    let cancelled = false
    Promise.all(uniqueFirmwares.map(async fw => {
      try {
        const p = await FirmwareService.GetCachedFirmwarePath(toBindingFw(fw))
        return p ? fw.id : -1
      } catch { return -1 }
    })).then(ids => {
      if (!cancelled) setCachedIds(new Set(ids.filter(id => id > 0)))
    })
    return () => { cancelled = true }
  }, [firmwareIdsSignature])

  // 事件订阅：进度/终态统一处理（done/error/canceled 清 downloading 集合）
  useEffect(() => {
    const apply = (st: DownloadState) => {
      setDlStates(prev => ({ ...prev, [st.fwId]: st }))
      if (st.status === 'downloading') {
        downloadingRef.current.add(st.fwId)
      } else {
        downloadingRef.current.delete(st.fwId)
        if (st.status === 'done') {
          setCachedIds(prev => new Set(prev).add(st.fwId))
        }
      }
    }
    const offs = [
      Events.On('firmware:download-progress', (ev: any) => {
        const st = cast<DownloadState>(ev.data ?? ev)
        if (st?.fwId) apply(st)
      }),
      Events.On('firmware:download-done', (ev: any) => {
        const st = cast<DownloadState>(ev.data ?? ev)
        if (st?.fwId) apply(st)
      }),
      Events.On('firmware:download-error', (ev: any) => {
        const st = cast<DownloadState>(ev.data ?? ev)
        if (st?.fwId) apply(st)
      }),
    ]
    return () => { for (const off of offs) off() }
  }, [])

  /** 发起下载；已在下载中返回 false（按钮禁用态双保险） */
  const startDownload = useCallback(async (fw: FirmwareItem): Promise<boolean> => {
    if (downloadingRef.current.has(fw.id)) return false
    try {
      await FirmwareService.DownloadFirmware(toBindingFw(fw))
      return true
    } catch (err: any) {
      console.error('发起固件下载失败:', err)
      return false
    }
  }, [])

  /** 取消下载 */
  const cancelDownload = useCallback(async (fwId: number) => {
    try { await FirmwareService.CancelDownload(fwId) } catch (err) {
      console.error('取消下载失败:', err)
    }
  }, [])

  /** 该固件是否下载中 */
  const isDownloading = useCallback((fwId: number) => {
    return dlStates[fwId]?.status === 'downloading'
  }, [dlStates])

  /** 提交固件刷写任务（fw 必须已缓存；devices 为目标列表）。返回任务 ID；
   * 校验失败（未缓存/同设备防重）抛错——调用方 toast 展示。 */
  const submitFlash = useCallback(async (fw: FirmwareItem, devices: FlashTargetDevice[]): Promise<string> => {
    const taskId = await FirmwareService.SubmitFlashTask(toBindingFw(fw), devices)
    return taskId
  }, [])

  return { dlStates, cachedIds, startDownload, cancelDownload, isDownloading, submitFlash }
}
