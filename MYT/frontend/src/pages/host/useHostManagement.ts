import { useState, useCallback, useRef, useMemo, useEffect } from 'react'
import * as DiscoverService from '../../../bindings/github.com/moyunteng/myt/services/discover/discoverservicewrapper'
import { ownerData } from '../../utils/ui/ownerData'
import { DeviceState, ViewMode, AndroidInfo, SlotExpiry, Orientation, MirrorItem } from '../../types/index'
import { USE_MOCK, MOCK_DEVICES, MOCK_ANDROIDS, MOCK_SLOT_EXPIRY } from '../../utils/net/mockData'
import { cast } from '../../utils/screencast/cast'
import { useDeployMode } from '../../hooks/ui/useDeployMode'
import { useEffectiveShowOffline, setShowOfflineAndroids } from '../../hooks/device/list/useShowOfflineAndroids'
import { compareAndroidByDeviceThenSlot, computeViewScopeAndroids } from './hostManagementUtils'
import { isStatusVisible, isRunnableStatus, normalizeStatus } from '../../utils/device/containerStatus'
import { useDeviceDiscovery } from '../../hooks/device/list/useDeviceDiscovery'
import { setSharedSelectedDevice, getSharedSelectedDevice } from '../../hooks/device/useSharedDeviceSelection'
import { useHostEvents } from './useHostEvents'
import { useHostDeviceSelection } from './selection/useHostDeviceSelection'
import { useHostAndroidSelection } from './selection/useHostAndroidSelection'
import { useHostTagFilter } from './selection/useHostTagFilter'

/** 云机 tab 数据根 hook：设备/容器状态 + 设备级与容器级两级勾选 + 标签筛选。 */
export function useHostManagement() {
  const { mode: deployMode } = useDeployMode()
  // 「云机展示：运行中 / 全部」设置（设置页开关，模块级 store 共享）：开启后关机云机
  // 也进展示/操作集合（视图层渲染为关机占位卡）；默认关闭保持现状（仅 running/starting）。
  // v4（tebox）豁免：无坑位概念，全部云机始终显示（生效值恒 true，见 useEffectiveShowOffline）。
  // 写回直接用模块级 setShowOfflineAndroids（生效值是派生的，没有独立的「生效 setter」）
  const showOffline = useEffectiveShowOffline()
  const [devices, setDevices] = useState<DeviceState[]>(USE_MOCK ? MOCK_DEVICES : [])
  const [selectedDevice, setSelectedDevice] = useState<DeviceState | null>(() => {
    if (USE_MOCK) return MOCK_DEVICES.find(d => d.state === 0) || null
    // 双向互通：从 ROM 页（或此前会话）选过的设备作为初始选中——云机页与 ROM 页
    // 同一共享 store，切 tab 时选中保持一致
    return getSharedSelectedDevice()
  })
  const [viewMode, setViewMode] = useState<ViewMode>('screenshot')

  const handleViewModeChange = (mode: ViewMode) => {
    // 勾选集合（selectedDeviceIds）跨模式沿用：两种模式的左侧列表都是多选，右侧按勾选渲染
    // （截图模式出卡片、坑位模式出设备分区）。
    // 容器级勾选（批量勾选 + 侧栏过滤器 sidebarAndroidIds）也跨模式保留（2026-09-26）：
    // 侧栏过滤器是用户显式输入，决定右侧展示范围，切换视图清掉会让展示范围意外扩大；
    // 批量勾选沿用也无歧义（两模式容器口径一致：都是 running/starting）。
    setViewMode(mode)
  }
  const [orientation, setOrientation] = useState<Orientation>('portrait')
  const [createTarget, setCreateTarget] = useState<DeviceState | null>(null)
  const [androidList, setAndroidList] = useState<AndroidInfo[]>(USE_MOCK ? MOCK_ANDROIDS : [])
  const [slotExpiry, setSlotExpiry] = useState<Record<string, SlotExpiry[]>>(USE_MOCK ? MOCK_SLOT_EXPIRY : {})
  const [expandedDeviceIds, setExpandedDeviceIds] = useState<Set<string>>(new Set())
  const [mirrors, setMirrors] = useState<MirrorItem[]>([])
  const [readyKeys, setReadyKeys] = useState<Set<string>>(new Set())
  const expandedDeviceIdsRef = useRef(expandedDeviceIds)
  expandedDeviceIdsRef.current = expandedDeviceIds
  const selectedDeviceIdRef = useRef(selectedDevice?.device_id)
  selectedDeviceIdRef.current = selectedDevice?.device_id

  // 状态可见性谓词（showOffline 变化重建，但引用随 render 同步进 ref）：
  // 勾选设备的运行容器（设备级语义：勾设备 = 其全部运行容器进范围）。
  // showOffline（设置「云机展示=全部」）时全状态进集合；关闭时仅开机相关可见
  // （isStatusVisible，见 containerStatus.ts 口径——created 关闭时同样不可见）。
  // 状态谓词集中一处（statusVisible）：三处过滤同口径，避免各写一遍演化分叉。
  const statusVisible = useCallback(
    (a: AndroidInfo) => isStatusVisible(a.status, showOffline),
    [showOffline],
  )

  // 容器级勾选（批量勾选 + 侧栏过滤器）：clearAndroidSelectionForDevice 供设备勾选 hook 联动
  const androidSelection = useHostAndroidSelection({
    androidList,
    statusVisible,
    removeFromDeviceSelection: (deviceId) => {
      // 设备从 selectedDeviceIds 摘除 + order 链路归零（order 是勾选唯一事实源）
      // setSelectedDeviceIds 由设备勾选 hook 提供，此处经 ref 转发（声明顺序在其后）
      deviceSelectionApi.current?.(deviceId)
    },
  })

  // 设备级勾选：selectedDeviceIds + 勾选/全选/分组/删除回调
  const selection = useHostDeviceSelection({
    devices,
    selectedDevice,
    clearAndroidSelectionForDevice: androidSelection.clearAndroidSelectionForDevice,
    setDevices,
    setAndroidList,
    setSelectedDevice,
  })
  const selectedDeviceIdsRef = useRef(selection.selectedDeviceIds)
  selectedDeviceIdsRef.current = selection.selectedDeviceIds

  // 排除单台时的设备摘除：为绕开声明顺序（removeFromDeviceSelection 在 selection
  // 之前声明），经 ref 转发到 selection.setSelectedDeviceIds
  const deviceSelectionApi = useRef<((deviceId: string) => void) | null>(null)
  deviceSelectionApi.current = (deviceId: string) => {
    selection.setSelectedDeviceIds(prev => {
      if (!prev.has(deviceId)) return prev
      const next = new Set(prev)
      next.delete(deviceId)
      if (!USE_MOCK) {
        DiscoverService.ToggleDeviceOrder(deviceId, 0).catch(console.error)
      }
      return next
    })
  }

  /** 三源抓图范围（勾选 ∪ 单选 ∪ 展开）：RefreshSelected 后恢复全集用。
   *  与 useHostEvents 的 selectedIdsRef 同口径（useHostEvents.ts:121-125），此处独立求值。 */
  const currentScopeIds = useCallback((): string[] => Array.from(new Set([
    ...selectedDeviceIdsRef.current,
    ...(selectedDeviceIdRef.current ? [selectedDeviceIdRef.current] : []),
    ...expandedDeviceIdsRef.current,
  ])), [])

  const handleRefreshSelected = useCallback(async (): Promise<string[]> => {
    if (USE_MOCK) return []
    const failed = await ownerData.RefreshSelected('host', currentScopeIds())
    return Array.isArray(failed) ? failed : []
  }, [currentScopeIds])

  // 待添加设备 + 设备发现/刷新（与主机 tab 的 DeviceSidebar 共用 useDeviceDiscovery）
  const {
    pendingDevices, scanning,
    refreshDevices: discoverDevices,
    addPendingDevices: handleAddPendingDevices,
    addAllPendingDevices: handleAddAllPendingDevices,
    clearPendingDevices: handleClearPendingDevices,
  } = useDeviceDiscovery()

  // 事件订阅 + 初始拉取（6 个 effect）抽到 useHostEvents，主 hook 只保留状态与操作
  useHostEvents({
    selectedDeviceId: selectedDevice?.device_id,
    viewMode,
    selectedDeviceIds: selection.selectedDeviceIds,
    expandedDeviceIds,
    setDevices, setSelectedDevice, setSelectedDeviceIds: selection.setSelectedDeviceIds,
    setAndroidList, setSlotExpiry,
    setMirrors,
  })

  // 模式切换时立即清空跨模式残留状态（容器/创建弹窗/展开态/坑位到期/选中与标签）
  const prevDeployModeRef = useRef(deployMode)
  useEffect(() => {
    const modeChanged = prevDeployModeRef.current !== deployMode
    prevDeployModeRef.current = deployMode
    setAndroidList([])
    setReadyKeys(new Set())
    if (!modeChanged) return
    setCreateTarget(null)
    setExpandedDeviceIds(new Set())
    setSlotExpiry({})
    setSelectedDevice(null)
    setSharedSelectedDevice(null)
    selectionRef.current.setSelectedDeviceIds(new Set())
    androidSelection.setSelectedAndroidIds(new Set())
    tagClearRef.current?.()
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [deployMode])

  const selectionRef = useRef(selection)
  selectionRef.current = selection

  // v4 单主机自动选中（单选语义）：v4 下仅一台设备时自动选中，省一步手动点选
  //（ROM 页同款逻辑迁入 host 页——选中即写入共享 store，ROM 页直接读到）。
  // 只补「未选中」的空档，不覆盖用户已做/已清的选择。
  useEffect(() => {
    if (deployMode !== 'v4') return
    if (devices.length !== 1 || selectedDevice) return
    const only = devices[0]
    setSelectedDevice(only)
    setSharedSelectedDevice(only)
  }, [deployMode, devices, selectedDevice])

  // useCallback：DeviceListItem memo 生效前提（回调引用跨渲染稳定）。
  // 同时写入跨 Tab 共享选中 store：ROM 页只读不选，与 host 页保持同一选中。
  //
  // 刷新分工（两场景，修「点旧设备不刷新」的不对称——maintenance 用
  // [deviceId] effect 无条件强刷，host 此前只有 sameDevice 分支有手动刷）：
  //  - 换到「已在三源集合」（勾选/展开/此前查看过）的设备：useHostEvents 的
  //    集合增量 diff 对它 addedIds 为空（无 addedIds → 只 SetSelectedDevices 不查询
  //    不重抓，截图全「加载中」直到后台轮询）——此处主动对被点设备做单台定向
  //    RefreshSelected 强刷，完成后恢复全集抓图范围；
  //  - 换到全新设备：三源集合不含它，交给 useHostEvents 的 addedIds diff 路径刷
  //    （避免与该路径并发刷同一台）。
  // 重复点击当前设备：纯选中态（上面已 set），**不发刷新**——全集强刷代价大
  // （用户拍板 2026-11-21）；需要手动刷走工具栏「刷新」按钮（onRefresh →
  // handleRefreshSelected）。
  const handleSelectDevice = useCallback((device: DeviceState) => {
    const sameDevice = selectedDeviceIdRef.current === device.device_id
    setSelectedDevice(device)
    setSharedSelectedDevice(device)
    if (USE_MOCK || sameDevice) return
    // 换设备：仅「已在抓图范围」的旧设备才需要本处定向补刷（新设备由
    // useHostEvents 的 addedIds diff 刷新）；失活/窗口隐藏时不发（激活时的
    // 恢复链路 useHostEvents activating 分支会刷，此处是激活时的主动行为，
    // 与第一批的失活门控不冲突）。
    if (document.hidden) return
    const scope = currentScopeIds()
    if (!scope.includes(device.device_id)) return
    ownerData.RefreshSelected('host', [device.device_id])
      .catch(() => {})
      .then(() => {
        // 定向刷完恢复全集抓图范围（RefreshSelected 会把后端范围临时收窄为单台）
        if (document.hidden) return
        ownerData.SetSelectedDevices('host', currentScopeIds()).catch(() => {})
      })
  }, [currentScopeIds])

  const handleToggleDeviceExpand = useCallback((deviceId: string) => {
    setExpandedDeviceIds(prev => {
      const next = new Set(prev)
      if (next.has(deviceId)) next.delete(deviceId)
      else next.add(deviceId)
      return next
    })
  }, [])

  // 开关机状态迁移窗口内同一坑位"占位卡/开机卡"交替闪现（重复坑位观感的来源）。
  // 可见性谓词 ref：handleExcludeAndroidFromDevice 排除单台时按同一口径取该设备
  // 其余可见容器；showOffline 变化重建谓词但回调依赖保持稳定（引用稳定范式同上）。
  const statusVisibleRef = useRef(statusVisible)
  statusVisibleRef.current = statusVisible
  const deviceVisibleAndroids = useMemo(() =>
    androidList.filter(a => selection.selectedDeviceIds.has(a.deviceId) && statusVisible(a))
      .sort((a, b) => compareAndroidByDeviceThenSlot(a, b, cast<'local' | 'public'>(deployMode))),
    [androidList, selection.selectedDeviceIds, deployMode, statusVisible]
  )

  // 有效容器集合（右侧两视图的展示集合，ActionBar N/M 分母同源）。
  // **不依赖设备级勾选前置**（2026-09-26 取消联动后）：设备勾选与容器勾选完全独立——
  //   勾选设备 → 全量 running/starting 容器；未勾选设备 → 仅 sidebar 过滤器命中的容器。
  //   两者并集即展示范围（仅勾容器未勾设备的容器必须在展示/操作范围内）。
  // 收窄语义：某设备下 sidebar 命中任一容器 → 该设备只展示被勾选的那些（勾选设备同样收窄）。
  // 视图范围（未做标签筛选）：设备勾选 ∪ sidebar 过滤器命中（状态可见）。
  const viewScopeAndroids = useMemo(
    () => computeViewScopeAndroids(
      androidList, selection.selectedDeviceIds, androidSelection.sidebarAndroidIds, statusVisible,
      (a, b) => compareAndroidByDeviceThenSlot(a, b, cast<'local' | 'public'>(deployMode)),
    ),
    [androidList, androidSelection.sidebarAndroidIds, selection.selectedDeviceIds, deployMode, statusVisible],
  )

  // 标签筛选（tagControl 组装见 useHostTagFilter.ts）：
  // 标签筛选状态提升到本层（2026-09-27）：截图/列表两视图共用一份（同一套标签体系 +
  // 同款「命中任一选中标签」或语义），effectiveAndroids 追加标签收窄——否则标签筛选后
  // 「全选」会按未筛选的全量收窄前集合收，把被标签筛掉的云机也选进来（同源 bug）。
  const { tagControl, selectedTags } = useHostTagFilter({ viewScopeAndroids, deployMode })
  const tagClearRef = useRef<(() => void) | null>(null)
  tagClearRef.current = tagControl.filter.clearTags

  // 有效容器集合：视图范围追加标签收窄（判定用 android.tags，2026-10-27 与筛选数据源
  // 同源；原 slotTags[slotTagKey] 查的是已停止消费的本地坑位映射，容器标签筛不动它）。
  const effectiveAndroids = useMemo(() => {
    const tagFilterActive = selectedTags.size > 0
    if (!tagFilterActive) return viewScopeAndroids
    return viewScopeAndroids.filter(a => (a.tags ?? []).some(tag => selectedTags.has(tag)))
  }, [viewScopeAndroids, selectedTags])

  // 批量操作目标 = 「有效容器集合」中已勾选的云机：与右侧展示、ActionBar 的 N/M
  // 分母同一份集合（effectiveAndroids），已勾选后被关机的云机自动掉出目标，
  // 不会出现"操作打到看不见的云机"。
  // 关机云机恢复可选（勾选源头闸门撤除，2026-11 回滚）：selectedAndroids 直接从
  // effectiveAndroids 收口。死容器安全性由 Go 侧护栏兜底（批量上传逐台返回
  // 「已关机」failed 明细不毒整组）；ADB 批量（唯一无逐台兜底的路径）由 ActionBar
  // executeAdb 在执行前按 isRunnableStatus 过滤被选集合并 toast 跳过。
  const selectedAndroids = useMemo(
    () => effectiveAndroids.filter(a => androidSelection.selectedAndroidIds.has(a.id)),
    [effectiveAndroids, androidSelection.selectedAndroidIds],
  )

  // 选中集合收敛（悬空 id 清理 + 关机自动取消勾选）：容器列表变化时做两件事——
  // 1) 把**已不存在**的容器从勾选集合中剔除（Set 单调累积会残留悬空 id——删除/移动/
  //    换设备后旧 id 永远留着）；
  // 2) 状态**从可运行跃迁为关机终态**的容器剔除（用户报的 bug：关机后批量操作栏
  //    「已选 N」仍把它算进去，后续批量重启/删除会对已关机实例生效）。按跃迁判定
  //    而非静态状态：用户手动勾选一台本来就关机的实例（批量开机）仍合法；快照里
  //    没有记录的新条目（首次拉到就是 exited）不剔除。created 不算关机终态——
  //    重置/新建流程会路过它，剔除会误伤（该流程由 Go 侧逐台护栏兜底）。
  // 时序：effect 内**先**按旧快照算出待剔除集合，**再**回填新快照（setState updater
  // 是在下一轮 render 才执行，届时旧快照必须还可用——render 期回填会把它提前冲掉）。
  // 引用稳定范式：集合无变化时返回 prev，避免高频事件每秒重建 Set（卡顿教训同款）。
  const prevAndroidStatusRef = useRef<Map<string, string>>(new Map())
  useEffect(() => {
    // 关机跃迁检测：上一次快照为可运行、当前为关机终态（exited/dead/removing 等）
    const removeIds = new Set<string>()
    for (const [id, prevStatus] of prevAndroidStatusRef.current) {
      if (!isRunnableStatus(prevStatus)) continue
      const cur = androidList.find(a => a.id === id)
      if (!cur) continue
      const curStatus = normalizeStatus(cur.status)
      if (curStatus === 'created' || isRunnableStatus(curStatus)) continue
      removeIds.add(id)
    }
    // 回填新快照（待剔除集合已捕获，updater 晚执行不受影响）
    const snapshot = new Map<string, string>()
    for (const a of androidList) snapshot.set(a.id, normalizeStatus(a.status))
    prevAndroidStatusRef.current = snapshot
    if (removeIds.size === 0) return

    androidSelection.setSelectedAndroidIds(prev => {
      if (prev.size === 0) return prev
      const live = new Set(androidSelection.effectiveIdsRef.current)
      let changed = false
      const next = new Set<string>()
      for (const id of prev) {
        if (live.has(id) && !removeIds.has(id)) next.add(id)
        else changed = true
      }
      if (!changed) return prev
      return next
    })
    // effectiveIdsRef 每次 render 回填（见下），此处只依赖 androidList
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [androidList])

  // effectiveIdsRef 回填（useHostAndroidSelection 的全选回调按此收口）
  androidSelection.effectiveIdsRef.current = effectiveAndroids.map(a => a.id)

  // 第三层数据：设备 ID → 该设备下的云机列表（按坑位号排序）。
  // 只包含有云机的设备 —— 侧栏据此决定是否显示展开箭头（无云机的设备不显示 0 的可展开项）。
  const androidGroups = useMemo(() => {
    const map: Record<string, AndroidInfo[]> = {}
    for (const a of androidList) {
      const arr = map[a.deviceId]
      if (arr) arr.push(a)
      else map[a.deviceId] = [a]
    }
    for (const arr of Object.values(map)) arr.sort((x, y) => x.indexNum - y.indexNum)
    return map
  }, [androidList])

  return {
    devices,
    scanning,
    selectedDevice,
    selectedDeviceIds: selection.selectedDeviceIds,
    viewMode,
    handleViewModeChange,
    orientation,
    setOrientation,
    createTarget,
    setCreateTarget,
    androidList,
    slotExpiry,
    selectedAndroidIds: androidSelection.selectedAndroidIds,
    // 侧栏展开的设备（容器子列表）；useHostEvents 据此扩大容器查询范围
    expandedDeviceIds,
    handleToggleDeviceExpand,
    mirrors,
    readyKeys,
    setReadyKeys,
    discoverDevices,
    handleSelectDevice,
    handleRefreshSelected,
    handleToggleSelect: selection.handleToggleSelect,
    handleExcludeAndroidFromDevice: androidSelection.handleExcludeAndroidFromDevice,
    handleSelectAll: selection.handleSelectAll,
    handleDeselectAll: selection.handleDeselectAll,
    handleDeleteDevice: selection.handleDeleteDevice,
    handleToggleAndroidSelect: androidSelection.handleToggleAndroidSelect,
    handleSelectAllAndroids: androidSelection.handleSelectAllAndroids,
    handleDeselectAllAndroids: androidSelection.handleDeselectAllAndroids,
    handleToggleGroupSelect: androidSelection.handleToggleGroupSelect,
    handleToggleGroupDevices: selection.handleToggleGroupDevices,
    handleSetSelectedAndroidIds: androidSelection.setSelectedAndroidIds,
    pendingDevices,
    handleAddPendingDevices,
    handleAddAllPendingDevices,
    handleClearPendingDevices,
    handleDeleteDevices: selection.handleDeleteDevices,
    // 勾选设备的 running/starting 容器（设备级语义，不含仅勾容器的未勾设备）
    deviceVisibleAndroids,
    // 有效容器集合（由侧栏过滤器收窄）：右侧视图展示集合
    effectiveAndroids,
    selectedAndroids,
    // 侧栏过滤器勾选集合（决定右侧展示范围）+ 其切换回调
    sidebarAndroidIds: androidSelection.sidebarAndroidIds,
    handleToggleSidebarAndroid: androidSelection.handleToggleSidebarAndroid,
    // 设备 ID → 该设备下的云机列表（多设备坑位视图按设备分区时用）
    androidGroups,
    // 坑位标签控制包（标签数据 + 筛选状态）：下发给两视图，与 effectiveAndroids 同源
    tagControl,
    // 「云机展示=全部」设置：视图层据此放宽 onlyRunning / 渲染关机占位卡
    // （v4 恒 true；写回走底层 store 的 setShowOfflineAndroids，v4 下 UI 不消费该开关）
    showOffline,
    setShowOffline: setShowOfflineAndroids,
  }
}
