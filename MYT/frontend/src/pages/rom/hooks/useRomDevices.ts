import { useCallback, useEffect, useMemo, useRef, useState } from 'react'
import { Events } from '@wailsio/runtime'
import * as DiscoverService from '../../../../bindings/github.com/moyunteng/myt/services/discover/discoverservicewrapper'
import { useDeployMode } from '../../../hooks/ui/useDeployMode'
import { useActiveTab } from '../../../hooks/ui/useNavigation'
import { mergeDeviceList } from '../../../utils/device/deviceMerge'
import { setSharedSelectedDevice, useSharedSelectedDevice } from '../../../hooks/device/useSharedDeviceSelection'
import { cast } from '../../../utils/screencast/cast'
import type { DeviceState } from '../../../types/index'

/**
 * ROM 页的设备列表数据 + 选中（V4 单选语义）。
 *
 * 设备数据：独立订阅 devicelist:updated（与 useHostEvents 同一事件源，轻量自持——
 * host 页是懒挂载 keep-alive，切到 ROM tab 时它可能尚未挂载，不能依赖 host 页喂数据）。
 * 只读列表不回灌勾选（order 字段的多选语义属于 host 页，ROM 页用不到）。
 *
 * 选中：读写跨 Tab 共享选中 store（useSharedDeviceSelection）——本页点行写入，
 * host 页点击选中的结果也经此读入（双向互通）；host 页的单主机自动选中保留，
 * 本页再补一份（直接进 ROM tab 时 host 页 effect 可能未跑过，死锁兜底）。
 */
export function useRomDevices() {
  const { mode: deployMode } = useDeployMode()
  const activeTab = useActiveTab()
  const activeTabRef = useRef(activeTab)
  activeTabRef.current = activeTab
  const [devices, setDevices] = useState<DeviceState[]>([])
  const [devicesLoaded, setDevicesLoaded] = useState(false)
  const [scanning, setScanning] = useState(false)
  const selectedDevice = useSharedSelectedDevice()

  const loadDevices = useCallback(() => {
    DiscoverService.GetDeviceList().then(list => {
      const dl = cast<DeviceState[]>(list)
      if (Array.isArray(dl)) setDevices(prev => mergeDeviceList(prev, dl))
      setDevicesLoaded(true)
    }).catch(() => {
      setDevicesLoaded(true)
    })
  }, [])

  useEffect(() => {
    loadDevices()
    const off = Events.On('devicelist:updated', (ev: any) => {
      if (activeTabRef.current !== 'rom') return
      const list = cast<DeviceState[]>(ev.data ?? ev)
      if (Array.isArray(list)) setDevices(prev => mergeDeviceList(prev, list))
    })
    return () => { off() }
  }, [loadDevices])

  const wasActiveRef = useRef(activeTab === 'rom')
  useEffect(() => {
    const isActive = activeTab === 'rom'
    const was = wasActiveRef.current
    wasActiveRef.current = isActive
    if (isActive && !was) loadDevices()
  }, [activeTab, loadDevices])

  // 选中设备掉出列表（被删除/下线清退）→ 清共享选中，右侧回未选空态（须等首次列表加载完，避免冷启动清空从云机页带来的选中）
  useEffect(() => {
    if (!devicesLoaded || !selectedDevice) return
    if (!devices.some(d => d.device_id === selectedDevice.device_id)) {
      setSharedSelectedDevice(null)
    }
  }, [devices, devicesLoaded, selectedDevice])

  // v4 单主机自动选中：与 useHostManagement 同款兜底——v4 下仅一台设备且未选中时
  // 自动选中（直接进 ROM tab 时 host 页尚未挂载，其 effect 不会运行）。
  useEffect(() => {
    if (deployMode !== 'v4') return
    if (devices.length !== 1 || selectedDevice) return
    setSharedSelectedDevice(devices[0])
  }, [deployMode, devices, selectedDevice])

  // 刷新：与 useDeviceDiscovery.refreshDevices 同口径（RefreshDevices 增量合并，
  // 修 IP 漂移 + 新设备进待添加列表），结果由 devicelist:updated 事件回灌
  const refresh = useCallback(async () => {
    setScanning(true)
    try { await DiscoverService.RefreshDevices() } finally { setScanning(false) }
  }, [])

  const handleSelect = useCallback((device: DeviceState) => {
    setSharedSelectedDevice(device)
  }, [])

  // 在线在上，离线在下（与 DeviceList 内部排序口径一致）
  const sortedDevices = useMemo(() => [...devices].sort((a, b) => {
    if (a.state === 0 && b.state !== 0) return -1
    if (a.state !== 0 && b.state === 0) return 1
    return 0
  }), [devices])

  return {
    devices: sortedDevices,
    selectedDevice,
    scanning,
    onSelect: handleSelect,
    refresh,
  }
}
