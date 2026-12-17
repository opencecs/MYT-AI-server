// 远控插件（VPN）更新弹窗：展示当前/最新版本，确认后调用 /mytVpn/reinstall 重装。

import { useState } from 'react'
import { useTranslation } from 'react-i18next'
import { RefreshCw } from 'lucide-react'
import * as SdkApiService from '../../../../bindings/github.com/moyunteng/myt/services/sdkapi/sdkapiservicewrapper'
import Modal from '../../../components/ui/Modal'
import { showToast } from '../../../components/ui/Toast'
import { getErrorMessage } from '../../../utils/ui/error'
import { VpnVersionWarning } from './useVpnVersionCheck'

interface Props {
  /** 设备标识符（local=IP / public=device_id，由 getDeviceId 取得） */
  deviceIdent: string
  /** 设备展示名（IP），用于弹窗副标题 */
  deviceLabel: string
  warning: VpnVersionWarning
  onClose: () => void
  /** 重装成功回调（宿主据此重查该设备版本，消除警告） */
  onUpdated: () => void
}

/** 远控插件更新确认弹窗：确认后重装设备端 VPN 客户端（耗时较长，期间禁止关闭）。 */
export function VpnUpdateDialog({ deviceIdent, deviceLabel, warning, onClose, onUpdated }: Props) {
  const { t } = useTranslation()
  const [updating, setUpdating] = useState(false)
  const [error, setError] = useState('')

  const handleConfirm = async () => {
    setUpdating(true)
    setError('')
    try {
      await SdkApiService.ReinstallVpn(deviceIdent)
      showToast(t('payment:vpn.updateSuccess'), 'success')
      onUpdated()
      onClose()
    } catch (e) {
      const msg = t('payment:vpn.updateFailed', { error: getErrorMessage(e) })
      setError(msg)
      showToast(msg, 'error')
    } finally {
      setUpdating(false)
    }
  }

  const versionText = (v: number) => (v > 0 ? String(v) : t('payment:vpn.noVersion'))

  return (
    <Modal
      title={t('payment:vpn.dialogTitle')}
      subtitle={deviceLabel}
      width="w-[400px]"
      portal
      closable={!updating}
      clickOverlayToClose={false}
      onClose={onClose}
      footer={
        <>
          <button onClick={onClose} disabled={updating}
            className="px-3 py-1.5 text-xs bg-gray-100 text-gray-700 rounded hover:bg-gray-200 disabled:opacity-50">
            {t('button.cancel')}
          </button>
          <button onClick={() => void handleConfirm()} disabled={updating}
            className="flex items-center gap-1.5 px-3 py-1.5 text-xs font-medium text-white bg-blue-600 rounded hover:bg-blue-700 disabled:opacity-50">
            {updating && <RefreshCw size={12} className="animate-spin" />}
            {updating ? t('payment:vpn.updating') : t('payment:vpn.confirmUpdate')}
          </button>
        </>
      }
    >
      <div className="space-y-3">
        <p className="text-xs text-gray-500 leading-relaxed">{t('payment:vpn.dialogDesc')}</p>
        <div className="bg-gray-50 rounded-lg px-3 py-2 space-y-1.5">
          <div className="flex items-center justify-between text-xs">
            <span className="text-gray-500">{t('payment:vpn.currentVersion')}</span>
            <span className="font-medium text-amber-600">{versionText(warning.current)}</span>
          </div>
          <div className="flex items-center justify-between text-xs">
            <span className="text-gray-500">{t('payment:vpn.latestVersion')}</span>
            <span className="font-medium text-gray-700">{versionText(warning.latest)}</span>
          </div>
        </div>
        {error && <div className="text-xs text-red-500 bg-red-50 rounded-lg px-3 py-2 break-all">{error}</div>}
      </div>
    </Modal>
  )
}
