// 「云机展示=全部」开关（模块级 store + localStorage）。

import { useSyncExternalStore } from 'react'
import { useDeployMode } from '../../ui/useDeployMode'

const STORAGE_KEY = 'myt.showOfflineAndroids'

/** 模块级状态：所有订阅组件共享同一份（设置页切换 → 云机/主机 Tab 立即重渲染） */
let value = load()
const listeners = new Set<() => void>()

/** 读「云机展示=全部」开关（localStorage 持久化，缺省仅显示运行中）。 */
function load(): boolean {
  try {
    return localStorage.getItem(STORAGE_KEY) === 'true'
  } catch { /* localStorage 不可用：回退默认（仅运行中） */ }
  return false
}

const getSnapshot = () => value

/** 订阅开关变化（useSyncExternalStore 协议）；返回退订函数。 */
function subscribe(listener: () => void): () => void {
  listeners.add(listener)
  return () => { listeners.delete(listener) }
}

/** 写开关并广播（值未变化时短路）。 */
function set(next: boolean) {
  if (next === value) return
  try {
    localStorage.setItem(STORAGE_KEY, String(next))
  } catch { /* 写入失败静默：仅丢失持久化，不影响本次会话 */ }
  value = next
  for (const l of listeners) l()
}

/** 直接写底层设置（不走 hook 的场景：useHostManagement 对外的 setShowOffline 回调） */
export { set as setShowOfflineAndroids }

/**
 * 「生效的云机展示」口径：v4（tebox）模式恒为 true（=全部）。
 * tebox 没有坑位概念，主机下全部云机（running/exited/created…）始终显示，
 * 不受「云机展示=运行中」设置过滤（用户澄清 2026-11）；其余模式透传设置值。
 * 消费端（useHostManagement / DeviceList 等）一律用本 hook 而非直接 useShowOfflineAndroids，
 * 保证 v4 豁免在 statusVisible 过滤链的源头一次生效。
 */
export function useEffectiveShowOffline(): boolean {
  const { mode: deployMode } = useDeployMode()
  const [showOffline] = useShowOfflineAndroids()
  return deployMode === 'v4' ? true : showOffline
}

/**
 * 「云机展示：运行中 / 全部」设置（持久化 localStorage，key 与 useCardScale 同前缀 myt.）。
 * 模块级 store + useSyncExternalStore：设置页与消费组件（云机 Tab / 主机 Tab）共享同一份
 * 状态——设置页切换后消费端立即重渲染，无需刷新或事件转发。
 * 默认 false = 仅显示运行中（含 starting）云机，保持既有行为。
 */
export function useShowOfflineAndroids(): [boolean, (v: boolean) => void] {
  return [useSyncExternalStore(subscribe, getSnapshot), set]
}
