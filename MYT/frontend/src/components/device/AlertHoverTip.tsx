// 设备告警 hover 大浮层（⚠️ 触发）：受控 enterDelay + 逐条渲染告警列表。

import { useEffect, useLayoutEffect, useRef, useState, type ReactNode } from 'react'
import { createPortal } from 'react-dom'
import { AlertTriangle, AlertCircle } from 'lucide-react'
import type { DeviceAlert } from '../../utils/device/deviceAlerts'

interface AlertHoverTipProps {
  alerts: DeviceAlert[]
  /** 翻译函数（t(key, values)），由调用方注入避免组件再订阅 i18n */
  t: (key: string, opts?: any) => string
  /** 触发元素（通常是 ⚠️ 图标；调用方负责 onClick 弹详情） */
  children: ReactNode
}

const ENTER_DELAY_MS = 150
const VIEWPORT_MARGIN = 8

/**
 * 告警 hover 浮层（2026-12）：替代 ⚠️ 上的原生 title——多原因告警逐条渲染
 * （severity 色点 + 文案），max-w 360px、z-50。
 * fixed + portal 到 body 定位（参照 MenuDropdown/Modal 先例）：侧栏/表格的
 * overflow 与 transform 祖先都不会裁切它。触发时记 getBoundingClientRect，
 * 渲染后按浮层实测尺寸水平 clamp 到视口内、垂直默认上方空间不足翻到下方；
 * 打开期间跟随 scroll(capture)/resize 实时重算。
 * 受控 hover（onMouseEnter/Leave + 150ms 延迟）代替 CSS group-hover：延迟防
 * 掠过误弹；stopPropagation 防触发行级 hover 行为；浮层 pointer-events-none
 * 防抢鼠标焦点。
 */
export default function AlertHoverTip({ alerts, t, children }: AlertHoverTipProps) {
  const [open, setOpen] = useState(false)
  const [pos, setPos] = useState<{ top: number; left: number } | null>(null)
  const triggerRef = useRef<HTMLSpanElement>(null)
  const panelRef = useRef<HTMLDivElement>(null)
  const rectRef = useRef<DOMRect | null>(null)
  const timerRef = useRef<ReturnType<typeof setTimeout> | null>(null)

  const clearTimer = () => {
    if (timerRef.current !== null) {
      clearTimeout(timerRef.current)
      timerRef.current = null
    }
  }
  useEffect(() => clearTimer, [])

  // 打开期间实时重算位置：scroll 用 capture 捕获任意祖先容器滚动
  useLayoutEffect(() => {
    if (!open) return
    const update = () => {
      const rect = rectRef.current ?? triggerRef.current?.getBoundingClientRect()
      if (!rect) return
      rectRef.current = rect
      const pw = panelRef.current?.offsetWidth ?? 200
      const ph = panelRef.current?.offsetHeight ?? 60
      const vw = window.innerWidth
      // 水平：以触发元素中心为基准，clamp 到视口内
      let left = rect.left + rect.width / 2 - pw / 2
      left = Math.min(Math.max(VIEWPORT_MARGIN, left), vw - VIEWPORT_MARGIN - pw)
      // 垂直：默认上方，空间不足翻到下方
      let top = rect.top - ph - VIEWPORT_MARGIN
      if (top < VIEWPORT_MARGIN) top = rect.bottom + VIEWPORT_MARGIN
      top = Math.min(top, window.innerHeight - VIEWPORT_MARGIN - ph)
      setPos({ top, left })
    }
    update()
    window.addEventListener('scroll', update, true)
    window.addEventListener('resize', update)
    return () => {
      window.removeEventListener('scroll', update, true)
      window.removeEventListener('resize', update)
    }
  }, [open])

  const enter = (e: React.MouseEvent) => {
    e.stopPropagation()
    clearTimer()
    timerRef.current = setTimeout(() => {
      const rect = triggerRef.current?.getBoundingClientRect()
      if (!rect) return
      rectRef.current = rect
      setPos(null)
      setOpen(true)
    }, ENTER_DELAY_MS)
  }
  const leave = (e: React.MouseEvent) => {
    e.stopPropagation()
    clearTimer()
    setOpen(false)
    setPos(null)
  }

  if (alerts.length === 0) return <>{children}</>

  return (
    <span ref={triggerRef} className="relative inline-flex" onMouseEnter={enter} onMouseLeave={leave}>
      {children}
      {open && createPortal(
        <div
          ref={panelRef}
          style={{ position: 'fixed', top: pos?.top ?? 0, left: pos?.left ?? 0, visibility: pos ? 'visible' : 'hidden', zIndex: 50 }}
          className="w-max max-w-[360px] px-3 py-2 bg-gray-800 text-white text-xs rounded-lg shadow-lg pointer-events-none text-left"
        >
          <div className="flex flex-col gap-1.5">
            {alerts.map(a => (
              <div key={a.key} className="flex items-start gap-1.5">
                {a.severity === 'error'
                  ? <AlertCircle size={12} className="text-red-400 shrink-0 mt-[3px]" />
                  : <AlertTriangle size={12} className="text-amber-400 shrink-0 mt-[3px]" />}
                <div className="leading-snug">{t(a.messageKey, a.values)}</div>
              </div>
            ))}
          </div>
        </div>,
        document.body
      )}
    </span>
  )
}
