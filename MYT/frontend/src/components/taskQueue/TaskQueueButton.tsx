import { useRef, useState, useEffect, useLayoutEffect, useCallback } from 'react'
import { createPortal } from 'react-dom'
import { useTranslation } from 'react-i18next'
import { useTaskQueue } from '../../hooks/taskQueue/useTaskQueue'
import TaskQueuePanel from './TaskQueuePanel'
import { ClockGlyph } from './TaskQueueGlyphs'
import { useDropdownEnter, animateDropdownOut } from '../../hooks/ui/anim/useModalAnimation'

export default function TaskQueueButton() {
  const { t } = useTranslation()
  const { activeCount, failedCount, isPanelOpen, closePanel: closeCtxPanel } = useTaskQueue()
  const [open, setOpen] = useState(false)
  const closingRef = useRef(false) // 退场动画播放中：忽略重复关闭/切换
  const panelRef = useRef<HTMLDivElement>(null)
  useDropdownEnter(panelRef, open)
  const containerRef = useRef<HTMLDivElement>(null)
  const [pos, setPos] = useState({ top: 0, right: 0 })

  // 响应业务模块 openPanel() 调用
  useEffect(() => {
    if (isPanelOpen && !open && !closingRef.current) {
      setOpen(true)
    }
  }, [isPanelOpen, open])

  const closePanel = useCallback(() => {
    if (closingRef.current) return
    closingRef.current = true
    closeCtxPanel()
    animateDropdownOut(panelRef.current, () => {
      closingRef.current = false
      setOpen(false)
    })
  }, [closeCtxPanel])

  // 计算面板定位（贴按钮右下，fixed 到 body，避免被顶部栏层叠上下文裁剪）
  useLayoutEffect(() => {
    if (!open || !containerRef.current) return
    const update = () => {
      const r = containerRef.current!.getBoundingClientRect()
      setPos({ top: r.bottom + 4, right: window.innerWidth - r.right })
    }
    update()
    window.addEventListener('resize', update)
    return () => window.removeEventListener('resize', update)
  }, [open])

  // 点击面板与触发按钮外部任意位置（含任务详情等弹窗区域）即关闭任务队列浮层
  useEffect(() => {
    if (!open) return
    const handler = (e: MouseEvent) => {
      const target = e.target as Node
      if (containerRef.current?.contains(target) || panelRef.current?.contains(target)) return
      closePanel()
    }
    document.addEventListener('mousedown', handler)
    return () => document.removeEventListener('mousedown', handler)
  }, [open, closePanel])

  const toggle = useCallback(() => {
    if (closingRef.current) return
    if (open) closePanel()
    else setOpen(true)
  }, [open, closePanel])

  const badge = activeCount > 0 ? activeCount : failedCount > 0 ? failedCount : 0
  const badgeType = activeCount > 0 ? 'bg-[#2f6fd6]' : 'bg-[#d4483f]'

  return (
    <div className="relative" ref={containerRef}>
      <button
        onClick={toggle}
        className={`h-6 px-2 flex items-center text-[11px] rounded-lg transition-colors cursor-pointer gap-1.5 ${open ? 'bg-[#e9f1fc] text-[#2f6fd6]' : 'text-gray-500 hover:text-blue-500 hover:bg-gray-200'}`}
        title={t('taskQueue.title')}
      >
        {/* 时钟图标 */}
        <ClockGlyph size={13} />
        <span>{t('taskQueue.title')}</span>
        {badge > 0 && (
          <span className={`min-w-[17px] h-[17px] px-1 flex items-center justify-center rounded-full text-[9.5px] font-bold text-white ${badgeType}`}>
            {badge > 99 ? '99+' : badge}
          </span>
        )}
      </button>

      {open && createPortal(
        // 层级约定：面板属全局反馈 UI，抬到顶层梯队（与 Select 下拉同档 9999），
        // 高于一切弹窗/右键菜单，保证不被遮（用户决策 2026-12，推翻 2026-09 的让位策略）。
        <div ref={panelRef} style={{ position: 'fixed', top: pos.top, right: pos.right, zIndex: 9999 }}>
          <TaskQueuePanel onClose={closePanel} />
        </div>,
        document.body
      )}
    </div>
  )
}
