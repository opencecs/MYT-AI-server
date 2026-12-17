// 设备列表拖拽排序开关（模块级 store + localStorage）。

import { useCallback, useState, useSyncExternalStore } from 'react'

const SWITCH_KEY = 'myt.deviceDragSort'

/** 模块级状态：所有订阅组件共享同一份（设置页切换 → 分组树立即生效） */
let dragSort = loadSwitch()
const listeners = new Set<() => void>()

/** 读「设备列表拖拽排序」开关（localStorage 持久化，缺省关闭）。 */
function loadSwitch(): boolean {
  try {
    const raw = localStorage.getItem(SWITCH_KEY)
    if (raw !== null) return raw === 'true'
  } catch { /* localStorage 不可用：回退默认（仅运行中） */ }
  return false
}

const getSnapshot = () => dragSort

/** 订阅开关变化（useSyncExternalStore 协议）；返回退订函数。 */
function subscribe(listener: () => void): () => void {
  listeners.add(listener)
  return () => { listeners.delete(listener) }
}

/** 写开关并广播（值未变化时短路，不触发订阅方重渲染）。 */
function setDragSort(next: boolean) {
  if (next === dragSort) return
  try {
    localStorage.setItem(SWITCH_KEY, String(next))
  } catch { /* 写入失败静默：仅丢失持久化，不影响本次会话 */ }
  dragSort = next
  for (const l of listeners) l()
}

/**
 * 「允许拖拽排序设备」设置（持久化 localStorage，key 前缀 myt. 与其他 hook 一致）。
 * 模块级 store + useSyncExternalStore：设置页与分组树共享同一份状态。
 * 默认 false = 完全保持现状（组内按在线+显示名排序，无排序拖拽）；
 * 开启后分组内设备按 deviceIds 原序渲染，卡片间拖拽重排（调 SetGroupDevices 持久化）。
 */
export function useDragSortDevices(): [boolean, (v: boolean) => void] {
  return [useSyncExternalStore(subscribe, getSnapshot), setDragSort]
}

/**
 * 卡片间拖拽排序的放置目标信息：被拖设备 ID + 目标设备 ID + 插到其上/下半区。
 */
export interface SortDragTarget {
  /** 目标设备所在分组（未分组虚拟 ID 的分组不参与排序，由调用方拦截） */
  groupId: string
  draggedIds: string[]
  targetDeviceId: string
  /** true = 放到目标卡片上半区（插到目标之前）；false = 下半区（插到目标之后） */
  before: boolean
}

/**
 * 计算组内新 deviceIds：从原数组移除被拖设备（多选按 payload 顺序逐个摘除），
 * 再按目标卡片上下半区插入到目标位置。纯函数，无副作用。
 */
export function computeSortedDeviceIds(deviceIds: string[], drag: SortDragTarget): string[] {
  const removed = deviceIds.filter(id => !drag.draggedIds.includes(id))
  const insertAt = removed.indexOf(drag.targetDeviceId)
  if (insertAt === -1) return deviceIds // 目标不在组内（异常防御）：原序返回，不做变更
  const toInsert = drag.draggedIds.filter(id => deviceIds.includes(id))
  const at = drag.before ? insertAt : insertAt + 1
  return [...removed.slice(0, at), ...toInsert, ...removed.slice(at)]
}

/**
 * 卡片级拖拽排序的单卡拖拽状态（仅拖拽过程中存在，用于渲染插入指示线）。
 */
export function useCardSortDrag(onDropSort: (drag: SortDragTarget) => void) {
  const [sortDrag, setSortDrag] = useState<SortDragTarget | null>(null)

  const endSortDrag = useCallback(() => setSortDrag(null), [])

  /** 卡片 dragover：指针在上/下半区决定插入位置，命中即阻断默认并高亮边缘 */
  const onCardDragOver = useCallback((
    e: React.DragEvent,
    groupId: string,
    targetDeviceId: string,
    draggingIds: string[],
  ) => {
    if (!draggingIds.includes(targetDeviceId)) {
      e.preventDefault()
      e.stopPropagation()
      e.dataTransfer.dropEffect = 'move'
      const rect = (e.currentTarget as HTMLElement).getBoundingClientRect()
      const before = e.clientY - rect.top < rect.height / 2
      setSortDrag(prev => (
        prev && prev.targetDeviceId === targetDeviceId && prev.before === before
          ? prev
          : { groupId, draggedIds: draggingIds, targetDeviceId, before }
      ))
    }
  }, [])

  /** 卡片 drop：提交排序并阻断冒泡（分组标题的 onDrop 不再触发） */
  const onCardDrop = useCallback((e: React.DragEvent) => {
    e.preventDefault()
    e.stopPropagation()
    const current = sortDrag
    setSortDrag(null)
    if (current) onDropSort(current)
  }, [sortDrag, onDropSort])

  return { sortDrag, endSortDrag, onCardDragOver, onCardDrop }
}
