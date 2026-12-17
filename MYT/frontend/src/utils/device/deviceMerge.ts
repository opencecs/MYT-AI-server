import { DeviceState } from '../../types/index'

/**
 * 设备对象字段级比较（不用 JSON.stringify）：心跳事件 500ms 一轮 × 几百台设备，
 * stringify 深比较在此量级下 CPU 开销显著。
 * 新增影响 DeviceItem/DeviceListItem 渲染的字段时须同步加入比较。
 */
export function deviceEqual(a: DeviceState, b: DeviceState): boolean {
  return a.device_id === b.device_id
    && a.ip === b.ip
    && a.state === b.state
    && a.order === b.order
    && a.device_type === b.device_type
    && a.device_name === b.device_name
    && a.version === b.version
    && a.bind_status === b.bind_status
    && a.disk_used === b.disk_used
    && a.disk_total === b.disk_total
    && a.mem_used === b.mem_used
    && a.mem_total === b.mem_total
    && a.sdk_unreachable === b.sdk_unreachable
    && a.super_sdk_ready === b.super_sdk_ready
    && a.host_type === b.host_type
}

/** 设备动态指标增量载荷（对应后端 config.DeviceStatsPatch） */
export interface DeviceStatsPatch {
  device_id: string
  disk_used: number
  disk_total: number
  mem_used: number
  mem_total: number
}

/**
 * 应用设备动态指标增量补丁（devicestats:updated 专用）：
 * 仅原地更新发生磁盘/内存变化的极少数设备引用，未变设备 100% 复用原对象引用。
 * 同时向下兼容旧全量 DeviceState[] 载荷。
 */
export function applyDeviceStatsPatches(prev: DeviceState[], incoming: unknown): DeviceState[] {
  if (!Array.isArray(incoming) || incoming.length === 0) return prev
  // 判断是否为全量 DeviceState[]（含 state 字段）
  if ('state' in (incoming[0] as Record<string, unknown>)) {
    return mergeDeviceList(prev, incoming as DeviceState[])
  }
  const byId = new Map<string, DeviceStatsPatch>()
  for (const p of incoming as DeviceStatsPatch[]) {
    if (p && p.device_id) byId.set(p.device_id, p)
  }
  if (byId.size === 0) return prev
  let changed = false
  const next = prev.map(d => {
    const patch = byId.get(d.device_id)
    if (!patch) return d
    if (
      d.disk_used === patch.disk_used &&
      d.disk_total === patch.disk_total &&
      d.mem_used === patch.mem_used &&
      d.mem_total === patch.mem_total
    ) {
      return d
    }
    changed = true
    return {
      ...d,
      disk_used: patch.disk_used,
      disk_total: patch.disk_total,
      mem_used: patch.mem_used,
      mem_total: patch.mem_total,
    }
  })
  return changed ? next : prev
}

/**
 * 引用稳定合并：未变化的设备复用旧对象 → DeviceItem/DeviceListItem 的 memo 生效，
 * 心跳/列表事件只重渲染真正变化的行。
 * 事件 payload 每次都是全新 JSON 对象（引用全新），直接 setDevices 会让 memo
 * 全部失效——2026-09-18 卡顿根因（DeviceSidebar 4 份 × 136 卡片 × 2 次/秒）。
 *
 * @returns 变化时返回合并后的新数组（未变项保留旧引用）；无任何变化时返回 prev
 */
export function mergeDeviceList(prev: DeviceState[], next: DeviceState[]): DeviceState[] {
  if (prev.length !== next.length) return next
  const prevMap = new Map(prev.map(d => [d.device_id, d]))
  let changed = false
  const merged = next.map(nd => {
    const old = prevMap.get(nd.device_id)
    if (!old || !deviceEqual(old, nd)) {
      changed = true
      return nd
    }
    return old
  })
  return changed ? merged : prev
}
