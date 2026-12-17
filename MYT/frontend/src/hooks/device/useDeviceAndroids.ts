import { useEffect, useState } from 'react'
import { Events } from '@wailsio/runtime'
import * as DiscoverService from '../../../bindings/github.com/moyunteng/myt/services/discover/discoverservicewrapper'
import * as AndroidListService from '../../../bindings/github.com/moyunteng/myt/services/devicesvc/androidlistservicewrapper'
import { AndroidInfo } from '../../types/index'
import { onSlotStatus } from '../../utils/net/wailsEvent'
import { resolveStatus } from '../../utils/ui/statusIntent'
import { cast } from '../../utils/screencast/cast'
import { ownerData, onOwnerAndroidList, type Owner } from '../../utils/ui/ownerData'

/** 容器列表过滤排序：按 deviceId 过滤 + 乐观状态合并（statusIntent 覆盖真实状态）。 */
function filterAndSort(list: unknown, deviceId: string): AndroidInfo[] {
  const arr = cast<AndroidInfo[]>(Array.isArray(list) ? list : [])
  return arr
    .map(a => ({ ...a, status: resolveStatus(a) }))
    .filter(a => a.deviceId === deviceId).sort((a, b) => a.indexNum - b.indexNum)
}

/**
 * 指定设备的云机列表（全部坑位含已关机），刷新机制与主机 tab（useHostEvents）对齐：
 * 1. 初始拉取 GetAndroidList；选中设备经 SetSelectedDevices 进入后端查询范围（立即查一次）
 * 2. androidlist:updated 事件直接用事件携带的全量数据（不重新拉取）
 * 3. screenshot:slot-status 事件实时更新容器 status（云机操作后即时生效，不等后端轮询）
 *
 * 备份页继续 shared；维护页传 owner 后使用独立容器缓存、事件与刷新范围。
 * 失活时保留本页缓存，只停掉该 owner 的选中范围；激活时无条件强制刷新。
 */
export function useDeviceAndroids(deviceId: string, active = true, owner?: Owner): AndroidInfo[] {
  const [androids, setAndroids] = useState<AndroidInfo[]>([])

  useEffect(() => {
    if (!owner) return
    const syncSelected = () => {
      if (!active || document.hidden) {
        ownerData.SetSelectedDevices(owner, []).catch(() => {})
      } else {
        ownerData.SetSelectedDevices(owner, deviceId ? [deviceId] : []).catch(() => {})
      }
    }
    syncSelected()
    document.addEventListener('visibilitychange', syncSelected)
    return () => {
      document.removeEventListener('visibilitychange', syncSelected)
      ownerData.SetSelectedDevices(owner, []).catch(() => {})
    }
  }, [active, deviceId, owner])

  useEffect(() => {
    if (!deviceId) {
      setAndroids([])
      return
    }
    if (!active || document.hidden) return
    let cancelled = false
    if (owner) {
      ownerData.GetAndroidList(owner).then(al => {
        if (!cancelled) setAndroids(filterAndSort(al, deviceId))
      }).catch(() => {})
      return () => { cancelled = true }
    }
    AndroidListService.SetSelectedDevices([deviceId]).catch(() => {})
    AndroidListService.QuerySelectedDevicesNow([deviceId]).catch(() => {})
    DiscoverService.GetAndroidList().then(al => {
      if (!cancelled) setAndroids(filterAndSort(al, deviceId))
    }).catch(() => {})
    return () => { cancelled = true }
  }, [active, deviceId, owner])

  useEffect(() => {
    if (!owner) {
      return Events.On('androidlist:updated', (ev: any) => {
        const list = ev?.data ?? ev
        if (Array.isArray(list)) setAndroids(filterAndSort(list, deviceId))
      })
    }
    return onOwnerAndroidList(owner, list => setAndroids(filterAndSort(list, deviceId)))
  }, [deviceId, owner])

  // 云机操作后即时更新 status（匹配逻辑与 useHostEvents 一致：ip 或 deviceId + indexNum）
  useEffect(() => {
    const off = onSlotStatus(({ key, status }) => {
      const [id, idxStr] = key.split('_')
      const indexNum = Number(idxStr)
      if (!id || isNaN(indexNum)) return
      setAndroids(prev => {
        const idx = prev.findIndex(a => (a.ip === id || a.deviceId === id) && a.indexNum === indexNum)
        if (idx < 0 || prev[idx].status === status) return prev
        const next = [...prev]
        next[idx] = { ...next[idx], status }
        return next
      })
    })
    return () => { off() }
  }, [deviceId])

  return androids
}
