// 右键菜单二级子菜单：hover 主菜单父项后右侧飞出（贴屏幕右缘时翻转到左侧）。
// 分组结构与主菜单一致（MenuGroup：可带 title 分组小标题 / danger 红色 / disabled）。

import { useLayoutEffect, useRef, useState } from 'react'
import { gsap } from 'gsap'
import { useGSAP } from '@gsap/react'
import type { MenuGroup } from './AndroidContextMenu'

gsap.registerPlugin(useGSAP)

/** 子菜单宽度：定位翻转计算与渲染共用同一常量，保证两者一致 */
export const SUBMENU_WIDTH = 190

interface Props {
  /** 父项按钮的 getBoundingClientRect 结果（hover 时由主菜单捕获） */
  anchor: DOMRect
  groups: MenuGroup[]
  /** 鼠标进入子菜单：取消主菜单排定的关闭（hover 从父项滑入子菜单的过渡窗口） */
  onMouseEnter: () => void
  /** 鼠标离开子菜单：交回主菜单排定关闭 */
  onMouseLeave: () => void
}

/** 二级飞出菜单：白底/圆角/阴影与主菜单一致，组间分隔线 + 灰色分组小标题。 */
function AndroidSubmenu({ anchor, groups, onMouseEnter, onMouseLeave }: Props) {
  const ref = useRef<HTMLDivElement>(null)
  const [pos, setPos] = useState({ x: anchor.right + 2, y: anchor.top })

  useLayoutEffect(() => {
    const el = ref.current
    if (!el) return
    const margin = 4
    const w = el.offsetWidth
    const h = el.offsetHeight
    let x = anchor.right + 2
    // 贴屏幕右缘放不下 → 翻转到父项左侧
    if (x + w > window.innerWidth - margin) x = anchor.left - w - 2
    if (x < margin) x = margin
    let y = anchor.top
    if (y + h > window.innerHeight - margin) y = window.innerHeight - h - margin
    if (y < margin) y = margin
    setPos({ x, y })
  }, [anchor])

  useGSAP(() => {
    if (!ref.current) return
    gsap.fromTo(ref.current, { x: -4, autoAlpha: 0 }, { x: 0, autoAlpha: 1, duration: 0.12, ease: 'power2.out' })
  }, [])

  return (
    <div
      ref={ref}
      role="menu"
      className="fixed top-0 left-0 z-[60] bg-white border border-gray-200 rounded-lg shadow-lg py-1 max-h-[calc(100vh-8px)] overflow-y-auto scrollbar-thin"
      style={{ left: pos.x, top: pos.y, width: SUBMENU_WIDTH }}
      onMouseEnter={onMouseEnter}
      onMouseLeave={onMouseLeave}
      onClick={e => e.stopPropagation()}
      onContextMenu={e => { e.preventDefault(); e.stopPropagation() }}
    >
      {/* 空组不渲染（与主菜单同一口径；调用方 filterMenuGroups 已保证父项非空，此处为渲染自防御） */}
      {groups.filter(g => g.items.length > 0).map((group, gi) => (
        <div key={gi}>
          {gi > 0 && <div className="border-t border-gray-100 my-1" />}
          {group.title && <div className="px-3 pt-1.5 pb-0.5 text-[10px] leading-none text-gray-400 select-none">{group.title}</div>}
          {group.items.map((item, ii) => {
            const Icon = item.icon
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
              >
                <Icon size={14} className="shrink-0" />
                <span className="truncate">{item.label}</span>
              </button>
            )
          })}
        </div>
      ))}
    </div>
  )
}

export default AndroidSubmenu
