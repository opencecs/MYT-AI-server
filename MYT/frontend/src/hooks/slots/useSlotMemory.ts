import { useSyncExternalStore } from 'react'
import { RESOLUTION_OPTIONS, DNS_OPTIONS, ANDROID_VERSIONS, DEFAULT_RESOLUTION } from '../../pages/host/create/lib/CreateInstanceConstants'

// resolution 兜底默认值（校验失败时的回退目标，与表单初值一致）
const DEFAULT_RESOLUTION_VALUE: string = DEFAULT_RESOLUTION

const SWITCH_KEY = 'myt.slotMemory'
const SLOTS_KEY = 'myt.lastCreateSlots'
const FORM_KEY = 'myt.createFormMemory'

/** 新建云机表单记忆（非坑位字段；坑位走 getLastCreateSlots 独立链路） */
export interface CreateFormMemory {
  createType: 'simulator' | 'container'
  count: number
  resolution: string
  customResolution: { width: string; height: string; dpi: string }
  androidVersion: string
  selectedImage: string
  customImageUrl: string
  modelKind: 'online' | 'local'
  selectedModelId: string
  selectedLocalModel: string
  selectedCountry: string
  dnsType: string
  customDns: string
  sandboxSize: string
  sandboxMode: boolean
  enableMagisk: boolean
  enableGMS: boolean
  enforce: boolean
  randomFile: boolean
  keepIdentity: boolean
  keepMac: boolean
  compatMode: boolean
  enableBridge: boolean
  macVlanIp: string
  networkCardType: 'private' | 'public'
  mytBridgeName: string
  vpcGroupId: string
  vpcNodeId: string
  vpcSelectMode: 'specified' | 'random'
}

const asStr = (v: unknown, fallback: string): string => typeof v === 'string' ? v : fallback
const asBool = (v: unknown, fallback: boolean): boolean => typeof v === 'boolean' ? v : fallback
const asNum = (v: unknown, fallback: number): number => typeof v === 'number' && Number.isFinite(v) ? v : fallback
const asEnum = <T extends string>(v: unknown, allowed: readonly T[], fallback: T): T =>
  allowed.includes(v as T) ? v as T : fallback

// resolution 校验：预设白名单（RESOLUTION_OPTIONS 全集，含 'custom'/'model'——
// 'model' 的 Tab 可用性由回填侧 normalizeResolution 按当前模式校正）或自定义
// 「宽x高xDPI」格式（创建入口的下拉与自定义输入共用此格式）。脏值回退默认。
const RESOLUTION_PRESET_VALUES: readonly string[] = RESOLUTION_OPTIONS.map(o => o.value)
const DNS_VALUES: readonly string[] = DNS_OPTIONS.map(o => o.value)
const isResolutionFormat = (v: string): boolean => /^\d+x\d+x\d+$/.test(v)
const asResolution = (v: unknown): string => {
  if (typeof v !== 'string') return DEFAULT_RESOLUTION_VALUE
  return (RESOLUTION_PRESET_VALUES.includes(v) || isResolutionFormat(v)) ? v : DEFAULT_RESOLUTION_VALUE
}

/** 模块级状态：所有订阅组件共享同一份（设置页切换 → 创建弹窗立即生效） */
let enabled = loadSwitch()
const listeners = new Set<() => void>()

/** 读「坑位记忆」开关（localStorage 持久化，缺省关闭）。 */
function loadSwitch(): boolean {
  try {
    return localStorage.getItem(SWITCH_KEY) === 'true'
  } catch { /* localStorage 不可用：回退默认（仅运行中） */ }
  return false
}

const getSnapshot = () => enabled

/** 订阅开关变化（useSyncExternalStore 协议）；返回退订函数。 */
function subscribe(listener: () => void): () => void {
  listeners.add(listener)
  return () => { listeners.delete(listener) }
}

/** 写开关并广播（值未变化时短路）。 */
function setEnabled(next: boolean) {
  if (next === enabled) return
  try {
    localStorage.setItem(SWITCH_KEY, String(next))
  } catch { /* 写入失败静默：仅丢失持久化，不影响本次会话 */ }
  enabled = next
  for (const l of listeners) l()
}

/**
 * 「坑位记忆」设置（持久化 localStorage，key 前缀 myt. 与其他 hook 一致）。
 * 模块级 store + useSyncExternalStore：设置页与消费组件共享同一份状态。
 * 默认 false = 新建云机表单默认不选任何坑位，保持既有行为；
 * 开启后，再次打开创建表单自动回填上一次提交（或可提交状态下关闭弹窗）时选择的坑位。
 */
export function useSlotMemory(): [boolean, (v: boolean) => void] {
  return [useSyncExternalStore(subscribe, getSnapshot), setEnabled]
}

/**
 * 读取上一次提交（或可提交状态下关闭弹窗）时选择的坑位（跨设备共享一份记忆；
 * 回填时需按当前设备 allSlots 过滤有效性）。localStorage 不可用或无记录时返回空数组。
 */
export function getLastCreateSlots(): number[] {
  try {
    const raw = localStorage.getItem(SLOTS_KEY)
    if (!raw) return []
    const parsed: unknown = JSON.parse(raw)
    if (!Array.isArray(parsed)) return []
    return parsed.filter((v): v is number => typeof v === 'number' && v > 0)
  } catch { return [] }
}

/** 写入上一次提交（或可提交状态下关闭弹窗）时选择的坑位（去重、去非法值） */
export function setLastCreateSlots(slots: number[]) {
  const cleaned = Array.from(new Set(slots.filter(v => typeof v === 'number' && v > 0)))
  try {
    localStorage.setItem(SLOTS_KEY, JSON.stringify(cleaned))
  } catch { /* 写入失败静默：仅丢失记忆，不影响创建流程 */ }
}

/**
 * 读取表单记忆（localStorage 不可用 / 无记录 / JSON 损坏时返回 null，
 * 调用方按各自字段默认值走既有初始化逻辑）。逐字段类型兜底，防止旧版本
 * 或手工编辑的脏数据把非预期类型灌进表单。
 */
export function getFormMemory(): CreateFormMemory | null {
  try {
    const raw = localStorage.getItem(FORM_KEY)
    if (!raw) return null
    const p = JSON.parse(raw) as Record<string, unknown>
    return {
      createType: asEnum(p.createType, ['simulator', 'container'] as const, 'simulator'),
      count: asNum(p.count, 0),
      resolution: asResolution(p.resolution),
      customResolution: {
        width: asStr((p.customResolution as Record<string, unknown> | undefined)?.width, ''),
        height: asStr((p.customResolution as Record<string, unknown> | undefined)?.height, ''),
        dpi: asStr((p.customResolution as Record<string, unknown> | undefined)?.dpi, ''),
      },
      androidVersion: asEnum(p.androidVersion, ANDROID_VERSIONS, '14'),
      selectedImage: asStr(p.selectedImage, ''),
      customImageUrl: asStr(p.customImageUrl, ''),
      modelKind: asEnum(p.modelKind, ['online', 'local'] as const, 'online'),
      selectedModelId: asStr(p.selectedModelId, ''),
      selectedLocalModel: asStr(p.selectedLocalModel, ''),
      selectedCountry: asStr(p.selectedCountry, ''),
      dnsType: asEnum(p.dnsType, DNS_VALUES, '223.5.5.5'),
      customDns: asStr(p.customDns, ''),
      sandboxSize: asStr(p.sandboxSize, ''),
      sandboxMode: asBool(p.sandboxMode, true),
      enableMagisk: asBool(p.enableMagisk, false),
      enableGMS: asBool(p.enableGMS, false),
      enforce: asBool(p.enforce, true),
      randomFile: asBool(p.randomFile, false),
      keepIdentity: asBool(p.keepIdentity, false),
      keepMac: asBool(p.keepMac, false),
      compatMode: asBool(p.compatMode, false),
      enableBridge: asBool(p.enableBridge, false),
      macVlanIp: asStr(p.macVlanIp, ''),
      networkCardType: asEnum(p.networkCardType, ['private', 'public'] as const, 'public'),
      mytBridgeName: asStr(p.mytBridgeName, ''),
      vpcGroupId: asStr(p.vpcGroupId, ''),
      vpcNodeId: asStr(p.vpcNodeId, ''),
      vpcSelectMode: asEnum(p.vpcSelectMode, ['specified', 'random'] as const, 'specified'),
    }
  } catch { return null }
}

/** 覆盖式写入表单记忆（提交点/可提交关闭时调用；写失败静默，仅丢失记忆） */
export function saveFormMemory(memory: CreateFormMemory) {
  try {
    localStorage.setItem(FORM_KEY, JSON.stringify(memory))
  } catch { /* 写入失败静默：仅丢失记忆，不影响创建流程 */ }
}
