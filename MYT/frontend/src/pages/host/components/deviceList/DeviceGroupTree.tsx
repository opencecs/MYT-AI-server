// 设备分组树（拖拽移动/多选/右键菜单容器）。

import { useCallback, useMemo, useState } from 'react'
import type { ReactNode } from 'react'
import { useTranslation } from 'react-i18next'
import { DeviceState, DeviceGroup } from '../../../../types/index'
import GroupTreeSection from './GroupTreeSection'
import DeviceContextMenu, { ContextMenuState } from '../../../../components/device/DeviceContextMenu'
import { useDeviceGroupMode } from '../../../../hooks/device/useDeviceGroupMode'
import { useDragSortDevices, useCardSortDrag, computeSortedDeviceIds } from '../../../../hooks/device/list/useDragSortDevices'
import type { SortDragTarget } from '../../../../hooks/device/list/useDragSortDevices'
import * as GroupControlService from '../../../../../bindings/github.com/moyunteng/myt/services/maintsvc/groupcontrolservicewrapper'
import { compareDeviceByDisplayName } from '../../hostManagementUtils'

interface Props {
  groups: DeviceGroup[]
  expandedGroups: Set<string>
  devices: DeviceState[]
  selectedDeviceIds: Set<string>
  ungroupedId: string
  onToggleExpand: (groupId: string) => void
  onRenameGroup: (groupId: string, name: string) => void
  onDeleteGroup: (groupId: string) => void
  onMoveDevices: (moves: { deviceId: string; fromGroupId: string | null; toGroupId: string | null }[]) => void
  onAddToGroup: (groupId: string, deviceId: string) => void
  onRemoveFromGroup: (groupId: string, deviceId: string) => void
  /** 右键菜单：设置备注弹窗 */
  onSetNote: (device: DeviceState) => void
  /** 右键菜单：设备信息弹窗 */
  onDeviceInfo: (device: DeviceState) => void
  /** 右键菜单：重启 ARM 设备（不传则菜单不显示该项） */
  onRebootDevice?: (device: DeviceState) => void
  /** 右键菜单：魔云互联 / 公网穿透 / VPN 穿透 / 镜像清理 / 日志清理 / 格式化 */
  onMytPanel?: (device: DeviceState) => void
  onTunnel?: (device: DeviceState) => void
  onVpnTunnel?: (device: DeviceState) => void
  onDockerCleanup?: (device: DeviceState) => void
  onLogCleanup?: (device: DeviceState) => void
  onFormatDisk?: (device: DeviceState) => void
  /** 右键菜单：SDK 升级（仅在线设备；不传则菜单不显示该项） */
  onSdkUpgrade?: (device: DeviceState) => void
  /** SDK 升级 v2 模式标记（文案「更新」） */
  sdkUpgradeV2?: boolean
  /** 右键菜单：tebox 插件弹窗（安装/状态/卸载，仅 local 模式；不传则菜单不显示该项） */
  onTeboxPlugin?: (device: DeviceState) => void
  /** 右键菜单：删除设备（所有模式；确认由调用方处理；不传则菜单不显示该项） */
  onDeleteDevice?: (device: DeviceState) => void
  /** 当前备注映射（菜单打开备注弹窗时取最新值） */
  notes?: Record<string, string>
  /** 分组全选（三态 checkbox）：select=true 勾选该组全部可见设备，false 取消；不传则不渲染 */
  onSelectGroupDevices?: (deviceIds: string[], select: boolean) => void
  renderCard: (device: DeviceState) => ReactNode
}

interface DragPayload {
  deviceIds: string[]
  /** 每台拖动设备当前所属的全部分组 ID（单分组模式每组最多 1 个） */
  currentGroupIds: string[][]
}

const DRAG_TYPE = 'application/x-myt-device'

/**
 * 组内设备排序：在线（含认证失败 state===2，口径同 DeviceList「在线在上」）优先，
 * 同层按显示名（备注 || IP || device_id，notes 从组件 props 传入）。
 */
function makeOnlineThenDisplayName(notes?: Record<string, string>) {
  return (a: DeviceState, b: DeviceState) => {
    const wa = a.state === 0 ? 0 : 1
    const wb = b.state === 0 ? 0 : 1
    if (wa !== wb) return wa - wb
    return compareDeviceByDisplayName(a, b, notes)
  }
}

/**
 * 设备分组树：分组标题 + 设备卡片（复用群控分组数据）。
 * 卡片可拖拽到分组/未分组标题上进行移动，右键弹出分组菜单。
 * 「允许拖拽排序设备」开关开启后：分组内卡片间拖拽重排（组内按 deviceIds 原序渲染，
 * drop 调 SetGroupDevices 持久化），卡片 drop 区与分组标题的移动语义互不干扰。
 */
function DeviceGroupTree({
  groups, expandedGroups, devices, selectedDeviceIds, ungroupedId,
  onToggleExpand, onRenameGroup, onDeleteGroup, onMoveDevices,
  onAddToGroup, onRemoveFromGroup, onSetNote, onDeviceInfo, onRebootDevice,
  onMytPanel, onTunnel, onVpnTunnel, onDockerCleanup, onLogCleanup, onFormatDisk, onSdkUpgrade, sdkUpgradeV2, onTeboxPlugin, onDeleteDevice, notes,
  onSelectGroupDevices, renderCard,
}: Props) {
  const { t } = useTranslation()
  const [singleGroup] = useDeviceGroupMode()
  const [dragSort] = useDragSortDevices()
  const [dragOverGroupId, setDragOverGroupId] = useState<string | null>(null)
  const [draggingCount, setDraggingCount] = useState(0)
  /** 本次拖拽的设备 ID 列表（排序 dragover 时用于排除目标为被拖项自身、并透传给 drop 计算） */
  const [draggingIds, setDraggingIds] = useState<string[]>([])
  const [contextMenu, setContextMenu] = useState<ContextMenuState>({
    visible: false, x: 0, y: 0, deviceId: '', currentGroupIds: [],
  })
  const byOnlineThenDisplayName = useMemo(() => makeOnlineThenDisplayName(notes), [notes])

  // 设备 ID → DeviceState 索引（O(1) 查找，消除分组渲染里 devices.find 的 O(N²) 扫描）
  const deviceById = useMemo(() => {
    const map = new Map<string, DeviceState>()
    for (const d of devices) map.set(d.device_id, d)
    return map
  }, [devices])

  // 设备→分组映射 & 分组内设备列表全部 memo 化，勾选单台或心跳更新时不重跑全量分组排序
  const { deviceGroupIdsMap, groupDevicesMap, ungroupedDevices } = useMemo(() => {
    const devGroups = new Map<string, string[]>()
    const groupedIds = new Set<string>()
    for (const g of groups) {
      for (const id of g.deviceIds) {
        groupedIds.add(id)
        const arr = devGroups.get(id)
        if (arr) arr.push(g.id)
        else devGroups.set(id, [g.id])
      }
    }
    const perGroup = new Map<string, DeviceState[]>()
    for (const g of groups) {
      const list: DeviceState[] = []
      for (const id of g.deviceIds) {
        const d = deviceById.get(id)
        if (d) list.push(d)
      }
      if (!dragSort) list.sort(byOnlineThenDisplayName)
      perGroup.set(g.id, list)
    }
    const ungrouped = devices
      .filter(d => !groupedIds.has(d.device_id))
      .sort(byOnlineThenDisplayName)
    return { deviceGroupIdsMap: devGroups, groupDevicesMap: perGroup, ungroupedDevices: ungrouped }
  }, [groups, devices, deviceById, dragSort, byOnlineThenDisplayName])

  // ====== 拖拽 ======

  const handleDragStart = (e: React.DragEvent, deviceId: string) => {
    const isSelected = selectedDeviceIds.has(deviceId)
    const dragIds = isSelected ? Array.from(selectedDeviceIds) : [deviceId]
    const currentGroupIds = dragIds.map(id => deviceGroupIdsMap.get(id) ?? [])
    const payload: DragPayload = { deviceIds: dragIds, currentGroupIds }
    e.dataTransfer.setData(DRAG_TYPE, JSON.stringify(payload))
    e.dataTransfer.effectAllowed = 'move'
    setDraggingCount(dragIds.length)
    setDraggingIds(dragIds)
  }

  const handleDragEnd = () => {
    setDraggingCount(0)
    setDraggingIds([])
    setDragOverGroupId(null)
    endSortDrag()
  }

  const handleDragOver = (e: React.DragEvent, groupId: string) => {
    e.preventDefault()
    e.dataTransfer.dropEffect = 'move'
    setDragOverGroupId(groupId)
    endSortDrag() // 从卡片移到分组标题：清除卡片排序指示线（卡片 dragover 已 stopPropagation，不会误清）
  }

  const handleDragLeave = () => {
    setDragOverGroupId(null)
    endSortDrag()
  }

  const handleDrop = (e: React.DragEvent, targetGroupId: string) => {
    e.preventDefault()
    setDragOverGroupId(null)
    setDraggingCount(0)
    setDraggingIds([])
    endSortDrag() // 落到分组标题（移动语义）：清卡片排序状态
    try {
      const raw = e.dataTransfer.getData(DRAG_TYPE)
      if (!raw) return
      const { deviceIds, currentGroupIds } = JSON.parse(raw) as DragPayload
      const moves: { deviceId: string; fromGroupId: string | null; toGroupId: string | null }[] = []
      for (let i = 0; i < deviceIds.length; i++) {
        const deviceId = deviceIds[i]
        const owned = currentGroupIds[i] ?? []
        // ungroupedId 表示移到未分组（只移出，不加入任何组）
        const toGroupId = targetGroupId === ungroupedId ? null : targetGroupId
        if (singleGroup) {
          // 单分组：保持移动语义（从当前组移出）
          const fromGroupId = owned[0] ?? null
          if (fromGroupId === toGroupId) continue
          moves.push({ deviceId, fromGroupId, toGroupId })
        } else {
          // 多分组：仅添加，不摘旧组；已在目标组则跳过
          if (owned.includes(targetGroupId)) continue
          moves.push({ deviceId, fromGroupId: null, toGroupId })
        }
      }
      if (moves.length > 0) {
        onMoveDevices(moves)
      }
    } catch {}
  }

  // ====== 卡片级拖拽排序（仅开关开启时启用：卡片 drop 区拦截，不冒泡到分组标题）======

  const handleDropSort = useCallback((drag: SortDragTarget) => {
    if (drag.groupId === ungroupedId) return // 未分组无 deviceIds 存储，不做排序
    const group = groups.find(g => g.id === drag.groupId)
    if (!group) return
    const nextIds = computeSortedDeviceIds(group.deviceIds, drag)
    if (nextIds.join('\n') === group.deviceIds.join('\n')) return
    // 已知取舍：deviceIds 快照+整体覆盖写，排序 drop 与并发的组成员写入口
    // （AddDeviceToGroup/RemoveDeviceFromGroup/移动分组）存在读-改-写竞态，
    // 并发增量可能被排序结果覆盖；单用户桌面场景可接受
    void GroupControlService.SetGroupDevices(drag.groupId, nextIds) // 成功后 devicegroups:updated 自动广播刷新
  }, [groups, ungroupedId])

  const { sortDrag, endSortDrag, onCardDragOver, onCardDrop } = useCardSortDrag(handleDropSort)

  // ====== 右键菜单 ======

  const handleContextMenu = (e: React.MouseEvent, deviceId: string) => {
    e.preventDefault()
    e.stopPropagation()
    setContextMenu({
      visible: true,
      x: e.clientX,
      y: e.clientY,
      deviceId,
      currentGroupIds: deviceGroupIdsMap.get(deviceId) ?? [],
    })
  }

  const closeContextMenu = () => {
    setContextMenu(prev => ({ ...prev, visible: false }))
  }

  // ====== 渲染设备卡片 ======
  // 排序开关开启：分组卡片额外挂上/下半区 drop 目标（拦截 drop，不冒泡到分组标题的移动语义）；
  // 关闭（或未分组）：维持现有「拖拽到分组标题 = 移动分组」行为，卡片仅作为拖拽源。
  const renderDeviceCard = (device: DeviceState, groupId?: string) => {
    // 仅当被拖设备全部属于本分组时启用排序 drop 区：跨组拖拽（被拖项不在本组）
    // 不拦截 drop，让其冒泡到分组标题保持「移动分组」语义
    const group = groupId !== undefined ? groups.find(g => g.id === groupId) : undefined
    const canSort = !!group && dragSort && draggingIds.length > 0
      && draggingIds.every(id => group.deviceIds.includes(id))
    const sortIndicator = sortDrag?.targetDeviceId === device.device_id
      ? (sortDrag.before ? 'border-t-2 border-t-blue-500' : 'border-b-2 border-b-blue-500')
      : ''
    return (
      <div
        key={device.device_id}
        draggable
        onDragStart={(e) => handleDragStart(e, device.device_id)}
        onDragEnd={handleDragEnd}
        onContextMenu={(e) => handleContextMenu(e, device.device_id)}
        onDragOver={canSort && groupId !== undefined
          ? (e) => onCardDragOver(e, groupId, device.device_id, draggingIds)
          : undefined}
        onDrop={canSort ? onCardDrop : undefined}
        className={sortIndicator}
        style={{ contentVisibility: 'auto', containIntrinsicSize: 'auto 34px' }}
      >
        {renderCard(device)}
      </div>
    )
  }

  return (
    <>
      {draggingCount > 1 && (
        <div className="text-[10px] text-blue-500 bg-blue-50 text-center py-0.5">
          {t('groupcontrol:dragging', { count: draggingCount })}
        </div>
      )}
      {groups.map(group => {
        const groupDevices = groupDevicesMap.get(group.id) ?? []
        // 分组三态（相对「过滤后可见设备」的勾选集合）：every→checked、some→半选
        let groupSelectedCount = 0
        for (const d of groupDevices) {
          if (selectedDeviceIds.has(d.device_id)) groupSelectedCount++
        }
        return (
          <GroupTreeSection
            key={group.id}
            title={group.name}
            count={groupDevices.length}
            isExpanded={expandedGroups.has(group.id)}
            isDragOver={dragOverGroupId === group.id}
            checked={groupDevices.length > 0 && groupSelectedCount === groupDevices.length}
            indeterminate={groupSelectedCount > 0 && groupSelectedCount < groupDevices.length}
            onToggleSelectGroup={onSelectGroupDevices
              ? () => onSelectGroupDevices(
                  groupDevices.map(d => d.device_id),
                  groupSelectedCount < groupDevices.length,
                )
              : undefined}
            onToggleExpand={() => onToggleExpand(group.id)}
            onDragOver={(e) => handleDragOver(e, group.id)}
            onDragLeave={handleDragLeave}
            onDrop={(e) => handleDrop(e, group.id)}
            onRename={(name) => onRenameGroup(group.id, name)}
            onDelete={() => onDeleteGroup(group.id)}
          >
            {expandedGroups.has(group.id) && groupDevices.map(d => renderDeviceCard(d, group.id))}
          </GroupTreeSection>
        )
      })}

      <GroupTreeSection
        title={t('groupcontrol:ungrouped')}
        count={ungroupedDevices.length}
        isExpanded={expandedGroups.has(ungroupedId)}
        isUngrouped
        isDragOver={dragOverGroupId === ungroupedId}
        checked={ungroupedDevices.length > 0 && ungroupedDevices.every(d => selectedDeviceIds.has(d.device_id))}
        indeterminate={ungroupedDevices.some(d => selectedDeviceIds.has(d.device_id))
          && !ungroupedDevices.every(d => selectedDeviceIds.has(d.device_id))}
        onToggleSelectGroup={onSelectGroupDevices
          ? () => onSelectGroupDevices(
              ungroupedDevices.map(d => d.device_id),
              !ungroupedDevices.every(d => selectedDeviceIds.has(d.device_id)),
            )
          : undefined}
        onToggleExpand={() => onToggleExpand(ungroupedId)}
        onDragOver={(e) => handleDragOver(e, ungroupedId)}
        onDragLeave={handleDragLeave}
        onDrop={(e) => handleDrop(e, ungroupedId)}
      >
        {expandedGroups.has(ungroupedId) && ungroupedDevices.map(d => renderDeviceCard(d))}
      </GroupTreeSection>

      <DeviceContextMenu
        menu={contextMenu}
        groups={groups}
        device={devices.find(d => d.device_id === contextMenu.deviceId)}
        note={notes?.[contextMenu.deviceId]}
        selectedDeviceIds={selectedDeviceIds}
        onSetNote={onSetNote}
        onDeviceInfo={onDeviceInfo}
        onRebootDevice={onRebootDevice}
        onMytPanel={onMytPanel}
        onTunnel={onTunnel}
        onVpnTunnel={onVpnTunnel}
        onDockerCleanup={onDockerCleanup}
        onLogCleanup={onLogCleanup}
        onFormatDisk={onFormatDisk}
        onSdkUpgrade={onSdkUpgrade}
        sdkUpgradeV2={sdkUpgradeV2}
        onTeboxPlugin={onTeboxPlugin}
        onDeleteDevice={onDeleteDevice}
        onAddToGroup={onAddToGroup}
        onRemoveFromGroup={onRemoveFromGroup}
        onBatchMoveDevicesToGroup={onMoveDevices}
        onClose={closeContextMenu}
      />
    </>
  )
}

export default DeviceGroupTree
