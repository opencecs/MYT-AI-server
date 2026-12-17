// 设备密码验证弹窗（侧栏设备卡片入口）。

import { useState } from 'react'
import { useTranslation } from 'react-i18next'
import * as DeviceDetailService from '../../../bindings/github.com/moyunteng/myt/services/devicesvc/devicedetailservicewrapper'
import { DeviceState } from '../../types/index'

interface Props {
  authTarget: DeviceState
  onClose: () => void
}

/**
 * 设备认证弹窗（从 DeviceSidebar.tsx 拆出）：设备卡片点锁图标后输入设备密码验证。
 * 状态（authPwd/authLoading/authError）与验证请求在本组件内自持。
 * 渲染与行为与原内联实现逐行等价。
 */
export function DeviceAuthModal({ authTarget, onClose }: Props) {
  const { t } = useTranslation()
  const [authPwd, setAuthPwd] = useState('')
  const [authLoading, setAuthLoading] = useState(false)
  const [authError, setAuthError] = useState('')

  const deviceLabel = authTarget.ip || authTarget.device_name || authTarget.device_id
  const handleVerifyAuth = async () => {
    if (!authPwd.trim()) return
    setAuthLoading(true); setAuthError('')
    try {
      const ok = await DeviceDetailService.VerifyDeviceAuth(authTarget.device_id, authTarget.ip, authPwd.trim())
      if (ok) { onClose() }
      else { setAuthError(t('auth.authFailed')) }
    } catch { setAuthError(t('auth.requestFailed')) }
    finally { setAuthLoading(false) }
  }

  return (
    <div className="fixed inset-0 bg-black/30 flex items-center justify-center z-50">
      <div className="bg-white rounded-2xl shadow-xl p-6 w-[320px] text-center" onClick={e => e.stopPropagation()}>
        <div className="w-12 h-12 rounded-full bg-gradient-to-br from-amber-400 to-orange-500 flex items-center justify-center mx-auto mb-4 shadow-lg shadow-amber-200/50">
          <svg width="24" height="24" viewBox="0 0 24 24" fill="none" stroke="white" strokeWidth="2" strokeLinecap="round" strokeLinejoin="round"><rect x="3" y="11" width="18" height="11" rx="2" ry="2"/><path d="M7 11V7a5 5 0 0 1 10 0v4"/></svg>
        </div>
        <div className="flex items-center justify-between mb-1">
          <div className="text-base font-semibold text-gray-700">{t('auth.title')}</div>
          <button onClick={onClose} aria-label={t('button.close')} className="text-gray-400 hover:text-gray-600 text-lg leading-none">&times;</button>
        </div>
        <div className="text-sm font-medium text-gray-800 bg-gray-50 rounded-lg px-3 py-2 mb-3 break-all">{deviceLabel}</div>
        {authError && <div className="text-[11px] text-red-500 bg-red-50 rounded-lg px-3 py-2 mb-3">{authError}</div>}
        <input type="password" value={authPwd} onChange={e => setAuthPwd(e.target.value)} onKeyDown={e => { if (e.key === 'Enter') handleVerifyAuth() }} placeholder={t('auth.enterPassword')} autoFocus
          className="w-full bg-gray-50 text-sm px-3 py-2 rounded-lg border border-gray-200 focus:border-amber-400 focus:outline-none mb-4" />
        <div className="flex gap-3">
          <button onClick={onClose} disabled={authLoading}
            className="flex-1 px-4 py-2 text-sm bg-gray-100 text-gray-600 rounded-lg hover:bg-gray-200 transition-colors disabled:opacity-50">{t('button.cancel')}</button>
          <button onClick={handleVerifyAuth} disabled={authLoading || !authPwd.trim()}
            className="flex-1 px-4 py-2 text-sm bg-gradient-to-r from-amber-500 to-orange-500 text-white rounded-lg hover:from-amber-600 hover:to-orange-600 transition-all shadow-md shadow-amber-200/50 disabled:opacity-50">{authLoading ? t('status.verifying') : t('button.confirm')}</button>
        </div>
      </div>
    </div>
  )
}
