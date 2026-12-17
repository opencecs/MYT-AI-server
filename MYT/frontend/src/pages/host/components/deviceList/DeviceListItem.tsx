// 设备行（勾选三态/展开容器/右键菜单）。

import { memo, useCallback } from 'react'
import type { AndroidInfo, DeviceState } from '../../../../types/index'
import { useDeployMode } from '../../../../hooks/ui/useDeployMode'
import { sdkVerdict } from '../../../../hooks/sdk/useSdkVersions'
import { useTranslation } from 'react-i18next'
import { AlertTriangle } from 'lucide-react'
import { SeriesBadge, GenBadge } from '../../../../components/device/DeviceRowBits'
import AlertHoverTip from '../../../../components/device/AlertHoverTip'
import { isStatusVisible, isRunnableStatus } from '../../../../utils/device/containerStatus'
import { getDeviceAlerts } from '../../../../utils/device/deviceAlerts'
import { useAlertFiltersSync } from '../../../../hooks/device/useAlertFilters'
import DeviceAndroidList from '../deviceExpand/DeviceAndroidList'
import type { VpnVersionWarning } from '../../../payment/license/useVpnVersionCheck'

interface DeviceListItemProps {
  device: DeviceState
  isChecked: boolean
  isSingleSelected: boolean
  isMultiSelect: boolean
  /** 设备 SDK 版本（useSdkVersions 缓存值）：sdkVerdict 判 low（<208「SDK过期」）
   *  / bad（黑名单「SDK异常」）徽章；不传或 0（未查到）不显示 */
  sdkVersion?: number
  note: string | undefined
  /** 该设备下的云机列表（无云机/未加载时不显示展开箭头） */
  androids?: AndroidInfo[]
  isExpanded: boolean
  onToggleExpand: (deviceId: string) => void
  /** 已勾选的云机 id 集合（侧栏过滤器 sidebarAndroidIds，checkbox 选中态来源） */
  checkedAndroidIds: Set<string>
  /** 容器勾选切换（侧栏过滤器）；勾选（非取消）时联动勾选所属设备 */
  onToggleAndroidSelect: (androidId: string) => void
  /** 设备已勾选时点容器行 = 从该设备的全选中排除这一台容器（其余容器勾选保留） */
  onExcludeAndroidFromDevice: (androidId: string, deviceId: string) => void
  onSelect: (device: DeviceState) => void
  /**
   * 设备行勾选切换。indeterminate 参数为三态感知：半选时点击 = 全选补齐
   * （宿主层勾回设备 + 清 sidebar 收窄），未勾/全勾时维持 toggle 语义。
   */
  onToggleSelect: (deviceId: string, indeterminate?: boolean) => void
  onCreateInstance: (device: DeviceState) => void
  /** 「云机展示=全部」设置：开启时关机容器也进可见集合（展开区 + 三态勾选口径） */
  showOffline?: boolean
  /** 认证按钮：singleSelect 场景传 null 隐藏（ROM 页不提供认证入口） */
  onAuth: ((device: DeviceState) => void) | null
  /** 删除按钮：singleSelect 场景传 null 隐藏（ROM 页不提供设备删除入口） */
  onDelete: ((device: DeviceState) => void) | null
  onNavigateToPayment: () => void
  loggedIn: boolean
  /** 远控插件版本过低警告（非空并入设备级告警 ⚠️；宿主层已判定，行组件不查询） */
  vpnWarning?: VpnVersionWarning
  /** 点击 ⚠️ 弹告警详情弹窗（弹窗挂宿主层 DeviceList 的 alertDevice state） */
  onShowAlerts: (device: DeviceState) => void
}

/**
 * 设备列表单行（2026-09-27 单行紧凑改造）：展开箭头 + 勾选框 + 系列徽标 + 名称/IP
 * + 容器数 (N) + hover 浮出的操作（+/认证/×）。
 * - 原第二行（磁盘条 DiskPill + 绑定徽章）随单行化移除：磁盘占用不展示（可在
 *   设备详情查看），绑定状态徽章暂删（如需恢复可挂 hover 或行尾）。
 * - 行内操作按钮：+（新建实例，常显）、认证、×（移除设备，hover 浮出）。
 * memo 化（2026-09-05）：几百台设备时 devicestats 心跳事件频繁全量刷新列表，
 * 行组件不 memo 会导致每秒十几次 330 行全量重渲染。
 * 生效前提：device 对象引用稳定（useHostEvents.mergeDeviceData 按字段合并
 * 复用旧对象）+ 回调引用稳定（useHostManagement/DeviceList 的 useCallback）。
 */
const DeviceListItem = memo(function DeviceListItem({
  device, isChecked, isSingleSelected, isMultiSelect, sdkVersion, note,
  androids, isExpanded, onToggleExpand, checkedAndroidIds, onToggleAndroidSelect,
  onExcludeAndroidFromDevice,
  onSelect, onToggleSelect, onCreateInstance, showOffline = false,
  onAuth, onDelete,
  onNavigateToPayment, loggedIn, vpnWarning, onShowAlerts,
}: DeviceListItemProps) {
  const { t } = useTranslation()
  const { mode } = useDeployMode()
  // 行显示口径：public 保持 device_id；local/v2 与侧栏 DeviceItem 统一为
  // device.ip || device.device_id——v2 设备用 Docker ID 回退作 device_id 时（无
  // 形态、超长串），ip 优先显示真实 IP，ip 为空才落 device_id。
  const displayName = mode === 'public' ? device.device_id : (device.ip || device.device_id)
  const isOnline = device.state === 0
  const isAuthFail = device.state === 2
  // 只有已知有云机的设备才显示展开箭头（androidGroups 只含有云机的设备）
  const hasAndroids = !!androids && androids.length > 0
  // 容器数口径：showOffline（「云机展示=全部」）显示全量；关闭时只计运行相关
  // （isRunnableStatus，与可见性谓词 isStatusVisible 同源），避免「(N) 全量 vs
  // 展开区只有运行中」的数字对不上。
  const androidCount = showOffline
    ? (androids?.length ?? 0)
    : (androids?.filter(a => isRunnableStatus(a.status)).length ?? 0)

  // SDK 版本徽标三态：low（<208）维持「SDK过期」现状；bad（黑名单 233）橙色
  // 短徽章「SDK异常」+ 新 hint；ok 不显示。
  const sdkVer = sdkVerdict(sdkVersion)
  // 设备级告警（远控插件版本过低 / SDK 连接失败 / 坏版本黑名单 / 未购买实例 / 被其他账号绑定 / 磁盘快满）
  // →「+」左侧 ⚠️：hover 出逐条大浮层（AlertHoverTip），仅 VPN 告警时点击直达更新弹窗，否则弹详情弹窗。
  // 多原因并列全显示（2026-12 起，原「SDK 不可达时去重 unbound」已取消）。
  // 订阅告警开关（设置页切换 → 重渲染，getDeviceAlerts 过滤结果同步刷新）
  useAlertFiltersSync()
  const alerts = getDeviceAlerts(device, { loggedIn, vpn: vpnWarning, deployMode: mode, sdkVersion })

  // 容器勾选点击分派（2026-09-27，2026-11-30 语义更新）：
  // - 设备**未勾选**：走原链路——写侧栏过滤器（sidebarAndroidIds）+ 同步批量勾选，
  //   勾容器不代表勾设备（2026-09-26 用户要求，两级选择独立）。
  // - 设备**已勾选**（容器行此时显示为全勾）：点容器行 = **只排除这一台容器**，
  //   其余容器的勾选保留（由 hook 统一处理：设备摘勾 + 其余可见容器写回 sidebar
  //   过滤器，展示范围收敛为「除被排除台之外的可见容器」）。
  const handleAndroidToggle = useCallback((androidId: string) => {
    if (isChecked) {
      onExcludeAndroidFromDevice(androidId, device.device_id)
    } else {
      onToggleAndroidSelect(androidId)
    }
  }, [isChecked, device.device_id, onExcludeAndroidFromDevice, onToggleAndroidSelect])

  // 设备行勾选框三态（2026-09-27）：显示口径与右侧展示范围（effectiveAndroids 收窄
  // 规则）对齐——某设备下 sidebar 勾了任一容器 → 右侧只展示被勾的那些，设备框显示
  // 半选；全没勾 → 设备级语义（勾了设备 = 全部容器进范围 → ✓，没勾 → 空）。
  //   全部可见容器被勾选（checkedCount === visibleCount）→ ✓
  //   部分被勾选（0 < checkedCount < visibleCount）→ −（indeterminate）
  //   全不选（checkedCount === 0）→ 沿用设备级勾选态 isChecked
  // **仅影响显示**：点击仍走原 toggle 设备链路（行 onClick → onToggleSelect），语义不变。
  // 口径与 DeviceAndroidList 的 visible 一致：showOffline（「云机展示=全部」）时关机容器
  // 也计入可见集合（三态的「全部被勾选/部分被勾选」覆盖关机行）。
  const visibleAndroids = androids?.filter(
    a => isStatusVisible(a.status, showOffline)) ?? []
  const checkedCount = visibleAndroids.reduce(
    (n, a) => n + (checkedAndroidIds.has(a.id) ? 1 : 0), 0)
  const indeterminate = visibleAndroids.length > 0 && checkedCount > 0
    && checkedCount < visibleAndroids.length
  const checked = visibleAndroids.length === 0 || checkedCount === 0
    ? isChecked
    : checkedCount === visibleAndroids.length

  return (
    <div
      onClick={() => {
        onSelect(device)
        if (isMultiSelect) {
          // 三态感知（2026-11-30）：半选（部分容器被勾选收窄）时点击 = 全选补齐——
          // 勾回设备 + 容器级勾选保持；未勾/全勾维持原 toggle 语义。
          onToggleSelect(device.device_id, indeterminate)
        }
      }}
      className={`border-b border-gray-50 transition-colors ${
        isMultiSelect ? (isChecked ? 'bg-blue-50' : '') : (isSingleSelected ? 'bg-blue-50 border-l-2 border-l-blue-500 ring-1 ring-blue-400 ring-inset' : '')
      }`}
    >
      {/* 设备行本体：flex items-center（hover 高亮在本行生效，不覆盖展开区） */}
      <div
        className="group flex items-center gap-2 pl-3 pr-2 py-1.5 cursor-pointer hover:bg-gray-50"
      >
      {isMultiSelect && (
        <input
          type="checkbox"
          checked={checked}
          // 三态半选：受控 checked 之外由 ref 设 indeterminate（DOM 属性无对应 React prop）
          ref={(el) => { if (el) el.indeterminate = indeterminate }}
          readOnly
          aria-checked={indeterminate ? 'mixed' : checked}
          aria-label={t('a11y.selectDevice', { ip: displayName })}
          className="w-3.5 h-3.5 rounded border-gray-300 text-blue-500 focus:ring-blue-400 pointer-events-none shrink-0"
        />
      )}
      {hasAndroids ? (
        <button
          onClick={(e) => { e.stopPropagation(); onToggleExpand(device.device_id) }}
          className="p-0.5 text-gray-400 hover:text-blue-500 transition-colors shrink-0"
          title={t('host:deviceList.expandAndroids')}
          aria-label={t('host:deviceList.expandAndroids')}
          aria-expanded={isExpanded}
        >
          <svg
            className={`w-3 h-3 transition-transform ${isExpanded ? 'rotate-90' : ''}`}
            viewBox="0 0 12 12" fill="currentColor"
          >
            <path d="M4 2l4 4-4 4z"/>
          </svg>
        </button>
      ) : (
        <span className="w-4 shrink-0" />
      )}
      <SeriesBadge deviceType={device.device_type} state={device.state} />
      <GenBadge version={device.version} />
      <span
        className={`flex-1 min-w-0 text-sm text-gray-800 truncate transition-colors ${!isMultiSelect && isSingleSelected ? 'font-semibold' : ''}`}
        title={note ? displayName + " - " + note : t('host:deviceList.setNote')}
      >
        {note || displayName}
      </span>
      {sdkVer !== 'ok' && (
        <span className="text-[10px] text-orange-600 bg-orange-50 px-1 rounded shrink-0"
          title={t(sdkVer === 'bad' ? 'host:deviceList.badSdkHint' : 'host:deviceList.lowSdkHint')}>
          {t(sdkVer === 'bad' ? 'host:deviceList.badSdk' : 'host:deviceList.lowSdk')}
        </span>
      )}
      {/* 容器数徽章（androidGroups[deviceId].length；showOffline=「云机展示=全部」时
          显示全量，关闭时只计运行相关——与展开区/右侧展示的可见性口径一致） */}
      {hasAndroids && (
        <span
          className="text-[10px] text-gray-400 tabular-nums shrink-0"
          title={t('host:deviceList.androidCount', { count: androidCount })}
        >
          ({androidCount})
        </span>
      )}
      {alerts.length > 0 && (
        <AlertHoverTip alerts={alerts} t={t}>
          <button
            onClick={(e) => {
              e.stopPropagation()
              onShowAlerts(device)
            }}
            className="text-amber-500 hover:text-amber-600 shrink-0 inline-flex p-1 -m-1 rounded transition-colors"
            aria-label={alerts.map(a => t(a.messageKey, a.values)).join('；')}
          >
            <AlertTriangle size={13} />
          </button>
        </AlertHoverTip>
      )}
      {isOnline && (
        <button
          onClick={(e) => { e.stopPropagation(); onCreateInstance(device) }}
          className="flex items-center justify-center w-5 h-5 rounded text-blue-500 hover:bg-blue-100 text-lg font-bold leading-none shrink-0" title={t('host:deviceList.newInstance')}
          aria-label={t('a11y.newInstanceOn', { ip: displayName })}
        >
          +
        </button>
      )}
      {isAuthFail && onAuth && (
        <button
          onClick={(e) => { e.stopPropagation(); onAuth(device) }}
          className="hidden group-hover:block text-amber-500 text-xs hover:text-amber-600 shrink-0" title={t('auth.enterPasswordShort')}
        >
          {t('auth.authenticate')}
        </button>
      )}
      {!isOnline && !isAuthFail && onDelete && (
        <button
          onClick={(e) => { e.stopPropagation(); onDelete(device) }}
          className="hidden group-hover:block text-red-400 text-sm hover:text-red-500 shrink-0" title={t('host:deviceList.deleteDevice')}
          aria-label={t('host:deviceList.deleteDevice')}
        >
          &times;
        </button>
      )}
      </div>
      {/* 展开区：必须是设备行本体的**兄弟节点**（外层容器的子元素），不能放进上面的
          flex row——放进去会被 items-center 当作行内 flex item 横向挤压，展开的容器
          列表错位到分组标题区域（2026-09-27 用户截图反馈）。 */}
      {isExpanded && hasAndroids && (
        <DeviceAndroidList
          androids={androids!}
          checkedIds={checkedAndroidIds}
          onToggleAndroid={handleAndroidToggle}
          showOffline={showOffline}
          deviceChecked={isChecked}
        />
      )}
    </div>
  )
})

export default DeviceListItem