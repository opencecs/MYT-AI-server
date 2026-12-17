import { useState } from 'react'
import { useTranslation } from 'react-i18next'
import { Download, CheckCircle2, Loader2, HardDrive, X, Rocket } from 'lucide-react'
import { formatFileSize, parseFirmwareName, type FirmwareItem } from '../../api/firmwareApi'
import type { DownloadState } from './useFirmwareDownloads'
import { useDeployMode } from '../../hooks/ui/useDeployMode'
import SegmentedControl from '../vpc/shared/SegmentedControl'

/**
 * 固件版本列表：按选中设备最终身份匹配的固件条目。
 * 当前设备已装版本标记「当前版本」徽标；点击条目**选定**目标固件（刷写用，
 * 受控 selectedFwId）；下载走 Go 侧拉包（CDN hotlink：WebView Referer 被 403，
 * 空 Referer 放行——window.open 不可用）：下载中显示进度条 + 可取消；
 * 已下载标记本地盘符徽标。
 *
 * 代际 Tab（纯渲染层）：列表顶部分段控件切换「v2 / v3 / 通用」（gen 空 → 通用，
 * 仅存在时渲染），一次只显示当前代际的固件卡片；Tab 标签带数量。默认选中由当前
 * 部署模式决定——v2 模式选 v2，其余模式选 v3；用户手动切换后保持手动选择，未手动
 * 切换时跟随模式。组内排序沿用数据源（build_time 降序）。选中/下载进度条在当前
 * Tab 内始终可见。
 */

/** 单个固件条目卡片（分组渲染抽出的渲染单元，避免组循环里重复整段 JSX） */
function FirmwareCard({
  fw,
  currentVersion,
  deviceGen,
  dlStates,
  cachedIds,
  selectedFwId,
  onSelect,
  onDownload,
  onCancelDownload,
}: {
  fw: FirmwareItem
  currentVersion: string
  deviceGen: string
  dlStates: Record<number, DownloadState>
  cachedIds: Set<number>
  selectedFwId: number | null
  onSelect: (fw: FirmwareItem) => void
  onDownload: (fw: FirmwareItem) => void
  onCancelDownload: (fwId: number) => void
}) {
  const { t } = useTranslation('firmware')
  // 归一化比对（trim+lower）：设备上报版本与发布站 version 大小写/空白可能有差异
  const isCurrent = !!currentVersion
    && fw.version.trim().toLowerCase() === currentVersion.trim().toLowerCase()
  const dl = dlStates[fw.id]
  const isDownloading = dl?.status === 'downloading'
  const isCached = cachedIds.has(fw.id)
  const isSelected = selectedFwId === fw.id
  const pct = dl && dl.bytesTotal > 0 ? Math.min(100, Math.round(dl.bytesDone / dl.bytesTotal * 100)) : 0
  // 固件代际徽标（v2/v3）+ 跨模式标注（固件代际 ≠ 设备当前代际且两者都已知）
  const fwGen = parseFirmwareName(fw.name, fw)?.gen ?? ''
  const isCrossMode = !!fwGen && !!deviceGen && fwGen !== deviceGen
  return (
    <div
      onClick={() => onSelect(fw)}
      className={`rounded-lg border p-3 transition-colors cursor-pointer ${
        isSelected
          ? 'border-blue-500 bg-blue-50 ring-1 ring-blue-400'
          : isCurrent ? 'border-blue-300 bg-blue-50/50' : 'border-gray-200 bg-white hover:border-gray-300'
      }`}
    >
      <div className="flex items-center gap-2">
        <span className="font-mono text-sm font-semibold text-gray-800">{fw.version}</span>
        {fwGen && (
          <span className={`text-[10.5px] px-1.5 py-px rounded-full font-medium ${
            isCrossMode ? 'text-amber-700 bg-amber-50' : 'text-gray-500 bg-gray-100'
          }`}>{fwGen.toUpperCase()}</span>
        )}
        {isCrossMode && (
          <span className="text-[10.5px] text-amber-700 bg-amber-50 px-1.5 py-px rounded-full">
            {t('list.crossModeBadge')}
          </span>
        )}
        {isSelected && (
          <span className="flex items-center gap-1 text-[10.5px] text-white bg-blue-500 px-1.5 py-px rounded-full">
            <Rocket size={11} />
            {t('list.targetBadge')}
          </span>
        )}
        {isCurrent && (
          <span className="flex items-center gap-1 text-[10.5px] text-blue-600 bg-blue-100 px-1.5 py-px rounded-full">
            <CheckCircle2 size={11} />
            {t('list.currentBadge')}
          </span>
        )}
        {isCached && !isDownloading && (
          <span className="flex items-center gap-1 text-[10.5px] text-gray-500 bg-gray-100 px-1.5 py-px rounded-full" title={t('list.cached')}>
            <HardDrive size={11} />
            {t('list.cached')}
          </span>
        )}
        <span className="text-[11px] text-gray-400">{fw.name}</span>
        <span className="ml-auto text-[11px] text-gray-400 tabular-nums">{formatFileSize(fw.file_size)}</span>
        {isDownloading ? (
          <button
            onClick={e => { e.stopPropagation(); onCancelDownload(fw.id) }}
            className="flex items-center gap-1 text-xs text-red-500 hover:text-red-600 cursor-pointer"
            title={t('list.cancelDownload')}
          >
            <X size={13} />
            {pct}%
          </button>
        ) : (
          <button
            onClick={e => { e.stopPropagation(); onDownload(fw) }}
            className="flex items-center gap-1 text-xs text-blue-600 hover:text-blue-700 cursor-pointer"
            title={isCached ? t('list.redownload') : fw.mirror_url}
          >
            <Download size={13} />
            {isCached ? t('list.redownload') : t('list.download')}
          </button>
        )}
      </div>
      {isDownloading && (
        <div className="mt-2">
          <div className="h-1.5 rounded-full bg-gray-100 overflow-hidden">
            <div
              className="h-full rounded-full bg-blue-500 transition-all duration-300"
              style={{ width: `${pct}%` }}
            />
          </div>
          <div className="mt-1 flex justify-between text-[10.5px] text-gray-400 tabular-nums">
            <span>{t('list.downloading')}</span>
            <span>{formatFileSize(dl?.bytesDone ?? 0)} / {formatFileSize(dl?.bytesTotal ?? fw.file_size)}</span>
          </div>
        </div>
      )}
      {dl?.status === 'error' && (
        <div className="mt-1.5 text-[11px] text-red-500 truncate" title={dl.error}>
          {t('list.downloadFailed')}：{dl.error}
        </div>
      )}
      {fw.changelog && (
        <div className="mt-1.5 text-xs text-gray-500 leading-relaxed whitespace-pre-wrap">
          <span className="text-gray-400">{t('list.changelog')}：</span>
          {fw.changelog}
        </div>
      )}
      {fw.build_time && (
        <div className="mt-1 text-[11px] text-gray-400">
          {t('list.buildAt')}：{fw.build_time}
        </div>
      )}
    </div>
  )
}

/** 代际分组键：v2 / v3 / gen 空 → 通用（unknown） */
type GenGroupKey = 'v2' | 'v3' | 'unknown'

interface GenGroup {
  key: GenGroupKey
  items: FirmwareItem[]
}

/**
 * 按固件代际分组：v2 / v3 / 通用（gen 空）。与列表条目徽标同源
 * （parseFirmwareName），分组不改变组内顺序（沿用数据源排序）。
 */
function groupByGen(firmwares: FirmwareItem[]): GenGroup[] {
  const groups: Record<GenGroupKey, FirmwareItem[]> = { v2: [], v3: [], unknown: [] }
  for (const fw of firmwares) {
    const gen = parseFirmwareName(fw.name, fw)?.gen ?? ''
    if (gen === 'v2') groups.v2.push(fw)
    else if (gen === 'v3') groups.v3.push(fw)
    else groups.unknown.push(fw)
  }
  const list: GenGroup[] = [
    { key: 'v2', items: groups.v2 },
    { key: 'v3', items: groups.v3 },
    { key: 'unknown', items: groups.unknown },
  ]
  return list.filter(g => g.items.length > 0)
}

export default function FirmwareVersionList({
  firmwares,
  currentVersion,
  deviceGen,
  loading,
  error,
  onRetry,
  onDownload,
  onCancelDownload,
  dlStates,
  cachedIds,
  selectedFwId,
  onSelect,
}: {
  firmwares: FirmwareItem[]
  currentVersion: string
  /** 设备当前代际（v2/v3；空串未知）——与固件代际不同的条目标「跨模式」 */
  deviceGen: string
  loading: boolean
  error: string
  onRetry: () => void
  onDownload: (fw: FirmwareItem) => void
  onCancelDownload: (fwId: number) => void
  dlStates: Record<number, DownloadState>
  cachedIds: Set<number>
  selectedFwId: number | null
  onSelect: (fw: FirmwareItem) => void
}) {
  const { t } = useTranslation('firmware')
  const { mode } = useDeployMode()
  // 当前选中的代际 Tab；null = 未手动切换（跟随部署模式默认）
  const [manualGen, setManualGen] = useState<GenGroupKey | null>(null)

  if (loading) {
    return (
      <div className="flex items-center justify-center gap-2 py-16 text-sm text-gray-400">
        <Loader2 size={16} className="animate-spin" />
        {t('list.loading')}
      </div>
    )
  }

  if (error) {
    return (
      <div className="flex flex-col items-center gap-2 py-16 text-sm">
        <span className="text-red-500">{t('list.loadFailed')}</span>
        <span className="text-xs text-gray-400 max-w-md truncate" title={error}>{error}</span>
        <button onClick={onRetry} className="text-xs text-blue-600 hover:text-blue-700 cursor-pointer">
          {t('common:button.retryFailed')}
        </button>
      </div>
    )
  }

  if (firmwares.length === 0) {
    return <div className="py-16 text-center text-sm text-gray-400">{t('list.empty', { gen: '' })}</div>
  }

  // 代际分组（不改变组内顺序，沿用数据源 build_time 降序）
  const genGroups = groupByGen(firmwares)

  // Tab 文案与徽标文案
  const genLabel = (key: GenGroupKey) =>
    t(key === 'v2' ? 'list.groupV2' : key === 'v3' ? 'list.groupV3' : 'list.groupGeneric')

  // 仅渲染实际有固件的代际 Tab（通用组只在存在 gen 为空的条目时出现）
  const tabOptions = genGroups.map(g => ({
    key: g.key,
    label: `${genLabel(g.key)} (${g.items.length})`,
  }))

  // 默认选中由部署模式决定：v2 模式 → v2，其余模式 → v3（v4 落 v3）。
  // 用户手动切换过则跟随手动选择；手动选中的 Tab 被数据刷新移除时回退默认。
  const defaultGen: GenGroupKey = mode === 'v2' ? 'v2' : 'v3'
  const activeGen = manualGen && genGroups.some(g => g.key === manualGen)
    ? manualGen
    : (genGroups.some(g => g.key === defaultGen) ? defaultGen : genGroups[0]?.key)
  const activeGroup = genGroups.find(g => g.key === activeGen)

  return (
    <div className="space-y-2.5">
      <div className="flex items-center justify-between">
        <div className="text-[11px] text-gray-400">{t('list.selectHint')}</div>
        {tabOptions.length > 1 && (
          <SegmentedControl<GenGroupKey>
            value={activeGen ?? tabOptions[0].key}
            options={tabOptions}
            onChange={setManualGen}
          />
        )}
      </div>
      {activeGroup?.items.map(fw => (
        <FirmwareCard
          key={fw.id}
          fw={fw}
          currentVersion={currentVersion}
          deviceGen={deviceGen}
          dlStates={dlStates}
          cachedIds={cachedIds}
          selectedFwId={selectedFwId}
          onSelect={onSelect}
          onDownload={onDownload}
          onCancelDownload={onCancelDownload}
        />
      ))}
    </div>
  )
}
