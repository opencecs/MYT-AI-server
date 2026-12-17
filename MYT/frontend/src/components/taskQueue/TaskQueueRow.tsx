import { useTranslation } from 'react-i18next'
import { AlertCircle, Ban, Check, ChevronRight } from 'lucide-react'
import { TaskQueueItem, taskTypeLabel } from '../../hooks/taskQueue/types'
import {
  buildTaskSummary,
  computeTaskProgress,
  isActiveTask,
  targetDisplay,
  targetFullList,
  timeText,
} from './taskQueuePanelUtils'

/** 状态图标方块（36×36 圆角瓷砖）：运行中旋转蓝环 / 完成绿勾 / 失败红感叹 / 取消灰禁。 */
function StatusTile({ status }: { status: TaskQueueItem['status'] }) {
  if (isActiveTask(status)) {
    return (
      <span className="w-9 h-9 rounded-[10px] bg-[#eaf3ff] text-[#1677ff] flex items-center justify-center shrink-0">
        <svg className="w-[18px] h-[18px] animate-spin" viewBox="0 0 24 24" fill="none">
          <circle cx="12" cy="12" r="8.5" stroke="currentColor" strokeOpacity="0.18" strokeWidth="2.4" />
          <path d="M12 3.5a8.5 8.5 0 0 1 8.5 8.5" stroke="currentColor" strokeWidth="2.4" strokeLinecap="round" />
        </svg>
      </span>
    )
  }
  if (status === 'completed') {
    return (
      <span className="w-9 h-9 rounded-[10px] bg-[#eafaf0] text-[#16a34a] flex items-center justify-center shrink-0">
        <Check size={17} strokeWidth={2.4} />
      </span>
    )
  }
  if (status === 'failed') {
    return (
      <span className="w-9 h-9 rounded-[10px] bg-[#fef1f1] text-[#ef4444] flex items-center justify-center shrink-0">
        <AlertCircle size={17} strokeWidth={2.1} />
      </span>
    )
  }
  return (
    <span className="w-9 h-9 rounded-[10px] bg-[#f3f4f6] text-[#6b7280] flex items-center justify-center shrink-0">
      <Ban size={16} strokeWidth={2} />
    </span>
  )
}

/** 单条任务行：左侧状态瓷砖 + 标题/目标/时间 + 运行中进度条 + 单行状态副文 + 右侧箭头。 */
export default function TaskRow({ task, onOpenDetail }: { task: TaskQueueItem; onOpenDetail: () => void }) {
  const { t } = useTranslation()
  const label = t(taskTypeLabel[task.type] || task.type)
  const target = targetDisplay(task)
  const fullTargets = targetFullList(task)
  const active = isActiveTask(task.status)
  const pct = computeTaskProgress(task)
  const summary = buildTaskSummary(task, 'row')

  return (
    <div
      onClick={onOpenDetail}
      className="px-5 py-3.5 flex items-center gap-3.5 hover:bg-[#f9fafb] cursor-pointer transition-colors group"
    >
      <StatusTile status={task.status} />

      <div className="flex-1 min-w-0">
        {/* 第一行：任务名 + 目标摘要 + 开始时间 */}
        <div className="flex items-baseline gap-1.5 min-w-0">
          <span className="text-[13.5px] font-semibold text-[#111827] shrink-0 leading-snug">{label}</span>
          {target && (
            <span
              className="text-[12.5px] text-[#6b7280] truncate flex-1 leading-snug"
              title={fullTargets.length > 1 ? fullTargets.join('\n') : target}
            >
              {target}
            </span>
          )}
          {task.startTime && (
            <span className="text-[12px] text-[#9ca3af] tabular-nums shrink-0 ml-auto pl-2">
              {timeText(task.startTime)}
            </span>
          )}
        </div>

        {/* 第二行（仅进行中展示）：4px 细进度条（0% 走滑动不定态） */}
        {active && (
          <div className="mt-2 h-[4px] rounded-full bg-[#e5e7eb] overflow-hidden">
            {pct <= 0 ? (
              <div className="h-full w-[36%] rounded-full bg-[#1677ff] animate-[tqslide_1.4s_ease-in-out_infinite]" />
            ) : (
              <div
                className="h-full rounded-full bg-[#1677ff] transition-[width] duration-300 ease-out"
                style={{ width: `${Math.min(100, Math.max(0, pct))}%` }}
              />
            )}
          </div>
        )}

        {/* 第三行：单行进度/结果摘要 */}
        <div
          className={`mt-1.5 text-[12px] truncate leading-snug ${summary.isError ? 'text-[#ef4444]' : 'text-[#6b7280]'}`}
          title={summary.text}
        >
          {summary.text}
        </div>
      </div>

      <ChevronRight size={15} className="text-[#c4cad4] group-hover:text-[#6b7280] shrink-0 transition-colors" />
    </div>
  )
}
