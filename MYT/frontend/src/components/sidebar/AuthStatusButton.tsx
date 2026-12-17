import { useState, useEffect, useRef, useCallback } from 'react'
import { useTranslation } from 'react-i18next'
import { UserRound, LogOut, RefreshCw, UserX, Globe, Smartphone, X } from 'lucide-react'
import QRCode from 'qrcode'
import { Browser } from '@wailsio/runtime'
import { useAuth } from '../../hooks/useAuth'
import { useModalEnter, animateModalOut } from '../../hooks/ui/anim/useModalAnimation'
import { useDeployMode } from '../../hooks/ui/useDeployMode'
import * as AuthService from '../../../bindings/github.com/moyunteng/myt/services/paymentauth/authservicewrapper'
import { CancelAccountDialog } from '../auth/CancelAccountDialog'
import { showToast } from '../ui/Toast'

/** 远控网站入口 */
const REMOTE_SITE_URL = 'https://agent.opencecs.com/'
/** 远控 APP（Android）下载链接，用于二维码 */
const REMOTE_APP_URL =
  'https://mirror.opencecs.com/f/doc/PC%E5%AE%A2%E6%88%B7%E7%AB%AF/android/app-arm64-v8a-release.apk'

/** 远控 APP 下载二维码弹窗（从用户卡片打开） */
function RemoteAppQrModal({ onClose }: { onClose: () => void }) {
  const { t } = useTranslation()
  const rootRef = useRef<HTMLDivElement>(null)
  useModalEnter(rootRef)
  const [qrDataUrl, setQrDataUrl] = useState('')

  useEffect(() => {
    QRCode.toDataURL(REMOTE_APP_URL, { width: 200, margin: 2, color: { dark: '#000000', light: '#ffffff' } })
      .then(setQrDataUrl)
      .catch(err => console.error('Failed to generate QR code:', err))
  }, [])

  return (
    <div className="fixed inset-0 z-50 flex items-center justify-center bg-black/40 modal-overlay" ref={rootRef} onClick={onClose}>
      <div className="bg-white rounded-xl shadow-2xl w-[320px] max-w-[calc(100vw-32px)] modal-content" onClick={e => e.stopPropagation()}>
        <div className="flex items-center justify-between px-5 py-3 border-b border-gray-100">
          <h3 className="text-sm font-semibold text-gray-700">{t('userMenu.remoteApp')}</h3>
          <button onClick={onClose} className="text-gray-400 hover:text-gray-600 text-lg leading-none">&times;</button>
        </div>
        <div className="flex flex-col items-center py-6 px-5">
          <p className="text-sm text-gray-600 mb-4 font-medium">{t('userMenu.scanToDownload')}</p>
          {qrDataUrl ? (
            <div className="p-4 bg-gray-50 rounded-lg">
              <img src={qrDataUrl} alt={t('userMenu.scanToDownload')} className="w-[200px] h-[200px]" />
            </div>
          ) : (
            <div className="w-[200px] h-[200px] flex items-center justify-center text-gray-400 text-xs">{t('status.loading')}</div>
          )}
          <p className="mt-4 text-xs text-gray-400 text-center">{t('userMenu.qrHint')}</p>
        </div>
        <div className="flex justify-end px-5 py-3 border-t border-gray-100">
          <button
            onClick={onClose}
            className="px-4 py-1.5 text-xs text-white bg-blue-500 rounded-lg hover:bg-blue-600"
          >
            {t('button.close')}
          </button>
        </div>
      </div>
    </div>
  )
}

/**
 * 导航栏登录状态按钮：放在"设置"按钮上方。
 * - 未登录：灰色小人 + "未登录"，点击弹出登录弹窗
 * - 已登录：蓝色小人头像，点击弹出用户信息弹窗（授权同步 / 退出登录）
 *
 * 授权同步推的是**当前登录账号**的 token（Go 侧 paymentSvc.GetToken），
 * 与后台每 60 秒的自动同步（包内硬编码账号）区分开：用户点这里 = 把我的授权同步给设备。
 */
export function AuthStatusButton({ horizontal = false }: { horizontal?: boolean }) {
  const { t } = useTranslation()
  const { loggedIn, username, logout, openLoginPrompt } = useAuth()
  const { refresh: refreshDeployMode } = useDeployMode()
  const [userMenuOpen, setUserMenuOpen] = useState(false)
  const [qrModalOpen, setQrModalOpen] = useState(false)
  const [syncing, setSyncing] = useState(false)
  const [cancelDialogOpen, setCancelDialogOpen] = useState(false)
  const userMenuRef = useRef<HTMLDivElement>(null)
  // 退场动画播放期间遮罩仍在，连点会重放动画并二次触发 onClosed——用 ref 标记防重入
  const closingRef = useRef(false)
  useModalEnter(userMenuRef)

  const openMenu = useCallback(() => {
    closingRef.current = false
    setUserMenuOpen(true)
  }, [])

  // 关闭必须走 gsap 退场（animateModalOut 播完才卸载），否则弹窗是"啪"地消失
  const closeMenu = useCallback(() => {
    if (closingRef.current) return
    closingRef.current = true
    animateModalOut(userMenuRef.current, () => setUserMenuOpen(false))
  }, [])

  const handleSyncAuth = useCallback(async () => {
    if (syncing) return
    setSyncing(true)
    try {
      const count = await AuthService.SyncNow()
      // UDP 无应答：count 只代表已发出，文案不承诺"设备已生效"
      if (count > 0) showToast(t('authSync.sent', { count }), 'success')
      else showToast(t('authSync.noDevice'), 'warning')
    } catch (err) {
      showToast(String(err), 'error')
    } finally {
      setSyncing(false)
    }
  }, [syncing, t])

  const handleLogout = async () => {
    await logout()
    setUserMenuOpen(false)
    // 后端已自动切回本地模式，同步前端部署模式状态
    refreshDeployMode()
  }

  if (!loggedIn) {
    if (horizontal) {
      return (
        <button
          onClick={() => openLoginPrompt()}
          className="h-6 px-2 flex items-center text-[11px] rounded transition-colors cursor-pointer gap-1 text-gray-400 hover:text-gray-600 hover:bg-gray-200"
          title={t('payment:login.loginBtn')}
        >
          <UserRound size={13} />
          <span>{t('nav.notLoggedIn')}</span>
        </button>
      )
    }
    return (
      <>
        <button
          onClick={() => openLoginPrompt()}
          className="w-[60px] py-2.5 rounded-lg text-xs flex flex-col items-center gap-0.5 mt-1 cursor-pointer transition-colors duration-150 text-gray-400 hover:bg-gray-100 hover:text-gray-600"
          title={t('payment:login.loginBtn')}
        >
          <UserRound size={18} />
          <span>{t('nav.notLoggedIn')}</span>
        </button>
      </>
    )
  }

  // 按钮形态二选一（顶栏横向 / 竖导航竖排），弹窗共享一份
  const button = horizontal ? (
    <button
      onClick={openMenu}
      className="h-6 px-2 flex items-center text-[11px] rounded transition-colors cursor-pointer gap-1 text-blue-500 hover:bg-blue-50"
      title={username}
    >
      <UserRound size={13} />
      <span className="max-w-[80px] truncate">{t('nav.loggedIn')}</span>
    </button>
  ) : (
    <button
      onClick={openMenu}
      className="w-[60px] py-2.5 rounded-lg text-xs flex flex-col items-center gap-0.5 mt-1 cursor-pointer transition-colors duration-150 hover:bg-blue-50"
      title={username}
    >
      <UserRound size={18} className="text-blue-500" />
      <span className="text-blue-500">{t('nav.loggedIn')}</span>
    </button>
  )

  return (
    <>
      {button}
      {userMenuOpen && (
        <div ref={userMenuRef} className="fixed inset-0 z-50 flex items-center justify-center bg-black/30 backdrop-blur-sm modal-overlay"
          onClick={closeMenu}>
          <div className="bg-white rounded-3xl shadow-2xl w-[340px] p-6 modal-content relative" onClick={e => e.stopPropagation()}>
            <button
              onClick={closeMenu}
              className="absolute top-3 right-3 w-7 h-7 flex items-center justify-center rounded-full text-gray-400 hover:text-gray-600 hover:bg-gray-100 transition-colors"
              aria-label={t('button.close')}
            >
              <X size={16} />
            </button>
            <div className="flex flex-col items-center mb-5">
              <div className="w-14 h-14 rounded-full bg-gradient-to-br from-blue-400 to-blue-600 flex items-center justify-center shadow-lg shadow-blue-200/50 mb-3">
                <UserRound size={26} className="text-white" />
              </div>
              <div className="text-base font-semibold text-gray-800">{username || '—'}</div>
              <div className="text-xs text-green-500 mt-1 flex items-center gap-1">
                <span className="w-1.5 h-1.5 rounded-full bg-green-500" /> {t('nav.loggedIn')}
              </div>
            </div>
            {/* 新入口：远控网站 / 远控APP 并排半宽按钮 */}
            <div className="flex gap-2 mb-2">
              <button
                onClick={() => Browser.OpenURL(REMOTE_SITE_URL)}
                className="flex-1 flex items-center justify-center gap-2 py-2.5 text-sm text-gray-700 bg-white border border-gray-200 rounded-xl hover:bg-gray-50 hover:border-gray-300 transition-colors cursor-pointer"
              >
                <Globe size={16} className="text-gray-500" /> {t('userMenu.remoteSite')}
              </button>
              <button
                onClick={() => setQrModalOpen(true)}
                className="flex-1 flex items-center justify-center gap-2 py-2.5 text-sm text-gray-700 bg-white border border-gray-200 rounded-xl hover:bg-gray-50 hover:border-gray-300 transition-colors cursor-pointer"
              >
                <Smartphone size={16} className="text-gray-500" /> {t('userMenu.remoteApp')}
              </button>
            </div>
            <button
              onClick={handleSyncAuth}
              disabled={syncing}
              title={t('authSync.hint')}
              className="w-full flex items-center justify-center gap-2 py-2.5 text-sm text-blue-600 bg-blue-50 rounded-xl hover:bg-blue-100 transition-colors disabled:opacity-50 mb-2"
            >
              <RefreshCw size={16} className={syncing ? 'animate-spin' : ''} />
              {syncing ? t('authSync.syncing') : t('authSync.button')}
            </button>
            <button
              onClick={handleLogout}
              className="w-full flex items-center justify-center gap-2 py-2.5 text-sm text-red-500 bg-red-50 rounded-xl hover:bg-red-100 transition-colors"
            >
              <LogOut size={16} /> {t('button.logout')}
            </button>
            <button
              onClick={() => setCancelDialogOpen(true)}
              title={t('cancelAccount.hint')}
              className="w-full flex items-center justify-center gap-2 py-2.5 text-xs text-red-400 hover:text-red-600 transition-colors"
            >
              <UserX size={14} /> {t('cancelAccount.menuItem')}
            </button>
          </div>
        </div>
      )}
      {qrModalOpen && <RemoteAppQrModal onClose={() => setQrModalOpen(false)} />}
      {cancelDialogOpen && (
        <CancelAccountDialog
          username={username}
          onClose={() => setCancelDialogOpen(false)}
          onSuccess={() => {
            // 后端已切回本地模式，同步前端部署模式状态
            refreshDeployMode()
            setUserMenuOpen(false)
          }}
        />
      )}
    </>
  )
}
