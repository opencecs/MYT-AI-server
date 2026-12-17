import { useMemo } from 'react'
import { useTranslation } from 'react-i18next'
import { Check, ChevronDown, ChevronRight, Server, XCircle, Ban, ChevronsUpDown } from 'lucide-react'
import type { DetailNodeRow, HostGroup, NodeStatus, TaskDetailModel } from './taskDetailBuilder'

export type DetailFilterTab = 'all' | 'running' | 'completed' | 'failed'
export type SortKey = 'none' | 'node' | 'status'

function MiniSpinner() {
  return (
    <svg className="w-3.5 h-3.5 animate-spin text-[#1677ff] shrink-0" viewBox="0 0 24 24" fill="none">
      <circle cx="12" cy="12" r="9" stroke="currentColor" strokeOpacity="0.2" strokeWidth="2.5" />
      <path d="M12 3a9 9 0 0 1 9 9" stroke="currentColor" strokeWidth="2.5" strokeLinecap="round" />
    </svg>
  )
}

function StatusCell({ status, text }: { status: NodeStatus; text: string }) {
  if (status === 'done') {
    return (
      <span className="inline-flex items-center justify-end gap-1.5 text-[12.5px] font-medium text-[#16a34a] whitespace-nowrap">
        <Check size={14} strokeWidth={2.4} />
        <span>{text}</span>
      </span>
    )
  }
  if (status === 'running') {
    return (
      <span className="inline-flex items-center justify-end gap-1.5 text-[12.5px] font-medium text-[#1677ff] tabular-nums text-right leading-tight">
        <MiniSpinner />
        <span>{text}</span>
      </span>
    )
  }
  if (status === 'failed') {
    return (
      <span className="inline-flex items-center justify-end gap-1.5 text-[12.5px] font-medium text-[#ef4444] whitespace-nowrap">
        <XCircle size={14} strokeWidth={2.1} />
        <span>{text}</span>
      </span>
    )
  }
  if (status === 'canceled') {
    return (
      <span className="inline-flex items-center justify-end gap-1.5 text-[12.5px] text-[#6b7280] whitespace-nowrap">
        <Ban size={13} strokeWidth={2} />
        <span>{text}</span>
      </span>
    )
  }
  return (
    <span className="text-[12.5px] text-[#9ca3af] whitespace-nowrap">{text}</span>
  )
}

function InlineBar({ pct, status }: { pct: number; status: NodeStatus }) {
  const fillColor =
    status === 'done' ? '#22c55e'
      : status === 'failed' ? '#ef4444'
        : status === 'canceled' ? '#9ca3af'
          : '#1677ff'
  const indet = status === 'running' && pct <= 0
  return (
    <div className="h-[5px] flex-1 min-w-[72px] max-w-[160px] rounded-full bg-[#e5e7eb] overflow-hidden">
      {indet ? (
        <div className="h-full w-[38%] rounded-full bg-[#1677ff] animate-[tqslide_1.4s_ease-in-out_infinite]" />
      ) : (
        <div
          className="h-full rounded-full transition-[width] duration-300 ease-out"
          style={{ width: `${Math.min(100, Math.max(0, pct))}%`, backgroundColor: fillColor }}
        />
      )}
    </div>
  )
}

function matchesFilter(status: NodeStatus, filter: DetailFilterTab): boolean {
  if (filter === 'all') return true
  if (filter === 'running') return status === 'running' || status === 'pending'
  if (filter === 'completed') return status === 'done'
  if (filter === 'failed') return status === 'failed'
  return true
}

function matchesSearch(row: DetailNodeRow, kw: string): boolean {
  if (!kw) return true
  return (
    row.label.toLowerCase().includes(kw)
    || row.hostIp.toLowerCase().includes(kw)
    || row.detailText.toLowerCase().includes(kw)
    || row.statusText.toLowerCase().includes(kw)
    || (row.error?.toLowerCase().includes(kw) ?? false)
  )
}

const statusOrder: Record<NodeStatus, number> = {
  running: 0,
  failed: 1,
  pending: 2,
  done: 3,
  canceled: 4,
}

interface TaskDetailTableProps {
  model: TaskDetailModel
  filter: DetailFilterTab
  search: string
  expandedHosts: Set<string>
  onToggleHost: (hostKey: string) => void
  sortKey: SortKey
  sortAsc: boolean
  onToggleSort: (key: 'node' | 'status') => void
}

/** 详情弹窗核心表格：支持「主机父行 → 云机子行」可折叠层级结构，以及单机/文件平铺结构。 */
export function TaskDetailTable({
  model,
  filter,
  search,
  expandedHosts,
  onToggleHost,
  sortKey,
  sortAsc,
  onToggleSort,
}: TaskDetailTableProps) {
  const { t } = useTranslation()
  const kw = search.trim().toLowerCase()

  const filteredGroups = useMemo<HostGroup[]>(() => {
    if (!model.isGrouped) return []
    const res: HostGroup[] = []
    for (const g of model.groups) {
      const hostMatchesKw = !kw || g.hostIp.toLowerCase().includes(kw) || g.statusText.toLowerCase().includes(kw)
      const matchedChildren = g.children.filter(c => matchesFilter(c.status, filter) && (hostMatchesKw || matchesSearch(c, kw)))
      if (matchedChildren.length === 0) continue
      const sortedChildren = [...matchedChildren]
      if (sortKey === 'node') {
        sortedChildren.sort((a, b) => sortAsc ? a.label.localeCompare(b.label) : b.label.localeCompare(a.label))
      } else if (sortKey === 'status') {
        sortedChildren.sort((a, b) => sortAsc ? statusOrder[a.status] - statusOrder[b.status] : statusOrder[b.status] - statusOrder[a.status])
      }
      res.push({ ...g, children: sortedChildren })
    }
    if (sortKey === 'node') {
      res.sort((a, b) => sortAsc ? a.hostIp.localeCompare(b.hostIp) : b.hostIp.localeCompare(a.hostIp))
    } else if (sortKey === 'status') {
      res.sort((a, b) => sortAsc ? statusOrder[a.status] - statusOrder[b.status] : statusOrder[b.status] - statusOrder[a.status])
    }
    return res
  }, [model, filter, kw, sortKey, sortAsc])

  const filteredFlat = useMemo<DetailNodeRow[]>(() => {
    if (model.isGrouped) return []
    const rows = model.flatRows.filter(r => matchesFilter(r.status, filter) && matchesSearch(r, kw))
    if (sortKey === 'node') {
      rows.sort((a, b) => sortAsc ? a.label.localeCompare(b.label) : b.label.localeCompare(a.label))
    } else if (sortKey === 'status') {
      rows.sort((a, b) => sortAsc ? statusOrder[a.status] - statusOrder[b.status] : statusOrder[b.status] - statusOrder[a.status])
    }
    return rows
  }, [model, filter, kw, sortKey, sortAsc])

  const isEmpty = model.isGrouped ? filteredGroups.length === 0 : filteredFlat.length === 0

  return (
    <div className="flex flex-col min-h-0 flex-1">
      {/* 表头 */}
      <div className="grid grid-cols-[1.35fr_0.95fr_1.75fr_1fr] gap-3 px-6 py-2.5 text-[12px] font-medium text-[#8c95a4] border-y border-[#f0f2f5] bg-[#fafbfc] shrink-0 select-none">
        <button
          onClick={() => onToggleSort('node')}
          className="inline-flex items-center gap-1 hover:text-[#374151] cursor-pointer text-left"
        >
          <span>{t('taskQueue.detail.colNode')}</span>
          <ChevronsUpDown size={12} className={sortKey === 'node' ? 'text-[#1677ff]' : 'text-[#c0c6d0]'} />
        </button>
        <div>{t('taskQueue.detail.colHost')}</div>
        <div>{model.isFileTask ? t('taskQueue.detail.colProgressFile') : t('taskQueue.detail.colProgressDetail')}</div>
        <button
          onClick={() => onToggleSort('status')}
          className="inline-flex items-center justify-end gap-1 hover:text-[#374151] cursor-pointer text-right"
        >
          <span>{t('taskQueue.detail.colStatus')}</span>
          <ChevronsUpDown size={12} className={sortKey === 'status' ? 'text-[#1677ff]' : 'text-[#c0c6d0]'} />
        </button>
      </div>

      {/* 表体 */}
      <div className="divide-y divide-[#f0f2f5]">
        {isEmpty ? (
          <div className="py-10 text-center text-[12.5px] text-[#9ca3af]">{t('taskQueue.detail.noMatchNodes')}</div>
        ) : model.isGrouped ? (
          filteredGroups.map(group => {
            const expanded = expandedHosts.has(group.key)
            return (
              <div key={group.key}>
                {/* 主机父行 */}
                <div
                  onClick={() => onToggleHost(group.key)}
                  className="grid grid-cols-[1.35fr_0.95fr_1.75fr_1fr] gap-3 items-center px-6 py-3 bg-[#fafbfd]/80 hover:bg-[#f3f6fa] cursor-pointer transition-colors"
                >
                  <div className="flex items-center gap-2 min-w-0">
                    <span className="text-[#9ca3af] shrink-0">
                      {expanded ? <ChevronDown size={14} /> : <ChevronRight size={14} />}
                    </span>
                    <Server size={14} className="text-[#8c95a4] shrink-0" />
                    <span className="text-[13px] font-semibold text-[#111827] font-mono truncate" title={group.hostIp}>
                      {group.hostIp}
                    </span>
                  </div>
                  <div className="text-[12.5px] text-[#6b7280] truncate">{group.countLabel}</div>
                  <div className="flex items-center gap-2.5 min-w-0">
                    <InlineBar pct={group.progress} status={group.status} />
                    {group.fileName && (
                      <span className="text-[12px] text-[#6b7280] truncate max-w-[96px]" title={group.fileName}>
                        {group.fileName}
                      </span>
                    )}
                  </div>
                  <div className="flex justify-end">
                    <StatusCell status={group.status} text={group.statusText} />
                  </div>
                </div>

                {/* 云机子行 */}
                {expanded && (
                  <div className="divide-y divide-[#f5f6f8] border-t border-[#f0f2f5]">
                    {group.children.map(child => (
                      <div
                        key={child.key}
                        className="grid grid-cols-[1.35fr_0.95fr_1.75fr_1fr] gap-3 items-center px-6 py-2.5 bg-white hover:bg-[#fafbfc] transition-colors"
                      >
                        <div className="pl-7 text-[13px] text-[#1f2937] truncate" title={child.label}>
                          {child.label}
                        </div>
                        <div className="text-[12.5px] text-[#6b7280] font-mono truncate" title={child.hostIp}>
                          {child.hostIp}
                        </div>
                        <div className="flex items-center gap-2.5 min-w-0">
                          {child.status === 'running' ? (
                            <>
                              <InlineBar pct={child.progress} status="running" />
                              <span className="text-[12px] text-[#6b7280] truncate" title={child.detailText}>
                                {child.fileName || child.detailText}
                              </span>
                            </>
                          ) : (
                            <span
                              className={`text-[12.5px] truncate ${child.status === 'failed' ? 'text-[#ef4444]' : 'text-[#6b7280]'}`}
                              title={child.error || child.detailText}
                            >
                              {child.detailText}
                            </span>
                          )}
                        </div>
                        <div className="flex justify-end">
                          <StatusCell status={child.status} text={child.statusText} />
                        </div>
                      </div>
                    ))}
                  </div>
                )}
              </div>
            )
          })
        ) : (
          filteredFlat.map(row => (
            <div
              key={row.key}
              className="grid grid-cols-[1.35fr_0.95fr_1.75fr_1fr] gap-3 items-center px-6 py-3 bg-white hover:bg-[#fafbfc] transition-colors"
            >
              <div className="flex items-center gap-2 min-w-0">
                <Server size={14} className="text-[#8c95a4] shrink-0" />
                <span className="text-[13px] font-medium text-[#111827] truncate" title={row.label}>
                  {row.label}
                </span>
              </div>
              <div className="text-[12.5px] text-[#6b7280] font-mono truncate" title={row.hostIp}>
                {row.hostIp}
              </div>
              <div className="flex items-center gap-2.5 min-w-0">
                {row.status === 'running' || (row.status === 'done' && model.isFileTask) ? (
                  <>
                    <InlineBar pct={row.progress} status={row.status} />
                    <span className="text-[12px] text-[#6b7280] truncate" title={row.detailText}>
                      {row.detailText}
                    </span>
                  </>
                ) : (
                  <span
                    className={`text-[12.5px] truncate ${row.status === 'failed' ? 'text-[#ef4444]' : 'text-[#6b7280]'}`}
                    title={row.error || row.detailText}
                  >
                    {row.detailText}
                  </span>
                )}
              </div>
              <div className="flex justify-end">
                <StatusCell status={row.status} text={row.statusText} />
              </div>
            </div>
          ))
        )}
      </div>
    </div>
  )
}
