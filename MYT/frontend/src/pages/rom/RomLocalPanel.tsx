// ROM 本地面板（本机已下载清单）。

import { useTranslation } from 'react-i18next'
import { HardDrive, Loader2 } from 'lucide-react'
import RomVariantList from './lists/RomVariantList'

interface Props {
  host: string
  rows: import('./romShared').RomVariantRow[]
  loading: boolean
  error: string
  searchKw: string
  root: string
  busyVariant: string
  /** 通道 slug → 封面图 URL（透传 RomVariantList 行首封面用） */
  channelCovers: Record<string, string>
  onPull: (v: import('./romShared').RomVariantRow) => void
  onUpload: (v: import('./romShared').RomVariantRow) => void
  onDelete: (v: import('./romShared').RomVariantRow) => void
}

/** 「本机镜像」tab 的列表区 */
export default function RomLocalPanel({
  host, rows, loading, error, searchKw, busyVariant, channelCovers, onPull, onUpload, onDelete,
}: Props) {
  const { t } = useTranslation()
  return (
    <div className="flex-1 overflow-auto min-h-0 pr-0.5">
      {error && (
        <div className="mb-3 px-3.5 py-2.5 rounded-xl border border-red-200/80 bg-red-50/80 text-xs text-red-600">
          {t('rom:loadFailed', { message: error })}
        </div>
      )}
      {loading ? (
        <div className="flex items-center justify-center py-16 text-slate-400 text-sm gap-2 rounded-2xl border border-slate-200/70 bg-white">
          <Loader2 size={16} className="animate-spin text-blue-500" />
          {t('rom:loading')}
        </div>
      ) : rows.length === 0 ? (
        <div className="flex flex-col items-center justify-center py-16 gap-2 text-center px-8 rounded-2xl border border-dashed border-slate-200 bg-white/70">
          <div className="w-11 h-11 rounded-xl bg-slate-100 flex items-center justify-center text-slate-400">
            <HardDrive size={20} />
          </div>
          <div className="text-sm font-medium text-slate-700">
            {searchKw ? t('rom:noMatch') : t('rom:emptyTitle')}
          </div>
          {!searchKw && (
            <div className="text-xs text-slate-400 max-w-md leading-relaxed">{t('rom:emptyHint')}</div>
          )}
        </div>
      ) : (
        <RomVariantList
          host={host}
          rows={rows}
          busyVariant={busyVariant}
          channelCovers={channelCovers}
          onPull={onPull}
          onUpload={onUpload}
          onDelete={onDelete}
        />
      )}
    </div>
  )
}
