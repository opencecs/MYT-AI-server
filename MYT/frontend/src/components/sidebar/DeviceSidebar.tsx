// 设备列表侧栏（多页面共用）：设备树 + 搜索 + 维护菜单。

import { useState, useEffect, useMemo, useCallback, useRef } from 'react'
import { useTranslation } from 'react-i18next'
import { Events } from '@wailsio/runtime'
import { ListChecks, Plus, RefreshCw } from 'lucide-react'
import * as DiscoverService from '../../../bindings/github.com/moyunteng/myt/services/discover/discoverservicewrapper'
import { DeviceState } from '../../types/index'
import type { BindActions } from '../../utils/device/bindLabel'
import { useDeployMode } from '../../hooks/ui/useDeployMode'
import { getDeviceId } from '../../utils/device/deviceId'
import { useDeviceNotes } from '../../hooks/device/useNoteSync'
import { mergeDeviceList, applyDeviceStatsPatches } from '../../utils/device/deviceMerge'
import { useDeviceGroups, UNGROUPED_ID } from '../../hooks/device/useDeviceGroups'
import { DeviceItem } from '../device/DeviceItem'
import DeviceGroupTree from '../../pages/host/components/deviceList/DeviceGroupTree'
import CreateGroupModal from '../../pages/groupcontrol/CreateGroupModal'
import DeviceNoteModal from '../device/DeviceNoteModal'
import DeviceInfoModal from '../device/DeviceInfoModal'
import HostAlertsModal from '../device/HostAlertsModal'
import ConfirmDialog from '../ui/ConfirmDialog'
import { DeviceAuthModal } from './DeviceAuthModal'
import { useDeviceOpsMenu } from '../../hooks/device/useDeviceOpsMenu'
import { useDeviceDiscovery } from '../../hooks/device/list/useDeviceDiscovery'
import AddDeviceDialog from '../../pages/host/components/dialogs/AddDeviceDialog'
import { useVpnVersionCheck } from '../../pages/payment/license/useVpnVersionCheck'
import { VpnUpdateDialog } from '../../pages/payment/license/VpnUpdateDialog'
import { useActiveTab, type TabId } from '../../hooks/ui/useNavigation'

interface Props {
  selectedIP: string
  onSelect: (ip: string) => void
  sdkVersions?: Record<string, number>
  /** 标题行「批量操作」图标按钮：打开批量操作弹窗（升级 SDK / 移除设备；不传则不显示） */
  onOpenBatchOps?: () => void
  /** 设备行「+」新建云机（不传则不显示 + 入口；仅主机页传入，另三页共用方零影响） */
  onCreateInstance?: (device: DeviceState) => void
  /** 隐藏搜索框（仅主机页传入，2026-09-25 用户要求；search 恒空 → 过滤直通） */
  hideSearch?: boolean
  /** 「添加设备 / 刷新」按钮（仅主机页传入；样式与云机 tab 的 DeviceList 一致） */
  showDeviceActions?: boolean
  /**
   * 绑定状态徽章的动作包（仅主机 Tab 传入；宿主须 useMemo 稳定引用，否则 DeviceItem
   * memo 全部失效）。不传则设备卡片不显示绑定徽章。
   */
  bindActions?: BindActions
  /**
   * 本侧栏所在页面的 Tab id（keep-alive 失活门控 M2）：失活时跳过 devicestats:updated
   * （500ms 节流的指标心跳，高频全量）与 devicelist:updated（低频但全量 merge）事件——
   * 失活实例不再被心跳/列表推送触发 setState/merge 全链路重算。失活期间列表会陈旧，
   * 切回本 tab 时由下方的「切入沿补拉」自愈。不传则不门控（行为与现状一致）。
   */
  activeTab?: TabId
}

/** 设备列表侧栏（maintenance/backup/vpc/diskless 等页面共用）：设备树 + 搜索 + 维护菜单入口。 */
function DeviceSidebar({ selectedIP, onSelect, sdkVersions, onOpenBatchOps, onCreateInstance, hideSearch, showDeviceActions, bindActions, activeTab }: Props) {
  const { t } = useTranslation()
  const currentActiveTab = useActiveTab()
  const currentActiveTabRef = useRef(currentActiveTab)
  currentActiveTabRef.current = currentActiveTab
  const activeTabSelfRef = useRef(activeTab)
  activeTabSelfRef.current = activeTab
  const { mode, modeLoading } = useDeployMode()
  // idOf 稳定引用（useCallback）：DeviceItem memo 的 prop 之一——每次渲染新建
  // 会让全部卡片 memo 失效（心跳 2 次/秒 × 136 卡片全量重渲染 = 渲染进程打满）。
  const idOf = useCallback((d: DeviceState) => getDeviceId(d, mode) || d.ip, [mode])
  const [devices, setDevices] = useState<DeviceState[]>([])
  const [authTarget, setAuthTarget] = useState<DeviceState | null>(null)
  const [search, setSearch] = useState('')
  const [showCreateGroup, setShowCreateGroup] = useState(false)
  const [showAddDevice, setShowAddDevice] = useState(false)
  // 待添加设备 + 设备发现/刷新（与云机 tab 的 useHostManagement 共用）
  const {
    pendingDevices, scanning, refreshDevices,
    addPendingDevices, addAllPendingDevices, clearPendingDevices,
  } = useDeviceDiscovery()
  // 备注展示（搜索/名称）+ 右键菜单最新值；编辑保存由 DeviceNoteModal 内部完成
  const { notes } = useDeviceNotes()
  // 右键菜单：设置备注 / 设备信息 弹窗目标
  const [noteTarget, setNoteTarget] = useState<DeviceState | null>(null)
  const [infoTarget, setInfoTarget] = useState<DeviceState | null>(null)
  // 告警详情弹窗目标（设备卡片点击 ⚠️ 触发，HostAlertsModal 渲染告警列表）
  const [alertDevice, setAlertDevice] = useState<DeviceState | null>(null)
  // 删除分组确认弹窗目标（分组名；点垃圾桶先弹确认，确认才删——与云机 tab DeviceList 同构）
  const [deleteGroupTarget, setDeleteGroupTarget] = useState<string | null>(null)
  // 右键菜单：维护操作（重启/魔云互联/镜像清理/日志清理/格式化）+ 删除设备
  // 删除执行：调 Go DeleteDevice（Go 端推 devicelist:updated，本侧栏事件订阅自动收敛列表），
  // 选中设备被删时清空选中。DeleteDevice 是 void 返回，失败只能靠 catch 兜底。
  const handleDeleteDevice = useCallback((device: DeviceState) => {
    DiscoverService.DeleteDevice(device.device_id).catch(() => {})
    if (idOf(device) === selectedIP) onSelect('')
  }, [idOf, selectedIP, onSelect])
  const ops = useDeviceOpsMenu(handleDeleteDevice)
  // 远控插件版本检查（复用授权页同款 hook）：仅在线设备查询，命中 ⚠️ 设备级告警
  // （与磁盘/绑定告警同一图标同一 hover）。查询按设备集合签名节流，不随心跳重查。
  const { warnings: vpnWarnings, recheck: recheckVpn } = useVpnVersionCheck(devices, mode)
  // 远控插件更新弹窗目标（⚠️ 点击打开；重装成功后 recheck 该设备消除警告）
  const [vpnDialogTarget, setVpnDialogTarget] = useState<DeviceState | null>(null)
  const {
    groups, expandedGroups, toggleGroupExpand,
    createGroup, deleteGroup, renameGroup,
    addDeviceToGroup, removeDeviceFromGroup, batchMoveDevicesToGroup,
  } = useDeviceGroups()

  useEffect(() => {
    const load = async () => {
      try {
        const list = await DiscoverService.GetDeviceList() as DeviceState[]
        if (Array.isArray(list)) setDevices(list.filter(d => d.state === 0 || d.state === 1 || d.state === 2))
      } catch {}
    }
    load()
    // 引用稳定合并（与 useHostEvents.mergeDeviceData 同款）：事件 payload 是全新
    // JSON 对象，直接 setDevices 会让所有卡片引用全变 → memo 全失效 → 每次心跳
    // 全量重渲染。本侧栏被 maintenance/backup/vpc/diskless 四个常驻页面各挂一份
    // （App 全页面 display:none 不卸载），是 2026-09-18 客户端卡顿的主因。
    const apply = (list: DeviceState[]) => {
      if (!Array.isArray(list)) return
      setDevices(prev => mergeDeviceList(prev, list.filter(d => d.state === 0 || d.state === 1 || d.state === 2)))
    }
    // M2 失活门控：keep-alive 下本页面失活时直接丢弃推送（订阅保留，处理短路）——
    // 不暂停则 4~5 份失活侧栏每次推送都做一次全量 merge + setState；
    // 失活期间的列表陈旧由「切入沿补拉」自愈（见下方 effect）。
    const gated = () => activeTabSelfRef.current !== undefined && activeTabSelfRef.current !== currentActiveTabRef.current
    const off = Events.On('devicelist:updated', (ev: any) => {
      if (gated()) return
      apply((ev.data ?? ev) as DeviceState[])
    })
    // 指标心跳（磁盘/内存条增量补丁）；授权页不订阅本事件——心跳不触发授权重查。
    const offStats = Events.On('devicestats:updated', (ev: any) => {
      if (gated()) return
      const payload = ev.data ?? ev
      if (Array.isArray(payload)) {
        setDevices(prev => applyDeviceStatsPatches(prev, payload))
      }
    })
    return () => { off(); offStats() }
  }, [])

  // 切入沿补拉（keep-alive 失活期间列表陈旧自愈，参照 useVpcData 同款模式）：
  // 失活时 devicelist:updated 被门控丢弃，切回本页面时主动拉一次全量列表收敛。
  // 触发源必须是 useActiveTab()（全局当前 tab，会变）——props.activeTab 是本页面
  // 的常量身份，依赖它 effect 永不重跑，补拉成为死代码（2026-11-21 回归：
  // maintenance/backup/vpc/diskless 侧栏切回后列表陈旧，与 host 页分叉）。
  const wasActiveRef = useRef(activeTab !== undefined && currentActiveTab === activeTab)
  useEffect(() => {
    const isActive = activeTab !== undefined && currentActiveTab === activeTab
    const wasActive = wasActiveRef.current
    wasActiveRef.current = isActive
    if (!activeTab || !isActive || wasActive) return
    DiscoverService.GetDeviceList().then(list => {
      if (Array.isArray(list)) setDevices(prev => mergeDeviceList(prev, list.filter(d => d.state === 0 || d.state === 1 || d.state === 2)))
    }).catch(() => {})
  }, [activeTab, currentActiveTab])

  const { onlineCount, offlineCount, authFailCount } = useMemo(() => {
    let online = 0, offline = 0, authFail = 0
    for (const d of devices) {
      if (d.state === 0) online++
      else if (d.state === 1) offline++
      else if (d.state === 2) authFail++
    }
    return { onlineCount: online, offlineCount: offline, authFailCount: authFail }
  }, [devices])

  // 搜索过滤 + 在线在上排序（memo 避免每次交互/心跳重复分配数组和排序）
  const sorted = useMemo(() => {
    const keyword = search.trim().toLowerCase()
    const matched = keyword
      ? devices.filter(d => {
          const ipMatch = d.ip.toLowerCase().includes(keyword)
          const idMatch = (d.device_id || '').toLowerCase().includes(keyword)
          const noteMatch = (notes[d.device_id] || '').toLowerCase().includes(keyword)
          return ipMatch || idMatch || noteMatch
        })
      : devices
    return [...matched].sort((a, b) => {
      if (a.state === 0 && b.state !== 0) return -1
      if (a.state !== 0 && b.state === 0) return 1
      return 0
    })
  }, [devices, search, notes])

  // DeviceGroupTree 需要的 selectedDeviceIds（单选模式下用当前选中设备）
  const selectedDeviceIds = useMemo(() => {
    const selected = devices.find(d => idOf(d) === selectedIP)
    return new Set(selected ? [selected.device_id] : [])
  }, [devices, selectedIP, idOf])

  // 设备卡片渲染：稳定 useCallback 引用，配合 DeviceItem memo 生效
  const renderCard = useCallback((device: DeviceState) => (
    <DeviceItem
      device={device}
      selectedIP={selectedIP}
      onSelect={onSelect}
      sdkVersions={sdkVersions}
      notes={notes}
      setAuthTarget={setAuthTarget}
      idOf={idOf}
      t={t}
      onCreateInstance={onCreateInstance}
      bindActions={bindActions}
      vpnWarning={vpnWarnings.get(device.device_id)}
      onShowAlerts={setAlertDevice}
    />
  ), [selectedIP, onSelect, sdkVersions, notes, idOf, t, onCreateInstance, bindActions, vpnWarnings])


  return (
    // w-64（256px）：标题行「设备列表 + 批量 + 刷新 + 分组」需 ~206px，w-60（216px 内宽）
    // 中文勉强放下但 en locale 临界会换行，加宽留余量；主区 flex-1 弹性自适应。
    <div className="w-64 bg-white border-r border-gray-200 flex flex-col shrink-0">
      <div className="p-3 border-b border-gray-100">
        <div className="flex items-center justify-between mb-2">
          <span className="text-sm font-medium text-gray-700">{t('deviceList.title')}</span>
          <div className="flex items-center gap-1">
            {onOpenBatchOps && (
              <button
                onClick={onOpenBatchOps}
                className="px-2 py-1.5 gap-1 text-xs text-gray-500 hover:text-gray-700 hover:bg-gray-100 rounded transition-colors flex items-center"
                title={t('maintenance:batchOps.button')}
                aria-label={t('maintenance:batchOps.button')}
              >
                <ListChecks size={14} />
                {t('maintenance:batchOps.batch')}
              </button>
            )}
            {showDeviceActions && (
              <button
                onClick={refreshDevices}
                disabled={scanning}
                className="p-1.5 text-gray-500 hover:text-gray-700 hover:bg-gray-100 rounded transition-colors disabled:opacity-50 flex items-center"
                title={t('button.refresh')}
                aria-label={t('button.refresh')}
              >
                <RefreshCw size={14} className={scanning ? 'animate-spin' : ''} />
              </button>
            )}
            <button
              onClick={() => setShowCreateGroup(true)}
              className="px-2 py-1.5 gap-1 text-xs text-gray-500 hover:text-gray-700 hover:bg-gray-100 rounded transition-colors flex items-center"
              title={t('groupcontrol:newGroup')}
              aria-label={t('groupcontrol:newGroup')}
            >
              <Plus size={14} />
              {t('groupcontrol:newGroupShort')}
            </button>
          </div>
        </div>
        {showDeviceActions && mode !== 'public' && (
          <button
            onClick={() => setShowAddDevice(true)}
            className="w-full text-xs px-2.5 py-1.5 bg-blue-500 text-white rounded-lg hover:bg-blue-600 transition-colors flex items-center justify-center gap-1"
          >
            <Plus size={13} />
            {t('host:deviceList.addDevice')}
          </button>
        )}
      </div>
      <div className="px-3 py-2 flex items-center gap-3 border-b border-gray-100 text-[11px]">
        <span className="flex items-center gap-1"><span className="w-1.5 h-1.5 rounded-full bg-green-500" />{t('status.online')} {onlineCount}</span>
        <span className="flex items-center gap-1"><span className="w-1.5 h-1.5 rounded-full bg-red-400" />{t('status.offline')} {offlineCount}</span>
        <span className="text-gray-400">{t('deviceList.total')} {devices.length}</span>
      </div>
      {!hideSearch && (
        <div className="px-3 py-2 border-b border-gray-100">
          <div className="relative">
            <svg className="absolute left-2 top-1/2 -translate-y-1/2 w-3.5 h-3.5 text-gray-400" viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="2" strokeLinecap="round" strokeLinejoin="round"><circle cx="11" cy="11" r="8"/><line x1="21" y1="21" x2="16.65" y2="16.65"/></svg>
            <input type="text" value={search} onChange={e => setSearch(e.target.value)} placeholder={t('deviceList.searchPlaceholder')}
              aria-label={t('deviceList.searchPlaceholder')}
              className="w-full text-xs pl-7 pr-2 py-1.5 bg-gray-50 border border-gray-200 rounded-md focus:outline-none focus:border-blue-400 placeholder:text-gray-300" />
          </div>
        </div>
      )}
      <div className="flex-1 overflow-y-auto overflow-x-hidden scrollbar-hide">
        {modeLoading ? (
          // 切模式后到收到新模式首个 devicelist:updated 之前：显示加载中，
          // 不渲染上一模式的残留列表（与云机 tab DeviceList 同款）
          <div className="h-full flex flex-col items-center justify-center gap-2">
            <div className="w-8 h-8 border-4 border-blue-100 border-t-blue-500 rounded-full animate-spin"></div>
            <div className="text-xs text-gray-400">{t('deployMode.loadingDevices')}</div>
          </div>
        ) : (
        <DeviceGroupTree
          groups={groups}
          expandedGroups={expandedGroups}
          devices={sorted}
          selectedDeviceIds={selectedDeviceIds}
          ungroupedId={UNGROUPED_ID}
          onToggleExpand={toggleGroupExpand}
          onRenameGroup={renameGroup}
          onDeleteGroup={setDeleteGroupTarget}
          onMoveDevices={batchMoveDevicesToGroup}
          onAddToGroup={addDeviceToGroup}
          onRemoveFromGroup={removeDeviceFromGroup}
          onSetNote={setNoteTarget}
          onDeviceInfo={setInfoTarget}
          onRebootDevice={ops.onRebootDevice}
          onMytPanel={ops.onMytPanel}
          onTunnel={ops.onTunnel}
          onVpnTunnel={ops.onVpnTunnel}
          onDockerCleanup={ops.onDockerCleanup}
          onLogCleanup={ops.onLogCleanup}
          onFormatDisk={ops.onFormatDisk}
          onSdkUpgrade={ops.onSdkUpgrade}
          sdkUpgradeV2={ops.sdkUpgradeV2}
          onTeboxPlugin={ops.onTeboxPlugin}
          onDeleteDevice={ops.onDeleteDevice}
          notes={notes}
          renderCard={renderCard}
          />
        )}
      </div>
      {authFailCount > 0 && (
        <div className="px-3 py-2 border-t border-gray-100 flex items-center gap-1.5 shrink-0">
          <span className="w-1.5 h-1.5 rounded-full bg-amber-500" />
          <span className="text-[11px] text-amber-600">{t('deviceList.authFailCount', { count: authFailCount })}</span>
        </div>
      )}
      {authTarget && <DeviceAuthModal authTarget={authTarget} onClose={() => setAuthTarget(null)} />}

      {alertDevice && (
        <HostAlertsModal
          device={alertDevice}
          loggedIn={bindActions?.loggedIn ?? false}
          deployMode={mode}
          sdkVersion={sdkVersions?.[alertDevice.device_id]}
          vpnWarning={vpnWarnings.get(alertDevice.device_id)}
          onVpnUpdate={() => { const target = alertDevice; setAlertDevice(null); setVpnDialogTarget(target) }}
          t={t}
          onClose={() => setAlertDevice(null)}
        />
      )}

      <CreateGroupModal
        visible={showCreateGroup}
        onClose={() => setShowCreateGroup(false)}
        onSubmit={async (name: string) => { await createGroup(name); setShowCreateGroup(false) }}
      />

      <AddDeviceDialog
        visible={showAddDevice}
        onClose={() => setShowAddDevice(false)}
        pendingDevices={pendingDevices}
        onAddPendingDevices={addPendingDevices}
        onAddAllPendingDevices={addAllPendingDevices}
        onClearPendingDevices={clearPendingDevices}
      />

      {noteTarget && (
        <DeviceNoteModal
          device={noteTarget}
          note={notes[noteTarget.device_id]}
          onClose={() => setNoteTarget(null)}
        />
      )}

      {infoTarget && (
        <DeviceInfoModal
          deviceIP={getDeviceId(infoTarget, mode)}
          onClose={() => setInfoTarget(null)}
        />
      )}

      {ops.dialogs}

      {deleteGroupTarget && (
        <ConfirmDialog
          title={t('host:deviceList.confirmDeleteGroupTitle')}
          message={t('host:deviceList.confirmDeleteGroupMessage')}
          confirmLabel={t('button.delete')}
          onConfirm={() => { deleteGroup(deleteGroupTarget); setDeleteGroupTarget(null) }}
          onCancel={() => setDeleteGroupTarget(null)}
        />
      )}

      {/* 远控插件更新弹窗（⚠️ 含 vpn 告警的设备行点击打开；重装成功后重查消除警告） */}
      {vpnDialogTarget && vpnWarnings.get(vpnDialogTarget.device_id) && (
        <VpnUpdateDialog
          deviceIdent={getDeviceId(vpnDialogTarget, mode)}
          deviceLabel={vpnDialogTarget.ip || vpnDialogTarget.device_id}
          warning={vpnWarnings.get(vpnDialogTarget.device_id)!}
          onClose={() => setVpnDialogTarget(null)}
          onUpdated={() => { void recheckVpn(vpnDialogTarget) }} />
      )}
    </div>
  )
}

export default DeviceSidebar