import { useState, useEffect, useMemo, useRef, memo, useCallback } from 'react'
import { useTranslation } from 'react-i18next'
import { ClipboardList, Eraser } from 'lucide-react'
import { ownerData } from '../../utils/ui/ownerData'
import { DeviceState, AndroidInfo, Orientation, ViewMode } from '../../types/index'
import DeviceSidebar from '../../components/sidebar/DeviceSidebar'
import { useDeployMode } from '../../hooks/ui/useDeployMode'
import { useCardScale } from '../../hooks/ui/anim/useCardScale'
import { useShowOfflineAndroids } from '../../hooks/device/list/useShowOfflineAndroids'
import { useSdkVersions } from '../../hooks/sdk/useSdkVersions'
import { useSingleCastScale } from '../../hooks/ui/anim/useSingleCastScale'
import { useDeviceAndroids } from '../../hooks/device/useDeviceAndroids'
import { getDeviceId } from '../../utils/device/deviceId'
import { isStatusVisible } from '../../utils/device/containerStatus'
import { useScreenshotVisibilityGate } from '../host/components/screenshot/detail/hooks/useVisibilityGate'
import SlotView from '../host/components/slot/SlotView'
import ScreenshotView from '../host/components/screenshot/ScreenshotView'
import ActionBar from '../host/components/actions/ActionBar'
import CreateInstanceModal from '../host/create/CreateInstanceModal'
import { DeviceInfoBar } from './DeviceInfoBar'
import { MaintenanceModal } from './MaintenanceModal'
import BatchOpsModal from './BatchOpsModal'
import BindDialog from '../host/components/dialogs/BindDialog'
import UnbindDialog from '../host/components/dialogs/UnbindDialog'
import { useAuth } from '../../hooks/useAuth'
import { useMaintenanceData } from './useMaintenanceData'
import { useNavigation, useActiveTab } from '../../hooks/ui/useNavigation'
import type { BindActions } from '../../utils/device/bindLabel'
import type { ModalType } from './maintenanceTypes'

/**
 * 维护页（UI「主机」tab）：默认截图模式（单设备卡片网格），可切到坑位模式看全量坑位表。
 * 两种模式共用 ActionBar 批量工具条（设备 API/固件版本/SDK 升级/密码操作并入工具条第一行左侧 infoSlot）。
 * 设备级维护操作（信息/重启/魔云互联/镜像清理/日志清理/格式化）在设备列表右键菜单；
 * 批量操作（升级 SDK / 移除设备）走侧栏标题行「批量操作」按钮弹窗。云机级日志/缓存清理经行内按钮注入坑位表（仅运行中实例）。
 */
function MaintenancePage() {
  const { t } = useTranslation()
  const { mode } = useDeployMode()
  const [selectedIP, setSelectedIP] = useState('')
  const selectedIPRef = useRef(selectedIP)
  selectedIPRef.current = selectedIP
  // 批量操作弹窗（设备列表侧栏标题行「批量操作」按钮打开）
  const [showBatchOps, setShowBatchOps] = useState(false)
  const [singleCastScale, setSingleCastScale] = useSingleCastScale() // 单台投屏窗口大小（localStorage + Go config 落档）
  // 失活只停止 maintenance owner 的查询与抓图，保留其容器和截图缓存；
  // 激活、设备切换由 useDeviceAndroids 强制 RefreshSelected 恢复。
  const activeTab = useActiveTab()

  // 创建云机弹窗目标（声明提前：useMaintenanceData 的授权查询需要其 device_id）
  const [createTarget, setCreateTarget] = useState<DeviceState | null>(null)
  const [createSlot, setCreateSlot] = useState<number | undefined>(undefined)

  // 数据获取（设备列表/镜像/坑位授权/弹窗授权）抽至 useMaintenanceData.ts
  const { devices, reloadDevices, mirrors, slotExpiry, createSlotExpiry } = useMaintenanceData({
    mode, selectedIP, selectedIPRef, setSelectedIP,
    activeTab, tabActive: activeTab === 'maintenance',
    createTargetId: createTarget?.device_id,
  })
  const { sdkVersions } = useSdkVersions(devices)

  const selectedDevice = useMemo(() => devices.find(d => getDeviceId(d, mode) === selectedIP), [devices, selectedIP, mode])

  // 坑位表空坑位「创建」：当前查看设备即目标设备，传入来源坑位让弹窗默认选中
  const handleCreateInSlot = useCallback((slot: number) => {
    if (!selectedDevice) return
    setCreateSlot(slot)
    setCreateTarget(selectedDevice)
  }, [selectedDevice])

  // 新设备由 useDeviceAndroids 的 deviceId effect 刷新；仅重复点击当前设备手动刷新。
  const handleSelectDevice = useCallback((id: string) => {
    const sameDevice = selectedIPRef.current === id
    setSelectedIP(id)
    if (!sameDevice) return
    const currentID = devices.find(d => getDeviceId(d, mode) === id)?.device_id
    ownerData.RefreshSelected('maintenance', currentID ? [currentID] : []).catch(() => {})
  }, [devices, mode])
  const handleRefreshSelected = useCallback(async (): Promise<string[]> => {
    const currentID = selectedDevice?.device_id
    const failed = await ownerData.RefreshSelected('maintenance', currentID ? [currentID] : [])
    return Array.isArray(failed) ? failed : []
  }, [selectedDevice?.device_id])

  // 失活时清空 maintenance owner 的选择集（停止查询与抓图，保留其容器和截图缓存）。
  useEffect(() => {
    if (activeTab === 'maintenance') return
    ownerData.SetSelectedDevices('maintenance', []).catch(() => {})
  }, [activeTab])

  // 云机清理弹窗：log（android 模式）/ cache
  const [modalType, setModalType] = useState<ModalType>(null)
  const [modalAndroid, setModalAndroid] = useState('')

  // 绑定/解绑弹窗目标（设备卡片徽章点击）：绑定后 Go 侧回写 bind_status 缓存但不广播
  // devicelist:updated，故成功后显式重拉一次设备列表刷新徽章文案。
  const [bindTarget, setBindTarget] = useState<DeviceState | null>(null)
  const [unbindTargets, setUnbindTargets] = useState<DeviceState[]>([])
  const { loggedIn, username } = useAuth()
  const navigate = useNavigation()

  // 窗口最小化门控（S3，见 host/components/screenshot/detail/hooks/useVisibilityGate.ts）：
  // hidden → 清空截图集合停 Go 抓图 + 暂停前端 poll；visible → 本页活跃时恢复
  // 当前查看设备（云机 tab 由 useHostEvents 的可见性订阅自行恢复，互不越界）。
  useScreenshotVisibilityGate({
    owner: 'maintenance',
    getIds: () => (selectedDevice ? [selectedDevice.device_id] : []),
    isRecoveryOwner: () => activeTab === 'maintenance',
  })

  // 坑位表数据：云机列表（全部坑位含已关机，事件驱动刷新）
  const androids = useDeviceAndroids(selectedDevice?.device_id ?? '', activeTab === 'maintenance', 'maintenance')


  // 行内注入「日志清理/缓存清理」（原云机卡片按钮的等价入口）：仅运行中实例可清理
  const openCleanModal = useCallback((type: ModalType, name: string) => {
    setModalAndroid(name); setModalType(type)
  }, [])
  const renderRowActions = useCallback((a: AndroidInfo) =>
    a.status === 'running' ? (
      <>
        <button onClick={(e) => { e.stopPropagation(); openCleanModal('log', a.name) }}
          className="text-gray-400 hover:text-gray-700 hover:bg-gray-200 rounded p-1 transition-colors cursor-pointer"
          title={t('maintenance:logCleanup')}>
          <ClipboardList size={14} />
        </button>
        <button onClick={(e) => { e.stopPropagation(); openCleanModal('cache', a.name) }}
          className="text-gray-400 hover:text-gray-700 hover:bg-gray-200 rounded p-1 transition-colors cursor-pointer"
          title={t('maintenance:cacheCleanup')}>
          <Eraser size={14} />
        </button>
      </>
    ) : null
  , [t, openCleanModal])

  // 云机勾选（提升到页面级：SlotView 复选框与 ActionBar 批量操作共用同一集合）
  const [selectedAndroidIds, setSelectedAndroidIds] = useState<Set<string>>(new Set())
  // 坑位表实例搜索词：与云机 tab 列表模式同款（实例名 / IP）
  const [slotSearchKw, setSlotSearchKw] = useState('')
  const handleToggleAndroidSelect = useCallback((id: string) => {
    setSelectedAndroidIds(prev => {
      const next = new Set(prev)
      if (next.has(id)) next.delete(id)
      else next.add(id)
      return next
    })
  }, [])
  const handleDeselectAllAndroids = useCallback(() => {
    setSelectedAndroidIds(new Set())
  }, [])
  // 分组全选切换：截图模式的设备头全选框用（该组所有实例 id 都已选中→全不选，否则→全选）
  const handleToggleGroupSelect = useCallback((ids: string[]) => {
    if (ids.length === 0) return
    setSelectedAndroidIds(prev => {
      const next = new Set(prev)
      const allSelected = ids.every(id => next.has(id))
      if (allSelected) for (const id of ids) next.delete(id)
      else for (const id of ids) next.add(id)
      return next
    })
  }, [])
  // 切换设备清空勾选：另一台设备的实例 id 残留会让批量操作打到不存在的目标
  useEffect(() => {
    setSelectedAndroidIds(new Set())
  }, [selectedDevice?.device_id])

  const selectedAndroids = useMemo(
    () => androids.filter(a => selectedAndroidIds.has(a.id)).sort((a, b) => a.indexNum - b.indexNum),
    [androids, selectedAndroidIds],
  )

  // 批量投屏就绪集合：坑位模式以事件驱动 androidList 的 running 态为准
  // （云机 tab 用截图就绪 key；此处语义等价——投屏要求实例在运行）。
  // 键统一为 `${a.ip}_${index}`（与 useBatchProjection 消费端及截图体系一致；
  // getDeviceId 在 v2 下返回序列号，会与消费端错位）
  const slotReadyKeys = useMemo(() => {
    const keys = new Set<string>()
    for (const a of androids) {
      if (a.status === 'running') keys.add(`${a.ip}_${a.indexNum}`)
    }
    return keys
  }, [androids])

  // 截图模式就绪集合：由 ScreenshotView 回传（有画面才可投屏），与坑位模式的 running 判定并存，
  // 按当前模式二选一喂给 ActionBar —— 两种模式下「可投屏」的判据本就不同
  const [screenshotReadyKeys, setScreenshotReadyKeys] = useState<Set<string>>(new Set())
  // 默认截图模式（与云机 tab 一致）：维护页单设备，进来先看画面比先看坑位表更常用；
  // 坑位模式仍可在 ActionBar 切换（模式选择不是持久化的，每次进页面都回到默认）
  const [viewMode, setViewMode] = useState<ViewMode>('screenshot')
  const [cardScale, setCardScale] = useCardScale() // 缩放滑条持久化（localStorage，android-client 同款）
  const readyKeys = viewMode === 'screenshot' ? screenshotReadyKeys : slotReadyKeys

  // 截图模式（device 布局）传全量 androids：collect() 把非运行中实例渲染为关机占位卡、
  // 运行中照常出截图卡，设备全关机时也能出空坑位占位（主机的设计目的）。
  // ActionBar 分母（allAndroids=runningAndroids）与勾选/全选口径保持不动，
  // 避免影响批量操作语义；设置「云机展示=全部」时关机云机也进截图模式。
  const [showOffline] = useShowOfflineAndroids()
  const runningAndroids = useMemo(
    () => androids.filter(a => isStatusVisible(a.status, showOffline)),
    [androids, showOffline],
  )

  // ActionBar 要求 Record 形态（云机 tab 全设备 map）；主机 tab 单设备，构造同构 map
  const slotExpiryMap = useMemo(() => (
    selectedDevice ? { [selectedDevice.device_id]: slotExpiry } : {}
  ), [selectedDevice, slotExpiry])

  // 与 ActionBar 分母同源：列表（坑位）模式用全量 androids，截图模式用 runningAndroids
  const handleSelectAllAndroids = useCallback(() => {
    const visible = viewMode === 'slot' ? androids : runningAndroids
    setSelectedAndroidIds(new Set(visible.map(a => a.id)))
  }, [viewMode, androids, runningAndroids])

  const [orientation, setOrientation] = useState<Orientation>('portrait')

  // 设备卡片绑定徽章的动作包：必须 useMemo 稳定引用——它是 DeviceItem 的 memo
  // 比较依据之一，内联对象会让侧栏每张卡片每轮重渲染（心跳 2 次/秒）。
  const handleNavigateToPayment = useCallback(() => navigate('payment'), [navigate])
  const handleUnbind = useCallback((device: DeviceState) => setUnbindTargets([device]), [])
  const bindActions = useMemo<BindActions>(() => ({
    loggedIn,
    onNavigateToPayment: handleNavigateToPayment,
    onBind: setBindTarget,
    onUnbind: handleUnbind,
  }), [loggedIn, handleNavigateToPayment, handleUnbind])

  return (
    <div className="flex h-full">
      <DeviceSidebar
        selectedIP={selectedIP}
        onSelect={handleSelectDevice}
        activeTab="maintenance"
        sdkVersions={sdkVersions}
        onOpenBatchOps={() => setShowBatchOps(true)}
        onCreateInstance={setCreateTarget}
        showDeviceActions
        bindActions={bindActions}
      />
      <div className="flex-1 flex flex-col overflow-hidden">
        {!selectedDevice ? (
          <div className="flex items-center justify-center h-full text-gray-400 text-sm">{t('maintenance:selectDevice')}</div>
        ) : (
          <>
            <ActionBar
              viewMode={viewMode}
              onViewModeChange={(m) => { setViewMode(m); setSelectedAndroidIds(new Set()) }}
              orientation={orientation}
              onOrientationChange={setOrientation}
              infoSlot={<DeviceInfoBar device={selectedDevice} />}
              selectedAndroids={selectedAndroids}
              allAndroids={runningAndroids}
              slotAndroids={androids}
              mirrors={mirrors}
              devices={devices}
              readyKeys={readyKeys}
              slotExpiry={slotExpiryMap}
              onSelectAllAndroids={handleSelectAllAndroids}
              onDeselectAllAndroids={handleDeselectAllAndroids}
              hasSelectedDevices
              onRefresh={handleRefreshSelected}
            />
            <div className="flex-1 overflow-auto p-5 pt-4">
              {selectedDevice.state !== 0 ? (
                <div className="flex items-center justify-center h-full text-gray-400 text-sm">
                  {t('host:empty.deviceOffline')}
                </div>
              ) : viewMode === 'screenshot' ? (
                <ScreenshotView
                  owner="maintenance"
                  androids={androids}
                  allAndroids={androids}
                  devices={[selectedDevice]}
                  slotExpiry={slotExpiryMap}
                  mirrors={mirrors}
                  orientation={orientation}
                  onOrientationChange={setOrientation}
                  hasSelectedDevices
                  selfTab="maintenance"
                  selectedAndroidIds={selectedAndroidIds}
                  onToggleAndroidSelect={handleToggleAndroidSelect}
                  onToggleGroupSelect={handleToggleGroupSelect}
                  onReadyKeysChange={setScreenshotReadyKeys}
                  cardScale={cardScale}
                  onCardScaleChange={setCardScale}
                  singleCastScale={singleCastScale}
                  onSingleCastScaleChange={setSingleCastScale}
                  hideDeviceFilter
                  hideTagFilter
                  layout="device"
                  onCreateInstance={(d, slot) => { setCreateSlot(slot); setCreateTarget(d) }}
                />
              ) : (
                <>
                  {/* 实例搜索行：与云机 tab 列表模式同款（单台设备容器列表，标签条无独立数据源故不加） */}
                  <div className="flex items-center gap-3 px-1 pb-3 pt-1">
                    <input
                      type="text"
                      className="w-56 rounded-md border border-gray-300 bg-white px-3 py-1.5 text-sm text-gray-700 outline-none placeholder:text-gray-400 focus:border-blue-400"
                      placeholder={t('host:screenshot.searchInstance')}
                      value={slotSearchKw}
                      onChange={e => setSlotSearchKw(e.target.value)}
                    />
                  </div>
                  <SlotView
                    device={selectedDevice}
                    devices={devices}
                    androids={androids}
                    slotExpiry={slotExpiry}
                    mirrors={mirrors}
                    selectedIds={selectedAndroidIds}
                    onToggleSelect={handleToggleAndroidSelect}
                    onSetSelectedIds={setSelectedAndroidIds}
                    rowActions={renderRowActions}
                    searchKw={slotSearchKw}
                    onCreateInSlot={handleCreateInSlot}
                  />
                </>
              )}
            </div>
          </>
        )}
      </div>
      {/* 绑定/解绑弹窗（设备卡片徽章触发）：成功后 Go 已回写 bind_status 缓存，
          这里再拉一次列表把新状态刷进 devices（徽章文案随之更新）。 */}
      <BindDialog
        device={bindTarget}
        username={username}
        onClose={() => setBindTarget(null)}
        onSuccess={reloadDevices}
      />
      <UnbindDialog
        devices={unbindTargets}
        username={username}
        onClose={() => setUnbindTargets([])}
        onSuccess={reloadDevices}
      />
      {modalType && selectedDevice && (
        <MaintenanceModal
          type={modalType}
          deviceIP={getDeviceId(selectedDevice, mode)}
          hostIP={selectedDevice.ip}
          androidName={modalAndroid}
          logMode="android"
          onClose={() => setModalType(null)}
        />
      )}
      {showBatchOps && (
        <BatchOpsModal sdkVersions={sdkVersions} onClose={() => setShowBatchOps(false)} />
      )}
      {/* 创建云机：创建成功后云机列表由 androidlist:updated 事件自动刷新（useDeviceAndroids） */}
      {createTarget && (
        <CreateInstanceModal
          device={createTarget}
          slotExpiry={createSlotExpiry}
          defaultSlot={createSlot}
          onClose={() => { setCreateTarget(null); setCreateSlot(undefined) }}
          onCreated={() => { setCreateTarget(null); setCreateSlot(undefined) }}
        />
      )}
    </div>
  )
}

export default memo(MaintenancePage)
