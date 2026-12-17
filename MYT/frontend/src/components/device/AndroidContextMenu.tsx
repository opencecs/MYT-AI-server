// 云机右键菜单（通用：卡片/坑位表共用）。

import { useLayoutEffect, useRef, useState, useEffect } from 'react'
import { createPortal } from 'react-dom'
import { gsap } from 'gsap'
import { useGSAP } from '@gsap/react'
import { ChevronRight } from 'lucide-react'
import AndroidSubmenu from './AndroidSubmenu'

gsap.registerPlugin(useGSAP)

export interface MenuItemConfig {
  icon: React.ComponentType<{ size?: number; className?: string }>
  label: string
  disabled?: boolean
  /** 点击回调；带 children 的父项不触发（展开子菜单） */
  onClick?: () => void
  /** 二级子菜单（hover 父项右侧飞出）；父项本身不触发 onClick，箭头指示可展开 */
  children?: MenuGroup[]
}
export interface MenuGroup {
  items: MenuItemConfig[]
  danger?: boolean
  /** 子菜单内的分组小标题（灰色小字，如「硬件与坑位」）；主菜单组忽略此字段 */
  title?: string
}

interface Props {
  x: number
  y: number
  groups: MenuGroup[]
  /** 顶部快捷按钮区（Win11 风格：图标在上/文字在下，五项等宽铺满）；复用 MenuItemConfig，
   *  关闭逻辑沿用现有模式——onClick 里自带关闭，组件不代关。空数组不渲染。 */
  quickActions?: MenuItemConfig[]
  /** 菜单宽度（px），默认 200；带 quickActions 的调用方传更宽值让按钮间距舒展 */
  width?: number
  onClose: () => void
}

/**
 * 安卓云机右键/操作菜单：带边界检测的定位 + gsap 入场动画 + 分组渲染 + 二级子菜单
 * （hover 父项右侧飞出，子菜单渲染见 AndroidSubmenu）。
 * 截图模式右键、坑位模式操作按钮共用。
 */
function AndroidContextMenu({ x, y, groups, quickActions, width = 200, onClose }: Props) {
  const ref = useRef<HTMLDivElement>(null)
  const [pos, setPos] = useState({ x, y })
  const [openSubmenu, setOpenSubmenu] = useState<{ key: string; anchor: DOMRect; groups: MenuGroup[] } | null>(null)
  const submenuCloseTimer = useRef<number | null>(null)
  /** 悬停其它父项立即换开新子菜单；离开父项/子菜单延迟关闭（滑过间隙不掉菜单） */
  const openSubmenuNow = (key: string, anchor: DOMRect, children: MenuGroup[]) => {
    if (submenuCloseTimer.current !== null) { window.clearTimeout(submenuCloseTimer.current); submenuCloseTimer.current = null }
    setOpenSubmenu({ key, anchor, groups: children })
  }
  const scheduleSubmenuClose = () => {
    if (submenuCloseTimer.current !== null) window.clearTimeout(submenuCloseTimer.current)
    submenuCloseTimer.current = window.setTimeout(() => { submenuCloseTimer.current = null; setOpenSubmenu(null) }, 180)
  }
  const cancelSubmenuClose = () => {
    if (submenuCloseTimer.current !== null) { window.clearTimeout(submenuCloseTimer.current); submenuCloseTimer.current = null }
  }
  /** 移入非父项主菜单区域（普通项/快捷按钮）：子菜单立即关闭，不留双选中态 */
  const closeSubmenuNow = () => {
    if (submenuCloseTimer.current !== null) { window.clearTimeout(submenuCloseTimer.current); submenuCloseTimer.current = null }
    setOpenSubmenu(null)
  }
  // 组件卸载时清掉排定的关闭定时器，避免对已卸载组件 setState / 计时器泄漏
  useEffect(() => () => {
    if (submenuCloseTimer.current !== null) window.clearTimeout(submenuCloseTimer.current)
  }, [])

  useLayoutEffect(() => {
    const el = ref.current
    if (!el) return
    const h = el.offsetHeight
    const w = el.offsetWidth
    const maxX = window.innerWidth - w - 4
    const nx = Math.max(4, Math.min(x, maxX))
    const margin = 4
    const vh = window.innerHeight
    let ny = y
    if (y + h + margin > vh) {
      ny = vh - h - margin
    }
    if (ny < margin) ny = margin
    setPos({ x: nx, y: ny })
  }, [x, y])

  useGSAP(() => {
    if (!ref.current) return
    gsap.fromTo(ref.current, { scale: 0.9, autoAlpha: 0 }, { scale: 1, autoAlpha: 1, duration: 0.18, ease: 'power3.out' })
  }, [])

  return createPortal(
    <div className="fixed inset-0 z-50" onClick={onClose} onContextMenu={e => { e.preventDefault(); onClose() }}>
      <div ref={ref} role="menu" className="fixed top-0 left-0 bg-white border border-gray-200 rounded-lg shadow-lg py-1 max-h-[calc(100vh-8px)] overflow-y-auto scrollbar-thin" style={{ left: pos.x, top: pos.y, width }} onClick={e => e.stopPropagation()}
        /* 容器级兜底：进入主菜单取消排定的子菜单关闭；离开主菜单（含滑向 portal 出去的
           子菜单的间隙）排定 180ms 关闭，子菜单 onMouseEnter 会取消——整菜单失焦后
           子菜单不再永久残留 */
        onMouseEnter={cancelSubmenuClose}
        onMouseLeave={scheduleSubmenuClose}
      >
        {/* 顶部快捷按钮区（Win11 风格）：图标在上/文字在下，五项 flex-1 等宽铺满整行；
            观感与下方列表项一致——图标中性灰、文字深灰、hover 三态同列表项，默认透明底 */}
        {quickActions && quickActions.length > 0 && (
          <div className="flex px-1 py-1 border-b border-gray-100 mb-1" onMouseEnter={closeSubmenuNow}>
            {quickActions.map((item, i) => {
              const Icon = item.icon
              const color = item.disabled
                ? 'text-gray-300 cursor-not-allowed'
                : 'text-gray-700 hover:bg-blue-50 hover:text-blue-600'
              return (
                <button
                  key={i}
                  role="menuitem"
                  disabled={item.disabled}
                  onClick={item.disabled ? undefined : item.onClick}
                  className={`flex flex-1 flex-col items-center justify-center gap-1 px-1 py-2 rounded-md cursor-pointer ${color}`}
                >
                  <Icon size={20} className={`shrink-0 ${item.disabled ? '' : 'text-gray-500'}`} />
                  <span className={`text-[11px] leading-none whitespace-nowrap ${item.disabled ? 'text-gray-300' : 'text-gray-700'}`}>{item.label}</span>
                </button>
              )
            })}
          </div>
        )}
        {/* 空组不渲染（v2 模式砍掉部分功能后组可能为空，避免残留分隔线） */}
        {groups.filter(g => g.items.length > 0).map((group, gi) => (
          <div key={gi} onMouseEnter={closeSubmenuNow}>
            {gi > 0 && <div className="border-t border-gray-100 my-1" />}
            {group.items.map((item, ii) => {
              const Icon = item.icon
              const key = `${gi}-${ii}`
              if (item.children) {
                return (
                  <ParentMenuItem
                    key={ii}
                    item={item}
                    open={openSubmenu?.key === key}
                    onOpen={e => openSubmenuNow(key, (e.currentTarget as HTMLElement).getBoundingClientRect(), item.children ?? [])}
                    onHoverOther={cancelSubmenuClose}
                    onLeave={scheduleSubmenuClose}
                  />
                )
              }
              const base = 'w-full text-left flex items-center gap-2 px-3 py-1.5 text-xs cursor-pointer'
              const color = item.disabled
                ? 'text-gray-300 cursor-not-allowed'
                : group.danger
                  ? 'text-red-600 hover:bg-red-50'
                  : 'text-gray-700 hover:bg-blue-50 hover:text-blue-600'
              return (
                <button
                  key={ii}
                  role="menuitem"
                  disabled={item.disabled}
                  onClick={item.disabled ? undefined : item.onClick}
                  className={`${base} ${color}`}
                  onMouseEnter={closeSubmenuNow}
                >
                  <Icon size={14} className="shrink-0" />
                  <span className="truncate">{item.label}</span>
                </button>
              )
            })}
          </div>
        ))}
      </div>
      {/* 子菜单 portal 到 body：主菜单容器经 gsap 动画后残留内联 transform，会成为内部
          fixed 后代的包含块（子菜单被塞进主菜单内部左上角），必须脱离该容器渲染；
          z-[60] 高于主菜单遮罩（z-50），避免显示被盖、点击被遮罩拦截。 */}
      {openSubmenu && createPortal(
        <AndroidSubmenu
          anchor={openSubmenu.anchor}
          groups={openSubmenu.groups}
          onMouseEnter={cancelSubmenuClose}
          onMouseLeave={scheduleSubmenuClose}
        />,
        document.body,
      )}
    </div>,
    document.body,
  )
}

export default AndroidContextMenu

/** 带子菜单的父项：hover 打开子菜单 / 移出延迟关闭，右侧 › 箭头，样式与普通项一致。 */
function ParentMenuItem({ item, open, onOpen, onHoverOther, onLeave }: {
  item: MenuItemConfig
  open: boolean
  onOpen: (e: React.MouseEvent<HTMLElement>) => void
  onHoverOther: () => void
  onLeave: () => void
}) {
  const Icon = item.icon
  return (
    <button
      role="menuitem"
      className={`w-full text-left flex items-center gap-2 px-3 py-1.5 text-xs cursor-pointer ${open ? 'bg-blue-50 text-blue-600' : 'text-gray-700 hover:bg-blue-50 hover:text-blue-600'}`}
      onMouseEnter={e => onOpen(e)}
      onMouseLeave={onLeave}
    >
      <Icon size={14} className="shrink-0" />
      <span className="truncate">{item.label}</span>
      <ChevronRight size={12} className="shrink-0 ml-auto text-gray-400" />
    </button>
  )
}
