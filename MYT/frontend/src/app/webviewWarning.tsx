// WebView2 Runtime 过旧警告条（全局，窗口顶部、自绘标题栏下方）。
//
// 背景：Tailwind v4 硬性要求 Chromium ≥111（oklch/@property 无回退），WebView2
// Runtime 过旧时界面样式大面积失效——但不阻塞使用，警告条即为此场景设计。
//
// 提示策略：每次启动都检测；TooOld/未装时显示，用户可关闭（会话内不再显示）；
// 勾选「不再提示」写 localStorage 永久记住（过旧是持续风险，默认每次启动提示，
// 用户明确表达意愿后才静默）。设置页 AboutSection 常显版本与状态，供客服指导。

import { useEffect, useState } from 'react'
import { Browser } from '@wailsio/runtime'
import * as AppService from '../../bindings/github.com/moyunteng/myt/appservice'
import { useTranslation } from 'react-i18next'

/** localStorage key：「不再提示」永久标记。 */
const WEBVIEW_DISMISS_KEY = 'webview-version-dismissed'

/** WebView2 Runtime 下载页（官方 Evergreen 引导安装/升级）。 */
export const WEBVIEW_DOWNLOAD_URL = 'https://developer.microsoft.com/microsoft-edge/webview2/'

/** 启动检测结果（App 启动 effect 填充，警告条与设置页共用）。 */
export interface WebviewCheckResult {
  version: string
  installed: boolean
  tooOld: boolean
}

/**
 * 启动时调用一次：返回检测结果并读取「不再提示」标记。
 * 一次 IPC，App 与设置页通过 props/状态共享，不重复调用。
 */
export function useWebviewVersionCheck(): { info: WebviewCheckResult | null; dismissed: boolean; dismiss: (permanent: boolean) => void } {
  const [info, setInfo] = useState<WebviewCheckResult | null>(null)
  const [dismissed, setDismissed] = useState(() => localStorage.getItem(WEBVIEW_DISMISS_KEY) === '1')

  useEffect(() => {
    let cancelled = false
    AppService.GetWebviewVersion().then((v) => {
      if (cancelled) return
      setInfo({ version: v.version ?? '', installed: v.installed ?? false, tooOld: v.tooOld ?? false })
    }).catch(() => { /* 检测失败 = 无法提示，静默 */ })
    return () => { cancelled = true }
  }, [])

  const dismiss = (permanent: boolean) => {
    if (permanent) localStorage.setItem(WEBVIEW_DISMISS_KEY, '1')
    setDismissed(true)
  }

  return { info, dismissed, dismiss }
}

/** 判定是否应显示警告条：未安装或过旧，且用户未关闭/未永久记住。 */
export function shouldShowWebviewWarning(info: WebviewCheckResult | null, dismissed: boolean): boolean {
  if (dismissed || !info) return false
  return !info.installed || info.tooOld
}

/** 全局顶部警告条（amber 底，标题栏下方，可关闭 + 不再提示勾选）。 */
export function WebviewWarningBar({ info, onDismiss }: { info: WebviewCheckResult; onDismiss: (permanent: boolean) => void }) {
  const { t } = useTranslation()
  const [dontAsk, setDontAsk] = useState(false)

  return (
    <div className="shrink-0 flex items-center gap-3 px-4 py-1.5 bg-amber-50 border-b border-amber-200 text-xs text-amber-800">
      <span className="text-amber-500 shrink-0">
        <svg width="14" height="14" viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="2" strokeLinecap="round" strokeLinejoin="round">
          <path d="M10.29 3.86L1.82 18a2 2 0 0 0 1.71 3h16.94a2 2 0 0 0 1.71-3L13.71 3.86a2 2 0 0 0-3.42 0z" />
          <line x1="12" y1="9" x2="12" y2="13" /><line x1="12" y1="17" x2="12.01" y2="17" />
        </svg>
      </span>
      <span className="flex-1 truncate">
        {info.installed
          ? t('settings:webviewTooOld', { version: info.version })
          : t('settings:webviewNotInstalled')}
      </span>
      <label className="flex items-center gap-1 text-[11px] text-amber-700 cursor-pointer shrink-0">
        <input type="checkbox" checked={dontAsk} onChange={e => setDontAsk(e.target.checked)} className="accent-amber-600" />
        {t('settings:webviewDontAsk')}
      </label>
      <button
        onClick={() => Browser.OpenURL(WEBVIEW_DOWNLOAD_URL)}
        className="px-2 py-0.5 rounded bg-amber-500 hover:bg-amber-600 text-white font-medium transition-colors cursor-pointer shrink-0"
      >
        {t('settings:webviewUpgrade')}
      </button>
      <button
        onClick={() => onDismiss(dontAsk)}
        aria-label={t('settings:webviewDismiss')}
        title={t('settings:webviewDismiss')}
        className="w-5 h-5 flex items-center justify-center text-amber-600 hover:text-amber-800 hover:bg-amber-100 rounded transition-colors cursor-pointer shrink-0"
      >
        &times;
      </button>
    </div>
  )
}
