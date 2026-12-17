// 远控插件（VPN）版本检查：仅对「已安装 + 运行中 + 已启用」的设备校验版本，
// 无版本号或版本号低于最低要求时标记警告（设备行/主机卡片上的 ⚠️ 设备级告警）。

import { useCallback, useEffect, useMemo, useRef, useState } from 'react'
import * as SdkApiService from '../../../../bindings/github.com/moyunteng/myt/services/sdkapi/sdkapiservicewrapper'
import { DeviceState } from '../../../types/index'
import { getDeviceId } from '../../../utils/device/deviceId'
import { DeployMode } from '../../../hooks/ui/useDeployMode'
import { useAlertEnabled } from '../../../hooks/device/useAlertFilters'

/** 远控插件最低可用版本：低于此版本（或无版本号）提示更新 */
export const MIN_VPN_VERSION = 3

/** 巡检轮询间隔：每 N ms 对全部在线设备发起一轮后台巡检（异步推进，不阻塞 UI） */
const POLL_INTERVAL_MS = 3000

/** 并发查询上限：侧栏可能同时展示上百台设备，避免一次性打满设备 API */
const QUERY_CONCURRENCY = 8

export interface VpnVersionWarning {
  /** 当前版本（0 = 设备未上报版本号） */
  current: number
  /** 设备端已知最新版本（0 = 未知） */
  latest: number
}

/** 状态是否满足版本校验前提：已安装 + 运行中 + 已启用 */
function shouldCheckVersion(status: { installed?: boolean; running?: boolean; enabled?: boolean } | null): boolean {
  return !!status?.installed && !!status.running && !!status.enabled
}

/** 版本是否过低：无版本号（<=0）或低于最低要求 */
function isLowVersion(current: number): boolean {
  return current <= 0 || current < MIN_VPN_VERSION
}

/**
 * 批量查询设备远控插件版本，返回需要提示更新的设备（key = device_id）。
 *
 * 结果**逐台累积**（查到一台写入一台），不做「整轮作废」——早期版本用代际号
 * 作废旧轮：侧栏心跳让任意一台设备 state 抖动 → 签名变化 → 重启整轮 → 旧轮
 * 15s 查询窗口内反复作废，warnings 永远落不了地（2026-12-07 161 台设备全部
 * 查完仍无警告的根因）。设备消失时才移除对应警告。
 *
 * 仅查询**在线**设备（离线连不上，3s 超时让位）。
 * enabled=false 时完全不查询（零请求），用于按页面门控（仅主机页显示警告）。
 */
export function useVpnVersionCheck(devices: DeviceState[], mode: DeployMode, enabled = true) {
  const [warnings, setWarnings] = useState<Map<string, VpnVersionWarning>>(new Map())
  // 进行中标记：防止同一设备被并发查询（结果乱序互相覆盖）
  const inFlightRef = useRef<Set<string>>(new Set())
  // 当前增量调度任务的取消标记（签名再次变化时中断旧队列的补位循环）
  const schedCancelRef = useRef<(() => void) | null>(null)
  // warnings 的同步 ref（effect 内判断「已有结果」用，不触发重跑）
  const warningsRef = useRef(warnings)
  warningsRef.current = warnings

  // 设备标识签名：只有设备集合真的变化才调度查询（避免每次渲染都打设备 API）
  const signature = useMemo(
    () => devices.map(d => `${d.device_id}@${getDeviceId(d, mode)}`).join('|'),
    [devices, mode],
  )

  /** 查询单台并写入结果（有警告 set / 无警告 delete），结果直接落地 */
  const queryOne = useCallback(async (device: DeviceState) => {
    const ident = getDeviceId(device, mode)
    if (!ident || inFlightRef.current.has(device.device_id)) return
    inFlightRef.current.add(device.device_id)
    try {
      // 快速版（3s 超时）：拨号不通的设备立即失败让位，不拖慢整队（15s 默认超时
      // 会让超时设备占住并发位、几百台巡检要等数分钟——2026-12-07 实测「很久才出现」）
      const status = await SdkApiService.GetVpnStatusFast(ident)
      // 只在「已安装 + 运行中 + 已启用」时校验版本
      const warn = shouldCheckVersion(status) && isLowVersion(Number(status?.current) || 0)
      setWarnings(prev => {
        const next = new Map(prev)
        if (warn) {
          next.set(device.device_id, {
            current: Number(status?.current) || 0,
            latest: Number(status?.latest) || 0,
          })
        } else {
          next.delete(device.device_id)
        }
        return next
      })
    } catch {
      // 查询失败不提示（设备离线 / SDK 不支持该接口），保持现状
    } finally {
      inFlightRef.current.delete(device.device_id)
    }
  }, [mode])

  /** 并发受限地逐台调度（补位式：一台完成立即补下一台） */
  const schedule = useCallback((list: DeviceState[]) => {
    schedCancelRef.current?.()
    let cancelled = false
    schedCancelRef.current = () => { cancelled = true }
    const queue = [...list]
    let active = 0
    const drain = () => {
      if (cancelled) return
      while (active < QUERY_CONCURRENCY) {
        const device = queue.shift()
        if (!device) return
        active++
        queryOne(device).finally(() => { active--; drain() })
      }
    }
    drain()
  }, [queryOne])

  // 设备集合变化：清掉已消失设备的警告 + 增量调度「尚无结果」的在线设备
  useEffect(() => {
    const current = new Set(devices.map(d => d.device_id))
    setWarnings(prev => {
      const gone = [...prev.keys()].filter(id => !current.has(id))
      return gone.length === 0 ? prev : new Map([...prev].filter(([k]) => current.has(k)))
    })
    const known = warningsRef.current
    const pending = devices.filter(d => d.state === 0 && !known.has(d.device_id))
    if (pending.length > 0) schedule(pending)
    return () => schedCancelRef.current?.()
    // 只认设备集合签名（devices 数组每次事件都是新引用）
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [signature])

  // 3 秒周期巡检（替代原「启动后查一次」）：对全部在线设备异步发起一轮巡检
  // （补位式并发推进，结果落地即更新警告），**整轮排空后**才等下一个 3s tick 再起
  // 一轮——中途重启队列会让大列表尾部设备永远轮不到（饥饿）。巡检在后台异步跑，
  // 不阻塞 UI；设置页关闭 vpnOutdated 告警时轮询完全停止（零设备请求）。
  // ⚠️ 巡检自带独立推进循环，不走 schedule（schedCancelRef 会被设备集合变化的
  // 增量调度取消，若轮询依赖它，取消时未入列设备的 queryOne 永不结算 → 轮询链
  // 死亡）；两条调度线并发打到同一设备由 inFlightRef 去重，安全。
  const devicesRef = useRef(devices)
  devicesRef.current = devices
  const vpnEnabled = useAlertEnabled('vpnOutdated')
  useEffect(() => {
    if (!vpnEnabled) return
    let disposed = false
    let timer: ReturnType<typeof setTimeout> | null = null
    const round = () => {
      if (disposed) return
      const queue = devicesRef.current.filter(d => d.state === 0)
      if (queue.length === 0) { timer = setTimeout(round, POLL_INTERVAL_MS); return }
      let active = 0
      const drain = () => {
        if (disposed) return
        while (active < QUERY_CONCURRENCY) {
          const device = queue.shift()
          if (!device) break
          active++
          queryOne(device).finally(() => { active--; drain() })
        }
        // 队列排空且无在途 → 本轮结束，隔 3s 起下一轮
        if (queue.length === 0 && active === 0 && !disposed) {
          timer = setTimeout(round, POLL_INTERVAL_MS)
        }
      }
      drain()
    }
    timer = setTimeout(round, POLL_INTERVAL_MS)
    return () => { disposed = true; if (timer) clearTimeout(timer) }
    // queryOne 随 mode 变化：重建后重启轮询取新闭包
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [vpnEnabled, queryOne])

  /** 单台设备重查（重装完成后调用，用于消除警告） */
  const recheck = useCallback((device: DeviceState) => {
    void queryOne(device)
  }, [queryOne])

  /** 全量重查（手动刷新时调用）：清空已有结果，对全部在线设备重新调度 */
  const recheckAll = useCallback(() => {
    setWarnings(new Map())
    warningsRef.current = new Map()
    schedule(devices.filter(d => d.state === 0))
  }, [devices, schedule])

  return { warnings, recheck, recheckAll }
}
