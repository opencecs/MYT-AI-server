// 容器级勾选 hook（批量勾选 + 侧栏过滤器两组状态）。

import { useCallback, useRef, useState } from 'react'
import { AndroidInfo } from '../../../types/index'
import { buildDeviceVisibleAndroids } from '../hostManagementUtils'

interface Params {
  /** 容器列表（ref 保持回调身份稳定：androidList 高频事件刷新） */
  androidList: AndroidInfo[]
  /** 状态可见性谓词（handleExcludeAndroidFromDevice 计算 remaining 用，走 ref） */
  statusVisible: (a: AndroidInfo) => boolean
  /** 设备勾选摘除（排除单台时同步摘设备 + order 链路归零） */
  removeFromDeviceSelection: (deviceId: string) => void
}

/**
 * 容器级勾选 hook（从 useHostManagement.ts 拆出）：
 * 批量勾选（selectedAndroidIds）+ 侧栏过滤器（sidebarAndroidIds）两组状态与回调。
 * 侧栏展开区的容器勾选 = **过滤器**：决定右侧展示哪些容器（「以左侧选中的为准」），
 * 与批量操作勾选分离（同一集合承担双重职责会导致取消全选把展示范围扩大到全量）。
 */
export function useHostAndroidSelection(p: Params) {
  const [selectedAndroidIds, setSelectedAndroidIds] = useState<Set<string>>(new Set())
  const [sidebarAndroidIds, setSidebarAndroidIds] = useState<Set<string>>(new Set())
  const androidListRef = useRef(p.androidList)
  androidListRef.current = p.androidList
  const statusVisibleRef = useRef(p.statusVisible)
  statusVisibleRef.current = p.statusVisible

  // 取消设备勾选时清理该设备的容器级状态（sidebar 过滤器 + 批量勾选集合）。
  const clearAndroidSelectionForDevice = useCallback((deviceId: string) => {
    const androidIds = androidListRef.current
      .filter(a => a.deviceId === deviceId)
      .map(a => a.id)
    if (androidIds.length === 0) return
    const removeFrom = (prev: Set<string>) => {
      let changed = false
      const next = new Set(prev)
      for (const id of androidIds) { if (next.delete(id)) changed = true }
      return changed ? next : prev
    }
    setSidebarAndroidIds(removeFrom)
    setSelectedAndroidIds(removeFrom)
  }, [])

  // 以下选择类回调会作为 props 一路传到每张截图卡片，ScreenshotCard 的 memo
  // 比较器按引用判定 onToggleSelect——不包 useCallback 就是每轮 render 全部卡片
  // memo 失效（截图每秒推一轮，等于整页持续重渲染）。
  const handleToggleAndroidSelect = useCallback((id: string) => {
    setSelectedAndroidIds(prev => {
      const next = new Set(prev)
      if (next.has(id)) next.delete(id)
      else next.add(id)
      return next
    })
  }, [])

  // 全选 = 当前展示集合（effectiveAndroids）全量：点完必然 N === M。
  // 关机云机恢复参与全选/勾选（勾选源头不再按 isRunnableStatus 收口）：上传等批量
  // 操作有 Go 侧逐台护栏兜底。effectiveIdsRef 由调用方回填（useCallback 依赖数组在
  // render 期立即求值，闭包引用后置 ref 与同文件既有范式一致）。
  const effectiveIdsRef = useRef<string[]>([])
  const handleSelectAllAndroids = useCallback(() => {
    setSelectedAndroidIds(new Set(effectiveIdsRef.current))
  }, [])

  // 取消全选 = 清空批量勾选：右侧卡片勾选态全部清掉，但 **sidebar 过滤器不动**——
  // 展示范围保持「左侧勾选的那几个」，不会反弹回设备级全量（2026-09-26 反向 bug 的修复点）。
  const handleDeselectAllAndroids = useCallback(() => {
    setSelectedAndroidIds(new Set())
  }, [])

  // 侧栏展开区容器勾选切换（过滤器）：写入 sidebarAndroidIds；同时同步批量勾选集合
  // （勾上 → 加入批量集合，用户勾它通常就是要操作它；取消 → 从批量集合移除，避免
  // 「过滤器里看不到却被批量操作打到」）。联动设备勾选由 DeviceListItem 侧处理。
  const handleToggleSidebarAndroid = useCallback((id: string) => {
    let adding = true
    setSidebarAndroidIds(prev => {
      const next = new Set(prev)
      if (next.has(id)) { next.delete(id); adding = false }
      else next.add(id)
      return next
    })
    // 批量勾选同步：读旧值判断方向（updater 必须纯，副作用放外面）
    setSelectedAndroidIds(prev => {
      const has = prev.has(id)
      // adding 时若已在批量集合则不动；取消时必移除
      if (adding && !has) { const n = new Set(prev); n.add(id); return n }
      if (!adding) { const n = new Set(prev); n.delete(id); return n }
      return prev
    })
  }, [])

  // 设备已勾选状态下点容器行 = 从该设备的全选中**排除这一台容器**，其余保留。
  // （2026-11-30 语义修正：原实现摘除整台设备勾选 + 清掉该设备全部容器勾选，
  // 「取消一台」变成「整组清空」。）
  // 设备级勾选是 order 链路的「整台设备」粒度，无单容器维度——排除单台的落点：
  // - 设备从 selectedDeviceIds 摘除 + ToggleDeviceOrder(deviceId, 0)（order 链路维持）；
  // - **不清空**：该设备其余可见容器写回 sidebarAndroidIds（保持 viewScope 收窄语义），
  //   同时这些容器在批量勾选集合中保持勾选（用户没碰它们）；
  // - selectedAndroidIds 只移除被排除的那一台。
  const handleExcludeAndroidFromDevice = useCallback((androidId: string, deviceId: string) => {
    const remaining = buildDeviceVisibleAndroids(androidListRef.current, deviceId, statusVisibleRef.current)
      .map(a => a.id)
      .filter(id => id !== androidId)
    p.removeFromDeviceSelection(deviceId)
    // 其余可见容器写回 sidebar 过滤器（收窄语义），被排除那台从批量勾选集合移除
    setSidebarAndroidIds(prev => {
      const next = new Set(prev)
      for (const id of remaining) next.add(id)
      next.delete(androidId)
      return next
    })
    setSelectedAndroidIds(prev => {
      if (!prev.has(androidId)) return prev
      const next = new Set(prev)
      next.delete(androidId)
      return next
    })
  }, [p.removeFromDeviceSelection])

  // 分组全选切换：该组所有实例 id 都已选中→全不选(移除)，否则→全选(加入)。
  // 用于截图页分组标题的全选框。
  const handleToggleGroupSelect = useCallback((ids: string[]) => {
    if (ids.length === 0) return
    setSelectedAndroidIds(prev => {
      const next = new Set(prev)
      const allSelected = ids.every(id => next.has(id))
      if (allSelected) {
        for (const id of ids) next.delete(id)
      } else {
        for (const id of ids) next.add(id)
      }
      return next
    })
  }, [])

  return {
    selectedAndroidIds, setSelectedAndroidIds,
    sidebarAndroidIds, setSidebarAndroidIds,
    clearAndroidSelectionForDevice,
    handleToggleAndroidSelect, handleSelectAllAndroids, handleDeselectAllAndroids,
    handleToggleSidebarAndroid, handleExcludeAndroidFromDevice, handleToggleGroupSelect,
    effectiveIdsRef,
  }
}
