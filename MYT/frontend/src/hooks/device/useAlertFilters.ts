// 告警项开关（模块级 store + localStorage）：设置页「警告」组总开关 + 逐项启停，
// 消费方（getDeviceAlerts）按开关过滤告警——一处过滤，5 个页面 + hover + 弹窗全部生效。

import { useSyncExternalStore } from 'react'

const STORAGE_KEY = 'myt.alertFilters'

/** 告警项 key：与 deviceAlerts 的 DeviceAlert.key 一一对应 */
export type AlertKey =
  | 'vpnOutdated'      // 远控插件版本过低
  | 'unbound'          // 未购买实例（未绑定）
  | 'boundByOther'     // 被其他账号绑定
  | 'sdkUnreachable'   // SDK 连接失败
  | 'badSdk'           // SDK 黑名单坏版本
  | 'disk'             // 磁盘快满

export type AlertFilters = Record<AlertKey, boolean>

/**
 * 强制警告项：影响使用的基础告警（未购买实例 / 磁盘快满）——恒生效，
 * 不受总开关/分项开关控制（设置页开关恒亮且不可切换）。
 */
export const FORCE_ON_ALERTS: ReadonlySet<AlertKey> = new Set(['unbound', 'disk'])

const DEFAULTS: AlertFilters = {
  vpnOutdated: true,
  unbound: true,
  boundByOther: true,
  sdkUnreachable: true,
  badSdk: true,
  disk: true,
}

/** 存储结构：总开关 + 分项映射 */
interface AlertStore {
  enabled: boolean
  items: AlertFilters
}

/** 模块级状态：所有订阅组件共享同一份（设置页切换 → 各页面告警立即重渲染） */
let value: AlertStore = load()
const listeners = new Set<() => void>()

function load(): AlertStore {
  try {
    const raw = localStorage.getItem(STORAGE_KEY)
    if (raw) {
      const parsed = JSON.parse(raw)
      // 旧格式（无总开关的平铺分项）：整体视为 items，主开关默认开
      if (parsed && typeof parsed === 'object' && !Array.isArray(parsed)) {
        if ('items' in parsed || 'enabled' in parsed) {
          return {
            enabled: parsed.enabled ?? true,
            items: { ...DEFAULTS, ...(parsed.items ?? {}) },
          }
        }
        return { enabled: true, items: { ...DEFAULTS, ...parsed } }
      }
    }
  } catch { /* 损坏/不可用：回退默认全开 */ }
  return { enabled: true, items: { ...DEFAULTS } }
}

const getSnapshot = () => value

/** 订阅开关变化（useSyncExternalStore 协议）；返回退订函数。 */
function subscribe(listener: () => void): () => void {
  listeners.add(listener)
  return () => { listeners.delete(listener) }
}

function set(next: AlertStore) {
  value = next
  try { localStorage.setItem(STORAGE_KEY, JSON.stringify(next)) } catch { /* 写入失败仅丢持久化 */ }
  for (const l of listeners) l()
}

/** 某告警项是否生效：强制警告项恒生效（不受总开关/分项开关控制）；其余项
 * 含总开关短路（总开关关 = 全部不提示）。非 hook 场景用；getDeviceAlerts 内部过滤走这份。 */
export function isAlertEnabled(key: AlertKey): boolean {
  if (FORCE_ON_ALERTS.has(key)) return true
  if (!value.enabled) return false
  return value.items[key] ?? true
}

/** 总开关是否开启（非 hook 场景用）。 */
export function isAlertsGloballyEnabled(): boolean {
  return value.enabled
}

/** 总开关设置：关闭 = 所有设备告警一律不提示（VPN 轮询也随之停止）。 */
export function useAlertsMaster(): [boolean, (v: boolean) => void] {
  useSyncExternalStore(subscribe, getSnapshot)
  const setMaster = (v: boolean) => {
    if (value.enabled === v) return
    set({ ...value, enabled: v })
  }
  return [value.enabled, setMaster]
}

/** 分项开关设置：持久化 localStorage，默认全开（维持既有行为）。
 * 强制警告项（FORCE_ON_ALERTS）不落开关、写入忽略。
 * 设置页切换后消费端立即重渲染，无需刷新或事件转发。 */
export function useAlertFilters(): [AlertFilters, (key: AlertKey, v: boolean) => void] {
  useSyncExternalStore(subscribe, getSnapshot)
  const setOne = (key: AlertKey, v: boolean) => {
    if (FORCE_ON_ALERTS.has(key)) return
    if ((value.items[key] ?? true) === v) return
    set({ ...value, items: { ...value.items, [key]: v } })
  }
  return [value.items, setOne]
}

/**
 * 只订阅不取值的同步 hook：DeviceItem / DeviceListItem 等 memo 行组件自己不消费
 * 开关值（getDeviceAlerts 内部读模块级 store），但需要订阅才能在设置页切换时
 * 触发重渲染——否则过滤结果停留在旧值直到下一次心跳。切换极低频，全列表重渲染
 * 一次可接受。
 */
export function useAlertFiltersSync(): void {
  useSyncExternalStore(subscribe, getSnapshot)
}

/** 单项开关的响应式读取（含总开关）：变化时触发所在组件重渲染（如 VPN 轮询按开关启停）。 */
export function useAlertEnabled(key: AlertKey): boolean {
  useSyncExternalStore(subscribe, getSnapshot)
  return isAlertEnabled(key)
}
