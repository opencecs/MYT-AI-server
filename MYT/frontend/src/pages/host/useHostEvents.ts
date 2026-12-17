// 云机 tab 事件订阅 hook（设备/容器/授权多事件合并入 state）。

import { useEffect, useRef, useCallback } from 'react'
import { Events } from '@wailsio/runtime'
import { onSlotStatus } from '../../utils/net/wailsEvent'
import { useActiveTab } from '../../hooks/ui/useNavigation'
import * as DiscoverService from '../../../bindings/github.com/moyunteng/myt/services/discover/discoverservicewrapper'
import * as SlotService from '../../../bindings/github.com/moyunteng/myt/services/paymentauth/slotservicewrapper'
import { ownerData, onOwnerAndroidList } from '../../utils/ui/ownerData'
import * as MirrorService from '../../../bindings/github.com/moyunteng/myt/services/mirrorimg/mirrorservicewrapper'
import { DeviceState, AndroidInfo, SlotExpiry, SlotInfo, MirrorItem } from '../../types/index'
import { cast } from '../../utils/screencast/cast'
import { resolveStatus } from '../../utils/ui/statusIntent'
import { jsonEqualMap, toSlotExpiryList } from './hostManagementUtils'
import { mergeDeviceList, applyDeviceStatsPatches } from '../../utils/device/deviceMerge'
import { mergeAndroidList } from '../../utils/device/androidMerge'
import { setSharedSelectedDevice } from '../../hooks/device/useSharedDeviceSelection'
import { useDeployMode } from '../../hooks/ui/useDeployMode'
import { showToast } from '../../components/ui/Toast'
import { onEvent } from '../../utils/net/wailsEvent'
import i18n from '../../i18n'

interface HostEventsArgs {
  selectedDeviceId: string | undefined
  viewMode: string
  selectedDeviceIds: Set<string>
  /** 侧栏展开的设备 ID（展示容器子列表）：并入安卓列表查询范围，截图轮询范围不扩大 */
  expandedDeviceIds: Set<string>
  setDevices: (updater: (prev: DeviceState[]) => DeviceState[]) => void
  setSelectedDevice: (updater: (prev: DeviceState | null) => DeviceState | null) => void
  setSelectedDeviceIds: (updater: (prev: Set<string>) => Set<string>) => void
  setAndroidList: (updater: (prev: AndroidInfo[]) => AndroidInfo[]) => void
  setSlotExpiry: (updater: (prev: Record<string, SlotExpiry[]>) => Record<string, SlotExpiry[]>) => void
  setMirrors: (m: MirrorItem[]) => void
}

/**
 * useHostEvents 抽出 useHostManagement 中 6 个事件订阅 + 镜像/坑位/待添加的初始拉取。
 * 每个 effect 自包含，只通过 setter 写回状态，主 hook 保留状态定义与操作方法。
 */
export function useHostEvents(args: HostEventsArgs) {
  const {
    selectedDeviceId, viewMode, selectedDeviceIds, expandedDeviceIds,
    setDevices, setSelectedDevice, setSelectedDeviceIds,
    setAndroidList, setSlotExpiry, setMirrors,
  } = args
  const { mode } = useDeployMode()

  // 切部署模式后的一次性 force 重查标记：切模式瞬间 Go notifyContainers 推的是新模式
  // 数据桶的会话残留缓存且切模式路径无 force 重查 → UI 滞留旧桶。渲染期置标记（effect
  // 晚于 commit 会错过先到的列表事件；范式同 selectedIdsRef），列表到达后消费一次。
  const pendingModeRefreshRef = useRef(false)
  const prevModeRef = useRef(mode)
  if (prevModeRef.current !== mode) { prevModeRef.current = mode; pendingModeRefreshRef.current = true }

  // 按字段合并：未变化的设备复用旧对象（引用稳定）→ DeviceListItem memo
  // 生效，心跳/列表事件只重渲染真正变化的行。几百台设备时若直接 setDevices
  // (新数组)，所有行引用全变 = 每次全量重渲染（2026-09-05 卡顿修复）。
  //
  // 本函数**只合数据，不碰勾选**：勾选是用户意图，把"按 order 回灌勾选"混在
  // 数据合并里，会让 devicestats:updated（500ms 节流的指标心跳，高频频道）
  // 每秒改写用户刚做的选择 —— 全选/勾选被"自动取消"的真正来源。
  const mergeDeviceData = useCallback((list: DeviceState[]) => {
    setDevices(prev => mergeDeviceList(prev, list))
    setSelectedDevice(prev => {
      if (!prev) return null
      if (list.some(d => d.device_id === prev.device_id)) return prev
      // 选中设备已不在列表 → 清共享选中（ROM 页同步回到未选空态）
      setSharedSelectedDevice(null)
      return null
    })
  }, [setDevices, setSelectedDevice])

  // 勾选集合以 Go 端 order 字段为唯一事实源（order>0=勾选）。
  // 不按在线状态过滤（2026-09-05）：离线时保留勾选——WS 短暂闪断会把
  // 勾选 silently 清掉，批量操作漏设备；手动勾选离线设备也是合法操作
  // （批量执行时按台失败回报，UI 红点已标明离线）。「全选」的语义由
  // Go 端 SelectAllDevices 负责，与此处一致（同样不看 State）。
  const syncSelectionFromOrder = useCallback((list: DeviceState[]) => {
    const orderChecked = new Set(list.filter(d => d.order > 0).map(d => d.device_id))
    setSelectedDeviceIds(prev => {
      if (prev.size === orderChecked.size && [...prev].every(id => orderChecked.has(id))) return prev
      return orderChecked
    })
    // 新模式设备列表首次到达：消费标记 force 重查清残留缓存（order>0，只消费一次）
    if (pendingModeRefreshRef.current) {
      pendingModeRefreshRef.current = false
      ownerData.RefreshSelected('host', Array.from(orderChecked)).catch(() => {})
    }
  }, [setSelectedDeviceIds])

  // 全量拉取设备列表并收敛（挂载初拉 + 失活后切回补拉共用同一口径）
  const loadDevices = useCallback(() => {
    DiscoverService.GetDeviceList().then(list => {
      const dl = cast<DeviceState[]>(list)
      if (!Array.isArray(dl)) return
      mergeDeviceData(dl)
      syncSelectionFromOrder(dl)
    }).catch(() => {})
  }, [mergeDeviceData, syncSelectionFromOrder])

  // mode 变化 → 重拉设备列表（2026-11-21 回归修复，对齐 maintenance 页 useMaintenanceData
  // 的做法）：事件订阅 effect 是空依赖（失活门控丢弃失活期事件），切入沿补拉只在
  // 「host 激活翻转」时触发——停 maintenance/其他 tab 切模式后再回 host，或 host 激活时
  // 切模式（public 模式 Go 侧不立即 emit 列表事件），列表都停留在旧模式数据。mode 驱动
  // 的重拉兜底这三条路径。挂载时与订阅 effect 的初拉重复一次无妨（merge 幂等）。
  // loadDevices 的 useCallback 依赖是稳定 setter，不含 mode——无循环。
  useEffect(() => {
    loadDevices()
    // public 模式切入时主动拉一次网关列表，避免切模式后事件迟迟不来列表长期为空
    if (mode === 'public') DiscoverService.RefreshNow().catch(() => {})
  }, [loadDevices, mode])

  // 设备列表：事件驱动，Go端 devicelist:updated 事件自带数据（初始拉取已由上方 mode effect 承担）
  useEffect(() => {
    const off = Events.On('devicelist:updated', (ev: any) => {
      if (activeTabRef.current !== 'host') return
      const list = cast<DeviceState[]>(ev.data ?? ev)
      if (!Array.isArray(list)) return
      mergeDeviceData(list)
      syncSelectionFromOrder(list)
    })
    // 设备指标心跳（WS system/stats）：增量补丁直写磁盘/内存四字段，**不回灌勾选**。
    const offStats = Events.On('devicestats:updated', (ev: any) => {
      if (activeTabRef.current !== 'host') return
      const payload = ev.data ?? ev
      if (Array.isArray(payload)) {
        setDevices(prev => applyDeviceStatsPatches(prev, payload))
      }
    })
    return () => { off(); offStats() }
  }, [])

  const activeTab = useActiveTab()
  const activeTabRef = useRef(activeTab)
  activeTabRef.current = activeTab
  const prevActiveTabRef = useRef(activeTab)

  // host 独立容器与截图选择：勾选、单击查看和侧栏展开使用同一完整范围。
  // 首次进入/激活/窗口恢复时全量强刷；集合变化只强刷新增设备，既有设备仅更新
  // 查询与截图选择范围。失活/隐藏后清空增量基线，确保恢复时不会漏掉全量刷新。
  const selectedIdsRef = useRef<string[]>([])
  selectedIdsRef.current = Array.from(new Set([
    ...selectedDeviceIds,
    ...(selectedDeviceId ? [selectedDeviceId] : []),
    ...expandedDeviceIds,
  ]))
  const previousSelectedIdsRef = useRef<string[]>([])
  const activeTabValueRef = useRef(activeTab)
  activeTabValueRef.current = activeTab

  useEffect(() => {
    if (activeTab !== 'host') {
      if (prevActiveTabRef.current === 'host') ownerData.SetSelectedDevices('host', []).catch(() => {})
      prevActiveTabRef.current = activeTab
      previousSelectedIdsRef.current = []
      return
    }
    const activating = prevActiveTabRef.current !== 'host'
    prevActiveTabRef.current = activeTab
    if (document.hidden) {
      previousSelectedIdsRef.current = []
      return
    }

    const ids = selectedIdsRef.current
    previousSelectedIdsRef.current = ids
    if (activating) {
      // 切回云机 Tab：走 SetSelectedDevices（Go 端按 WS 健康门控：WS 健康跳过冗余 HTTP GET /android，
      // 非 WS 健康自动异步补拉，并补抓一轮最新截图）。
      ownerData.SetSelectedDevices('host', ids).catch(() => {})
      // 切入沿补拉：失活期间 devicelist:updated 被门控丢弃，设备列表已陈旧——
      // 重新拉一次全量列表收敛（与挂载时初拉同一口径：merge + 勾选回灌）。
      loadDevices()
      return
    }

    // 勾选/展开变化直接同步完整集合：Go 端 SetSelectedDevices 仅对新增设备按 WS 健康门控补查并刷首图，
    // 无需先临时收窄成 addedIds 再恢复全集。
    ownerData.SetSelectedDevices('host', ids).catch(() => {})
  }, [activeTab, selectedDeviceIds, selectedDeviceId, expandedDeviceIds])

  useEffect(() => {
    const onVisibility = () => {
      if (activeTabValueRef.current !== 'host') return
      if (document.hidden) {
        previousSelectedIdsRef.current = []
        ownerData.SetSelectedDevices('host', []).catch(() => {})
      } else {
        previousSelectedIdsRef.current = selectedIdsRef.current
        // 窗口恢复：走 WS 健康门控，WS 健康设备免发冗余 HTTP 列表查，直接重抓截图
        ownerData.SetSelectedDevices('host', selectedIdsRef.current).catch(() => {})
      }
    }
    document.addEventListener('visibilitychange', onVisibility)
    return () => document.removeEventListener('visibilitychange', onVisibility)
  }, [])

  useEffect(() => {
    // v4 没有 V3 镜像 URL 体系（镜像由 tobox /image 的 variant 管理，见 ROM tab）：
    // 拉 V3 镜像只会让「更新镜像/切换机型」下拉出现一堆对 V4 无效的选项，
    // 因此不拉取 —— mirrors 保持为空，相关下拉自然为空。
    if (mode === 'v4') {
      setMirrors([])
      return
    }
    MirrorService.FetchMirrors().then((m: any) => setMirrors(m)).catch(() => {})
  }, [mode])

  // 坑位模式下主动查询选中设备的坑位到期信息
  useEffect(() => {
    // v4 没有坑位/订阅概念：不查坑位到期（Go 侧也返回空）
    if (mode === 'v4') return
    if (viewMode !== 'slot' || !selectedDeviceId) return
    SlotService.QuerySlotInfo([selectedDeviceId]).then((results: { slots: SlotInfo[] }[]) => {
      if (results?.[0]?.slots) {
        setSlotExpiry(prev => {
          const next = { ...prev }
          next[selectedDeviceId] = toSlotExpiryList(results[0].slots)
          return jsonEqualMap(prev, next) ? prev : next
        })
      }
    }).catch(() => {})
  }, [viewMode, selectedDeviceId, mode])

  // host 独立容器列表：事件携带完整列表，合并时保留状态意图与对象复用。
  useEffect(() => {
    const applyList = (value: unknown) => {
      const list = cast<AndroidInfo[]>(value ?? []).map(a => ({ ...a, status: resolveStatus(a) }))
      setAndroidList(prev => mergeAndroidList(prev, list))
    }
    ownerData.GetAndroidList('host').then(applyList).catch(() => {})
    return onOwnerAndroidList('host', applyList)
  }, [])

  // 云机操作后即时更新 androidList 中的 status（不等后端 3 秒轮询）
  useEffect(() => {
    const off = onSlotStatus(({ key, status }) => {
      const [id, idxStr] = key.split('_')
      const indexNum = Number(idxStr)
      if (!id || isNaN(indexNum)) return
      setAndroidList(prev => {
        const idx = prev.findIndex(a => (a.ip === id || a.deviceId === id) && a.indexNum === indexNum)
        if (idx < 0 || prev[idx].status === status) return prev
        const next = [...prev]
        next[idx] = { ...next[idx], status }
        return next
      })
    })
    return () => { off() }
  }, [])

  // V4 剪贴板回灌通知：云机侧复制了文本，Go 已写系统剪贴板，这里 toast 提示。
  // 写剪贴板本体在 Go（Wails Clipboard.SetText，见 v4_clipboard.go），前端只提示。
  useEffect(() => {
    const off = onEvent('v4:clipboard', data => {
      const d = data as { instance?: string; text?: string } | undefined
      if (!d?.text) return
      const len = [...d.text].length
      showToast(String(i18n.t('host:toast.v4ClipboardPushed', { count: len })), 'success')
    })
    return () => { off() }
  }, [])

  // 坑位到期：挂载/切模式初拉一次 + 订阅后端 slotexpiry:updated 增量事件（彻底移除 3s IPC 空转轮询）。
  const mergeSlotExpiryIncoming = useCallback((se: Record<string, SlotExpiry[]> | null | undefined) => {
    const incoming = se ?? {}
    if (Object.keys(incoming).length === 0) return
    setSlotExpiry(prev => {
      const merged: Record<string, SlotExpiry[]> = { ...prev }
      for (const deviceId of Object.keys(incoming)) {
        const oldList = prev[deviceId] ?? []
        const newList = incoming[deviceId] ?? []
        const oldMap = new Map(oldList.map(s => [s.index, s]))
        const mergedList = newList.map(s => {
          if (s.state === undefined) {
            const old = oldMap.get(s.index)
            if (old && old.state !== undefined) return old
          }
          return s
        })
        for (const s of oldList) {
          if (!mergedList.some(m => m.index === s.index)) mergedList.push(s)
        }
        merged[deviceId] = mergedList
      }
      return jsonEqualMap(prev, merged) ? prev : merged
    })
  }, [setSlotExpiry])

  useEffect(() => {
    if (mode === 'v4') return
    DiscoverService.GetSlotExpiry().then(se => {
      mergeSlotExpiryIncoming(cast<Record<string, SlotExpiry[]>>(se))
    }).catch(() => {})
    return onEvent('slotexpiry:updated', data => {
      mergeSlotExpiryIncoming(cast<Record<string, SlotExpiry[]>>(data))
    })
  }, [mode, mergeSlotExpiryIncoming])

  // 「待添加设备」已收敛到 hooks/useDeviceDiscovery.ts（本 hook 不再维护订阅）
}
