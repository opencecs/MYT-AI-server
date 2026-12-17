// 通用弹窗壳：遮罩 + 内容卡片 + 可选标题栏/关闭按钮 + Escape/点遮罩关闭 + 入场动画。

import { useEffect, useRef, type CSSProperties, type ReactNode } from 'react'
import { createPortal } from 'react-dom'
import { useModalEnter } from '../../hooks/ui/anim/useModalAnimation'

interface ModalProps {
  onClose: () => void
  /** 标题栏文案；不传则不渲染标题栏（无头弹窗自绘头部） */
  title?: ReactNode
  /** 标题栏副文案（title 存在时渲染在标题下方小字） */
  subtitle?: ReactNode
  /** 头部右侧附加内容（× 按钮左侧，flex 排列与头部等高）：刷新/筛选等轻量动作入口。
   *  可选 prop，不传零渲染——其他调用方零影响。 */
  headerExtra?: ReactNode
  /** 不传则不渲染 footer 区（内容区滚动到底） */
  footer?: ReactNode
  /** 内容卡片宽度类（默认 w-[440px]，与各弹窗现值逐一对齐） */
  width?: string
  /** 内容卡片最大高度类（默认 max-h-[85vh]） */
  maxHeight?: string
  /** false 时禁用 Escape/点遮罩/关闭按钮（强交互弹窗，如必须先做选择） */
  closable?: boolean
  /** false 时点遮罩不关闭（Escape 与 × 仍可关；表单类弹窗防误触） */
  clickOverlayToClose?: boolean
  /** true 时标题栏不渲染 × 按钮（title 存在但关闭入口在别处） */
  hideClose?: boolean
  /** 标题文字类（默认 text-gray-800；个别弹窗原为 text-gray-700 等时传入覆盖） */
  titleClass?: string
  /** 副标题文字类（默认 text-[10px] text-gray-400） */
  subtitleClass?: string
  /** footer 区类（覆盖默认无背景的 flex justify-end gap-2 px-5 py-3 border-t border-gray-100） */
  footerClass?: string
  /** 内容区类（覆盖默认 px-5 py-4；含 padding 与 scrollbar 等） */
  bodyClass?: string
  /** 渲染到 body（默认 true）：避免挂在有 transform 祖先（如截图卡片网格/弹窗内）的子树里导致 fixed 遮罩被裁剪压缩 */
  portal?: boolean
  /** 内容卡片完整类（覆盖默认 bg-white rounded-2xl shadow-xl；默认规格的弹窗不传） */
  contentClass?: string
  /** 内容卡片附加类（追加在默认规格后，微调用） */
  contentClassName?: string
  /** 内容卡片内联样式（主题色弹窗用，如 agent 系 c.surface/c.line） */
  contentStyle?: CSSProperties
  /** 遮罩层附加类（含遮罩色，如 bg-black/40 backdrop-blur-sm；不传默认 bg-black/30） */
  overlayClassName?: string
  /** 遮罩 z-index 类（默认 z-50；嵌套弹窗用 z-[200] 等） */
  overlayZ?: string
  children: ReactNode
}

/** 默认视觉规格与现有 modal-overlay 弹窗一致：bg-black/30 遮罩 + white rounded-2xl shadow-xl 卡片。 */
export default function Modal({
  onClose, title, subtitle, subtitleClass, headerExtra, footer, footerClass,
  width = 'w-[440px]', maxHeight = 'max-h-[85vh]',
  closable = true, clickOverlayToClose = true, hideClose = false, portal = true, titleClass = 'text-gray-800', bodyClass = 'px-5 py-4',
  contentClass = '', contentClassName = '', contentStyle, overlayClassName = '', overlayZ = 'z-50', children,
}: ModalProps) {
  const rootRef = useRef<HTMLDivElement>(null)
  useModalEnter(rootRef)

  useEffect(() => {
    if (!closable) return
    const handleKey = (e: KeyboardEvent) => {
      if (e.key === 'Escape') onClose()
    }
    document.addEventListener('keydown', handleKey)
    return () => document.removeEventListener('keydown', handleKey)
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [closable])

  const shell = (
    <div
      className={`fixed inset-0 ${overlayZ} flex items-center justify-center modal-overlay ${overlayClassName || 'bg-black/30'}`}
      ref={rootRef}
      onClick={closable && clickOverlayToClose ? onClose : undefined}
    >
      <div
        className={`modal-content ${contentClass || `bg-white rounded-2xl shadow-xl ${width} ${maxHeight}`} flex flex-col ${contentClassName}`}
        style={contentStyle}
        onClick={e => e.stopPropagation()}
      >
        {title !== undefined && (
          <div className="flex items-center justify-between px-5 py-3 border-b border-gray-100">
            <div className="min-w-0">
              <div className={`text-sm font-semibold truncate ${titleClass}`}>{title}</div>
              {subtitle && <div className={`text-[10px] text-gray-400 mt-0.5 truncate ${subtitleClass ?? ''}`}>{subtitle}</div>}
            </div>
            <div className="flex items-center gap-1 shrink-0 ml-2">
              {headerExtra}
              {closable && !hideClose && (
                <button onClick={onClose}
                  className="text-gray-400 hover:text-gray-600 text-lg leading-none w-7 h-7 flex items-center justify-center rounded-lg hover:bg-gray-100 shrink-0">&times;</button>
              )}
            </div>
          </div>
        )}
        <div className={`flex-1 overflow-y-auto ${bodyClass}`}>{children}</div>
        {footer && (
          <div className={`flex justify-end gap-2 px-5 py-3 border-t border-gray-100 ${footerClass ?? ''}`}>{footer}</div>
        )}
      </div>
    </div>
  )

  return portal ? createPortal(shell, document.body) : shell
}
