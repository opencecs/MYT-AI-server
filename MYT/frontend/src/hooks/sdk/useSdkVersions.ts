import { useState, useEffect, useCallback, useMemo, useRef } from 'react'
import { Events } from '@wailsio/runtime'
import * as SdkApiService from '../../../bindings/github.com/moyunteng/myt/services/sdkapi/sdkapiservicewrapper'
import type { DeviceState } from '../../types/index'
import { useDeployMode, type DeployMode } from '../ui/useDeployMode'
import { getDeviceId } from '../../utils/device/deviceId'

/** SDK 版本阈值：低于此版本的设备部分 WS 功能不可用（事件推送等），列表提示升级。 */
export const MIN_SDK_VERSION = 208

/** 已知故障版本黑名单：无法正常使用，需更新（用户实测确认的坏版本集合）。 */
export const BAD_SDK_VERSIONS: ReadonlySet<number> = new Set([233])

/** SDK 版本三态判定：ok 正常 / low 功能受限（<208）/ bad 黑名单坏版本。 */
export type SdkVerdict = 'ok' | 'low' | 'bad'

/**
 * 版本三态判定（纯函数）：v 无效（0/undefined=查询失败或未查）→ 'ok'（不标）；
 * 黑名单 → 'bad'；低于 MIN_SDK_VERSION → 'low'；其余 → 'ok'。
 * 顺序上黑名单优先于 low（当前黑名单值 ≥208，两者互斥，此序仅为将来兼容）。
 */
export function sdkVerdict(v?: number): SdkVerdict {
  if (!v || v <= 0) return 'ok'
  if (BAD_SDK_VERSIONS.has(v)) return 'bad'
  if (v < MIN_SDK_VERSION) return 'low'
  return 'ok'
}

/**
 * runWithConcurrency 滑动窗口批量执行：窗口满一个补一个（慢项超时不拖累后续）。
 * batchRun 收到当前窗口的一批（并发 1）并负责消化结果。
 * 千台规模全并发 = 瞬时千余拨号（客户端+设备双重冲击），批量设备查询一律限流。
 */
export async function runWithConcurrency<T>(
  items: T[], limit: number, batchRun: (batch: T[]) => Promise<void>,
): Promise<void> {
  let next = 0
  const workers = Array.from({ length: Math.min(limit, items.length) }, async () => {
    while (next < items.length) {
      const item = items[next++]
      await batchRun([item])
    }
  })
  await Promise.all(workers)
}

/**
 * useSdkVersions 批量查询设备的 SDK 版本（currentVersion）结果按 device_id 索引，供设备列表展示 "v177"
 * 与低版本提示（< MIN_SDK_VERSION）。
 *
 * 版本的三个来源（互补）：
 * 1. **hello 实时推送**（sdkversion:updated）：设备重启（升级/回退）必经 WS 重连
 *    hello——版本变化的最权威失效信号，直达缓存（覆盖「升级完成后橙点不消失」：
 *    翻转清缓存依赖离线→在线边沿，升级时序下可能不翻转或翻转时查到旧值）
 * 2. 进页面批量查询（Promise.allSettled）：查询非认证失败（state!==2）设备——
 *    旧 SDK 设备可能被 WS 断连标离线但 HTTP 仍可达（老 SDK 无 hello，这是唯一源）
 * 3. 离线→在线翻转清缓存重查：设备重启的另一失效信号（与 1 双保险）
 *
 * 失败的设备版本记为 0（展示时不显示版本号），已查的不重复查（在飞守卫防重复批次）。
 *
 * v2 模式跳过查询：v2 的 SDK 版本是 string（"5.3.6.11"），int 化后语义失真且
 * DeviceItem/DeviceInfoBar 的版本徽标在 v2 模式一律隐藏（v2 版本只在
 * SDK 升级确认流程中展示）——v2 下批量查询纯属浪费设备拨号，直接不查。
 */
// ── 模块级共享版本 store：主机 Tab 与云机 Tab 共享唯一版本缓存、在途去重集与事件订阅 ──
// 消除两页各自维护独立 state + 对同一批设备双倍并发探测 + 逐台 setState 触发 200 次重绘。
let sharedVersions: Record<string, number> = {}
let sharedMode: DeployMode = 'local'
const sharedFetching = new Set<string>()
const sharedListeners = new Set<(v: Record<string, number>) => void>()
let sharedPendingPatch: Record<string, number> = {}
let sharedFlushTimer: ReturnType<typeof setTimeout> | null = null
let sharedEventRefCount = 0
let sharedEventOff: (() => void) | null = null

function notifySharedVersions() {
  for (const fn of sharedListeners) fn(sharedVersions)
}

function isSdkVersionSkippedMode(m: DeployMode): boolean {
  return m === 'v2' || m === 'v4'
}

function flushSharedPatch() {
  sharedFlushTimer = null
  if (Object.keys(sharedPendingPatch).length === 0) return
  if (isSdkVersionSkippedMode(sharedMode)) {
    sharedPendingPatch = {}
    return
  }
  const patch = sharedPendingPatch
  sharedPendingPatch = {}
  let changed = false
  for (const [id, v] of Object.entries(patch)) {
    if (sharedVersions[id] !== v) { changed = true; break }
  }
  if (!changed) return
  sharedVersions = { ...sharedVersions, ...patch }
  notifySharedVersions()
}

function scheduleSharedPatch(id: string, ver: number) {
  sharedPendingPatch[id] = ver
  if (!sharedFlushTimer) {
    sharedFlushTimer = setTimeout(flushSharedPatch, 120)
  }
}

async function fetchDeviceSdkVersion(device: DeviceState, mode: DeployMode): Promise<[string, number]> {
  try {
    const info = await SdkApiService.GetAPIVersionInfo(getDeviceId(device, mode)) as { currentVersion?: number; stringCurrentVersion?: string } | null
    if (info?.stringCurrentVersion) {
      const n = Number.parseInt(info.stringCurrentVersion, 10)
      return [device.device_id, Number.isFinite(n) ? n : 0]
    }
    return [device.device_id, info?.currentVersion ?? 0]
  } catch {
    return [device.device_id, 0]
  }
}

export function useSdkVersions(devices: DeviceState[]) {
  const { mode } = useDeployMode()
  const skipped = isSdkVersionSkippedMode(mode)
  const [sdkVersions, setSdkVersions] = useState<Record<string, number>>(() => skipped ? {} : sharedVersions)
  // 实例级 online 基线：避免多页面不同设备子集相互抖动清缓存
  const prevOnlineRef = useRef<Set<string>>(new Set())

  // 模式切换清空共享缓存，防跨模式残留
  useEffect(() => {
    const changed = sharedMode !== mode
    sharedMode = mode
    if (changed || skipped) {
      sharedPendingPatch = {}
      sharedFetching.clear()
      prevOnlineRef.current.clear()
      if (Object.keys(sharedVersions).length > 0) {
        sharedVersions = {}
        notifySharedVersions()
      } else {
        setSdkVersions(prev => Object.keys(prev).length === 0 ? prev : {})
      }
    }
  }, [mode, skipped])

  // 订阅模块级 store 与单一 sdkversion:updated 事件通道
  useEffect(() => {
    sharedListeners.add(setSdkVersions)
    setSdkVersions(skipped ? {} : sharedVersions)
    sharedEventRefCount++
    if (sharedEventRefCount === 1 && !sharedEventOff) {
      sharedEventOff = Events.On('sdkversion:updated', (ev: any) => {
        if (isSdkVersionSkippedMode(sharedMode)) return
        const d = (ev.data ?? ev) as { deviceId?: string; version?: number }
        const id = d?.deviceId
        const v = d?.version
        if (id && typeof v === 'number' && v > 0 && sharedVersions[id] !== v) {
          sharedVersions = { ...sharedVersions, [id]: v }
          notifySharedVersions()
        }
      })
    }
    return () => {
      sharedListeners.delete(setSdkVersions)
      sharedEventRefCount--
      if (sharedEventRefCount === 0 && sharedEventOff) {
        sharedEventOff()
        sharedEventOff = null
      }
    }
  }, [mode, skipped])

  useEffect(() => {
    if (skipped) return
    // 「离线→在线」翻转边沿清该设备的版本缓存（实例级 online 基线）
    const prevOnline = prevOnlineRef.current
    const onlineNow = new Set<string>()
    const flippedOnline: string[] = []
    for (const d of devices) {
      if (d.state === 0) {
        onlineNow.add(d.device_id)
        if (!prevOnline.has(d.device_id)) {
          flippedOnline.push(d.device_id)
        }
      }
    }
    for (const id of Array.from(prevOnline)) {
      if (!onlineNow.has(id)) prevOnline.delete(id)
    }
    for (const id of onlineNow) prevOnline.add(id)

    if (flippedOnline.length > 0) {
      let changed = false
      const next = { ...sharedVersions }
      for (const id of flippedOnline) {
        if (next[id] !== undefined) { delete next[id]; changed = true }
      }
      if (changed) {
        sharedVersions = next
        notifySharedVersions()
      }
    }

    const toFetch = devices.filter(d =>
      d.state !== 2 && !(d.device_id in sharedVersions) && !sharedFetching.has(d.device_id))
    if (toFetch.length === 0) return
    toFetch.forEach(d => sharedFetching.add(d.device_id))

    const reqMode = mode
    runWithConcurrency(toFetch, 8, async (batch) => {
      const results = await Promise.allSettled(batch.map(d => fetchDeviceSdkVersion(d, reqMode)))
      for (const r of results) {
        if (r.status === 'fulfilled') {
          const [id, ver] = r.value
          sharedFetching.delete(id)
          if (sharedMode === reqMode && !isSdkVersionSkippedMode(sharedMode)) scheduleSharedPatch(id, ver)
        }
      }
    })
  }, [devices, mode, skipped])

  /** 手动刷新单台设备 SDK 版本（升级后回查） */
  const refreshOne = useCallback(async (device: DeviceState) => {
    const reqMode = mode
    const [id, ver] = await fetchDeviceSdkVersion(device, reqMode)
    if (sharedMode !== reqMode || isSdkVersionSkippedMode(sharedMode)) return
    sharedVersions = { ...sharedVersions, [id]: ver }
    notifySharedVersions()
  }, [mode])

  /** 低版本设备 ID 集合（verdict === 'low'，即 0 < ver < MIN_SDK_VERSION）。 */
  const lowSdkIds = useMemo(() => {
    if (skipped) return new Set<string>()
    const s = new Set<string>()
    for (const [id, ver] of Object.entries(sdkVersions)) {
      if (sdkVerdict(ver) === 'low') s.add(id)
    }
    return s
  }, [sdkVersions, skipped])

  return { sdkVersions, lowSdkIds, refreshOne }
}
