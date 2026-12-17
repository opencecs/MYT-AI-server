import { useMemo } from 'react'
import type { AndroidInfo, DeviceState } from '../../../../types/index'
import { useDeployMode } from '../../../../hooks/ui/useDeployMode'
import { compareIP } from '../../../../utils/net/ipCompare'
import { cardStatusFromAndroid, isRunnableStatus, isRunningStatus, type CardStatus } from '../../../../utils/device/containerStatus'

/** 一台云机的分组键（本地=IP / 公网=设备 ID），标题显示与 DeviceListItem 同口径 */
export type GroupKeyOf = (a: AndroidInfo) => string

/** useScreenshotData 的入参（避免长参数表） */
export interface ScreenshotDataParams {
  androids: AndroidInfo[]
  allAndroids: AndroidInfo[]
  /** 完整设备列表（deviceById 用） */
  devices: import('../../../../types/index').DeviceState[]
  /** 标签筛选选中集合 */
  selectedTags: Set<string>
  /** 实例名搜索词 */
  searchKw: string
  /** 设备下拉选中 key（'' = 全部），仅 device 布局消费 */
  selectedDeviceKey: string
  /** androidNotes（key = 容器 id → 备注文本），搜索与显示名消费 */
  notes: Record<string, string>
  /** 设备 ID → 坑位数（device 布局坑位对齐用） */
  slotCountMap: Record<string, number>
  /** 布局：device=按设备分组 / flat=平铺 */
  layout: 'device' | 'flat'
  /** 「云机展示=全部」：flat 布局同坑位去重开关 */
  showOffline: boolean
  /**
   * 截图数据三源（state 引用，作为 filteredGroups 的重算信号）。
   * ⚠️ 依赖陷阱说明：filteredGroups 函数体读截图内容——依赖必须放**随截图推送变化
   * 的 state 引用**，不能放 ref 对象本身（身份恒定 → useMemo 永不重算 → 卡片 props
   * 冻结在「加载中」，2026-11-21 CDP 实测回归）。重算频率 = 截图合批推送频率
   * （~150ms 合批，与 HEAD 直接依赖 state 的行为一致），函数体读 state 与读 ref
   * 等价（setState 后重渲染时两者都已是最新值）。
   */
  screenshotMap: Record<string, string>
  statusMap: Record<string, CardStatus>
  /** 截图二进制 URL 解析（useCallback，身份随 versionMap 变化） */
  imageUrlOf: (key: string) => string | null
}
/** 分组行（device 布局）：一台设备一行的卡片与坑位占位 */
export interface ScreenshotRow {
  deviceKey: string
  cards: {
    android: AndroidInfo
    dataUrl: string | null
    imageUrl: string | null
    status: CardStatus
    note: string
  }[]
  emptySlots: number[]
  offlineSlots: number[]
  offlineStatus: Map<number, string>
  deviceId: string
}

/** GroupCardData 的结构兼容别名（与 ScreenshotGroup.tsx 的 GroupCardData 字段一致） */
export type GroupCardDataLike = ScreenshotRow['cards'][number]

/**
 * 截图视图的纯计算 hook（从 ScreenshotView.tsx 抽出）：
 * 分组（groupedAndroids）、设备下拉选项、坑位数获取（GetSlotCount）、
 * 标签/搜索筛选后的 device 分组行（filteredGroups）与 flat 平铺序列（visibleFlat）、
 * flat 排序（运行中优先→设备聚块→坑位→名称）与同坑位去重。
 * 行为与原实现逐行等价，注释含义不变。
 */
export function useScreenshotData(p: ScreenshotDataParams) {
  const { androids, devices, selectedTags, searchKw, selectedDeviceKey, notes, slotCountMap, layout, showOffline } = p
  const { mode: deployMode } = useDeployMode()

  // 设备分组 key：本地模式=设备 IP，公网模式=设备 ID。
  // 用 IP/ID 而非 deviceId，因为标题要显示 IP（本地）/ID（公网），与 DeviceListItem 一致。
  const groupKeyOf: GroupKeyOf = (a) => deployMode === 'public' ? a.deviceId : a.ip

  // 设备侧的分组键（与 groupKeyOf 同口径）：local=设备 IP，public=设备 ID。
  // 用于 device 布局给「无任何实例条目」的设备补空分组（设备全关机也要出占位卡）。
  const deviceKeyOf = (d: DeviceState) => deployMode === 'public' ? (d.device_id ?? '') : d.ip

  // 按设备分组：deviceKey → 实例列表。组内按坑位号升序，保证关机实例占住自己的坑位位置。
  // 组间按分组键排序：本地模式按 IP 数值序（compareIP），公网模式按设备 ID 字符串序。
  const groupedAndroids = useMemo(() => {
    const map = new Map<string, AndroidInfo[]>()
    for (const a of androids) {
      const k = groupKeyOf(a)
      const arr = map.get(k)
      if (arr) arr.push(a)
      else map.set(k, [a])
    }
    for (const arr of map.values()) arr.sort((a, b) => a.indexNum - b.indexNum)
    // 对分组键排序，避免后端 androidlist:updated 推送顺序变化导致设备分组乱跳
    const sortedEntries = [...map.entries()].sort(([keyA], [keyB]) =>
      deployMode === 'public' ? (keyA < keyB ? -1 : keyA > keyB ? 1 : 0) : compareIP(keyA, keyB)
    )
    return new Map(sortedEntries)
  }, [androids, deployMode])

  // 下拉框设备选项：有实例的设备列表（去重，保持顺序）。
  const deviceOptions = useMemo(() => Array.from(groupedAndroids.keys()), [groupedAndroids])

  // 设备顺序表（groupKey → 序号）：flat 布局「按设备聚块」的第一比较键。
  // 直接取 groupedAndroids 的键序（local 按 IP 数值序 / public 按设备 ID 字符串序，
  // 与 hostManagementUtils.compareAndroidByDeviceThenSlot 同口径），不再重复实现设备比较。
  const deviceOrder = useMemo(() => {
    const order = new Map<string, number>()
    let i = 0
    for (const key of groupedAndroids.keys()) order.set(key, i++)
    return order
  }, [groupedAndroids])

  // 坑位数只取决于「参与分组的设备集合」，与截图内容无关：
  // 依赖必须用设备 ID 签名，不能挂 groupedAndroids 引用——截图每推一轮，
  // 本组件就重渲染并算出新的 Map，旧实现于是每轮再发一轮 GetSlotCount，
  // 且在 for 循环里串行 await（115 台 = 115 次串行跨进程往返），
  // 这是"设备一多就卡"的主因之一。改签名依赖 + 并行 + 内容比对后不再自激。
  const slotCountDeviceIds = useMemo(() => {
    const ids = new Set<string>()
    for (const group of groupedAndroids.values()) {
      const id = group[0]?.deviceId
      if (id) ids.add(id)
    }
    // device 布局：空分组设备（devices 里有、androids 无实例）也要拉坑位数，
    // 否则它们永远拿不到 total、空坑位占位行无法生成（flat 不消费 filteredGroups，不扩）。
    if (layout === 'device') {
      for (const d of devices) {
        if (!d.device_id) continue
        if (selectedDeviceKey && deviceKeyOf(d) !== selectedDeviceKey) continue
        ids.add(d.device_id)
      }
    }
    return [...ids].sort()
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [groupedAndroids, layout, devices, selectedDeviceKey, deployMode])
  const slotCountSignature = slotCountDeviceIds.join(',')

  // 切换设备或实例集变化时，若选中的设备已不在列表，重置为全部。
  const selectedDeviceKeyValid = selectedDeviceKey === '' || deviceOptions.includes(selectedDeviceKey)

  // 最终展示的分组。三种布局：
  //  device = 按设备分组（每台设备一组，含坑位占位）
  //  tag    = 按标签分组（一台云机可出现在多个标签组；不打标签的归入「未打标签」）
  //  flat   = 不分类平铺（调用方按设备顺序连续排列）
  // 标签筛选（selectedTags）与实例名搜索（searchKw）对三种布局一致生效。
  const filteredGroups = useMemo(() => {
    // flat（云机平铺）布局完全不消费 filteredGroups：直接短路，避免每 150ms 截图更新白扫全量列表
    if (layout !== 'device') return []
    const kw = searchKw.trim().toLowerCase()
    const tagFilterActive = selectedTags.size > 0

    const passTagFilter = (a: AndroidInfo) => {
      if (!tagFilterActive) return true
      const list = a.tags ?? []
      return list.some(tag => selectedTags.has(tag))
    }

    // 收集一组云机的卡片 + 坑位占位（一坑位一卡、开机优先、按坑位去重）
    const collect = (list: AndroidInfo[], deviceId: string, withSlots: boolean) => {
      const total = slotCountMap[deviceId] || 0
      const cards: GroupCardDataLike[] = []
      const runningSlots = new Set<number>()   // 已有开机实例的坑位
      const usedSlots = new Set<number>()      // 有实例（开/关机）的坑位，避免被补全到末尾
      const offlineSlotSet = new Set<number>()  // 仅关机实例的坑位（一坑位一占位，去重）
      const offlineStatus = new Map<number, string>() // 坑位 → 占位实例的容器状态（占位卡显示真实状态文案）
      for (const a of list) {
        // 与坑位模式（SlotView）一致：超出设备坑位数的实例不渲染
        // （设备 API 可能返回非标准容器，如测试容器；total=0 表示坑位数未加载，不过滤避免闪空）
        if (total > 0 && a.indexNum > total) continue
        usedSlots.add(a.indexNum)
        // 搜索：实例名 / 备注（androidNotes，key = 容器 id）命中任一即保留
        if (kw && !a.name.toLowerCase().includes(kw) && !(notes[a.id] || '').toLowerCase().includes(kw)) continue
        if (!passTagFilter(a)) continue
        // starting 也按开机渲染：开机操作后乐观状态是 starting（状态意图保护期间），
        // 若不算 running 会把启动中的实例渲染成关机占位卡，"启动中"卡片消失
        const isRunning = isRunnableStatus(a.status)
        if (isRunning) {
          // 同坑位多条数据防御（后端/迁移中间态万一重复）：一坑位一卡，保留第一条并留诊断线索
          if (runningSlots.has(a.indexNum)) {
            console.warn('[ScreenshotView] 同坑位重复实例，已跳过:', deviceId, 'slot', a.indexNum, a.id, a.name, a.status)
            continue
          }
          runningSlots.add(a.indexNum)
          const key = `${a.ip}_${a.indexNum}`
          // statusMap 无值时按容器真实状态推导（与 flat 分支同语义，cardStatusFromAndroid：
          // starting→starting、created→created、restarting/resetting/removing→对应态，
          // running 无截图兜底 loading「加载中」）
          cards.push({
            android: a,
            // 缺图（本地无缓存，如 poll 失败写 null）= 这里为 null，卡片显示「加载中」；对应的定向补拉由
            // 上方 missingScreenshotKeys → useScreenshotOnDemand 负责（渲染期不发请求）
            dataUrl: p.screenshotMap[key] || null,
            imageUrl: p.imageUrlOf(key),
            status: isRunningStatus(a.status)
              ? (p.statusMap[key] ?? cardStatusFromAndroid(a.status))
              : cardStatusFromAndroid(a.status),
            note: notes[a.id] || '',
          })
        } else {
          // 仅当该坑位没有开机实例时才记为关机占位（一坑位一格，开机优先）；
          // 记录占位实例状态（dead「异常退出」/ created「已创建」等占位卡文案用）
          if (!runningSlots.has(a.indexNum)) {
            offlineSlotSet.add(a.indexNum)
            offlineStatus.set(a.indexNum, a.status)
          }
        }
      }
      // 有开机实例的坑位从关机占位中剔除（避免同坑位既显示开机卡又显示占位）
      for (const s of runningSlots) offlineSlotSet.delete(s)
      const offlineSlots = [...offlineSlotSet].sort((a, b) => a - b)
      // 补全真空闲坑位占位：搜索或标签筛选激活时不补——用户在看具体实例，占位卡只会干扰
      const emptySlots: number[] = []
      if (withSlots && !kw && !tagFilterActive) {
        for (let i = 1; i <= total; i++) {
          if (!usedSlots.has(i)) emptySlots.push(i)
        }
      }
      return { cards, emptySlots, offlineSlots, offlineStatus }
    }

    type Row = ScreenshotRow
    const result: Row[] = []

    for (const [deviceKey, groupAndroids] of groupedAndroids) {
      if (selectedDeviceKey && deviceKey !== selectedDeviceKey) continue
      const deviceId = groupAndroids[0]?.deviceId || ''
      const { cards, emptySlots, offlineSlots, offlineStatus } = collect(groupAndroids, deviceId, true)
      if (cards.length > 0 || emptySlots.length > 0 || offlineSlots.length > 0) {
        result.push({ deviceKey, cards, emptySlots, offlineSlots, offlineStatus, deviceId })
      }
    }

    // device 布局：有坑位数据但无任何实例条目的设备补空分组（整行空坑位占位）——
    // 主机 tab 设备全关机（androids 为空）时占位卡也要出现（主机的设计目的）。
    // 搜索/标签筛选激活时不补（与 collect 的空坑位补全同语义：用户在看具体实例）；
    // total=0（坑位数未加载/拉取失败）时无占位可补，跳过避免空标题行闪现。
    if (!kw && !tagFilterActive) {
      const grouped = new Set(groupedAndroids.keys())
      const added = new Set(result.map(r => r.deviceKey))
      for (const d of devices) {
        const key = deviceKeyOf(d)
        if (!d.device_id || grouped.has(key) || added.has(key)) continue
        if (selectedDeviceKey && key !== selectedDeviceKey) continue
        const total = slotCountMap[d.device_id] || 0
        if (total <= 0) continue
        const emptySlots: number[] = []
        for (let i = 1; i <= total; i++) emptySlots.push(i)
        result.push({ deviceKey: key, cards: [], emptySlots, offlineSlots: [], offlineStatus: new Map(), deviceId: d.device_id })
        added.add(key)
      }
    }
    // 空分组与有实例的组按同一键序规则穿插排序（与 groupedAndroids 的键序同口径）
    result.sort((ra, rb) => deployMode === 'public'
      ? (ra.deviceKey < rb.deviceKey ? -1 : ra.deviceKey > rb.deviceKey ? 1 : 0)
      : compareIP(ra.deviceKey, rb.deviceKey))
    return result
  }, [layout, groupedAndroids, selectedDeviceKey, searchKw, selectedTags, notes, slotCountMap,
    p.screenshotMap, p.statusMap, p.imageUrlOf, deployMode, devices])

  // 平铺布局（云机 Tab）的可见集合：直接对 androids 过滤（搜索/标签），**不按坑位对齐**——
  // running/starting 出正常卡，关机实例出关机卡（StoppedAndroidCard）。
  // 排序：**① 运行中（running/starting）优先 → ② 按设备聚块 → ③ 坑位号升序 → ④ 显示名
  // （备注||名称）**。即所有开机卡整体排在前面，关机卡排在后面；两个区段内部各自按设备
  // 聚块（不同主机的卡绝不相邻交错）、再按坑位号、再按名称。设备序沿用 groupedAndroids
  // 的键序（local 按 IP 数值序 / public 按设备 ID 字符串序，与
  // compareAndroidByDeviceThenSlot 同口径），见 deviceOrder。
  // device 布局（主机 Tab）走 filteredGroups 的 collect()（坑位对齐 + 空坑位补全），两布局各管各的。
  //
  // 同坑位去重（一坑位一卡）：创建云机会在已有 running 容器的坑位上再建一个 created
  // 容器（「选中坑位已有运行实例，新建云机默认不开机」），Go 侧 Merge 不去重（备份
  // 场景同坑位多容器合法），flat 若不去重会把同坑位的多条全渲染成多张 #4 卡
  // （2026-10-15「创建坑位4 出现 4 个坑位4 在启动」的根因之一）。去重优先级：
  // running/starting > created > stopped/exited——用户关心的是「这个坑位现在的状态」。
  // **仅「云机展示=运行中」时去重**：showOffline=true（「全部」）用户显式要求看到所有
  // 坑位下的所有云机（含同坑位的关机备份实例），去重会把这些卡丢掉（2026-10-17 bug）。
  const visibleFlat = useMemo(() => {
    if (layout !== 'flat') return []
    const kw = searchKw.trim().toLowerCase()
    const tagFilterActive = selectedTags.size > 0
    const displayName = (a: AndroidInfo) => notes[a.id] || a.name
    const isRunning = (a: AndroidInfo) => isRunnableStatus(a.status)
    // 去重优先级：running/starting > created > stopped/exited——用户关心的是「这个坑位现在的状态」
    const priority = (a: AndroidInfo) => (isRunning(a) ? 3 : a.status === 'created' ? 2 : 1)
    const filtered = androids.filter(a => {
      // 搜索：实例名 / 备注（androidNotes，key = 容器 id）命中任一即保留
      if (kw && !a.name.toLowerCase().includes(kw) && !(notes[a.id] || '').toLowerCase().includes(kw)) return false
      if (!tagFilterActive) return true
      const list = a.tags ?? []
      return list.some(tag => selectedTags.has(tag))
    })
    // 去重：同 deviceId+indexNum 只保留优先级最高的一条（并列时保留先出现的，稳定）。
    // showOffline=true 跳过去重：「全部」是用户显式要求看到同坑位的所有容器
    // （含关机备份实例各出一张卡，2026-10-17 bug）；false（默认「运行中」）必须去重——
    // 创建云机场景同坑位会同时存在 running（原）+ created（新）合法数据，
    // 不去重会短暂闪出多张卡（2026-10-17 二次回归）。
    const best = new Map<string, AndroidInfo>()
    if (!showOffline) {
      for (const a of filtered) {
        const k = `${a.deviceId}#${a.indexNum}`
        const prev = best.get(k)
        if (!prev || priority(a) > priority(prev)) best.set(k, a)
      }
    }
    const deduped = showOffline ? filtered : [...best.values()]
    // 排序（两分支共用同一比较器）：
    //   ① isRunning 降序——运行中（running/starting）的卡整体排前，关机卡整体排后；
    //   ② deviceOrder 升序——同状态内按设备聚块，不同主机的卡不相邻交错；
    //   ③ indexNum 升序——设备内的坑位自然顺序；
    //   ④ 显示名（备注||名称）localeCompare。
    // 设备键与 groupedAndroids 同口径（groupKeyOf），序号取 deviceOrder；未知键（理论上
    // 不会出现）排最后并按 key 兜底。
    return deduped.sort((a, b) => {
      const aRun = isRunning(a)
      const bRun = isRunning(b)
      if (aRun !== bRun) return aRun ? -1 : 1
      const aKey = groupKeyOf(a)
      const bKey = groupKeyOf(b)
      if (aKey !== bKey) {
        const aOrder = deviceOrder.get(aKey)
        const bOrder = deviceOrder.get(bKey)
        if (aOrder !== undefined && bOrder !== undefined && aOrder !== bOrder) return aOrder - bOrder
        if (aOrder === undefined && bOrder !== undefined) return 1
        if (aOrder !== undefined && bOrder === undefined) return -1
        return aKey < bKey ? -1 : aKey > bKey ? 1 : 0
      }
      if (a.indexNum !== b.indexNum) return a.indexNum - b.indexNum
      return displayName(a).localeCompare(displayName(b), 'zh-Hans-CN')
    })
  }, [layout, androids, searchKw, selectedTags, notes, showOffline, deployMode, deviceOrder])

  // devices.find 改 Map（99 台场景：每次渲染对每台卡做 O(n) 线性查找 → O(1)）
  const deviceById = useMemo(() => new Map(devices.map(d => [d.device_id, d])), [devices])

  return {
    deployMode, groupKeyOf, groupedAndroids, deviceOptions, deviceOrder, deviceById,
    slotCountSignature, selectedDeviceKeyValid, filteredGroups, visibleFlat,
  }
}
