import type { DeviceState } from '../../types/index'
import { sdkVerdict } from '../../hooks/sdk/useSdkVersions'
import { isAlertEnabled, type AlertKey } from '../../hooks/device/useAlertFilters'

/** 磁盘占用告警阈值（百分比）：超过即提示「磁盘快满」。 */
export const DISK_ALERT_THRESHOLD = 90

export interface DeviceAlert {
  key: string
  /** i18n key（host 命名空间 deviceList.*），渲染方用 t() 翻译 */
  messageKey: string
  /** 详情说明 i18n key（点击 ⚠️ 弹出的详情弹窗用；hover 浮层只显示 message） */
  detailKey?: string
  /** 告警级别：warn=提示（amber），error=故障（red） */
  severity: 'warn' | 'error'
  /** 插值参数（如磁盘百分比 pct；message 与 detail 共用同一组值） */
  values?: Record<string, unknown>
}

export interface DeviceAlertOptions {
  /** 磁盘告警阈值（百分比），默认 DISK_ALERT_THRESHOLD */
  diskThreshold?: number
  /**
   * 当前是否已登录（授权账号）。未登录时 bind_status 未知（omitempty 缺失），
   * 绑定类告警没有意义——与 PaymentPage / bindLabel 的口径一致。
   */
  loggedIn?: boolean
  /**
   * 远控插件（VPN）版本信息：调用方已按「已安装+运行中+已启用」过滤并判定
   * 版本过低/无版本号，此处只负责归入统一告警列表（有值即告警）。
   */
  vpn?: { current: number; latest: number }
  /**
   * 当前部署模式（useDeployMode）：SDK 不可达告警的数据源按模式区分——
   * v2 看 super_sdk_ready（81 探测链维护），local 看 sdk_unreachable
   * （device_state_reporter 复核链维护）。与原 SdkUnreachableBadge 同口径。
   */
  deployMode?: string
  /**
   * 设备 SDK 版本（useSdkVersions 缓存值，0/undefined=未查到不判定）：
   * 黑名单坏版本（sdkVerdict==='bad'，如 233）追加 error 级 badSdk 告警。
   * <208（low）不在此告警——维持独立「SDK过期」橙徽章现状（设计决策见下方函数注释）。
   */
  sdkVersion?: number
}

/**
 * 设备级告警计算（纯函数，不依赖 React/i18n 实例，单测友好）。
 *
 * 有数据支撑的告警项（数据源 DeviceState，见 types/index.ts），多原因并列全显示：
 * - bind_status === 0：未购买实例（未绑定）
 * - bind_status === 2：被其他账号绑定（影响购买/续费）
 * - 磁盘占用 > 阈值（默认 90%）
 * - SDK 黑名单坏版本（sdkVerdict==='bad'，如 233）：error 级「SDK异常」，<208（low）
 *   不在此列——维持独立「SDK过期」橙徽章现状（组件已有独立标识的不重复提示）
 * - SDK 连接失败：v2 模式 super_sdk_ready === false（81 探测链维护，undefined
 *   视为未知不告警——与 AddDeviceRow/DeviceInfoBar 的 needSdk 口径一致）；
 *   local 模式 sdk_unreachable === true（device_state_reporter 复核链维护，
 *   恢复即清）。原行内 SdkUnreachableBadge 已并入本条（2026-12）。
 *
 * ⚠️ 返回前按设置页「警告」组的逐项开关过滤（useAlertFilters/localStorage，
 * 默认全开）——行内 ⚠️、hover 浮层与详情弹窗同走本函数，关闭即三处同时生效。
 *
 * 不在此重复提示（组件已有独立标识）：离线/认证失败（状态点 + 认证按钮）、
 * SDK 过低 <208（lowSdk 橙色徽标，与 badSdk 黑名单告警语义分离）、授权到期（数据在坑位级 GetSlotExpiry，
 * 不在设备对象上，由坑位卡展示）。
 */
export function getDeviceAlerts(
  device: DeviceState,
  opts: DeviceAlertOptions = {},
): DeviceAlert[] {
  const { diskThreshold = DISK_ALERT_THRESHOLD, loggedIn, vpn, deployMode } = opts
  const alerts: DeviceAlert[] = []
  // 远控插件版本过低（判定由调用方完成，见 useVpnVersionCheck）——
  // 放最前：与登录/绑定无关，所有消费方都适用
  if (vpn) {
    alerts.push({
      key: 'vpnOutdated',
      messageKey: 'host:deviceList.alertVpnOutdated',
      severity: 'warn',
      values: { current: vpn.current > 0 ? vpn.current : '-' },
    })
  }
  if (loggedIn !== false) {
    // 显式跳过已绑定（belt-and-braces）：bind_status === 1 是「绑定当前账号」的
    // 正常态，不是告警——当前下方条件已隐含跳过，但显式写出来防止将来有人
    // 改判定条件（如改成包含 status===1 的宽口径）时把正常绑定也标成告警。
    if (device.bind_status === 1) {
      // 已绑定是正常态：补 SDK/坏版本/磁盘告警；vpn 告警已在上方入列，不能被提前返回吞掉
      return [...alerts, ...sdkAlerts(device, deployMode), ...badSdkAlerts(opts.sdkVersion), ...diskAlerts(device, diskThreshold)]
        .filter(a => isAlertEnabled(a.key as AlertKey))
    }
    if (device.bind_status === 0) {
      alerts.push({ key: 'unbound', messageKey: 'host:deviceList.alertUnbound', detailKey: 'host:deviceList.alertUnboundDetail', severity: 'warn' })
    }
    if (device.bind_status === 2) {
      alerts.push({ key: 'boundByOther', messageKey: 'host:deviceList.alertBoundByOther', detailKey: 'host:deviceList.alertBoundByOtherDetail', severity: 'warn' })
    }
  }
  return [...alerts, ...sdkAlerts(device, deployMode), ...badSdkAlerts(opts.sdkVersion), ...diskAlerts(device, diskThreshold)]
    .filter(a => isAlertEnabled(a.key as AlertKey))
}

/** 黑名单坏版本告警（error 级，与 SDK 不可达并列）。<208（low）不进告警集——
 *  low 维持独立「SDK过期」橙徽章现状（deviceAlerts 不重复提示已有独立标识的项）。 */
function badSdkAlerts(sdkVersion?: number): DeviceAlert[] {
  if (sdkVerdict(sdkVersion) !== 'bad') return []
  return [{
    key: 'badSdk',
    messageKey: 'host:deviceList.badSdk',
    detailKey: 'host:deviceList.badSdkHint',
    severity: 'error',
  }]
}

/** SDK 连接失败告警：v2 看 super_sdk_ready（81 探测链维护），local 看 sdk_unreachable
 * （device_state_reporter 复核链维护）。与原 SdkUnreachableBadge 同口径。 */
function sdkAlerts(device: DeviceState, deployMode?: string): DeviceAlert[] {
  const hit = (deployMode === 'v2' && device.super_sdk_ready === false)
    || (deployMode === 'local' && device.sdk_unreachable === true)
  if (!hit) return []
  return [{
    key: 'sdkUnreachable',
    messageKey: 'host:deviceList.sdkUnreachable',
    detailKey: 'host:deviceList.sdkUnreachableHint',
    severity: 'error',
  }]
}

/** 磁盘占用告警（bind 判定外的独立项，供上方提前返回路径复用）。 */
function diskAlerts(device: DeviceState, diskThreshold: number): DeviceAlert[] {
  if (device.disk_total && device.disk_total > 0) {
    const pct = Math.round(((device.disk_used ?? 0) / device.disk_total) * 100)
    if (pct > diskThreshold) {
      return [{
        key: 'disk',
        messageKey: 'host:deviceList.alertDiskFull',
        detailKey: 'host:deviceList.alertDiskFullDetail',
        severity: 'error',
        values: { pct },
      }]
    }
  }
  return []
}
