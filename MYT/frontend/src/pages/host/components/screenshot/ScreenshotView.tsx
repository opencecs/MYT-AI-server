import { useState, useEffect, useRef, useMemo, useCallback } from 'react'
import { useTranslation } from 'react-i18next'
import * as SlotService from '../../../../../bindings/github.com/moyunteng/myt/services/paymentauth/slotservicewrapper'
import { AndroidInfo, SlotExpiry, Orientation, DeviceState, MirrorItem } from '../../../../types/index'
import { ScreenshotCard, ScreenshotCardProps } from './ScreenshotCard'
import { ScreenshotGroup } from './ScreenshotGroup'
import StoppedAndroidCard from './detail/cards/StoppedAndroidCard'
import TagFilterBar from '../tags/TagFilterBar'
import { useDeployMode } from '../../../../hooks/ui/useDeployMode'
import { getDeviceId } from '../../../../utils/device/deviceId'
import { useAndroidNotes } from '../../../../hooks/device/useNoteSync'
import { useSlotTags, useSlotTagFilter, saveAndroidTags, collectAndroidTags, type SlotTagControl } from '../../../../hooks/slots/useSlotTags'
import { type TabId } from '../../../../hooks/ui/useNavigation'
import SlotTagEditor from '../../../../components/tags/SlotTagEditor'
import { showToast } from '../../../../components/ui/Toast'
import { isRunningStatus, isRunnableStatus, cardStatusFromAndroid, type CardStatus } from '../../../../utils/device/containerStatus'
import { ownerData, type Owner } from '../../../../utils/ui/ownerData'
import { useScreenshotSync } from './useScreenshotSync'
import { useScreenshotData } from './useScreenshotData'
import { ScreenshotFilterBar } from './ScreenshotFilterBar'
import { useTabActiveGate } from './detail/hooks/useVisibilityGate'
import { useDominantAspect } from './detail/hooks/useDominantAspect'
import { cardMinWidthPx, observeWidth } from './detail/hooks/cardGridWidth'
import { useVirtualGrid } from './detail/hooks/useVirtualGrid'

/** 缺省槽位到期空数组常量，避免渲染时每次新建 `[]` 触发下游无谓比较。 */
const EMPTY_SLOT_EXPIRY: SlotExpiry[] = []

/**
 * 截图卡片布局（由宿主固定，不做切换）：
 *  device = 按设备分组（设备头 + 组内网格 + 坑位占位），主机 tab 用；
 *  flat   = 不分类平铺（全部实例连续排列成一张虚拟网格，无设备头/无占位；运行中整体在前，
 *           其内部按设备聚块），云机 tab 用。
 */
type ScreenshotLayout = 'device' | 'flat'

interface Props {
  /** 本实例独占的容器与截图缓存。 */
  owner: Owner
  androids: AndroidInfo[]
  /** 完整云机列表（含非 running，用于切换云机弹窗展示该坑位所有容器）。 */
  allAndroids: AndroidInfo[]
  devices: DeviceState[]
  slotExpiry: Record<string, SlotExpiry[]>
  mirrors: MirrorItem[]
  orientation: Orientation
  onOrientationChange: (o: Orientation) => void
  hasSelectedDevices: boolean
  selectedAndroidIds: Set<string>
  onToggleAndroidSelect: (id: string) => void
  onToggleGroupSelect: (ids: string[]) => void
  onReadyKeysChange: (keys: Set<string>) => void
  cardScale: number
  onCardScaleChange: (v: number) => void
  /** 单台投屏窗口大小（%，50~100）；不传则不显示该滑条（MaintenancePage 等场景）。 */
  singleCastScale?: number
  onSingleCastScaleChange?: (v: number) => void
  /** 隐藏「实例名搜索框」（主机 tab 不做实例搜索，2026-09-26 用户要求删除）。 */
  hideSearch?: boolean
  /** 单设备宿主（主机 tab）隐藏「设备下拉筛选」——该场景下设备只有一台，下拉无意义。 */
  hideDeviceFilter?: boolean
  /** 隐藏「标签筛选行」（主机 tab 不做标签筛选：单设备场景下筛选价值低，标签仅作展示与编辑）。 */
  hideTagFilter?: boolean
  /** 卡片布局，由宿主固定（云机 tab = flat，主机 tab = device），组件内不做切换。 */
  layout?: ScreenshotLayout
  /**
   * 「云机展示=全部」设置（宿主层从 useShowOfflineAndroids 读入）：
   * flat 布局据此决定同坑位多容器是否去重——false 只显示每坑位优先级最高的一台
   * （现状）；true 全量渲染（同坑位多台各出一张卡，关机的走 StoppedAndroidCard）。
   */
  showOffline?: boolean
  /**
   * 宿主层提升的标签控制包（标签数据 + 筛选状态）。云机 tab 必传——
   * effectiveAndroids 的标签收窄/全选/批量操作与此同源；不传时组件自持
   * （MaintenancePage 单设备场景，该场景 hideTagFilter=true，无筛选）。
   */
  tagControl?: SlotTagControl
  /** 打开「创建云机」弹窗（宿主层持有弹窗状态）；不传则卡片不显示创建按钮。 */
  onCreateInstance?: (device: DeviceState, slot: number) => void
  /**
   * 本页所属 Tab id（keep-alive 失活门控 M3）：失活时 poll 首行短路 + 事件回调丢弃，
   * 激活时唤醒一轮重试。不传则不门控（行为与现状一致）。
   */
  selfTab?: TabId
}

/** 截图卡片墙（云机/维护两 tab 共用）：poll 同步 + 分组/平铺两布局 + 视口优化。 */
function ScreenshotView({ owner, androids, allAndroids, devices, slotExpiry, mirrors, orientation, hasSelectedDevices, selectedAndroidIds, onToggleAndroidSelect, onToggleGroupSelect, onReadyKeysChange, cardScale, onCardScaleChange, singleCastScale, onSingleCastScaleChange, hideSearch, hideDeviceFilter, hideTagFilter, layout = 'device', tagControl, showOffline = false, onCreateInstance, selfTab }: Props) {
  const { t } = useTranslation()
  const { mode: deployMode } = useDeployMode()
  // keep-alive 失活门控（M3）：本页失活时暂停 poll 与事件消费，激活时唤醒一轮重试
  // （与 S3 最小化门控取或，见 useVisibilityGate.ts）。selfTab 由两个挂载点显式
  // 传入（host=云机 / maintenance=主机维护）——不传则 hook 恒视为激活，门控空转。
  const [tabActive, tabActiveChanges] = useTabActiveGate(selfTab)
  const tabActiveRef = useRef(tabActive)
  tabActiveRef.current = tabActive
  const { notes, setNoteLocal } = useAndroidNotes()
  // 兜底定时轮询条件（useScreenshotSync 内每 10s 检查）
  const needsFallbackRef = useRef(false)

  // ── 截图数据同步（纯 HTTP URL 通道 + 增量版本号事件），见 useScreenshotSync.ts ──
  const {
    screenshotMap, statusMap, imageUrlOf,
  } = useScreenshotSync(owner, tabActiveRef, tabActive, tabActiveChanges, needsFallbackRef)
  useEffect(() => {
    needsFallbackRef.current = androids.some(a =>
      isRunningStatus(a.status) &&
      statusMap[`${a.ip}_${a.indexNum}`] !== 'screenshot'
    )
  }, [androids, statusMap])
  // 渲染镜像 ref 已移除：useScreenshotData 的 useMemo 依赖改为直接依赖截图三源
  // state（ref 身份恒定 → useMemo 永不重算 → 卡片冻结「加载中」，2026-11-21 CDP
  // 实测回归）。imageUrlOf/statusMap 本身在此组件内仍有其他消费点，直接用 state。

  // 筛选状态：选中的设备 key（'' = 全部设备），实例名搜索词
  const [selectedDeviceKey, setSelectedDeviceKey] = useState<string>('')
  const [searchKw, setSearchKw] = useState<string>('')
  // 坑位标签：云机 tab 由宿主提升传入（tagControl，与 effectiveAndroids 的标签收窄同源）；
  // 未传时自持（MaintenancePage 单设备场景）。注意：仅筛选数据源；筛选判定已改为
  // 设备端 android.tags（useSlotTags 的本地映射保留仅供「全局已有标签」聚合）。
  const localTag = useSlotTags()
  const { tags: slotTags } =
    tagControl
      ? { tags: tagControl.slotTags }
      : localTag
  // 标签筛选（选中集合 / 全局标签 / 失效标签自动收敛）：与列表模式共用同一套语义。
  // hook 必须无条件调用（React 规则），传入 tagControl 时其返回值仅被忽略。
  // 2026-10-27：筛选数据源改为「当前视图容器」的 android.tags 去重（标签唯一权威来源
  // 是设备端容器，本地坑位映射已停止消费）；allTags 聚合 / 失效收敛 / 判定同源，
  // 否则选中一个仅存在于容器 tags 的标签会被收敛 effect 误删（勾选后立即弹回）。
  // 标签乐观回填已下沉 Go 端（SetAndroidLabels 成功后补丁缓存并推 androidlist:updated）。
  const viewContainerTags = useMemo(
    () => collectAndroidTags(layout === 'flat' ? androids : allAndroids),
    [layout, androids, allAndroids],
  )
  const localFilter = useSlotTagFilter(slotTags, viewContainerTags)
  const { allTags, selectedTags, toggleTag, clearTags, hasFilterBar } =
    tagControl ? tagControl.filter : localFilter
  // 标签编辑浮层目标
  const [tagEditor, setTagEditor] = useState<{ indexNum: number; x: number; y: number; android: AndroidInfo } | null>(null)

  // 截图状态变化时通知父组件哪些实例就绪。
  // 必须做内容比对后再上报：setReadyKeys 写的是 HostManagement 的 state，
  // 无条件传新 Set 会让父页每轮（截图 1s 一轮）全量重渲染，并连带把
  // androids 引用换掉 → 本组件 groupedAndroids/filteredGroups 全部重算。
  const readyKeysRef = useRef<Set<string>>(new Set())
  // 模式切换时父组件会自行把 readyKeys 清空（useHostManagement 的 deployMode effect），
  // 那是本组件看不到的一次外部改动 —— 必须同步重置比对基线，否则新模式下若就绪集合
  // 恰好与旧模式相同，会被判为"无变化"而漏报，批量投屏按钮永远点不动。
  useEffect(() => { readyKeysRef.current = new Set() }, [deployMode])
  useEffect(() => {
    const ready = new Set<string>()
    for (const [key, status] of Object.entries(statusMap)) {
      if (status === 'screenshot') ready.add(key)
    }
    const prev = readyKeysRef.current
    if (prev.size === ready.size && [...ready].every(k => prev.has(k))) return
    readyKeysRef.current = ready
    onReadyKeysChange(ready)
    // 依赖含 deployMode：模式切换后强制重评估一次，配合上面的基线重置补报。
  }, [statusMap, onReadyKeysChange, deployMode])

  // 纯计算：分组 / 筛选 / 排序 / 坑位对齐（原内联实现，见 useScreenshotData.ts）
  const [slotCountMap, setSlotCountMap] = useState<Record<string, number>>({})
  const data = useScreenshotData({
    androids, allAndroids, devices, selectedTags, searchKw, selectedDeviceKey, notes,
    slotCountMap, layout, showOffline,
    screenshotMap, statusMap, imageUrlOf,
  })

  // 坑位数（deviceId → 坑位个数）：签名依赖 + 并行 + 内容比对后不再自激
  //（原注释与机制见 useScreenshotData.ts 的 slotCountDeviceIds）。
  useEffect(() => {
    if (!data.slotCountSignature) return
    let cancelled = false
    const ids = data.slotCountSignature.split(',')
    Promise.all(ids.map(async id => {
      try {
        return [id, await SlotService.GetSlotCount(id) as number] as const
      } catch {
        return null // 单台失败不致命：该设备不补空坑位占位
      }
    })).then(pairs => {
      if (cancelled) return
      const next: Record<string, number> = {}
      for (const p of pairs) if (p) next[p[0]] = p[1]
      setSlotCountMap(prev => {
        const prevIds = Object.keys(prev)
        if (prevIds.length !== Object.keys(next).length) return next
        for (const id of prevIds) if (prev[id] !== next[id]) return next
        return prev
      })
    })
    return () => { cancelled = true }
  }, [data.slotCountSignature])

  // 切换设备或实例集变化时，若选中的设备已不在列表，重置为全部。
  useEffect(() => {
    if (!data.selectedDeviceKeyValid) setSelectedDeviceKey('')
  }, [data.selectedDeviceKeyValid])

  // 卡片公共几何：比例与列宽（注释详见 useDominantAspect / cardGridWidth）。
  const isPortrait = orientation === 'portrait'
  const fallbackPortraitRatio = deployMode === 'v4' ? 9 / 20 : 9 / 16
  const [portraitRatio, reportImageSize] = useDominantAspect(fallbackPortraitRatio, deployMode)
  const aspectRatio = isPortrait ? portraitRatio : 1 / portraitRatio
  const scale = cardScale / 100
  // 网格可用宽度（0 = 尚未测量到）：横屏列宽封顶 & flat 虚拟网格列数计算同源。
  const gridRef = useRef<HTMLDivElement | null>(null)
  const [gridWidth, setGridWidth] = useState(0)
  useEffect(() => observeWidth(gridRef.current, setGridWidth), [androids.length])
  const cardMinPx = cardMinWidthPx({ isPortrait, portraitRatio, scale, availablePx: gridWidth })

  // ── 行级虚拟网格（仅 flat 云机平铺布局）─────────────────────────────────
  // 仅挂载视口内 + 上下各 2 行缓冲的卡片（DOM 恒定 ~40~60 张），
  // 并直接给出精准抓图窗口（视口内 + 上下 1 行），替代全量 DOM 挂载 + MutationObserver。
  const vgrid = useVirtualGrid({
    enabled: layout === 'flat',
    scrollRef: gridRef,
    totalCount: data.visibleFlat.length,
    gridWidth,
    cardMinPx,
    aspectRatio,
    scale,
    fetchOverscan: 2,
  })

  // 当前虚拟渲染切片与精准上报给后端抓图的运行中 key 列表（不再强行凑满 120 张屏外空转）
  const flatRenderSlice = useMemo(
    () => (layout === 'flat' ? data.visibleFlat.slice(vgrid.renderStartIdx, vgrid.renderEndIdx) : []),
    [layout, data.visibleFlat, vgrid.renderStartIdx, vgrid.renderEndIdx],
  )
  const flatFetchKeys = useMemo(() => {
    if (layout !== 'flat') return []
    const keys: string[] = []
    const seen = new Set<string>()
    for (let i = vgrid.fetchStartIdx; i < vgrid.fetchEndIdx && i < data.visibleFlat.length; i++) {
      const a = data.visibleFlat[i]
      if (!isRunnableStatus(a.status)) continue
      const k = `${a.ip}_${a.indexNum}`
      if (!seen.has(k)) { seen.add(k); keys.push(k) }
    }
    return keys
  }, [layout, data.visibleFlat, vgrid.fetchStartIdx, vgrid.fetchEndIdx])

  // ── 精准视口抓取范围上报（Go 只抓视口 + 上下 1 行缓冲）───────────────────
  // 150ms 合并 + 集合等价跳过：快速滚动期间避免逐帧 IPC。
  const visibleKeysReportRef = useRef<Set<string>>(new Set())
  useEffect(() => {
    if (layout !== 'flat') return
    if (!tabActive) return
    const prev = visibleKeysReportRef.current
    if (prev.size === flatFetchKeys.length && flatFetchKeys.every(k => prev.has(k))) return
    const next = new Set(flatFetchKeys)
    const timer = window.setTimeout(() => {
      visibleKeysReportRef.current = next
      ownerData.SetVisibleKeys(owner, flatFetchKeys).catch(() => {})
    }, 80)
    return () => window.clearTimeout(timer)
  }, [owner, layout, tabActive, flatFetchKeys])

  // 部署模式切换（切模式重置视口上报）：切模式后卡片集合整体换代，但
  // IntersectionObserver 只在 DOM 变化后增量报 enter/leave——旧模式的 key 永远
  // 不会收到 leave，残留集合与新模式 targets 零交集时 dispatchPoll 滤光全部目标，
  // 截图永久「加载中」。与失活清理同款处理：立即清空上报 ref + 上报空集
  // （Go 空集语义 = 退回勾选全集），新模式渲染后由上报 effect 自然重报新 key。
  useEffect(() => {
    if (layout !== 'flat') return
    if (visibleKeysReportRef.current.size === 0) return
    visibleKeysReportRef.current = new Set()
    ownerData.SetVisibleKeys(owner, []).catch(() => {})
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [owner, layout, deployMode])

  // 失活/卸载清理（视口过滤残留断链修复）：keep-alive 下失活不卸载，残留的旧集合会让
  // dispatchPoll 把「其他页面的 key」全部滤掉。失活或卸载时上报空集（Go 空集语义 =
  // 退回勾选全集），激活恢复后由上面的上报 effect 自然重发。
  useEffect(() => {
    if (layout !== 'flat') return
    if (tabActive) return
    if (visibleKeysReportRef.current.size === 0) return
    visibleKeysReportRef.current = new Set()
    ownerData.SetVisibleKeys(owner, []).catch(() => {})
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [owner, layout, tabActive])

  const updateNote = useCallback((id: string, value: string) => {
    setNoteLocal(id, value)
  }, [setNoteLocal])

  // 必须 useCallback：cardCommon 是 ScreenshotGroup/ScreenshotCard 的 memo 比较依据，
  // 内联箭头函数会让 cardCommon 每轮 render 都是新引用 → 截图每秒一轮时全部卡片重渲染
  const openTagEditor = useCallback((x: number, y: number, android: AndroidInfo) => {
    setTagEditor({ indexNum: android.indexNum, x, y, android })
  }, [])

  const openCreateInstance = useCallback((device: DeviceState, slot: number) => {
    onCreateInstance?.(device, slot)
  }, [onCreateInstance])

  const cardCommon: Omit<ScreenshotCardProps, 'android' | 'dataUrl' | 'status' | 'note' | 'selected' | 'deviceInfo' | 'slotExpiry' | 'deviceId'> = useMemo(() => ({
    androids,
    allAndroids,
    devices,
    mirrors,
    aspectRatio,
    isPortrait,
    onNoteChange: updateNote,
    onToggleSelect: onToggleAndroidSelect,
    clickToCast: true,
    // 标签 chip 显示源已切 android.tags（设备端同源，见 CardHeader），不再传 slotTags
    onEditTags: openTagEditor,
    onCreateInstance: openCreateInstance,
    onImageLoad: reportImageSize,
    scale,
  }), [androids, allAndroids, devices, mirrors, aspectRatio, isPortrait, onToggleAndroidSelect, updateNote, openTagEditor, openCreateInstance, reportImageSize, scale])

  // 空态短路：device 布局下 androids 为空但 devices 非空时继续走分组渲染——
  // 无实例的设备由 useScreenshotData 补空分组（空坑位占位行，主机 tab 设备全关机场景）；
  // flat 布局（云机 tab）保持原空态行为不变。
  if (androids.length === 0 && !(layout === 'device' && devices.length > 0)) {
    // 空态文案与刷新按钮同语义（设备级）；v4 部署模式接的是 P 系列设备（不带 tebox
    // 插件，截图链路不通）→ 引导去 V3/V2 装插件。
    if (deployMode === 'v4' && devices.length === 0) {
      return <div className="text-gray-400 text-center mt-10">{t('host:empty.v4NoDevices')}</div>
    }
    return <div className="text-gray-400 text-center mt-10">{hasSelectedDevices ? t('host:empty.noInstances') : t('host:empty.selectDeviceForScreenshot')}</div>
  }

  return (
    <div className="flex flex-col h-full">
      <ScreenshotFilterBar
        t={t}
        hideDeviceFilter={hideDeviceFilter}
        deviceOptions={data.deviceOptions}
        selectedDeviceKey={selectedDeviceKey}
        onSelectDevice={setSelectedDeviceKey}
        hideSearch={hideSearch}
        searchKw={searchKw}
        onSearch={setSearchKw}
        layout={layout}
        hasFilterBar={hasFilterBar}
        selectedTags={selectedTags}
        allTags={allTags}
        onToggleTag={toggleTag}
        onClearTags={clearTags}
        onTagsDropdownOpen={tagControl?.refreshTagDict}
        cardScale={cardScale}
        onCardScaleChange={onCardScaleChange}
        singleCastScale={singleCastScale}
        onSingleCastScaleChange={onSingleCastScaleChange}
      />

      {/* 标签筛选行（device 布局 = 主机 Tab 保留平铺 chips；flat 已改为搜索框右侧下拉）。 */}
      {layout === 'device' && !hideTagFilter && hasFilterBar && (
        <TagFilterBar allTags={allTags} selected={selectedTags} onToggle={toggleTag} onClear={clearTags} />
      )}

      {/* 实例列表：layout=device 按设备分组；flat 不分类平铺（连续网格） */}
      <div ref={gridRef} className="flex-1 overflow-auto p-1">
        {data.filteredGroups.length === 0 && data.visibleFlat.length === 0 ? (
          <div className="text-gray-400 text-center mt-10">{t('host:screenshot.noMatch')}</div>
        ) : layout === 'device' ? (
          data.filteredGroups.map(({ deviceKey, cards, emptySlots, offlineSlots, offlineStatus, deviceId }) => (
            <ScreenshotGroup
              key={deviceKey}
              groupTitle={deviceKey}
              cards={cards}
              emptySlots={emptySlots}
              offlineSlots={offlineSlots}
              offlineStatus={offlineStatus}
              groupDeviceId={deviceId}
              cardCommon={cardCommon}
              deviceById={data.deviceById}
              slotExpiry={slotExpiry}
              selectedAndroidIds={selectedAndroidIds}
              onToggleAndroidSelect={onToggleAndroidSelect}
              onToggleGroupSelect={onToggleGroupSelect}
              onNoteChange={updateNote}
              cardMinPx={cardMinPx}
              cardScaleVar={scale}
            />
          ))
        ) : (
          // 不分类平铺（行级虚拟网格）：外层占位完整滚动高度，内层仅渲染视口及缓冲行，
          // 无论勾选多少设备 DOM 节点始终维持常数级。
          <div style={{ position: 'relative', height: `${vgrid.totalHeight}px` }}>
            <div
              className="grid"
              style={{
                ['--card-scale' as string]: scale,
                position: 'absolute',
                top: `${Math.round(vgrid.offsetY)}px`,
                left: 0,
                right: 0,
                gridTemplateColumns: `repeat(${vgrid.cols}, minmax(0, 1fr))`,
                gap: `${vgrid.gap}px`,
              }}
            >
              {flatRenderSlice.map((a, idx) => {
                const isRunning = isRunnableStatus(a.status)
                const refProp = idx === 0 ? vgrid.measureFirstCardRef : undefined
                if (isRunning) {
                  const key = `${a.ip}_${a.indexNum}`
                  // 仅容器处于真实 running 态时才展示截图；starting/restarting/resetting 等
                  // 过渡态以容器真实状态优先，避免残留或竞态截图盖住「开机中/重启中」。
                  const cardStatus: CardStatus = isRunningStatus(a.status)
                    ? (statusMap[key] ?? cardStatusFromAndroid(a.status))
                    : cardStatusFromAndroid(a.status)
                  return (
                    <div key={a.id} data-key={key} ref={refProp}>
                      <ScreenshotCard
                        {...cardCommon}
                        compact
                        android={a}
                        deviceId={a.deviceId}
                        deviceInfo={data.deviceById.get(a.deviceId)}
                        slotExpiry={slotExpiry[a.deviceId] ?? EMPTY_SLOT_EXPIRY}
                        dataUrl={screenshotMap[key] || null}
                        imageUrl={imageUrlOf(key)}
                        status={cardStatus}
                        note={notes[a.id] || ''}
                        selected={selectedAndroidIds.has(a.id)}
                        onToggleSelect={onToggleAndroidSelect}
                        onNoteChange={updateNote}
                      />
                    </div>
                  )
                }
                return (
                  <div key={a.id} ref={refProp}>
                    <StoppedAndroidCard
                      android={a}
                      allAndroids={androids}
                      selected={selectedAndroidIds.has(a.id)}
                      onToggleSelect={onToggleAndroidSelect}
                      scale={scale}
                      aspectRatio={aspectRatio}
                      note={notes[a.id] || ''}
                      mirrors={mirrors}
                    />
                  </div>
                )
              })}
            </div>
          </div>
        )}
      </div>

      {tagEditor && (
        <SlotTagEditor
          x={tagEditor.x}
          y={tagEditor.y}
          /* 浮层持有的 android 是打开时的快照：保存成功后权威推送会替换 androids 里的
             条目，快照的 tags 不再更新 → 新标签「加了没反应」。按 id 找回最新条目取 tags。 */
          tags={androids.find(a => a.id === tagEditor.android.id)?.tags ?? tagEditor.android.tags ?? []}
          allTags={allTags}
          onSave={async (next) => {
            // 写设备端 /android/label（local 直连 / public 网关透传 / v2 走翻译层）；
            // Go 端 SetAndroidLabels 成功后统一乐观回填缓存并推 androidlist:updated。
            // 标识必须与 RenameModal 同款走 getDeviceId：local 模式传 IP 直连，
            // 传 device_id（序列号）会 dial http://<序列号>:8000 → no such host
            const deviceIdent = getDeviceId({ ip: tagEditor.android.ip, device_id: tagEditor.android.deviceId }, deployMode)
            try {
              await saveAndroidTags(deviceIdent, [tagEditor.android.name], next)
              showToast(t('host:toast.tagSaveSuccess'))
            } catch (e) {
              showToast(t('host:toast.tagSaveFailed', { error: String(e) }), 'error')
            }
          }}
          onClose={() => setTagEditor(null)}
        />
      )}
    </div>
  )
}

export default ScreenshotView
