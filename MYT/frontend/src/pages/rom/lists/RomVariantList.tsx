// ROM 变体列表（已装/可装状态标识 + 三件套状态胶囊）。

import { useTranslation } from 'react-i18next'
import { AlertCircle, CheckCircle2, Download, HardDrive, Loader2, Trash2, Upload } from 'lucide-react'
import { formatBytes, type RomVariantRow } from '../romShared'

interface Props {
  /** 当前选中主机（删除操作按它执行） */
  host: string
  rows: RomVariantRow[]
  busyVariant: string
  /** 通道 slug → 封面图 URL（已装记录按 channelSlug 取，构建自在线镜像通道列表） */
  channelCovers: Record<string, string>
  onPull: (v: RomVariantRow) => void
  onUpload: (v: RomVariantRow) => void
  onDelete: (v: RomVariantRow) => void
}

/** 来源徽标（已装记录）：在线镜像下载 → 「已下载 v{version}」；本地上传 → 「本地上传」 */
function SourceBadge({ source, installedVersion }: { source: RomVariantRow['source']; installedVersion: string }) {
  const { t } = useTranslation()
  if (source === 'release') {
    return (
      <span className="text-[10px] font-medium px-2 py-0.5 rounded-md bg-indigo-50 text-indigo-700 border border-indigo-200/60 whitespace-nowrap">
        {t('rom:sourceRelease', { version: installedVersion })}
      </span>
    )
  }
  if (source === 'upload') {
    return (
      <span className="text-[10px] font-medium px-2 py-0.5 rounded-md bg-slate-100 text-slate-600 whitespace-nowrap">
        {t('rom:sourceUpload')}
      </span>
    )
  }
  return null
}

/** 行首标识：有通道封面显示 40px 圆角封面，无则回退状态图标块 */
function RowCover({ cover, ready, fallbackAlt }: { cover: string; ready: boolean; fallbackAlt: string }) {
  if (cover) {
    return (
      <img
        src={cover}
        alt=""
        loading="lazy"
        className="w-10 h-10 rounded-xl object-cover shrink-0 border border-slate-200/80 shadow-xs"
      />
    )
  }
  return (
    <div
      title={fallbackAlt}
      className={`w-10 h-10 rounded-xl flex items-center justify-center shrink-0 border ${
        ready
          ? 'bg-emerald-50/80 border-emerald-200/60 text-emerald-600'
          : 'bg-amber-50/80 border-amber-200/60 text-amber-600'
      }`}
    >
      <HardDrive size={18} />
    </div>
  )
}

/**
 * ROM 变体卡片列表：清晰展示变体名、就绪态、总体积、三件套状态胶囊与操作组。
 */
export default function RomVariantList({ rows, busyVariant, channelCovers, onPull, onUpload, onDelete }: Props) {
  const { t } = useTranslation()
  return (
    <div className="flex flex-col gap-2.5 pb-2">
      {rows.map(v => {
        const busy = busyVariant === v.variant
        const ready = v.ready && v.missing.length === 0
        return (
          <div
            key={v.variant}
            className="flex items-center gap-3.5 px-4 py-3 rounded-xl border border-slate-200/85 bg-white shadow-[0_1px_2px_rgba(15,23,42,0.03)] hover:border-slate-300/90 hover:shadow-sm transition-all"
          >
            {/* 左侧图标/封面 */}
            <RowCover
              cover={v.channelSlug ? channelCovers[v.channelSlug] ?? '' : ''}
              ready={ready}
              fallbackAlt={ready ? t('rom:status.ready') : t('rom:status.incomplete')}
            />

            {/* 中间信息：主行 + 三件套胶囊 */}
            <div className="min-w-0 flex-1">
              <div className="flex items-center gap-2 min-w-0 flex-wrap">
                <span className="text-[13px] font-semibold text-slate-900 truncate font-mono" title={v.variant}>
                  {v.variant}
                </span>
                <span className={`inline-flex items-center gap-1 text-[10px] font-medium px-2 py-0.5 rounded-full whitespace-nowrap ${
                  ready
                    ? 'bg-emerald-50 text-emerald-700 border border-emerald-200/60'
                    : 'bg-amber-50 text-amber-700 border border-amber-200/60'
                }`}>
                  {ready ? <CheckCircle2 size={10} /> : <AlertCircle size={10} />}
                  {ready ? t('rom:status.ready') : t('rom:status.incomplete')}
                </span>
                <SourceBadge source={v.source} installedVersion={v.installedVersion} />
                <span className="text-[11px] font-mono text-slate-400 shrink-0">
                  {formatBytes(v.totalSize)}
                </span>
              </div>

              {/* 三件套文件状态胶囊 */}
              <div className="flex items-center gap-1.5 mt-2 min-w-0 flex-wrap">
                {v.files.map(f => (
                  <span
                    key={f.name}
                    className={`inline-flex items-center gap-1 px-2 py-0.5 rounded-md text-[10px] font-mono border ${
                      f.ready
                        ? 'bg-slate-50 border-slate-200/70 text-slate-600'
                        : 'bg-amber-50/90 border-amber-200 text-amber-700'
                    }`}
                    title={f.ready ? `${f.name} (${formatBytes(f.size)})` : t('rom:fileMissing')}
                  >
                    {f.ready
                      ? <CheckCircle2 size={10} className="text-emerald-500 shrink-0" />
                      : <AlertCircle size={10} className="text-amber-500 shrink-0" />
                    }
                    <span>{f.name}</span>
                    {f.ready
                      ? <span className="text-slate-400">{formatBytes(f.size)}</span>
                      : <span className="font-sans text-amber-600">缺失</span>
                    }
                  </span>
                ))}
              </div>
            </div>

            {/* 右侧操作按钮组 */}
            <div className="flex items-center gap-1.5 shrink-0">
              <button
                onClick={() => onPull(v)}
                disabled={busy}
                className="inline-flex items-center gap-1 px-2.5 py-1.5 rounded-lg border border-blue-200/80 bg-blue-50/50 hover:bg-blue-50 text-blue-600 hover:text-blue-700 text-[11px] font-medium disabled:opacity-40 disabled:cursor-not-allowed transition-colors cursor-pointer"
                title={t('rom:download')}
              >
                <Download size={12} />
                {t('rom:download')}
              </button>
              <button
                onClick={() => onUpload(v)}
                disabled={busy}
                className="inline-flex items-center gap-1 px-2.5 py-1.5 rounded-lg border border-slate-200 bg-white hover:bg-slate-50 text-slate-600 hover:text-slate-800 text-[11px] font-medium disabled:opacity-40 disabled:cursor-not-allowed transition-colors cursor-pointer"
                title={t('rom:upload.title')}
              >
                <Upload size={12} />
                {t('rom:upload.entry')}
              </button>
              <button
                onClick={() => onDelete(v)}
                disabled={busy}
                className="inline-flex items-center gap-1 px-2.5 py-1.5 rounded-lg border border-rose-200/70 bg-white hover:bg-rose-50 text-rose-600 hover:text-rose-700 text-[11px] font-medium disabled:opacity-40 disabled:cursor-not-allowed transition-colors cursor-pointer"
                title={t('rom:delete')}
              >
                {busy ? <Loader2 size={12} className="animate-spin" /> : <Trash2 size={12} />}
                {t('rom:delete')}
              </button>
            </div>
          </div>
        )
      })}
    </div>
  )
}
