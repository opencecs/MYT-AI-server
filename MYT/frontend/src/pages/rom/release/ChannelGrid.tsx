// 发布通道网格（通道卡片选择）。

import { useTranslation } from 'react-i18next'
import { ArrowRight, CheckCircle2, Layers, RefreshCw, Settings2, Smartphone, Sparkles } from 'lucide-react'
import type { ReleaseChannel } from '../../../api/releaseApi'
import { romVersionDiffers } from '../lists/romInstalled'
import type { RomInstalledEntry } from '../lists/romInstalled'

interface Props {
  channels: ReleaseChannel[]
  /** 选中的通道 slug（高亮） */
  activeSlug: string
  /** 各通道的已装记录索引（channelSlug → 最近一条记录；由父层传入避免重复扫 localStorage） */
  installedIndex: Record<string, RomInstalledEntry>
  /** 发布站 base URL（拼通道封面图绝对地址；空 = noBase 未配置） */
  base: string
  /** 发布站未配置 → 显示设置引导 */
  noBase: boolean
  onSelect: (slug: string) => void
  onOpenSettings: () => void
}

/**
 * 在线镜像通道卡片网格（在线镜像 tab 的一级视图）。
 */
export default function ChannelGrid({ channels, activeSlug, installedIndex, base, noBase, onSelect, onOpenSettings }: Props) {
  const { t } = useTranslation()

  if (noBase) {
    return (
      <div className="flex flex-col items-center justify-center gap-3 py-16 text-center px-8 rounded-2xl border border-dashed border-slate-200 bg-white/70">
        <div className="w-11 h-11 rounded-xl bg-slate-100 flex items-center justify-center text-slate-400">
          <Settings2 size={20} />
        </div>
        <div className="text-sm font-medium text-slate-700">{t('rom:release.noBase')}</div>
        <button
          onClick={onOpenSettings}
          className="px-3.5 py-1.5 rounded-lg bg-blue-600 hover:bg-blue-700 text-white text-xs font-medium shadow-sm transition-colors cursor-pointer"
        >
          {t('rom:tabs.goSettings')}
        </button>
      </div>
    )
  }

  if (channels.length === 0) {
    return (
      <div className="flex flex-col items-center justify-center gap-2 py-16 text-center rounded-2xl border border-dashed border-slate-200 bg-white/70">
        <Layers size={20} className="text-slate-300" />
        <div className="text-sm text-slate-400">{t('rom:release.noChannels')}</div>
      </div>
    )
  }

  return (
    <div className="grid grid-cols-[repeat(auto-fill,minmax(248px,1fr))] gap-3.5 pb-2">
      {channels.map(ch => {
        const installed = installedIndex[ch.slug]
        const updatable = !!installed && romVersionDiffers(installed.version, ch.latestVer)
        const upToDate = !!installed && !updatable
        const selected = activeSlug === ch.slug
        return (
          <button
            key={ch.slug}
            onClick={() => onSelect(ch.slug)}
            className={`group text-left rounded-2xl border bg-white overflow-hidden cursor-pointer transition-all duration-200 hover:-translate-y-0.5 hover:shadow-[0_8px_20px_-6px_rgba(15,23,42,0.10)] ${
              selected
                ? 'border-blue-400 ring-2 ring-blue-100 shadow-sm'
                : 'border-slate-200/85 hover:border-blue-300/80 shadow-[0_1px_2px_rgba(15,23,42,0.03)]'
            }`}
          >
            {/* 封面区 */}
            <div className="relative h-28 overflow-hidden bg-gradient-to-br from-slate-800 via-slate-900 to-blue-950">
              {ch.cover ? (
                <>
                  <img
                    src={`${base}${ch.cover}`}
                    alt=""
                    className="absolute inset-0 w-full h-full object-cover transition-transform duration-300 group-hover:scale-[1.03]"
                    loading="lazy"
                  />
                  <div className="absolute inset-0 bg-gradient-to-t from-slate-950/65 via-slate-950/15 to-transparent" />
                </>
              ) : (
                <>
                  <div
                    className="absolute inset-0 opacity-20"
                    style={{
                      backgroundImage: 'radial-gradient(rgba(148,163,184,0.45) 1px, transparent 1px)',
                      backgroundSize: '14px 14px',
                    }}
                  />
                  <div className="absolute -right-6 -top-6 w-28 h-28 rounded-full bg-blue-500/20 blur-2xl" />
                  <div className="absolute inset-0 flex items-center justify-center">
                    <span className="text-2xl font-bold tracking-tight text-white/15 select-none uppercase">
                      {ch.family || ch.slug}
                    </span>
                  </div>
                </>
              )}

              {/* 左下角系统/家族标签 */}
              <div className="absolute bottom-2.5 left-3 flex items-center gap-1.5">
                {ch.family && (
                  <span className="inline-flex items-center px-2 py-0.5 rounded-md bg-white/15 backdrop-blur-md border border-white/20 text-[10px] font-medium text-white">
                    {ch.family}
                  </span>
                )}
                {ch.android && (
                  <span className="inline-flex items-center gap-1 px-2 py-0.5 rounded-md bg-blue-500/30 backdrop-blur-md border border-blue-300/30 text-[10px] font-medium text-blue-50">
                    <Smartphone size={10} />
                    Android {ch.android}
                  </span>
                )}
              </div>

              {/* 右上角状态徽标 */}
              {updatable ? (
                <span className="absolute top-2.5 right-2.5 inline-flex items-center gap-1 px-2 py-0.5 rounded-full bg-amber-500 text-white text-[10px] font-medium shadow-sm">
                  <Sparkles size={10} />
                  {t('rom:release.updatable')}
                </span>
              ) : upToDate ? (
                <span className="absolute top-2.5 right-2.5 inline-flex items-center gap-1 px-2 py-0.5 rounded-full bg-emerald-500/90 backdrop-blur-sm text-white text-[10px] font-medium shadow-sm">
                  <CheckCircle2 size={10} />
                  {t('rom:release.installed')}
                </span>
              ) : null}
            </div>

            {/* 信息区 */}
            <div className="p-3.5">
              <div className="flex items-center justify-between gap-2">
                <span className="text-[14px] font-semibold text-slate-900 truncate tracking-[-0.01em] group-hover:text-blue-600 transition-colors">
                  {ch.name || ch.slug}
                </span>
                <ArrowRight
                  size={14}
                  className="shrink-0 text-slate-300 group-hover:text-blue-500 group-hover:translate-x-0.5 transition-all"
                />
              </div>

              <div className="mt-2.5 pt-2.5 border-t border-slate-100 flex items-center justify-between gap-2 text-[11px]">
                <span className="text-slate-400 truncate">
                  {t('rom:release.latestVer')}{' '}
                  <span className="font-mono font-medium text-slate-700 ml-0.5">
                    {ch.latestVer ? `v${ch.latestVer.replace(/^v/i, '')}` : '—'}
                  </span>
                </span>
                {installed?.version && (
                  <span className="text-[10px] font-mono text-slate-400 shrink-0">
                    已装 v{installed.version.replace(/^v/i, '')}
                  </span>
                )}
              </div>
            </div>
          </button>
        )
      })}
    </div>
  )
}

/** installedIndex 构建工具：全部已装记录按 channelSlug 取最近一条（仅 release 来源——upload 不参与版本比较） */
export function buildInstalledIndex(records: RomInstalledEntry[]): Record<string, RomInstalledEntry> {
  const idx: Record<string, RomInstalledEntry> = {}
  for (const r of records) {
    if (r.source !== 'release' || !r.channelSlug) continue
    const prev = idx[r.channelSlug]
    if (!prev || prev.installedAt < r.installedAt) idx[r.channelSlug] = r
  }
  return idx
}

/** 通道网格上方的标题行（通道数 + 刷新） */
export function ChannelGridHeader({ count, onRefresh, refreshing = false }: {
  count: number
  onRefresh: () => void
  refreshing?: boolean
}) {
  const { t } = useTranslation()
  return (
    <div className="flex items-center justify-between">
      <div className="flex items-center gap-2">
        <span className="text-xs font-semibold text-slate-700">在线 ROM 通道</span>
        <span className="text-[11px] px-2 py-0.5 rounded-full bg-slate-200/70 text-slate-600 font-medium">
          {t('rom:tabs.releaseChannelCount', { count })}
        </span>
      </div>
      <button
        onClick={onRefresh}
        disabled={refreshing}
        className="inline-flex items-center gap-1.5 px-2.5 py-1 rounded-lg border border-slate-200 bg-white hover:bg-slate-50 hover:border-slate-300 text-[11px] font-medium text-slate-600 cursor-pointer disabled:opacity-50 disabled:cursor-not-allowed transition-colors"
        title={t('rom:refresh')}
      >
        <RefreshCw size={12} className={refreshing ? 'animate-spin' : ''} />
        {t('rom:refresh')}
      </button>
    </div>
  )
}
