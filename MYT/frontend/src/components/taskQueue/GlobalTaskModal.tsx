import { useState, useRef, useCallback, useEffect, useMemo } from 'react'
import { useTranslation } from 'react-i18next'
import { X, Copy, Check, Search } from 'lucide-react'
import { useModalEnter, animateModalOut } from '../../hooks/ui/anim/useModalAnimation'
import { useTaskQueue } from '../../hooks/taskQueue/useTaskQueue'
import { taskTypeLabel, taskStatusLabel, type TaskQueueItem } from '../../hooks/taskQueue/types'
import { buildTaskSummary, computeTaskProgress, displayDeviceId, isActiveTask, timeText } from './taskQueuePanelUtils'
import { buildTaskDetailModel } from './taskDetailBuilder'
import { TaskDetailTable, type DetailFilterTab, type SortKey } from './TaskDetailTable'
import { cast } from '../../utils/screencast/cast'

/** 耗时格式化：MM:SS（超过 1 小时显示 HH:MM:SS），对齐详情弹窗时钟读数。 */
function formatElapsedClock(start: number | null, end: number | null, now: number): string {
  if (!start) return '00:00'
  const totalSec = Math.max(0, Math.floor(((end ?? now) - start) / 1000))
  const h = Math.floor(totalSec / 3600)
  const m = Math.floor((totalSec % 3600) / 60)
  const s = totalSec % 60
  const pad = (n: number) => String(n).padStart(2, '0')
  return h > 0 ? `${pad(h)}:${pad(m)}:${pad(s)}` : `${pad(m)}:${pad(s)}`
}

function fullTimeText(ts: number | null): string {
  if (!ts) return '-'
  return new Date(ts).toLocaleString()
}

function statusHeaderStyle(status: TaskQueueItem['status']): { dot: string; text: string } {
  if (isActiveTask(status)) return { dot: '#1677ff', text: '#1677ff' }
  if (status === 'completed') return { dot: '#16a34a', text: '#16a34a' }
  if (status === 'failed') return { dot: '#ef4444', text: '#ef4444' }
  return { dot: '#6b7280', text: '#6b7280' }
}

/**
 * 全局任务详情弹窗（App 层渲染，毛玻璃遮罩居中）：
 * 顶部标题+状态 → 实时总进度 Hero → 4 列概览（作用范围/执行统计/开始时间/耗时）→
 * 筛选 Tab + 收起/展开主机 + 搜索 → 可折叠主机/云机进度表 → 辅助明细（创建参数/步骤/日志/路径）→ 底部操作条。
 */
export function GlobalTaskModal() {
  const { t } = useTranslation()
  const { detailTaskId, closeTaskDetail, tasks, cancelTask } = useTaskQueue()
  const rootRef = useRef<HTMLDivElement>(null)
  const closingRef = useRef(false)
  const [copied, setCopied] = useState(false)
  const [filter, setFilter] = useState<DetailFilterTab>('all')
  const [search, setSearch] = useState('')
  const [sortKey, setSortKey] = useState<SortKey>('none')
  const [sortAsc, setSortAsc] = useState(true)
  const [expandedHosts, setExpandedHosts] = useState<Set<string>>(new Set())
  const [nowTick, setNowTick] = useState(() => Date.now())
  const initTaskIdRef = useRef<string | undefined>(undefined)

  useModalEnter(rootRef)

  const task = detailTaskId ? tasks.find(t2 => t2.id === detailTaskId) : undefined
  const active = task ? isActiveTask(task.status) : false

  // 进行中每秒跳动耗时读数
  useEffect(() => {
    if (!task || !active) return
    setNowTick(Date.now())
    const timer = setInterval(() => setNowTick(Date.now()), 1000)
    return () => clearInterval(timer)
  }, [task?.id, active])

  const model = useMemo(() => (task ? buildTaskDetailModel(task) : null), [task])

  // 切换查看新任务时重置筛选、搜索与默认展开主机（有运行中/失败的主机自动展开，总数<=5 全部展开）
  useEffect(() => {
    if (!task || !model) return
    if (initTaskIdRef.current === task.id) return
    initTaskIdRef.current = task.id
    setFilter('all')
    setSearch('')
    setSortKey('none')
    setSortAsc(true)
    if (model.isGrouped) {
      const next = new Set<string>()
      for (const g of model.groups) {
        if (model.groups.length <= 5 || g.status === 'running' || g.status === 'failed') {
          next.add(g.key)
        }
      }
      if (next.size === 0 && model.groups[0]) next.add(model.groups[0].key)
      setExpandedHosts(next)
    }
  }, [task, model])

  // 关闭走退场动画（× / 遮罩 / 完成按钮共用；closing 防重入）
  const requestClose = useCallback(() => {
    if (closingRef.current) return
    closingRef.current = true
    animateModalOut(rootRef.current, () => {
      closingRef.current = false
      initTaskIdRef.current = undefined
      closeTaskDetail()
    })
  }, [closeTaskDetail])

  if (!detailTaskId || !task || !model) return null

  const label = t(taskTypeLabel[task.type] || task.type)
  const savedPath = cast<Record<string, unknown>>(task).savedPath
  const pct = computeTaskProgress(task)
  const heroSummary = buildTaskSummary(task, 'hero')
  const stStyle = statusHeaderStyle(task.status)
  const elapsedText = formatElapsedClock(task.startTime, task.endTime, nowTick)

  const allHostKeys = model.groups.map(g => g.key)
  const allExpanded = allHostKeys.length > 0 && allHostKeys.every(k => expandedHosts.has(k))
  const toggleAllHosts = () => {
    if (allExpanded) setExpandedHosts(new Set())
    else setExpandedHosts(new Set(allHostKeys))
  }
  const toggleHost = (key: string) => {
    setExpandedHosts(prev => {
      const next = new Set(prev)
      if (next.has(key)) next.delete(key)
      else next.add(key)
      return next
    })
  }
  const handleToggleSort = (key: 'node' | 'status') => {
    if (sortKey === key) setSortAsc(a => !a)
    else { setSortKey(key); setSortAsc(true) }
  }

  // 作用范围文案
  const scopeText = model.hostCount > 0 && model.objectCount > 0 && model.isGrouped
    ? t('taskQueue.detail.scopeHostsObjects', { hosts: model.hostCount, objects: model.objectCount })
    : model.hostCount > 0
      ? t('taskQueue.detail.scopeHostsOnly', { hosts: model.hostCount })
      : t('taskQueue.detail.scopeObjectsOnly', { objects: Math.max(model.objectCount, task.total || 1) })

  // 执行统计数字
  const statSuccess = model.counts.all > 0 ? model.counts.completed : task.completed
  const statFailed = model.counts.all > 0 ? model.counts.failed : task.failed
  const statPending = model.counts.all > 0
    ? model.counts.pending + model.counts.running
    : Math.max(0, (task.total || 0) - task.completed - task.failed)

  // Hero 进度条颜色
  const heroBarColor =
    task.status === 'completed' ? '#22c55e'
      : task.status === 'failed' ? '#ef4444'
        : task.status === 'canceled' ? '#9ca3af'
          : '#1677ff'
  const heroIndet = active && pct <= 0

  // 筛选 Tab 项（失败数 > 0 时追加「失败」Tab）
  const filterTabs: Array<{ key: DetailFilterTab; label: string; count: number }> = [
    { key: 'all', label: t('taskQueue.tabs.all'), count: model.counts.all },
    { key: 'running', label: t('taskQueue.tabs.running'), count: model.counts.running + model.counts.pending },
    { key: 'completed', label: t('taskQueue.tabs.completed'), count: model.counts.completed },
    ...(model.counts.failed > 0 ? [{ key: 'failed' as const, label: t('taskQueue.tabs.failed'), count: model.counts.failed }] : []),
  ]

  const buildResultText = (item: TaskQueueItem): string => {
    const lines: string[] = []
    lines.push(`${t('common:taskQueue.copyReport.task')}: ${t(taskTypeLabel[item.type] || item.type)}`)
    lines.push(`${t('common:taskQueue.copyReport.status')}: ${t(taskStatusLabel[item.status])} (${pct}%)`)
    lines.push(t('common:taskQueue.copyReport.totals', { total: item.total, completed: item.completed, failed: item.failed }))
    if (item.startTime) lines.push(`${t('common:taskQueue.copyReport.start')}: ${fullTimeText(item.startTime)}`)
    if (item.endTime) lines.push(`${t('common:taskQueue.copyReport.end')}: ${fullTimeText(item.endTime)}`)
    if (item.startTime) lines.push(`${t('common:taskQueue.detail.duration')}: ${elapsedText}`)
    if (item.error) lines.push(`${t('common:taskQueue.detail.error')}: ${item.error}`)
    if (model.counts.all > 0) {
      lines.push(t('common:taskQueue.copyReport.perTargetSummary', {
        total: model.counts.all,
        pending: model.counts.pending,
        running: model.counts.running,
        done: model.counts.completed,
        failed: model.counts.failed,
      }))
    }
    if (item.failedTargets?.length) {
      lines.push('', `${t('common:taskQueue.detail.failedTargets')}:`)
      item.failedTargets.forEach(ft => {
        const ipText = displayDeviceId(ft.deviceIp || '')
        const ftTarget = ft.machineName ? `${ipText}/${ft.machineName}` : ipText
        const slot = ft.slot != null ? ` ${t('common:taskQueue.progress.slot', { slot: ft.slot })}` : ''
        lines.push(`  ${ftTarget}${slot}: ${ft.error}`)
      })
    }
    if (item.copyLogs?.length) {
      lines.push('', `${t('common:taskQueue.copyReport.copyLogs')}:`)
      item.copyLogs.forEach(l => lines.push(`  [${l.current}/${l.total}] ${l.message}`))
    }
    if (item.agentSteps?.length) {
      lines.push('', `${t('common:taskQueue.detail.agentSteps')}:`)
      item.agentSteps.forEach(s => lines.push(`  ${s.name}: ${s.status}${s.message ? ' - ' + s.message : ''}`))
    }
    if (item.steps?.length) {
      lines.push('', `${t('common:taskQueue.detail.steps')}:`)
      item.steps.forEach((s, i) => lines.push(`  ${i + 1}. ${s}`))
    }
    if (savedPath) lines.push(`${t('common:taskQueue.detail.savedPath')}: ${savedPath}`)
    return lines.join('\n')
  }

  const handleCopy = async () => {
    const text = buildResultText(task)
    try {
      await navigator.clipboard.writeText(text)
    } catch {
      const ta = document.createElement('textarea')
      ta.value = text
      document.body.appendChild(ta)
      ta.select()
      document.execCommand('copy')
      document.body.removeChild(ta)
    }
    setCopied(true)
    setTimeout(() => setCopied(false), 2000)
  }

  // 创建参数摘要（仅 create 任务展示）
  const createParamRows: Array<[string, string]> = []
  if (task.type === 'create') {
    if (typeof task.imageName === 'string' && task.imageName) createParamRows.push([t('taskQueue.createParams.image'), task.imageName])
    if (task.createType) createParamRows.push([t('taskQueue.createParams.type'), t(`host:create.${task.createType}`)])
    if (task.modelName) createParamRows.push([t('taskQueue.createParams.model'), String(task.modelName)])
    if (Number(task.count) > 0) createParamRows.push([t('taskQueue.createParams.perSlot'), String(task.count)])
    if (task.androidVersion) createParamRows.push([t('taskQueue.createParams.androidVersion'), String(task.androidVersion)])
  }

  return (
    <div
      ref={rootRef}
      className="fixed inset-0 z-[80] flex items-center justify-center bg-black/30 backdrop-blur-[2px] modal-overlay"
      onClick={requestClose}
    >
      <div
        className="bg-white rounded-[16px] shadow-[0_0_0_1px_rgba(15,23,42,0.06),0_20px_60px_-12px_rgba(15,23,42,0.28)] w-[700px] max-w-[calc(100vw-32px)] max-h-[82vh] flex flex-col modal-content overflow-hidden"
        role="dialog"
        aria-modal="true"
        aria-labelledby="task-detail-title"
        onClick={e => e.stopPropagation()}
      >
        {/* 顶部标题栏：标题 · 状态圆点+状态名 + 关闭 */}
        <div className="px-6 py-4 flex items-center justify-between border-b border-[#f0f2f5] shrink-0">
          <div className="flex items-center gap-2.5 min-w-0">
            <h2 id="task-detail-title" className="text-[16px] font-semibold text-[#111827] truncate">
              {label}
            </h2>
            <span className="text-[#d1d5db] select-none">·</span>
            <span className="inline-flex items-center gap-1.5 text-[13px] font-medium shrink-0" style={{ color: stStyle.text }}>
              <span className="w-2 h-2 rounded-full" style={{ backgroundColor: stStyle.dot }} />
              {t(taskStatusLabel[task.status])}
            </span>
          </div>
          <button
            onClick={requestClose}
            aria-label={t('button.close')}
            className="w-7 h-7 flex items-center justify-center rounded-lg text-[#6b7280] hover:text-[#111827] hover:bg-[#f3f4f6] cursor-pointer transition-colors shrink-0"
          >
            <X size={16} />
          </button>
        </div>

        {/* 进度 Hero + 四列元信息 */}
        <div className="px-6 py-4 border-b border-[#f0f2f5] shrink-0">
          <div className="flex items-baseline justify-between gap-4 mb-2">
            <span className={`text-[13px] truncate ${heroSummary.isError ? 'text-[#ef4444]' : 'text-[#374151]'}`} title={heroSummary.text}>
              {heroSummary.text}
            </span>
            <span className="text-[14px] font-bold tabular-nums text-[#111827] shrink-0">
              {pct}%
            </span>
          </div>

          <div className="h-[6px] rounded-full bg-[#e5e7eb] overflow-hidden">
            {heroIndet ? (
              <div className="h-full w-[32%] rounded-full bg-[#1677ff] animate-[tqslide_1.4s_ease-in-out_infinite]" />
            ) : (
              <div
                className="h-full rounded-full transition-[width] duration-300 ease-out"
                style={{ width: `${Math.min(100, Math.max(0, pct))}%`, backgroundColor: heroBarColor }}
              />
            )}
          </div>

          {/* 四列概览：作用范围 / 执行统计 / 开始时间 / 已运行耗时 */}
          <div className="grid grid-cols-4 gap-4 mt-4">
            <div>
              <div className="text-[12px] text-[#8c95a4]">{t('taskQueue.detail.scope')}</div>
              <div className="text-[13.5px] font-medium text-[#111827] mt-1 truncate" title={scopeText}>{scopeText}</div>
            </div>
            <div>
              <div className="text-[12px] text-[#8c95a4]">{t('taskQueue.detail.stats')}</div>
              <div className="text-[13.5px] mt-1 flex items-center gap-2 flex-wrap tabular-nums">
                <span className="font-medium text-[#111827]">{t('taskQueue.detail.success')} {statSuccess}</span>
                {statPending > 0 && (
                  <span className="text-[#8c95a4]">{t('taskQueue.detail.pending')} {statPending}</span>
                )}
                {statFailed > 0 && (
                  <span className="font-medium text-[#ef4444]">{t('taskQueue.detail.failed')} {statFailed}</span>
                )}
              </div>
            </div>
            <div>
              <div className="text-[12px] text-[#8c95a4]">{t('taskQueue.detail.startTimeLabel')}</div>
              <div className="text-[13.5px] font-medium text-[#111827] tabular-nums mt-1">
                {task.startTime ? timeText(task.startTime) : '-'}
              </div>
            </div>
            <div>
              <div className="text-[12px] text-[#8c95a4]">
                {active ? t('taskQueue.detail.elapsedRunning') : t('taskQueue.detail.elapsedTotal')}
              </div>
              <div className="text-[13.5px] font-medium text-[#111827] tabular-nums mt-1">{elapsedText}</div>
            </div>
          </div>
        </div>

        {/* 筛选 Tab + 展开/收起全部主机 + 搜索框 */}
        <div className="px-6 py-3 flex items-center justify-between gap-3 shrink-0 flex-wrap">
          <div className="inline-flex items-center bg-[#f3f4f6] p-[3px] rounded-[9px]">
            {filterTabs.map(tb => {
              const isAct = filter === tb.key
              return (
                <button
                  key={tb.key}
                  onClick={() => setFilter(tb.key)}
                  className={`px-3 py-1 text-[12.5px] rounded-[6px] transition-all cursor-pointer tabular-nums ${
                    isAct
                      ? 'bg-white text-[#111827] font-medium shadow-[0_1px_2px_rgba(0,0,0,0.06)]'
                      : 'text-[#6b7280] hover:text-[#374151]'
                  }`}
                >
                  {tb.label} ({tb.count})
                </button>
              )
            })}
          </div>

          <div className="flex items-center gap-3 ml-auto">
            {model.isGrouped && model.groups.length > 0 && (
              <button
                onClick={toggleAllHosts}
                className="text-[12.5px] font-medium text-[#1677ff] hover:text-[#0958d9] cursor-pointer whitespace-nowrap transition-colors"
              >
                {allExpanded ? t('taskQueue.detail.collapseAllHosts') : t('taskQueue.detail.expandAllHosts')}
              </button>
            )}
            <div className="relative w-[210px]">
              <Search size={13.5} className="absolute left-2.5 top-1/2 -translate-y-1/2 text-[#9ca3af] pointer-events-none" />
              <input
                type="text"
                value={search}
                onChange={e => setSearch(e.target.value)}
                placeholder={t('taskQueue.detail.searchPlaceholder')}
                className="w-full h-[30px] pl-8 pr-2.5 text-[12px] bg-[#f3f4f6] text-[#111827] placeholder:text-[#9ca3af] rounded-[8px] border border-transparent focus:bg-white focus:border-[#93c5fd] focus:outline-none transition-colors"
              />
            </div>
          </div>
        </div>

        {/* 主体滚动区：可折叠节点表格 + 辅助参数/日志 */}
        <div className="flex-1 overflow-y-auto scrollbar-thin min-h-[180px] flex flex-col">
          {/* 任务级错误（仅在无逐台失败详情时置顶提示） */}
          {!!task.error && !(task.failedTargets?.length > 0) && (
            <div className="mx-6 mb-3 px-3.5 py-2.5 rounded-lg bg-[#fef2f2] border border-[#fecaca] text-[12px] text-[#dc2626] break-all">
              {String(task.error)}
            </div>
          )}

          {/* 创建参数紧凑栏 */}
          {createParamRows.length > 0 && (
            <div className="mx-6 mb-3 px-3.5 py-2.5 rounded-lg bg-[#f9fafb] border border-[#f0f2f5] flex flex-wrap gap-x-5 gap-y-1 text-[12px]">
              {createParamRows.map(([k, v]) => (
                <div key={k} className="flex items-center gap-1.5 min-w-0">
                  <span className="text-[#8c95a4] shrink-0">{k}:</span>
                  <span className="text-[#374151] font-medium truncate max-w-[240px]" title={v}>{v}</span>
                </div>
              ))}
            </div>
          )}

          {/* 主表格 */}
          <TaskDetailTable
            model={model}
            filter={filter}
            search={search}
            expandedHosts={expandedHosts}
            onToggleHost={toggleHost}
            sortKey={sortKey}
            sortAsc={sortAsc}
            onToggleSort={handleToggleSort}
          />

          {/* 复制日志 */}
          {task.copyLogs && task.copyLogs.length > 0 && (
            <div className="px-6 py-3 border-t border-[#f0f2f5]">
              <div className="text-[11.5px] font-medium text-[#8c95a4] mb-1.5">{t('taskQueue.detail.logs')}</div>
              <div className="bg-[#f9fafb] border border-[#f0f2f5] rounded-lg px-3 py-2 font-mono text-[11.5px] text-[#4b5563] max-h-32 overflow-y-auto space-y-0.5">
                {task.copyLogs.map((l, i) => (
                  <div key={i} className="truncate">
                    <span className="text-[#9ca3af]">[{l.current}/{l.total}]</span> {l.message}
                  </div>
                ))}
              </div>
            </div>
          )}

          {/* 智能体步骤 */}
          {task.agentSteps && task.agentSteps.length > 0 && (
            <div className="px-6 py-3 border-t border-[#f0f2f5]">
              <div className="text-[11.5px] font-medium text-[#8c95a4] mb-1.5">{t('taskQueue.detail.agentSteps')}</div>
              <div className="space-y-1">
                {task.agentSteps.map((s, i) => (
                  <div key={i} className="flex items-center gap-2 text-[12px]">
                    <span className={s.status === 'success' ? 'text-[#16a34a]' : s.status === 'failed' ? 'text-[#ef4444]' : s.status === 'running' ? 'text-[#1677ff]' : 'text-[#9ca3af]'}>●</span>
                    <span className={s.status === 'success' ? 'text-[#9ca3af] line-through' : s.status === 'failed' ? 'text-[#ef4444]' : s.status === 'running' ? 'text-[#111827] font-medium' : 'text-[#6b7280]'}>{s.name}</span>
                    {s.message && s.status === 'running' && <span className="text-[#9ca3af] truncate">{s.message}</span>}
                  </div>
                ))}
              </div>
            </div>
          )}

          {/* 执行步骤（cleanDisk 等） */}
          {task.steps && task.steps.length > 0 && (
            <div className="px-6 py-3 border-t border-[#f0f2f5]">
              <div className="text-[11.5px] font-medium text-[#8c95a4] mb-1.5">{t('taskQueue.detail.steps')}</div>
              <div className="bg-[#f9fafb] border border-[#f0f2f5] rounded-lg px-3 py-2 font-mono text-[11.5px] text-[#4b5563] max-h-32 overflow-y-auto space-y-0.5">
                {task.steps.map((s, i) => (
                  <div key={i} className={task.currentStepIndex === i ? 'text-[#1677ff] font-medium' : ''}>
                    <span className="text-[#9ca3af]">[{i + 1}/{task.steps!.length}]</span> {s}
                  </div>
                ))}
              </div>
            </div>
          )}

          {/* 保存路径 */}
          {!!savedPath && (
            <div className="px-6 py-3 border-t border-[#f0f2f5]">
              <div className="text-[11.5px] font-medium text-[#8c95a4] mb-1">{t('taskQueue.detail.savedPath')}</div>
              <div className="bg-[#f9fafb] border border-[#f0f2f5] rounded-lg px-3 py-2 font-mono text-[11.5px] text-[#4b5563] break-all">
                {String(savedPath)}
              </div>
            </div>
          )}
        </div>

        {/* 底部操作条：左取消任务（运行中），右复制报告 + 完成 */}
        <div className="px-6 py-3.5 border-t border-[#f0f2f5] bg-white flex items-center justify-between gap-3 shrink-0">
          <div>
            {active && (
              <button
                onClick={() => cancelTask(task.id)}
                className="h-[34px] px-4 rounded-[8px] text-[13px] font-medium text-[#ef4444] bg-white border border-[#fca5a5] hover:bg-[#fef2f2] hover:border-[#f87171] active:scale-[0.98] transition-all cursor-pointer"
              >
                {t('taskQueue.detail.cancelTask')}
              </button>
            )}
          </div>
          <div className="flex items-center gap-2.5">
            <button
              onClick={handleCopy}
              className="h-[34px] px-4 rounded-[8px] text-[13px] font-medium text-[#374151] bg-white border border-[#d1d5db] hover:bg-[#f9fafb] hover:border-[#9ca3af] active:scale-[0.98] transition-all flex items-center gap-1.5 cursor-pointer"
            >
              {copied ? <Check size={14} className="text-[#16a34a]" /> : <Copy size={14} className="text-[#6b7280]" />}
              <span>{copied ? t('taskQueue.detail.copied') : t('taskQueue.detail.copyResult')}</span>
            </button>
            <button
              onClick={requestClose}
              className="h-[34px] px-5 rounded-[8px] text-[13px] font-medium text-white bg-[#1677ff] hover:bg-[#0958d9] active:scale-[0.98] transition-all cursor-pointer"
            >
              {t('taskQueue.detail.doneBtn')}
            </button>
          </div>
        </div>
      </div>
    </div>
  )
}

export default GlobalTaskModal
