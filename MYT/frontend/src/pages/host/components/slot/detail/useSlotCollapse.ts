// 坑位分组与折叠 hook（gsap 折叠动画）。

import { useEffect, useMemo, useRef, useState } from 'react'
import { gsap } from 'gsap'
import { useGSAP } from '@gsap/react'
import { AndroidInfo, SlotExpiry } from '../../../../../types/index'
import { isStatusVisible } from '../../../../../utils/device/containerStatus'
import { type SlotGroup } from './slotViewUtils'

interface Params {
  device: { device_id: string }
  androids: AndroidInfo[]
  slotExpiry: SlotExpiry[]
  slotCount: number
  onlyRunning: boolean
}

/**
 * 坑位折叠 hook（从 SlotView.tsx 拆出）：
 * slotGroups 分组、collapsedSlots 折叠集合、gsap 折叠/展开动画与 slotBodyRefs。
 * 折叠判定与可见集合同口径（isStatusVisible）。
 */
export function useSlotCollapse(p: Params) {
  const { androids, slotExpiry, slotCount, onlyRunning } = p

  const visibleAndroids = useMemo(() => {
    // onlyRunning（云机 tab 的列表模式）：只渲染运行中/启动中的云机（showOffline=false 时
    // 由 MultiDeviceSlotView 传 onlyRunning=!showOffline；created 关闭时同样不可见）。
    // 过滤放在分组之前 —— 下游全部派生（坑位分组 / 折叠判定 / 分组勾选 / 统计 / 行渲染）
    // 自然都基于可见集合，无需各自再判一次。
    return onlyRunning ? androids.filter(a => isStatusVisible(a.status, false)) : androids
  }, [androids, onlyRunning])

  // useMemo：collapsedSlots 的依赖，必须引用稳定——否则每次渲染都是新数组，
  // 下游 useGSAP 的 dependencies 每帧都变（等于每帧重跑折叠动画逻辑）。
  const slotGroups: SlotGroup[] = useMemo(() => {
    const groups = Array.from({ length: slotCount }, (_, i) => {
      const idx = i + 1
      const grouped = visibleAndroids.filter(a => a.indexNum === idx)
      const expire = slotExpiry.find(s => s.index === idx)
      return { index: idx, androids: grouped, expireSlot: expire }
    })
    // onlyRunning 时丢掉没有运行实例的坑位：否则一屏全是「空闲」占位分组
    return onlyRunning ? groups.filter(g => g.androids.length > 0) : groups
  }, [slotCount, visibleAndroids, slotExpiry, onlyRunning])

  // 坑位折叠：默认「没开机的收起、开机的不展开」——一台设备 12~24 个坑位里通常只有 1~3 台在跑，
  // 其余全是空坑位/关机占位，默认展开会让一屏大半是空白行（多选设备时更明显）。
  //
  // userSlotCollapsed 只记「用户手动点过」的坑位：一旦动过就以用户意图为准，自动策略不再介入
  // （与项目既有教训一致——自动合并/派生逻辑不得改写用户 UI 意图）。用户没动过的坑位则完全
  // 跟随云机状态派生，所以「关机自动收起、开机自动展开」都能即时生效。
  const [userSlotCollapsed, setUserSlotCollapsed] = useState<Map<number, boolean>>(new Map())
  // 坑位 body 容器 refs（容器常驻 DOM，折叠/展开走 gsap height+autoAlpha 动画）
  const slotBodyRefs = useRef(new Map<number, HTMLDivElement>())

  const collapsedSlots = useMemo(() => {
    const set = new Set<number>()
    for (const g of slotGroups) {
      const userValue = userSlotCollapsed.get(g.index)
      // 折叠判定与可见集合同口径（isStatusVisible）：同坑位仅 created 实例时
      // 若按 isRunnableStatus 判定会默认折叠，放行的 created 等于没显示
      const collapsed = userValue ?? !g.androids.some(a => isStatusVisible(a.status, false))
      if (collapsed) set.add(g.index)
    }
    return set
  }, [slotGroups, userSlotCollapsed])

  const toggleSlotCollapsed = (index: number) => {
    setUserSlotCollapsed(prev => {
      const next = new Map(prev)
      next.set(index, !collapsedSlots.has(index))
      return next
    })
  }

  // 切换设备重置用户折叠选择：坑位号相同的另一台设备不应继承上一台的展开/收起状态
  useEffect(() => {
    setUserSlotCollapsed(new Map())
  }, [p.device.device_id])

  // 折叠/展开动画（DeviceContextMenu 分组展开同款 height+autoAlpha）。
  // 只动「实际呈现态与目标不符」的坑位：避免把全部坑位高度反复固化为像素值
  // （height:'auto' 动画会显式设 px，内容变化后不自适应），也避免重复触发 tween。
  //
  // ⚠️ 收起态的「呈现」由渲染期的 CSS 类（body 的 h-0 invisible）兜底，gsap 只做过渡：
  // React StrictMode（开发模式）会把 effect 跑两遍（mount → 模拟卸载 → mount），
  // 模拟卸载时 useGSAP 的 cleanup 会 context.revert() 撤销 gsap 写过的 inline style，
  // 若收起态只靠 gsap 的 inline style，坑位就会停在被 revert 后的展开态
  // （2026-09-22 实机：dev 模式下未运行的坑位全部展开，生产构建不复现）。
  // 类名是 React 声明式写入的，revert 动不了它 —— 即使 gsap 一步没跑，收起态也成立。
  useGSAP(
    () => {
      for (const [index, el] of slotBodyRefs.current) {
        const collapsed = collapsedSlots.has(index)
        const target = collapsed ? 'collapsed' : 'open'
        // height 为 '0px' = 已收起；为空 = gsap 还没接管过（首屏，或被 revert 清掉）
        const applied = el.style.height === '0px' ? 'collapsed' : (el.style.height ? 'open' : null)
        // 已朝这个目标动过、且元素确实被 gsap 接管着（含动画进行中）→ 不重复触发，避免打断
        if (el.dataset.anim === target && applied !== null) continue
        el.dataset.anim = target
        const to = collapsed
          ? { height: 0, autoAlpha: 0 }
          : { height: 'auto', autoAlpha: 1 }
        if (!el.style.height) {
          // 瞬时落位：默认折叠的坑位若走 0.15s 收起动画，首屏会看到整片坑位「塌陷」一下
          gsap.set(el, to)
        } else if (collapsed) {
          gsap.to(el, { ...to, duration: 0.15, ease: 'power2.in', overwrite: 'auto' })
        } else {
          gsap.to(el, { ...to, duration: 0.22, ease: 'power2.out', overwrite: 'auto' })
        }
      }
    },
    { dependencies: [collapsedSlots] },
  )

  return { visibleAndroids, slotGroups, collapsedSlots, toggleSlotCollapsed, slotBodyRefs }
}
