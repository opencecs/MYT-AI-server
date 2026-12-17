import { useSyncExternalStore } from 'react'
import type { DeviceState } from '../../types/index'

/**
 * 跨 Tab 共享的「单选设备」模块级 store（仿 useDeviceGroupMode 惯例：模块级状态 +
 * useSyncExternalStore）。
 *
 * host 页与 ROM 页都挂了各自的 DeviceList（ROM 用 singleSelect 单选语义），两侧
 * 点行都经 setSharedSelectedDevice 写入——选中状态跨 Tab 双向互通（同一次选择）。
 * 持 DeviceState 全对象而非仅 device_id：ROM 页（与 DeviceList 惯例一致）需要
 * ip/device_id 派生 host。设备列表刷新后字段更新，由写入方保证传最新对象。
 */
let selected: DeviceState | null = null
const listeners = new Set<() => void>()

const getSnapshot = () => selected

/** 订阅跨页共享选中设备变化（useSyncExternalStore 协议）；返回退订函数。 */
function subscribe(listener: () => void): () => void {
  listeners.add(listener)
  return () => { listeners.delete(listener) }
}

/** 写入选中设备（host/ROM 页点行选中共用；null = 清除） */
export function setSharedSelectedDevice(next: DeviceState | null): void {
  if (next === selected) return
  selected = next
  for (const l of listeners) l()
}

/** 订阅共享选中设备（未选中时 null） */
export function useSharedSelectedDevice(): DeviceState | null {
  return useSyncExternalStore(subscribe, getSnapshot)
}

/** 非订阅式读取当前选中（初始化 state 时用；后续变化请用上面的 hook 订阅） */
export function getSharedSelectedDevice(): DeviceState | null {
  return selected
}
