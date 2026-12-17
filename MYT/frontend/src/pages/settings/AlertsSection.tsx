// 设置页「警告」分组（MCP 服务同款）：折叠头部行 + 展开区分项开关。
// 总开关关闭 = 所有设备告警不提示；展开后逐项启停（默认全开）。

import { useState } from 'react'
import { useTranslation } from 'react-i18next'
import Switch from '../../components/ui/Switch'
import { showToast } from '../../components/ui/Toast'
import {
  useAlertsMaster, useAlertFilters, type AlertKey,
} from '../../hooks/device/useAlertFilters'

/**
 * 强制警告行（最前，无开关）：影响使用的基础告警，总开关开启即恒提示。
 */
const FORCE_ROWS: { key: AlertKey; labelKey: string; descKey: string }[] = [
  { key: 'unbound', labelKey: 'settings:alertUnbound', descKey: 'settings:alertUnboundDesc' },
  { key: 'disk', labelKey: 'settings:alertDisk', descKey: 'settings:alertDiskDesc' },
]

/** 可关闭分项行：绑定类 → SDK 类 → 远控插件 */
const ALERT_ROWS: { key: AlertKey; labelKey: string; descKey: string }[] = [
  { key: 'boundByOther', labelKey: 'settings:alertBoundByOther', descKey: 'settings:alertBoundByOtherDesc' },
  { key: 'sdkUnreachable', labelKey: 'settings:alertSdkUnreachable', descKey: 'settings:alertSdkUnreachableDesc' },
  { key: 'badSdk', labelKey: 'settings:alertBadSdk', descKey: 'settings:alertBadSdkDesc' },
  { key: 'vpnOutdated', labelKey: 'settings:alertVpnOutdated', descKey: 'settings:alertVpnOutdatedDesc' },
]

/** 「警告」设置组：只有开启的告警项才会在设备列表/侧栏提示。 */
function AlertsSection() {
  const { t } = useTranslation()
  const [enabled, setMaster] = useAlertsMaster()
  const [filters, setFilter] = useAlertFilters()
  // 详情折叠：默认收起只留一行摘要（与 MCP 服务区块同款布局）
  const [expanded, setExpanded] = useState(false)

  const enabledCount = ALERT_ROWS.filter(r => filters[r.key]).length

  return (
    <div className="space-y-2 flex flex-col">
      <h3 className="text-xs font-semibold text-gray-500 uppercase tracking-wider">{t('settings:alerts')}</h3>
      <div className="bg-gray-50 rounded-lg p-3 space-y-2">
        {/* 头部一行：标题 + 状态摘要（N/6 项启用）+ 总开关 + 展开箭头 */}
        <button
          type="button"
          onClick={() => setExpanded(v => !v)}
          className="w-full flex items-center justify-between gap-2 cursor-pointer text-left group"
        >
          <div className="min-w-0 flex items-center gap-1.5">
            <span className="text-xs text-gray-600 shrink-0">{t('settings:alerts')}</span>
            <span className="text-[10px] text-gray-400 truncate">
              {enabled ? t('settings:alertsEnabledCount', { count: enabledCount, total: ALERT_ROWS.length }) : t('settings:alertsDisabledShort')}
            </span>
          </div>
          <div className="flex items-center gap-2 shrink-0">
            <div onClick={e => e.stopPropagation()}>
              <Switch checked={enabled} onChange={setMaster} />
            </div>
            <svg
              width="10"
              height="10"
              viewBox="0 0 10 10"
              fill="none"
              stroke="currentColor"
              strokeWidth="1.5"
              strokeLinecap="round"
              className={`text-gray-400 transition-transform ${expanded ? 'rotate-180' : ''}`}
            >
              <polyline points="2,4 5,7 8,4" />
            </svg>
          </div>
        </button>

        {/* 展开区：说明 + 强制警告（恒提示，任何开关不控制）+ 可关闭分项开关（总开关关闭时置灰） */}
        {expanded && (
          <>
            <div className="text-[10px] text-gray-400">{t('settings:alertsDesc')}</div>
            {FORCE_ROWS.map(row => (
              <div key={row.key} className="flex items-center justify-between">
                <div className="min-w-0">
                  <div className="text-xs text-gray-600 flex items-center gap-1.5">
                    {t(row.labelKey)}
                    <span className="text-[9px] text-amber-600 bg-amber-50 px-1 rounded">{t('settings:alertForced')}</span>
                  </div>
                  <div className="text-[10px] text-gray-400">{t(row.descKey)}</div>
                </div>
                {/* 强制警告：恒亮（连总开关也不控制），点击不切换而是 toast 说明 */}
                <div
                  className="cursor-not-allowed"
                  title={t('settings:alertForcedHint')}
                  onClick={() => showToast(t('settings:alertForcedHint'), 'warning')}
                >
                  <Switch checked onChange={() => {}} />
                </div>
              </div>
            ))}
            {ALERT_ROWS.map(row => (
              <div key={row.key} className={`flex items-center justify-between ${enabled ? '' : 'opacity-40'}`}>
                <div className="min-w-0">
                  <div className="text-xs text-gray-600">{t(row.labelKey)}</div>
                  <div className="text-[10px] text-gray-400">{t(row.descKey)}</div>
                </div>
                <Switch
                  checked={enabled && filters[row.key]}
                  onChange={(v: boolean) => setFilter(row.key, v)}
                  disabled={!enabled}
                />
              </div>
            ))}
          </>
        )}
      </div>
    </div>
  )
}

export default AlertsSection
