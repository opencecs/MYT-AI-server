// ROM 拉取弹窗（发布目录选择 + 任务队列提交）。

import { useEffect, useRef, useState } from 'react'
import { useTranslation } from 'react-i18next'
import { Loader2, X } from 'lucide-react'
import { useModalEnter } from '../../../hooks/ui/anim/useModalAnimation'
import { showToast } from '../../../components/ui/Toast'
import { IMAGE_FILE_NAMES, formatBytes, type RomVariantRow } from '../romShared'
import { useRomPullProgress, type RomFileTask } from './useRomPullProgress'
import { useTaskQueue } from '../../../hooks/taskQueue/useTaskQueue'

interface Props {
  host: string
  /** 目标变体（缺失的文件会被逐个下载） */
  variant: RomVariantRow
  onClose: () => void
  /** 任务提交后回调（页面据此关闭弹窗；进度/终态在任务面板 + RomPage 级消费） */
  onDone: () => void
}

/**
 * ROM 下载弹窗：为一个变体补齐缺失的三件套。
 *
 * 服务端契约（POST /image/pull）是**按单文件**下载的：一个变体要三次调用。队列化
 * 后前端只提交 romFilePull 任务（后端编排「逐文件触发 + 1.5s 轮询进度」，一个任务
 * 内顺序执行，避免同变体多任务互相覆盖设备端临时目录），本组件只管 URL 表单与
 * 提交；进度在任务面板（task:updated 回流），终态（toast/刷新）在 RomPage 级
 * useRomTaskCompletion 消费——关闭弹窗/切 tab 不断链。
 */
export default function RomPullDialog({ host, variant, onClose, onDone }: Props) {
  const { t } = useTranslation()
  const rootRef = useRef<HTMLDivElement>(null)
  useModalEnter(rootRef)
  const { openPanel } = useTaskQueue()
  const { tasks, running, initTasks, pullFiles } = useRomPullProgress(host)

  // 缺失文件 = 需要下载的文件；全部就绪时不允许打开（列表按钮会禁用）
  const missing: string[] = variant.missing.length > 0 ? [...variant.missing] : [...IMAGE_FILE_NAMES]
  const [urls, setUrls] = useState<Record<string, string>>(() => {
    const init: Record<string, string> = {}
    for (const f of missing) init[f] = ''
    return init
  })

  // 弹窗打开时重置任务认领（预置 idle 占位行）
  useEffect(() => { initTasks(missing) }, [initTasks, missing.join('|')]) // eslint-disable-line react-hooks/exhaustive-deps

  const start = async () => {
    if (running) return
    // 校验：每个缺失文件都必须填 URL（服务端需要它才知道从哪下载）
    for (const f of missing) {
      if (!urls[f]?.trim()) {
        showToast(t('rom:pull.urlRequired', { filename: f }), 'error')
        return
      }
    }
    try {
      const taskId = await pullFiles(variant.variant, missing.map(f => ({ filename: f, url: urls[f].trim() })))
      showToast(t('rom:pull.taskQueued'), 'success')
      openPanel(taskId)
      onDone()
      onClose()
    } catch (e) {
      showToast(t('rom:pull.taskFailed', { message: String(e) }), 'error')
    }
  }

  const statusText = (task: RomFileTask) => {
    switch (task.status) {
      case 'idle': return t('rom:pull.waiting')
      case 'pending': return t('rom:pull.queued')
      case 'running': {
        if (task.total > 0) {
          const pct = Math.min(100, Math.round((task.downloaded / task.total) * 100))
          return `${pct}%（${formatBytes(task.downloaded)} / ${formatBytes(task.total)}）`
        }
        return `${formatBytes(task.downloaded)}`
      }
      case 'completed': return t('rom:status.ready')
      case 'failed': return task.error || t('rom:status.failed')
      case 'skipped': return task.error || t('rom:pull.waiting')
    }
  }

  const fieldCls = 'w-full rounded-md border border-gray-300 bg-white px-2.5 py-1.5 text-xs text-gray-700 outline-none placeholder:text-gray-400 focus:border-blue-400 disabled:bg-gray-50 disabled:text-gray-400'

  return (
    <div
      className="fixed inset-0 bg-black/30 flex items-center justify-center z-50 modal-overlay"
      ref={rootRef}
      role="dialog"
      aria-modal="true"
      onKeyDown={e => { if (e.key === 'Escape' && !running) onClose() }}
    >
      <div className="bg-white rounded-lg shadow-xl w-[560px] max-w-[calc(100vw-32px)] flex flex-col modal-content" onClick={e => e.stopPropagation()}>
        <div className="flex items-center px-5 pt-4 pb-3 border-b border-gray-100">
          <h3 className="text-sm font-semibold text-gray-800">
            {t('rom:pull.title', { variant: variant.variant })}
          </h3>
          <button
            onClick={onClose}
            className="ml-auto text-gray-400 hover:text-gray-600 cursor-pointer"
            aria-label={t('button.cancel')}
          >
            <X size={16} />
          </button>
        </div>

        <div className="px-5 py-4 flex flex-col gap-3">
          <p className="text-[11px] text-gray-500 leading-relaxed">{t('rom:pull.hint')}</p>
          <div className="text-[11px] text-gray-400">
            {t('rom:pull.targetHost', { host })}
          </div>
          {missing.map(f => {
            const task = tasks.find(x => x.filename === f)
            const failed = task?.status === 'failed'
            const done = task?.status === 'completed'
            return (
              <div key={f} className="flex flex-col gap-1">
                <div className="flex items-center gap-2">
                  <span className="text-xs font-mono text-gray-600 w-28 shrink-0">{f}</span>
                  <input
                    className={fieldCls}
                    value={urls[f] ?? ''}
                    onChange={e => setUrls(prev => ({ ...prev, [f]: e.target.value }))}
                    placeholder={t('rom:pull.urlPlaceholder')}
                  />
                </div>
                {task && task.status !== 'idle' && (
                  <div className="flex items-center gap-1.5 pl-30 text-[11px]">
                    {task.status === 'running' || task.status === 'pending'
                      ? <Loader2 size={11} className="animate-spin text-blue-500" />
                      : null}
                    <span className={
                      done ? 'text-green-600' : failed ? 'text-red-500' : 'text-gray-500'
                    }>{statusText(task)}</span>
                  </div>
                )}
              </div>
            )
          })}
        </div>

        <div className="flex justify-end gap-2 px-5 pb-4">
          <button
            onClick={onClose}
            className="px-3 py-1.5 text-xs bg-gray-100 rounded hover:bg-gray-200 text-gray-700 cursor-pointer"
          >
            {t('button.cancel')}
          </button>
          <button
            onClick={start}
            className="flex items-center gap-1 px-3 py-1.5 text-xs bg-blue-500 rounded hover:bg-blue-600 text-white cursor-pointer"
          >
            {t('rom:pull.start')}
          </button>
        </div>
      </div>
    </div>
  )
}
