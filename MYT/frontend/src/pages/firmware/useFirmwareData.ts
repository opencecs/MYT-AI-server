// 固件数据 hook（版本/设备状态加载）。

import { useState, useEffect, useMemo, useRef, useCallback } from 'react'
import { Events } from '@wailsio/runtime'
import * as DiscoverService from '../../../bindings/github.com/moyunteng/myt/services/discover/discoverservicewrapper'
import { cast } from '../../utils/screencast/cast'
import { useActiveTab } from '../../hooks/ui/useNavigation'
import { mergeDeviceList } from '../../utils/device/deviceMerge'
import type { DeviceState } from '../../types/index'
import {
  fetchFirmwares, parseDeviceIdentity, parseFirmwareName, resolveFinalIdentity,
  type FirmwareItem, type DeviceIdentity,
} from '../../api/firmwareApi'

/**
 * 设备侧白名单：固件页只显示这些机型的设备（model 从 device_name 解析，
 * 大小写归一；gen 可空——无 _vN 后缀的设备仍显示，只是不参与代际匹配）。
 * 已知局限：设备 UDP 广播名可能与真实机型不符（实测 q1_v2 广播名实为 r1q 设备），
 * device_name 白名单会误拒/误收——身份判定已改以固件版本串为准（见
 * resolveFinalIdentity），白名单仅影响列表可见性（真实机型不在白名单的设备
 * 仍进不了列表，后续如需放宽另行处理）。
 */
const SUPPORTED_MODELS = new Set(['r1q', 'q1', 'q1n', 'q1l'])

/** 固件↔设备匹配结果条目：设备 + 按身份匹配出的固件 */
export interface DeviceFirmwareMatch {
  device: DeviceState
  identity: DeviceIdentity
  firmwares: FirmwareItem[] // model+gen 匹配；固件无代际时只按机型放行
}

/**
 * 固件页数据源：设备（白名单机型）+ 固件列表 + 固件↔设备身份匹配。
 *
 * 匹配机制（用户拍板）：不按 device_type 判断（local 模式上报大写 'R1Q'、v2 模式
 * 被截断，坑多），改为「固件 name 解析机型+代际 ↔ 设备最终身份」双侧大小写归一
 * 后相等比较。设备最终身份三级兜底（resolveFinalIdentity）：固件版本串
 * （get_host_ver 成功）→ device_name 解析 → 空身份——版本串是权威来源（UDP
 * 广播名与真实机型可能不符）。固件无代际（USB/开源类）只按机型匹配放行显示。
 *
 * versionIdentityMap：选中设备查到固件版本串后由 FirmwarePage 写入
 * （device_id → 版本串解析结果）——matches 据此用最终身份匹配，保证列表
 * 匹配与面板展示同源一致。
 */
export function useFirmwareData(versionIdentityMap: Map<string, DeviceIdentity | null>) {
  const activeTab = useActiveTab()
  const activeTabRef = useRef(activeTab)
  activeTabRef.current = activeTab
  const [devices, setDevices] = useState<DeviceState[]>([])
  const [scanning, setScanning] = useState(false)
  const [firmwares, setFirmwares] = useState<FirmwareItem[]>([])
  const [fwLoading, setFwLoading] = useState(true)
  const [fwError, setFwError] = useState('')

  const applyDevices = useCallback((list: DeviceState[]) => {
    if (!Array.isArray(list)) return
    setDevices(prev => mergeDeviceList(prev, list.filter(d => SUPPORTED_MODELS.has(parseDeviceIdentity(d.device_name).model))))
  }, [])

  // 设备过滤：device_name 解析身份 + 白名单机型（绕开 device_type 的大小写/截断坑）：
  // 订阅 devicelist:updated 同一事件源，失活时门控丢弃、切回补拉
  useEffect(() => {
    DiscoverService.GetDeviceList().then(list => applyDevices(cast<DeviceState[]>(list))).catch(() => {})
    const off = Events.On('devicelist:updated', (ev: any) => {
      if (activeTabRef.current !== 'firmware') return
      applyDevices(cast<DeviceState[]>(ev.data ?? ev))
    })
    return () => { off() }
  }, [applyDevices])

  const wasActiveRef = useRef(activeTab === 'firmware')
  useEffect(() => {
    const isActive = activeTab === 'firmware'
    const was = wasActiveRef.current
    wasActiveRef.current = isActive
    if (isActive && !was) {
      DiscoverService.GetDeviceList().then(list => applyDevices(cast<DeviceState[]>(list))).catch(() => {})
    }
  }, [activeTab, applyDevices])

  // 固件列表拉取（手动刷新触发）
  const loadFirmwares = async () => {
    setFwLoading(true)
    setFwError('')
    try {
      setFirmwares(await fetchFirmwares())
    } catch (err: any) {
      setFwError(err?.message || String(err))
    } finally {
      setFwLoading(false)
    }
  }

  useEffect(() => { void loadFirmwares() }, [])

  // 设备刷新：与 useDeviceDiscovery.refreshDevices 同口径（增量合并，事件回灌）
  const refreshDevices = async () => {
    setScanning(true)
    try { await DiscoverService.RefreshDevices() } finally { setScanning(false) }
  }

  // 固件解析身份缓存（id → identity）：name 解析优先，android_version/device_model 兜底
  const fwIdentities = useMemo(() => {
    const map = new Map<number, DeviceIdentity | null>()
    for (const fw of firmwares) map.set(fw.id, parseFirmwareName(fw.name, fw))
    return map
  }, [firmwares])

  // 设备身份缓存（device_id → identity）
  const deviceIdentityOf = useMemo(() => {
    const map = new Map<string, DeviceIdentity>()
    for (const d of devices) map.set(d.device_id, parseDeviceIdentity(d.device_name))
    return map
  }, [devices])

  /**
   * model 相等即放行；同代固件正常匹配可刷，异代固件也列出（跨模式刷写
   * v2↔v3，UI 加「跨模式」标注 + 确认弹窗红字警示）；固件无代际 → 只按机型放行。
   */
  const matchFirmware = (fwId: DeviceIdentity | null, dev: DeviceIdentity): boolean => {
    if (!fwId || fwId.model !== dev.model) return false
    return true
  }

  // 每台设备 → 匹配固件列表（按 build_time 降序，新在前）。
  // identity 用最终身份（版本串优先）：查到版本串的设备按真实机型匹配，
  // 未查到/解析失败的按 device_name——与面板展示同源（resolveFinalIdentity）。
  const matches = useMemo<DeviceFirmwareMatch[]>(() => {
    return devices.map(d => {
      const identity = resolveFinalIdentity(
        versionIdentityMap.get(d.device_id),
        deviceIdentityOf.get(d.device_id),
      )
      const firmwaresFor = firmwares
        .filter(fw => matchFirmware(fwIdentities.get(fw.id) ?? null, identity))
        .sort((a, b) => (b.build_time || '').localeCompare(a.build_time || ''))
      return { device: d, identity, firmwares: firmwaresFor }
    })
  }, [devices, firmwares, fwIdentities, deviceIdentityOf, versionIdentityMap])

  // 左栏设备列表保持单列结构，在线在上（与 DeviceList 排序口径一致）
  const sortedDevices = useMemo(() => [...devices].sort((a, b) => {
    if (a.state === 0 && b.state !== 0) return -1
    if (a.state !== 0 && b.state === 0) return 1
    return 0
  }), [devices])

  return {
    devices: sortedDevices,
    deviceIdentityOf,
    matches,
    fwLoading,
    fwError,
    scanning,
    refreshDevices,
    reloadFirmwares: loadFirmwares,
  }
}
