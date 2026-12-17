/**
 * 容器状态操作意图保护。
 *
 * 背景：点击开机/关机/重启等操作后，后端会立即回查设备容器列表，但此刻设备端
 * 容器状态迁移尚未完成（StopAndroid 返回 200 ≠ 容器已停止），立即查询拿到的仍是
 * 迁移前的旧状态。若前端合并时无条件采用，UI 会"翻回"旧状态——表现为点了开关机
 * 没反应、要手动刷新。
 *
 * 机制：emitSlotStatus 时记录操作意图（starting → 期望 running；stopped → 期望
 * stopped；resetting/removing → 期望同态过渡，有效期 30s）。各页合并
 * androidlist:updated 数据时经 resolveStatus
 * 过滤：意图未过期且后端尚未到达期望终态时，继续显示乐观状态；到达终态或过期后
 * 回归后端数据。后端的 dirty 追踪（5s 补查）保证最终一致。
 */

/* ========================================================================
 * 2026-11-18 用户拍板：暂时禁用乐观状态层（statusIntent 整层短路，代码保留）。
 * 操作后 UI 直接显示设备真实状态（等 WS destroy 事件/查询回灌），不再
 * 登记/仲裁/压制操作意图。恢复方式：把下面的 STATUS_INTENT_DISABLED
 * 改回 false 即可，本文件逻辑一行未删。
 * ======================================================================== */
const STATUS_INTENT_DISABLED = true

const INTENT_EXPIRE_MS = 30_000

/** 意图期望的终态：running（开机/重启链路）、stopped（关机/删除）、resetting / removing（过渡态） */
type IntentExpect = 'running' | 'stopped' | 'resetting' | 'removing'

interface StatusIntent {
  expect: IntentExpect
  until: number
}

const intents = new Map<string, StatusIntent>()

/** 乐观状态 → 期望终态（starting/restarting/resetting → running；stopped/removed → stopped；removing → removing） */
function expectOf(status: string): IntentExpect {
  switch (status) {
    case 'stopped': return 'stopped'
    case 'removed': return 'stopped'
    case 'removing': return 'removing'
    case 'resetting': return 'resetting'
    default: return 'running'
  }
}

/** 导出禁用标记（wailsEvent.ts emitSlotStatus 短路用） */
export { STATUS_INTENT_DISABLED }

/**
 * 顺带清扫过期项（L3）：matchIntent 只在「条目被逐个查询」时才删除对应过期意图，
 * 没被查到过的 key 会永久滞留。写路径（recordStatusIntent）量小（单次操作 1 项），
 * 每次写入全表扫一遍过期项，成本可忽略。
 */
function sweepExpired(): void {
  const now = Date.now()
  for (const [key, intent] of intents) {
    if (intent.until <= now) intents.delete(key)
  }
}

/** emitSlotStatus 内部调用：记录一次乐观状态的操作意图（写入时顺带清扫过期项，L3） */
export function recordStatusIntent(key: string, status: string): void {
  if (STATUS_INTENT_DISABLED) return // 已禁用（2026-11-18），见顶部注释
  sweepExpired()
  intents.set(key, { expect: expectOf(status), until: Date.now() + INTENT_EXPIRE_MS })
}

/** 匹配某个容器的意图（emit 时的 key 可能基于 ip 也可能是 deviceId） */
function matchIntent(ip: string, deviceId: string | undefined, indexNum: number): { intent: StatusIntent; key: string } | undefined {
  const now = Date.now()
  const candidates = deviceId ? [`${ip}_${indexNum}`, `${deviceId}_${indexNum}`] : [`${ip}_${indexNum}`]
  for (const key of candidates) {
    const intent = intents.get(key)
    if (!intent) continue
    if (intent.until <= now) {
      intents.delete(key)
      continue
    }
    return { intent, key }
  }
  return undefined
}

/**
 * 清除操作意图（手动刷新后调用）：手动刷新是优先级最高且强制的语义——
 * 刷新返回后列表已反映设备真实状态，残留的乐观意图会继续把真实状态
 * 遮蔽成 starting/stopped（表现为「点了刷新仍看到旧状态」）。
 * 不传 ids 清除全部未过期意图（刷新是全局语义）。
 */
export function clearStatusIntents(ids?: string[]): void {
  if (STATUS_INTENT_DISABLED) return // 已禁用（2026-11-18），意图表恒为空，清理是空操作
  if (!ids) {
    intents.clear()
    return
  }
  for (const id of ids) {
    intents.delete(id)
  }
}

/**
 * 清除单个容器（某设备某坑位）的操作意图。
 * id 与 emitSlotStatus 的 key 前缀同源（getDeviceId 的返回值：ip 或 device_id）。
 *
 * 场景：删除操作成功返回后，容器已真实删除、坑位序号可能立即被新实例复用
 * （v4 indexer 删除后序号立即释放）。残留的 removing 意图会把同 key 新实例的
 * starting 状态遮蔽成「删除中」，表现为新实例一直转圈直到手动刷新。
 */
export function clearStatusIntent(id: string, indexNum: number): void {
  if (STATUS_INTENT_DISABLED) return // 已禁用（2026-11-18），意图表恒为空，清理是空操作
  intents.delete(`${id}_${indexNum}`)
}

/**
 * 合并后端容器列表时逐条解析应显示的状态：
 * - 有未过期意图：后端已到达期望终态 → 采纳后端并清除意图；否则维持乐观状态
 * - 无意图：原样返回后端状态
 *
 * 例外：created（从未运行过的新容器）不被意图覆盖为 starting——创建云机场景
 * （emitSlotStatus starting + 新容器 created）会让新容器显示「启动中」spinner，
 * 但它根本没被要求开机（同坑位已有运行实例时新建默认不开机），显示「已创建」
 * 才是真实语义。手动开机的场景容器会很快经 WS start 事件变为 running。
 * 若此前的 removing 意图遇上 created（删除成功后序号被新实例复用），说明删除
 * 已完成——采纳后端并清意图，否则残留意图会继续遮蔽新实例后续的 starting。
 *
 * resetting/removing 意图：期望值到达（容器真实进入 resetting/removing）即采纳后端
 * 并清意图——过渡态的乐观值与真实值语义一致（重置中/删除中），到达即收敛。
 * removing 意图遇上 starting（删除成功后新实例开机中）同理采纳后端并清意图——
 * starting/created 是新实例才有的状态，条目消失的唯一健康信号就是被复用/不再过渡；
 * stopped 不放行（旧实例刚被请求删除、后端尚未反映时可能短暂停在 stopped）。
 */
export function resolveStatus<T extends { ip: string; deviceId?: string; indexNum: number; status: string }>(a: T): string {
  if (STATUS_INTENT_DISABLED) return a.status // 已禁用（2026-11-18）：直通真实状态，跳过仲裁/压制
  const real = (a.status || '').toLowerCase()
  const hit = matchIntent(a.ip, a.deviceId, a.indexNum)
  if (real === 'created') {
    if (hit && hit.intent.expect === 'removing') intents.delete(hit.key)
    return a.status
  }
  if (!hit) return a.status
  if (real === hit.intent.expect) {
    intents.delete(hit.key)
    return a.status
  }
  if (hit.intent.expect === 'removing' && real === 'starting') {
    intents.delete(hit.key)
    return a.status
  }
  switch (hit.intent.expect) {
    case 'stopped': return 'stopped'
    case 'removing': return 'removing'
    case 'resetting': return 'resetting'
    default: return 'starting'
  }
}
