import { useMemo, useState } from 'react'
import { useTranslation } from 'react-i18next'
import { X } from 'lucide-react'
import { useTaskQueue } from '../../hooks/taskQueue/useTaskQueue'
import { ClockGlyph } from './TaskQueueGlyphs'
import { isActiveTask, isTerminal } from './taskQueuePanelUtils'
import TaskRow from './TaskQueueRow'

type PanelTab = 'all' | 'running' | 'abnormal'

/** 任务队列浮层面板（TaskQueueButton 的 portal 内容）：简洁头部 + 三段筛选 + 紧凑任务行。 */
export default function TaskQueuePanel({ onClose }: { onClose?: () => void }) {
  const { t } = useTranslation()
  const { tasks, clearFinished, openTaskDetail } = useTaskQueue()
  const [tab, setTab] = useState<PanelTab>('all')

  const counts = useMemo(() => {
    let running = 0
    let abnormal = 0
    let finished = 0
    for (const item of tasks) {
      if (isActiveTask(item.status)) running++
      if (item.status === 'failed' || item.failed > 0) abnormal++
      if (isTerminal(item.status)) finished++
    }
    return { all: tasks.length, running, abnormal, finished }
  }, [tasks])

  const filteredTasks = useMemo(() => {
    if (tab === 'running') return tasks.filter(item => isActiveTask(item.status))
    if (tab === 'abnormal') return tasks.filter(item => item.status === 'failed' || item.failed > 0)
    return tasks
  }, [tasks, tab])

  const tabs: Array<{ key: PanelTab; label: string; count: number }> = [
    { key: 'all', label: t('taskQueue.tabs.all'), count: counts.all },
    { key: 'running', label: t('taskQueue.tabs.running'), count: counts.running },
    { key: 'abnormal', label: t('taskQueue.tabs.abnormal'), count: counts.abnormal },
  ]

  return (
    <div
      className="w-[420px] max-h-[580px] bg-white rounded-[16px] overflow-hidden flex flex-col select-none"
      style={{ boxShadow: '0 0 0 1px rgba(15,23,42,0.07), 0 12px 36px -8px rgba(15,23,42,0.18), 0 4px 12px rgba(15,23,42,0.06)' }}
    >
      {/* 头部：标题 + 清除已完成 + 关闭 */}
      <div className="px-5 pt-4 pb-3 flex items-center justify-between shrink-0">
        <span className="text-[15.5px] font-semibold text-[#111827] tracking-tight">{t('taskQueue.title')}</span>
        <div className="flex items-center gap-3">
          <button
            disabled={counts.finished === 0}
            onClick={clearFinished}
            className="text-[13px] font-medium text-[#1677ff] hover:text-[#0958d9] disabled:text-[#c0c6d0] disabled:cursor-default cursor-pointer transition-colors"
          >
            {t('taskQueue.clearFinished')}
          </button>
          {onClose && (
            <button
              onClick={onClose}
              aria-label={t('button.close')}
              className="w-6 h-6 flex items-center justify-center rounded-md text-[#6b7280] hover:text-[#111827] hover:bg-[#f3f4f6] cursor-pointer transition-colors"
            >
              <X size={16} />
            </button>
          )}
        </div>
      </div>

      {/* 三段筛选 Tab：全部 / 进行中 / 异常 */}
      <div className="px-5 pb-3.5 border-b border-[#f0f2f5] shrink-0">
        <div className="grid grid-cols-3 bg-[#f3f4f6] p-[3px] rounded-[10px]">
          {tabs.map(item => {
            const active = tab === item.key
            return (
              <button
                key={item.key}
                onClick={() => setTab(item.key)}
                className={`py-[6px] text-[13px] rounded-[7px] transition-all cursor-pointer tabular-nums ${
                  active
                    ? 'bg-white text-[#111827] font-medium shadow-[0_1px_2px_rgba(0,0,0,0.06)]'
                    : 'text-[#6b7280] hover:text-[#374151]'
                }`}
              >
                {item.label} ({item.count})
              </button>
            )
          })}
        </div>
      </div>

      {/* 列表 */}
      <div className="flex-1 overflow-y-auto scrollbar-thin divide-y divide-[#f0f2f5]">
        {filteredTasks.length === 0 ? (
          <div className="py-14 flex flex-col items-center gap-3">
            <span className="w-11 h-11 rounded-full flex items-center justify-center bg-[#f3f4f6] text-[#9ca3af]">
              <ClockGlyph size={20} />
            </span>
            <div className="text-[12.5px] text-[#9ca3af]">
              {tasks.length === 0 ? t('taskQueue.empty') : t('taskQueue.emptyFiltered')}
            </div>
          </div>
        ) : (
          filteredTasks.map(task => (
            <TaskRow
              key={task.id}
              task={task}
              onOpenDetail={() => {
                openTaskDetail(task.id)
                onClose?.()
              }}
            />
          ))
        )}
      </div>
    </div>
  )
}
