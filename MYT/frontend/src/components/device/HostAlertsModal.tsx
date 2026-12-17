// 设备告警详情弹窗（点击 ⚠️ 触发；DeviceSidebar / DeviceList 两处宿主共用）。

import Modal from '../ui/Modal'
import { AlertTriangle, AlertCircle } from 'lucide-react'
import type { DeviceState } from '../../types/index'
import type { VpnVersionWarning } from '../../pages/payment/license/useVpnVersionCheck'
import { getDeviceAlerts } from '../../utils/device/deviceAlerts'

interface HostAlertsModalProps {
  device: DeviceState
  loggedIn: boolean
  deployMode: string
  /** 设备 SDK 版本（useSdkVersions 缓存值）：黑名单坏版本 badSdk 告警重算用，与行内 ⚠️ 同源 */
  sdkVersion?: number
  /** 远控插件版本过低警告（与行内 ⚠️ 同源，含此项时支持在详情弹窗中直达更新） */
  vpnWarning?: VpnVersionWarning
  onVpnUpdate?: () => void
  t: (key: string, opts?: any) => string
  onClose: () => void
}

/**
 * 告警详情弹窗：标题=设备名/IP，内容=告警列表（severity 图标 + 标题 + 详情说明）。
 * getDeviceAlerts 与行内 ⚠️ 同源同参——弹窗打开时按当前 device 数据重算，多原因
 * 并列全显示（远控插件版本过低 / SDK 连接失败 / 未绑定 / 被其他账号绑定 / 磁盘占用）。
 */
export default function HostAlertsModal({ device, loggedIn, deployMode, sdkVersion, vpnWarning, onVpnUpdate, t, onClose }: HostAlertsModalProps) {
  const alerts = getDeviceAlerts(device, { loggedIn, vpn: vpnWarning, deployMode, sdkVersion })
  return (
    <Modal
      title={t('host:deviceList.alertDetailTitle')}
      subtitle={device.ip || device.device_id}
      width="w-[420px]"
      onClose={onClose}
    >
      {alerts.length === 0 ? (
        <p className="text-xs text-gray-400">{t('host:deviceList.alertDetailEmpty')}</p>
      ) : (
        <ul className="flex flex-col gap-3">
          {alerts.map(a => (
            <li key={a.key} className="flex items-start gap-2">
              {a.severity === 'error'
                ? <AlertCircle size={15} className="text-red-500 shrink-0 mt-0.5" />
                : <AlertTriangle size={15} className="text-amber-500 shrink-0 mt-0.5" />}
              <div className="min-w-0">
                <p className="text-sm font-medium text-gray-800 leading-snug">{t(a.messageKey, a.values)}</p>
                {a.detailKey && (
                  <p className="text-xs text-gray-500 mt-0.5 leading-relaxed">{t(a.detailKey, a.values)}</p>
                )}
                {a.key === 'vpnOutdated' && onVpnUpdate && (
                  <button
                    onClick={onVpnUpdate}
                    className="mt-1.5 text-xs text-blue-600 hover:text-blue-700 font-medium"
                  >
                    {t('common:button.update')}
                  </button>
                )}
              </div>
            </li>
          ))}
        </ul>
      )}
    </Modal>
  )
}
