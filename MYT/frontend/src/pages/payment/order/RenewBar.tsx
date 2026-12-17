// 底部固定操作区（参照云机续费平台参考图，白卡片整宽常驻）：
// 左 = 所选坑位 N 个 + 续费天数下拉；右 = 合计 ¥X（红色大字）紧贴确认续费大按钮。
// 合计实算 = 所选套餐单价 × 台数（天数在底栏选，弹窗不再重复选天数）。
import { useTranslation } from 'react-i18next'
import { ChevronDown } from 'lucide-react'
import { PackageItem } from '../types'

interface Props {
  count: number
  packages: PackageItem[]
  /** 选中的套餐 id（天数与套餐一一对应），空 = 未选 */
  selectedPkgId: string
  onPkgChange: (pkgId: string) => void
  /** 合计金额字符串（已 toFixed(2)）：选中套餐单价 × 台数 */
  total: string
  loading: boolean
  onRenew: () => void
}

export function RenewBar({ count, packages, selectedPkgId, onPkgChange, total, loading, onRenew }: Props) {
  const { t } = useTranslation()
  const sorted = [...packages].sort((a, b) => (parseFloat(a.day) || 0) - (parseFloat(b.day) || 0))

  return (
    <div className="shrink-0 bg-white border-t border-gray-100 px-6 py-3.5 flex items-center gap-4 shadow-[0_-2px_12px_rgba(0,0,0,0.04)]">
      <div className="flex items-baseline gap-1.5 shrink-0">
        <span className="text-sm text-gray-600">{t('payment:selectedDevicesLabel')}</span>
        <span className="text-xl font-bold text-gray-800">{count}</span>
        <span className="text-sm text-gray-600">{t('payment:deviceUnit')}</span>
      </div>
      {/* 续费天数下拉：选项=套餐按天数升序，label 与弹窗原下拉一致 */}
      <span className="text-xs text-gray-400 shrink-0">{t('payment:pkg.renewDays')}</span>
      <div className="relative shrink-0">
        <select value={selectedPkgId} disabled={loading || sorted.length === 0}
          onChange={e => onPkgChange(e.target.value)}
          className="appearance-none pl-3 pr-7 py-2 text-sm text-gray-700 bg-white border border-gray-200 rounded-lg
            focus:outline-none focus:border-blue-400 transition-colors disabled:opacity-50 cursor-pointer">
          {sorted.map(pkg => (
            <option key={pkg.id} value={pkg.id}>
              {t('payment:pkg.days', { days: pkg.day })}（¥{pkg.price}/{t('payment:pkg.perSlot')}）
            </option>
          ))}
        </select>
        <ChevronDown size={14} className="absolute right-2 top-1/2 -translate-y-1/2 text-gray-400 pointer-events-none" />
      </div>
      {/* 弹性空隙：合计紧贴按钮 */}
      <div className="flex-1" />
      <div className="flex items-center gap-4 shrink-0">
        <div className="flex items-baseline gap-2">
          <span className="text-sm text-gray-600">{t('payment:total')}</span>
          <span className="text-2xl font-bold text-red-500">&yen;{total}</span>
        </div>
        <button onClick={onRenew} disabled={count === 0 || loading}
          className="px-10 py-3 text-base font-medium text-white bg-gradient-to-r from-blue-500 to-blue-600 rounded-xl
            hover:from-blue-600 hover:to-blue-700 shadow-md shadow-blue-200/50 disabled:opacity-40 disabled:cursor-not-allowed transition-all">
          {t('payment:confirmRenew')}
        </button>
      </div>
    </div>
  )
}
