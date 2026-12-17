// 发布包时间线（逐文件/整包拉取进度）。

import { useCallback, useMemo } from 'react'
import { useTranslation } from 'react-i18next'
import { ArrowLeft, Calendar, CheckCircle2, Download, FileArchive, Loader2, X } from 'lucide-react'
import {
  artifactTargetFile, slugToVariant,
  type ReleaseArtifact, type ReleaseChannel, type ReleasePackage,
} from '../../../api/releaseApi'
import { formatBytes, formatPublishedAt } from '../romShared'
import { romVersionDiffers, type RomInstalledEntry } from '../lists/romInstalled'
import { useRomPullProgress, type RomFileTask } from '../dialogs/useRomPullProgress'
import { useRomZipPull, type RomZipProgressView } from './useRomZipPull'
import { useTaskQueue } from '../../../hooks/taskQueue/useTaskQueue'
import { showToast } from '../../../components/ui/Toast'

interface Props {
  channel: ReleaseChannel
  /** 选中通道的包列表（null = 加载中/未取到） */
  packages: ReleasePackage[] | null
  pkgLoading: boolean
  pkgError: string
  /** 当前选中主机（空 = 未选主机：一律禁用 + tooltip 引导选择） */
  host: string
  /** 兼容保留（队列化后终态消费统一在 RomPage 级 useRomTaskCompletion，不再使用） */
  onPulled: (channelSlug: string, variant: string, version: string) => void
  /** 当前通道的已装记录（父层按记录变化派生，null = 未装） */
  installed: RomInstalledEntry | null
  onBack: () => void
}

/**
 * 选中通道的版本时间线（发布站 tab 二级视图）：base + 增量按时间倒序，每版本
 * 卡内联「下载到主机」与逐文件/整包进度行。
 */
export default function PackageTimeline({ channel, packages, pkgLoading, pkgError, host, installed: propsInstalled, onBack }: Props) {
  const { t } = useTranslation()
  const { tasks, running, initTasks, pullFiles } = useRomPullProgress(host)
  const { openPanel } = useTaskQueue()
  const { zipTask, running: zipRunning, progress: zipProgress, pullZip, cancelPull } = useRomZipPull(host)
  const channelSlug = channel.slug
  const variant = slugToVariant(channelSlug)

  const sorted = useMemo(() => {
    if (!packages) return []
    return [...packages].sort((a, b) => (b.publishedAt || '').localeCompare(a.publishedAt || ''))
  }, [packages])

  /** 整包直拉：任务队列化（后端 romZipPull 任务，进度/取消在任务面板） */
  const pullWholeZip = useCallback(async (pkg: ReleasePackage) => {
    const artifact = pkg.artifacts.find(a => a.kind === 'images' && a.url)
    if (!artifact) {
      showToast(t('rom:release.noArtifacts'), 'error')
      return
    }
    try {
      const taskId = await pullZip(variant, artifact.url, artifact.sha256 || '', pkg.version, channelSlug)
      showToast(t('rom:release.zipPullQueued'), 'success')
      openPanel(taskId)
    } catch (e) {
      showToast(t('rom:release.zipPullTaskFailed', { message: String(e) }), 'error')
    }
  }, [channelSlug, openPanel, pullZip, t, variant])

  const pullPackage = useCallback(async (pkg: ReleasePackage) => {
    const files: { filename: string; url: string }[] = []
    let wholeZip = false
    for (const a of pkg.artifacts) {
      if (a.kind === 'images') { wholeZip = true; continue }
      const filename = artifactTargetFile(a)
      if (filename && a.url) files.push({ filename, url: a.url })
    }
    if (wholeZip && files.length === 0) {
      await pullWholeZip(pkg)
      return
    }
    if (files.length === 0) {
      showToast(t('rom:release.noArtifacts'), 'error')
      return
    }
    initTasks(files.map(f => f.filename))
    try {
      const taskId = await pullFiles(variant, files, { channelSlug: channel.slug, version: pkg.version })
      showToast(t('rom:pull.taskQueued'), 'success')
      openPanel(taskId)
    } catch (e) {
      showToast(t('rom:pull.taskFailed', { message: String(e) }), 'error')
    }
  }, [channel.slug, initTasks, openPanel, pullFiles, pullWholeZip, t, variant])

  const taskFor = (a: ReleaseArtifact): RomFileTask | undefined =>
    tasks.find(x => x.filename === artifactTargetFile(a))

  return (
    <div className="flex flex-col gap-3.5 pb-2">
      {/* 顶部面包屑卡片 */}
      <div className="flex items-center gap-3 px-4 py-2.5 rounded-xl border border-slate-200/80 bg-white shadow-[0_1px_2px_rgba(15,23,42,0.03)]">
        <button
          onClick={onBack}
          disabled={running}
          className="inline-flex items-center gap-1.5 px-2.5 py-1 rounded-lg border border-slate-200 bg-slate-50 hover:bg-slate-100 text-xs font-medium text-slate-700 disabled:opacity-40 transition-colors cursor-pointer"
        >
          <ArrowLeft size={13} />
          {t('rom:tabs.backToChannels')}
        </button>
        <div className="h-4 w-px bg-slate-200" />
        <div className="flex items-center gap-2 min-w-0 flex-wrap">
          <span className="text-sm font-semibold text-slate-900 truncate">{channel.name || channel.slug}</span>
          {channel.android && (
            <span className="text-[11px] px-2 py-0.5 rounded-md bg-slate-100 text-slate-600 font-medium">
              Android {channel.android}
            </span>
          )}
          {channel.latestVer && (
            <span className="text-[11px] px-2 py-0.5 rounded-md bg-blue-50 text-blue-700 font-mono font-medium">
              {t('rom:release.latestVer')} v{channel.latestVer.replace(/^v/i, '')}
            </span>
          )}
        </div>
      </div>

      {pkgLoading && (
        <div className="flex items-center justify-center gap-2 py-14 text-slate-400 text-sm rounded-2xl border border-slate-200/70 bg-white">
          <Loader2 size={16} className="animate-spin text-blue-500" />
          {t('rom:release.loading')}
        </div>
      )}
      {pkgError && (
        <div className="rounded-xl border border-red-200/80 bg-red-50/80 px-4 py-3 text-xs text-red-600">
          {t('rom:release.loadFailed', { message: pkgError })}
        </div>
      )}
      {!pkgLoading && !pkgError && sorted.length === 0 && (
        <div className="flex items-center justify-center py-14 text-sm text-slate-400 rounded-2xl border border-dashed border-slate-200 bg-white/70">
          {t('rom:release.noPackages')}
        </div>
      )}

      {/* 版本时间线 */}
      {sorted.length > 0 && (
        <div className="relative pl-6">
          <div className="absolute left-[9px] top-4 bottom-4 w-0.5 bg-slate-200/90 rounded-full" aria-hidden />
          <div className="flex flex-col gap-3">
            {sorted.map((pkg, idx) => {
              const installed = propsInstalled
              const isInstalled = !!installed && !romVersionDiffers(installed.version, pkg.version)
              const isLatest = idx === 0
              const canPull = !!host && !running && !zipRunning
              const isZipTaskOwner = !!zipTask && zipTask.targets?.some(
                tt => {
                  const item = tt as { url?: string; version?: string }
                  return (item.version && item.version === pkg.version) || (!item.version && item.url === pkg.artifacts.find(a => a.kind === 'images' && a.url)?.url)
                })
              const nodeStyle = isInstalled
                ? 'bg-emerald-500 ring-4 ring-emerald-100'
                : isLatest
                  ? 'bg-blue-600 ring-4 ring-blue-100'
                  : 'bg-slate-300 ring-4 ring-slate-100'
              return (
                <div key={pkg.id} className="relative">
                  <span className={`absolute -left-6 top-5 w-2.5 h-2.5 rounded-full translate-x-[4.5px] ${nodeStyle}`} aria-hidden />
                  <div className={`rounded-xl border bg-white p-4 transition-all shadow-[0_1px_2px_rgba(15,23,42,0.03)] hover:shadow-sm ${
                    isInstalled ? 'border-emerald-200/80' : isLatest ? 'border-blue-200/80' : 'border-slate-200/80'
                  }`}>
                    {/* 头部：版本号 + 徽章 + 发布日期 */}
                    <div className="flex items-center gap-2 flex-wrap">
                      <span className="text-[15px] font-semibold font-mono text-slate-900">
                        v{pkg.version.replace(/^v/i, '')}
                      </span>
                      <span className={`text-[10px] font-medium px-2 py-0.5 rounded-md whitespace-nowrap ${
                        pkg.kind === 'base'
                          ? 'bg-blue-50 text-blue-700 border border-blue-200/60'
                          : 'bg-slate-100 text-slate-600'
                      }`}>
                        {pkg.kind === 'base' ? t('rom:release.kindBase') : t('rom:release.kindIncremental')}
                      </span>
                      {isLatest && (
                        <span className="text-[10px] font-medium px-2 py-0.5 rounded-md bg-indigo-50 text-indigo-700 border border-indigo-200/60 whitespace-nowrap">
                          最新
                        </span>
                      )}
                      {isInstalled && (
                        <span className="inline-flex items-center gap-1 text-[10px] font-medium px-2 py-0.5 rounded-md bg-emerald-50 text-emerald-700 border border-emerald-200/60 whitespace-nowrap">
                          <CheckCircle2 size={10} />
                          {t('rom:release.installed')}
                        </span>
                      )}
                      {pkg.basedOn && (
                        <span className="text-[11px] text-slate-400 font-mono">
                          {t('rom:release.basedOn')} v{pkg.basedOn}
                        </span>
                      )}
                      {pkg.publishedAt && (
                        <span className="ml-auto inline-flex items-center gap-1 text-[11px] text-slate-400">
                          <Calendar size={11} />
                          {formatPublishedAt(pkg.publishedAt)}
                        </span>
                      )}
                    </div>

                    {/* 更新说明 */}
                    {pkg.changelog && (
                      <div className="mt-2.5 rounded-lg bg-slate-50/90 border border-slate-100 px-3 py-2 text-xs text-slate-600 whitespace-pre-wrap leading-relaxed line-clamp-4">
                        {pkg.changelog}
                      </div>
                    )}

                    {/* 产物胶囊 + 下载按钮 */}
                    <div className="mt-3 pt-2.5 border-t border-slate-100 flex items-center gap-2 flex-wrap">
                      {pkg.artifacts.map(a => {
                        const task = taskFor(a)
                        return (
                          <span
                            key={`${a.kind}-${a.filename}`}
                            className="inline-flex items-center gap-1.5 px-2.5 py-1 rounded-md bg-slate-50 border border-slate-200/70 text-[11px] text-slate-600 font-mono"
                          >
                            <FileArchive size={11} className="text-slate-400 shrink-0" />
                            <span>{a.filename || a.kind}</span>
                            <span className="text-slate-400">· {formatBytes(a.size)}</span>
                            {task && task.status !== 'idle' && (
                              <span className={`ml-0.5 font-sans font-medium ${
                                task.status === 'failed' ? 'text-red-500' : task.status === 'completed' ? 'text-emerald-600' : 'text-blue-600'
                              }`}>
                                ({taskProgressText(task, t)})
                              </span>
                            )}
                          </span>
                        )
                      })}

                      <div className="ml-auto flex items-center gap-2">
                        {zipRunning && isZipTaskOwner && (
                          <button
                            onClick={cancelPull}
                            className="inline-flex items-center gap-1 px-2.5 py-1.5 rounded-lg border border-slate-200 bg-white hover:bg-slate-50 text-slate-600 text-xs font-medium transition-colors cursor-pointer"
                          >
                            <X size={12} />
                            {t('rom:upload.cancel')}
                          </button>
                        )}
                        <button
                          onClick={() => pullPackage(pkg)}
                          disabled={!canPull}
                          title={host ? t('rom:release.pullTo', { host }) : t('rom:tabs.selectHostFirst')}
                          className="inline-flex items-center gap-1.5 px-3 py-1.5 rounded-lg bg-blue-600 hover:bg-blue-700 text-white text-xs font-medium shadow-sm disabled:opacity-40 disabled:cursor-not-allowed transition-colors cursor-pointer"
                        >
                          {(running || zipRunning) ? <Loader2 size={12} className="animate-spin" /> : <Download size={12} />}
                          {t('rom:release.pullBtn')}
                        </button>
                      </div>
                    </div>

                    {/* 逐文件下载进度 */}
                    {running && tasks.some(x => x.status === 'running' || x.status === 'pending') && (
                      <div className="mt-3 pt-2.5 border-t border-slate-100 flex flex-col gap-1.5">
                        {tasks.filter(x => x.status !== 'idle' && x.status !== 'completed').map(task => (
                          <div key={task.filename} className="flex items-center gap-2.5">
                            <span className="text-[11px] text-slate-600 font-mono w-28 truncate">{task.filename}</span>
                            <div className="flex-1 h-1.5 rounded-full bg-slate-100 overflow-hidden">
                              <div
                                className="h-full rounded-full bg-blue-600 transition-all"
                                style={{ width: taskPct(task) }}
                              />
                            </div>
                            <span className="text-[11px] text-slate-500 font-mono w-32 text-right">{taskProgressText(task, t)}</span>
                          </div>
                        ))}
                      </div>
                    )}

                    {/* 整包两段式进度 */}
                    {zipRunning && zipProgress && isZipTaskOwner && (
                      <div className="mt-3 pt-2.5 border-t border-slate-100 flex flex-col gap-1.5">
                        <ZipProgressRow progress={zipProgress} t={t} />
                      </div>
                    )}
                  </div>
                </div>
              )
            })}
          </div>
        </div>
      )}
    </div>
  )
}

function taskPct(task: RomFileTask): string {
  if (task.total > 0) {
    return `${Math.min(100, Math.round((task.downloaded / task.total) * 100))}%`
  }
  return task.status === 'pending' ? '0%' : '100%'
}

function taskProgressText(task: RomFileTask, t: (k: string) => string): string {
  switch (task.status) {
    case 'pending': return t('rom:pull.queued')
    case 'running':
      if (task.total > 0) {
        const pct = Math.min(100, Math.round((task.downloaded / task.total) * 100))
        return `${pct}%（${formatBytes(task.downloaded)} / ${formatBytes(task.total)}）`
      }
      return formatBytes(task.downloaded)
    case 'completed': return t('rom:status.ready')
    case 'failed': return task.error || t('rom:status.failed')
    default: return t('rom:pull.waiting')
  }
}

function ZipProgressRow({ progress, t }: { progress: RomZipProgressView; t: (k: string) => string }) {
  const pct = Math.min(100, Math.round(progress.percent))
  const detail = progress.total > 0
    ? `${pct}%（${formatBytes(progress.sent)} / ${formatBytes(progress.total)}）`
    : formatBytes(progress.sent)
  return (
    <div className="flex items-center gap-2.5">
      <span className="text-[11px] text-slate-600 w-28 truncate" title={progress.filename || undefined}>
        {progress.label || t(progress.phase === 'download' ? 'rom:release.zipDownloadPhase' : 'rom:release.zipUploadPhase')}
      </span>
      <div className="flex-1 h-1.5 rounded-full bg-slate-100 overflow-hidden">
        <div
          className={`h-full rounded-full transition-all ${progress.phase === 'download' ? 'bg-sky-500' : 'bg-blue-600'}`}
          style={{ width: `${pct}%` }}
        />
      </div>
      <span className="text-[11px] text-slate-500 font-mono w-32 text-right">{detail}</span>
    </div>
  )
}
