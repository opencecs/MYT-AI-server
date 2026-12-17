// 维护页数据获取 hook（设备/镜像/坑位授权）。

import { useState, useEffect, useCallback, useRef } from 'react'
import { Events } from '@wailsio/runtime'
import * as MirrorService from '../../../bindings/github.com/moyunteng/myt/services/mirrorimg/mirrorservicewrapper'
import * as SlotService from '../../../bindings/github.com/moyunteng/myt/services/paymentauth/slotservicewrapper'
import * as DiscoverService from '../../../bindings/github.com/moyunteng/myt/services/discover/discoverservicewrapper'
import { DeviceState, MirrorItem, SlotExpiry, SlotInfo } from '../../types/index'
import { jsonEqual, toSlotExpiryList } from '../host/hostManagementUtils'
import { getDeviceId } from '../../utils/device/deviceId'
import { mergeDeviceList } from '../../utils/device/deviceMerge'
import type { DeployMode } from '../../hooks/ui/useDeployMode'
import { usePollingWhenActive } from '../../hooks/ui/usePolling'

interface Params {
  /** 当前部署模式（reloadDevices 的选中保持逻辑需要） */
  mode: DeployMode
  selectedIP: string
  selectedIPRef: React.MutableRefObject<string>
  setSelectedIP: (ip: string) => void
  activeTab: string
  /** Tab 失活门控：失活时暂停轮询 */
  tabActive: boolean
  /** 创建云机弹窗目标设备 id（坑位授权独立查询） */
  createTargetId: string | undefined
}

/**
 * 维护页数据获取 hook（从 MaintenancePage.tsx 拆出）：
 *  - 设备列表（DiscoverService + devicelist:updated 事件刷新 + 选中保持）
 *  - 镜像列表（Go 缓存优先 + 空缓存兜底拉取）
 *  - 坑位授权状态（QuerySlotInfo 主动查 + 3s 缓存轮询合并）
 *  - 创建云机弹窗目标设备的坑位授权（独立查询，避免张冠李戴）
 * 行为与原内联实现逐行等价。
 */
export function useMaintenanceData(p: Params) {
  const [devices, setDevices] = useState<DeviceState[]>([])
  const tabActiveRef = useRef(p.tabActive)
  tabActiveRef.current = p.tabActive

  /** 拉取设备列表并落 state（首屏加载与绑定/解绑后刷新共用同一口径）。 */
  const reloadDevices = useCallback(async () => {
    try {
      const list = await DiscoverService.GetDeviceList() as DeviceState[]
      // 口径与侧栏 DeviceSidebar 一致：在线/离线/待认证都进列表
      // （此前只留 0/1，新添加的「待认证」设备进不了页面级 devices →
      // 侧栏看得见、选中它时右侧却显示「请选择设备」，2026-09-27 统一）
      const visible = list.filter(d => d.state === 0 || d.state === 1 || d.state === 2)
      setDevices(prev => mergeDeviceList(prev, visible))
      if (visible.length > 0 && !p.selectedIPRef.current) p.setSelectedIP(getDeviceId(visible[0], p.mode))
      if (p.selectedIPRef.current && !visible.find(d => getDeviceId(d, p.mode) === p.selectedIPRef.current) && visible.length > 0) p.setSelectedIP(getDeviceId(visible[0], p.mode))
    } catch {}
  }, [p.mode, p.selectedIPRef, p.setSelectedIP])

  useEffect(() => {
    reloadDevices()
    const off = Events.On('devicelist:updated', (ev: { data?: unknown }) => {
      // keep-alive 失活门控 + 引用稳定合并：切走后不再后台全量替换 devices 触发重渲染
      if (!tabActiveRef.current) return
      const list = (ev.data ?? ev) as DeviceState[]
      if (Array.isArray(list)) {
        const visible = list.filter((d: DeviceState) => d.state === 0 || d.state === 1 || d.state === 2)
        setDevices(prev => mergeDeviceList(prev, visible))
      }
    })
    return () => { off() }
  }, [reloadDevices])

  // 失活→激活切入沿补拉一次收敛设备列表
  const wasActiveRef = useRef(p.tabActive)
  useEffect(() => {
    const was = wasActiveRef.current
    wasActiveRef.current = p.tabActive
    if (p.tabActive && !was) reloadDevices()
  }, [p.tabActive, reloadDevices])

  // 镜像列表：读 Go 缓存（StartAutoRefresh 每 10 分钟后台维护，零外网请求），
  // 缓存为空时兜底拉一次（启动竞态：云机 tab 的 FetchMirrors 可能尚未返回）
  const [mirrors, setMirrors] = useState<MirrorItem[]>([])
  useEffect(() => {
    MirrorService.GetCachedMirrors().then((m: MirrorItem[]) => {
      if (Array.isArray(m) && m.length > 0) setMirrors(m)
      else MirrorService.FetchMirrors().then((r) => setMirrors(r ?? [])).catch(() => {})
    }).catch(() => {})
  }, [])

  // 坑位授权状态：与云机 tab 坑位模式同款数据源（useHostEvents）——
  // 1) 选中设备时 QuerySlotInfo 主动查一次（实时同步，Go 侧结果同时落缓存）
  // 2) 3s 轮询 GetSlotExpiry 缓存（本地读零外网），合入其他页面/后台 30 分钟兜底任务的更新
  const [slotExpiry, setSlotExpiry] = useState<SlotExpiry[]>([])
  // 当前查看设备 id：由 devices + selectedIP 推导（hook 内自足，避免调用方声明顺序问题）
  const selectedDeviceId = devices.find(d => getDeviceId(d, p.mode) === p.selectedIP)?.device_id
  useEffect(() => {
    if (p.activeTab !== 'maintenance' || !p.tabActive) return
    if (!selectedDeviceId) { setSlotExpiry([]); return }
    // 切换设备先清空：避免上个设备的授权状态错挂到新设备的坑位头
    setSlotExpiry([])
    SlotService.QuerySlotInfo([selectedDeviceId]).then((results: { slots: SlotInfo[] }[]) => {
      if (results?.[0]?.slots) {
        setSlotExpiry(toSlotExpiryList(results[0].slots))
      }
    }).catch(() => {})
  }, [p.activeTab, p.tabActive, selectedDeviceId])

  // 轮询合并语义同 useHostEvents：新数据 state 未定义时保留旧值，缓存缺项不丢
  // （usePollingWhenActive 收编：失活停摆，切回/切设备立即补刷一次）
  const fetchCached = useCallback(() => {
    if (!selectedDeviceId) return
    DiscoverService.GetSlotExpiry().then(se => {
      setSlotExpiry(prev => {
        const incoming = (se as Record<string, SlotExpiry[] | undefined>)?.[selectedDeviceId] ?? []
        const oldMap = new Map(prev.map(s => [s.index, s]))
        const merged = incoming.map(s => {
          if (s.state === undefined) {
            const old = oldMap.get(s.index)
            if (old && old.state !== undefined) return old
          }
          return s
        })
        for (const s of prev) {
          if (!merged.some(m => m.index === s.index)) merged.push(s)
        }
        return jsonEqual(prev, merged) ? prev : merged
      })
    }).catch(() => {})
  }, [selectedDeviceId])
  usePollingWhenActive('maintenance', fetchCached, 3000, p.tabActive && !!selectedDeviceId)

  // 创建云机弹窗：目标设备的坑位授权状态单独查（弹窗内的坑位边框/圆点颜色只认
  // slotExpiry prop，而页面级 slotExpiry 只跟当前查看设备——对另一台设备点「+」
  // 会张冠李戴，故按目标设备单独查一次）。
  const [createSlotExpiry, setCreateSlotExpiry] = useState<SlotExpiry[]>([])
  useEffect(() => {
    if (!p.createTargetId) { setCreateSlotExpiry([]); return }
    let cancelled = false
    SlotService.QuerySlotInfo([p.createTargetId]).then((results: { slots: SlotInfo[] }[]) => {
      if (!cancelled && results?.[0]?.slots) setCreateSlotExpiry(toSlotExpiryList(results[0].slots))
    }).catch(() => {})
    return () => { cancelled = true }
  }, [p.createTargetId])

  return { devices, reloadDevices, mirrors, slotExpiry, createSlotExpiry }
}
