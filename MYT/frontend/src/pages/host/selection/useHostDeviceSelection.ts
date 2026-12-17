// 设备级勾选 hook（order 链路 + 全选/分组/删除）。

import { useCallback, useRef, useState } from 'react'
import * as DiscoverService from '../../../../bindings/github.com/moyunteng/myt/services/discover/discoverservicewrapper'
import { DeviceState, AndroidInfo } from '../../../types/index'
import { USE_MOCK } from '../../../utils/net/mockData'
import { cast } from '../../../utils/screencast/cast'
import { ownerData } from '../../../utils/ui/ownerData'

interface Params {
  /** 当前设备列表（order 计算用，走 ref 保持回调身份稳定） */
  devices: DeviceState[]
  /** 当前单选设备（删除后清空用，走 ref） */
  selectedDevice: DeviceState | null
  /** 取消/切换设备勾选时清理该设备的容器级状态（容器勾选 hook 提供） */
  clearAndroidSelectionForDevice: (deviceId: string) => void
  setDevices: React.Dispatch<React.SetStateAction<DeviceState[]>>
  setAndroidList: React.Dispatch<React.SetStateAction<AndroidInfo[]>>
  setSelectedDevice: React.Dispatch<React.SetStateAction<DeviceState | null>>
}

/**
 * 设备级勾选 hook（从 useHostManagement.ts 拆出）：
 * selectedDeviceIds 状态 + 勾选切换/全选/分组全选/删除设备回调。
 * 勾选唯一事实源是 Go 的 order 字段，乐观改写后必须用 Go 返回的权威列表收敛。
 */
export function useHostDeviceSelection(p: Params) {
  const [selectedDeviceIds, setSelectedDeviceIds] = useState<Set<string>>(new Set())
  const devicesRef = useRef(p.devices)
  devicesRef.current = p.devices
  const selectedDeviceRef = useRef(p.selectedDevice)
  selectedDeviceRef.current = p.selectedDevice

  // 删除设备后刷新设备列表与容器列表（内容比对：无变化返回原引用，防事件重渲染风暴）
  const refreshAfterDelete = useCallback(() => {
    DiscoverService.GetDeviceList().then(list => {
      const dl = cast<DeviceState[]>(list)
      if (Array.isArray(dl)) p.setDevices(prev => prev.length === dl.length && JSON.stringify(prev) === JSON.stringify(dl) ? prev : dl)
    }).catch(() => {})
    ownerData.GetAndroidList('host').then(al => {
      const list = cast<AndroidInfo[]>(al ?? [])
      p.setAndroidList(prev => prev.length === list.length && JSON.stringify(prev) === JSON.stringify(list) ? prev : list)
    }).catch(() => {})
  }, [p.setDevices, p.setAndroidList])

  const handleDeleteDevice = useCallback((device: DeviceState) => {
    if (USE_MOCK) {
      p.setDevices(prev => prev.filter(d => d.device_id !== device.device_id))
      p.setAndroidList(prev => prev.filter(a => a.deviceId !== device.device_id))
      return
    }
    DiscoverService.DeleteDevice(device.device_id).then(() => {
      refreshAfterDelete()
    }).catch(console.error)
    setSelectedDeviceIds(prev => {
      const next = new Set(prev)
      next.delete(device.device_id)
      return next
    })
    if (selectedDeviceRef.current?.device_id === device.device_id) {
      p.setSelectedDevice(null)
    }
  }, [p.setAndroidList, p.setDevices, p.setSelectedDevice, refreshAfterDelete])

  const handleDeleteDevices = useCallback(async (deviceIDs: string[]) => {
    if (USE_MOCK) {
      p.setDevices(prev => prev.filter(d => !deviceIDs.includes(d.device_id)))
      return
    }
    await DiscoverService.DeleteDevices(JSON.stringify(deviceIDs))
    refreshAfterDelete()
    setSelectedDeviceIds(prev => {
      const next = new Set(prev)
      deviceIDs.forEach(id => next.delete(id))
      return next
    })
    if (selectedDeviceRef.current && deviceIDs.includes(selectedDeviceRef.current.device_id)) {
      p.setSelectedDevice(null)
    }
  }, [p.setDevices, p.setSelectedDevice, refreshAfterDelete])

  // 设备勾选切换：toggle order 链路（唯一事实源）。**勾选/取消两个方向**都同步清理
  // 该设备的容器级状态（sidebar 过滤器 + 批量勾选集合）：
  // - 取消勾选：设备已不在选择范围，残留会让展开区容器「视觉还勾着」、右侧按旧
  //   过滤器收窄（与设备未勾选矛盾，2026-09-27 修复）。
  // - 勾选：设备级语义是「该设备全部容器进范围」，若此前勾过该设备的部分容器
  //   （sidebar 过滤器残留），viewScopeAndroids 的收窄规则会继续压住设备级全量。
  // 三态感知（2026-11-30）：indeterminate=true（半选）时点击 = **全选补齐**——
  // 补齐走「勾选」分支；且**不能 clearAndroidSelectionForDevice**——那会清掉该设备
  // 全部容器勾选，半选补齐应保持现有容器勾选、解除 sidebar 收窄。
  const handleToggleSelect = useCallback((deviceId: string, indeterminate?: boolean) => {
    if (!indeterminate) {
      setSelectedDeviceIds(prev => {
        const next = new Set(prev)
        if (next.has(deviceId)) {
          next.delete(deviceId)
        } else {
          next.add(deviceId)
        }
        if (!USE_MOCK) {
          const maxOrder = Math.max(0, ...devicesRef.current.filter(d => next.has(d.device_id)).map(d => d.order))
          let order = maxOrder
          DiscoverService.ToggleDeviceOrder(deviceId, next.has(deviceId) ? ++order : 0).catch(console.error)
        }
        return next
      })
      // 勾选/取消都清：取消是移除矛盾残留，勾选是解除过滤器对设备级全量的压制（见上）
      p.clearAndroidSelectionForDevice(deviceId)
      return
    }
    // 半选 → 全选补齐：勾回设备（order 链路，与全选同源）+ 不动容器级勾选
    setSelectedDeviceIds(prev => {
      if (prev.has(deviceId)) return prev
      const next = new Set(prev)
      next.add(deviceId)
      if (!USE_MOCK) {
        const maxOrder = Math.max(0, ...devicesRef.current.filter(d => next.has(d.device_id)).map(d => d.order))
        DiscoverService.ToggleDeviceOrder(deviceId, maxOrder + 1).catch(console.error)
      }
      return next
    })
  }, [p.clearAndroidSelectionForDevice])

  // 全选/全不选：先乐观改写（瞬时反馈），再用 Go 返回的权威列表收敛。
  // 权威收敛这步不能省：勾选的唯一事实源是 Go 的 order 字段，只靠乐观改写的话，
  // 写入期间任何一次 devicelist:updated 快照都会按"还没写完的 order"把勾选挤掉。
  // Go 侧已改为一次锁内批量写，返回的列表必然是写完之后的状态。
  const applySelectionFromOrder = useCallback((list: DeviceState[]) => {
    setSelectedDeviceIds(new Set(list.filter(d => d.order > 0).map(d => d.device_id)))
  }, [])

  const handleSelectAll = useCallback(() => {
    // 全选=列表全部设备（含离线/待认证），与单选取舍一致；不可达设备在批量
    // 执行时按台失败回报，不在勾选阶段偷偷过滤。
    setSelectedDeviceIds(new Set(devicesRef.current.map(d => d.device_id)))
    if (USE_MOCK) return
    DiscoverService.SelectAllDevices()
      .then(list => {
        const dl = cast<DeviceState[]>(list)
        if (Array.isArray(dl)) applySelectionFromOrder(dl)
      })
      .catch(console.error)
  }, [applySelectionFromOrder])

  const handleDeselectAll = useCallback(() => {
    setSelectedDeviceIds(new Set())
    if (USE_MOCK) return
    DiscoverService.DeselectAll()
      .then(list => {
        const dl = cast<DeviceState[]>(list)
        if (Array.isArray(dl)) applySelectionFromOrder(dl)
      })
      .catch(console.error)
  }, [applySelectionFromOrder])

  // 分组设备全选/取消全选（云机 tab 侧栏分组树的三态 checkbox）：
  // - 乐观改写 selectedDeviceIds（瞬时反馈）；
  // - 一次 IPC 批量落 Go order（SetDevicesOrder，整组几十台不再逐台 Toggle）；
  // - 勾选/取消两个方向都清理该组设备的容器级状态（同 handleToggleSelect 的理由）；
  // - 用 Go 返回的权威列表收敛（order 是勾选唯一事实源，乐观改写期间的心跳快照
  //   会按「还没写完的 order」挤掉勾选——全选后离线设备自动取消的同款复发路径）。
  const handleToggleGroupDevices = useCallback((deviceIds: string[], select: boolean) => {
    if (deviceIds.length === 0) return
    setSelectedDeviceIds(prev => {
      const next = new Set(prev)
      if (select) for (const id of deviceIds) next.add(id)
      else for (const id of deviceIds) next.delete(id)
      return next
    })
    for (const id of deviceIds) p.clearAndroidSelectionForDevice(id)
    if (USE_MOCK) return
    DiscoverService.SetDevicesOrder(deviceIds, select)
      .then(list => {
        const dl = cast<DeviceState[]>(list)
        if (Array.isArray(dl)) applySelectionFromOrder(dl)
      })
      .catch(console.error)
  }, [applySelectionFromOrder, p.clearAndroidSelectionForDevice])

  return {
    selectedDeviceIds, setSelectedDeviceIds,
    handleToggleSelect, handleSelectAll, handleDeselectAll,
    handleToggleGroupDevices, handleDeleteDevice, handleDeleteDevices,
  }
}
