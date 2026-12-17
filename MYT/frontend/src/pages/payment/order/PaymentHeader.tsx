// 授权页顶部区（参照云机续费平台参考图）：
// 上半部 = 大标题「云机续费」+ 副标题 + 右侧「订单记录 / 刷新设备」；
// 下半部 = 已选统计条（搜索框 + 已选 N 台 + 全选全部 / 清空全部）。
import { useTranslation } from 'react-i18next'
import { Search, RefreshCw, ReceiptText } from 'lucide-react'

interface Props {
  search: string
  onSearchChange: (v: string) => void
  selectedCount: number
  /** 参与统计的设备总数（搜索过滤后），用于「已选 N/total 台」 */
  totalCount: number
  boundCount: number
  loading: boolean
  onSelectAll: () => void
  onClearAll: () => void
  onRefresh: () => void
  onShowOrders: () => void
}

export function PaymentHeader({ search, onSearchChange, selectedCount, totalCount, boundCount, loading, onSelectAll, onClearAll, onRefresh, onShowOrders }: Props) {
  const { t } = useTranslation()
  const canSelect = boundCount > 0 && !loading
  return (
    <>
      {/* 顶部说明区 */}
      <div className="shrink-0 px-6 pt-4 pb-3 flex items-start justify-between bg-white/60 backdrop-blur-sm border-b border-gray-100">
        <div>
          <h1 className="text-lg font-bold text-gray-800">{t('payment:page.title')}</h1>
          <p className="text-xs text-gray-400 mt-0.5">{t('payment:page.subtitle')}</p>
        </div>
        <div className="flex items-center gap-2.5">
          <button onClick={onShowOrders}
            className="flex items-center gap-1.5 px-3 py-1.5 text-xs text-gray-500 bg-white border border-gray-200 rounded-lg hover:text-blue-500 hover:border-blue-300 transition-colors">
            <ReceiptText size={13} /> {t('payment:orders.title')}
          </button>
          <button onClick={onRefresh} disabled={loading}
            className="flex items-center gap-1.5 px-3 py-1.5 text-xs text-gray-500 bg-white border border-gray-200 rounded-lg hover:text-blue-500 hover:border-blue-300 disabled:opacity-40 transition-colors">
            <RefreshCw size={13} className={loading ? 'animate-spin' : ''} /> {t('button.refresh')}
          </button>
        </div>
      </div>

      {/* 已选统计条 */}
      <div className="shrink-0 px-5 py-3 flex items-center gap-3">
        <div className="relative flex-1">
          <Search size={15} className="absolute left-3.5 top-1/2 -translate-y-1/2 text-gray-400" />
          <input value={search} onChange={e => onSearchChange(e.target.value)} placeholder={t('payment:searchPlaceholder')}
            className="w-full pl-10 pr-3 py-2.5 text-xs border border-gray-200 rounded-xl bg-white focus:outline-none focus:border-blue-300 placeholder:text-gray-300 transition-colors" />
        </div>
        <span className="text-xs text-gray-600 shrink-0">{t('payment:selectedCountBar', { count: selectedCount, total: totalCount })}</span>
        <button onClick={onSelectAll} disabled={!canSelect}
          className="text-xs text-blue-500 hover:text-blue-600 disabled:text-gray-300 shrink-0 transition-colors">
          {t('payment:selectAllAll')}
        </button>
        <button onClick={onClearAll} disabled={selectedCount === 0}
          className="text-xs text-gray-500 hover:text-red-500 disabled:text-gray-300 shrink-0 transition-colors">
          {t('payment:clearAllAll')}
        </button>
      </div>
    </>
  )
}
