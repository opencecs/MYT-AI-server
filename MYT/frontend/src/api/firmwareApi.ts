import * as FirmwareService from '../../bindings/github.com/moyunteng/myt/services/mirrorimg/firmwareservicewrapper'
import { cast } from '../utils/screencast/cast'

/** 固件条目（对应 Go internal/firmware.Firmware 的 JSON 序列化） */
export interface FirmwareItem {
  id: number
  device_model: string   // 硬件机型 base，如 "r1q"（仅 24 类目有值）
  android_version: string // 固件版本代："v2" | "v3"（仅 24 类目有值）
  name: string
  version: string
  changelog: string
  build_time: string
  file_size: number      // 字节
  mirror_url: string
  /** 服务器原始文件名（Content-Disposition 同名），Go 侧本地缓存文件名用 */
  original_filename: string
  enabled: boolean
}

/** 设备身份（从 device_name 解析出的机型 + 代际，小写归一） */
export interface DeviceIdentity {
  model: string // 机型 base，如 "r1q"；空串 = 未解析出
  gen: string   // 代际，如 "v3"；空串 = device_name 无 _vN 后缀
}

/** 拉取固件列表（只含启用的；经 Go 侧代理避免 CORS，多类目合并） */
export async function fetchFirmwares(): Promise<FirmwareItem[]> {
  const list = await FirmwareService.FetchFirmwares()
  return cast<FirmwareItem[]>(list) ?? []
}

/**
 * 从固件版本串解析版本代：尾部 "-v3"/"-v2"（"QL-r1q-2026.v0.8.8.202608110721-v3" → "v3"）。
 * 与 Go 侧 sdkapi.firmwareGenRe 同源；无尾部标记返回空串。
 */
export function parseFirmwareGen(version: string): string {
  const m = /-v(\d+)$/.exec(version)
  return m ? `v${m[1]}` : ''
}

/**
 * 固件机型识别序列（长名优先——q1n/q1l 必须排在 q1 前，否则 q1n 会先命中 q1）。
 * 兼容复合名（如 "R1/R1QV3"：串内搜索会命中 r1q 优先于 r1）。
 */
const MODEL_PATTERN = /(r1q|r1s|r1p|q1n|q1l|q1|c1|p1|r1)v(\d+)/i

/** 固件名称解析结果：机型 + 代际；两者都拿不到时为 null */
export interface FirmwareIdentity {
  model: string
  gen: string
}

/**
 * 从固件 name 解析机型+代际（如 "R1QV3 固件"、"Q1V3 xxx"、"R1/R1QV3 内核包"）：
 * 串内搜索 MODEL_PATTERN（大小写归一）。解析失败兜底 fw.device_model/android_version
 * （仅 24 类目有值）；都拿不到返回 null。
 */
export function parseFirmwareName(name: string, fw: FirmwareItem): FirmwareIdentity | null {
  const m = MODEL_PATTERN.exec(name || '')
  if (m) return { model: m[1].toLowerCase(), gen: `v${m[2]}` }
  // 兜底：结构化字段（仅 24 类目有值；同样大小写归一）
  const model = (fw.device_model || '').trim().toLowerCase()
  const gen = (fw.android_version || '').trim().toLowerCase()
  if (model) return { model, gen }
  return null
}

/**
 * 从 device_name 解析设备身份："r1q_v3" → {model:"r1q", gen:"v3"}；
 * "q1_v3_cecs" → {model:"q1", gen:"v3"}（非贪婪 + 后缀兼容）。
 * 无 _vN 后缀 → {model: 整串小写, gen: ''}（如 "p1_10" 解析出 model="p1_10"，
 * 调用方白名单会把它排除——但语义上仍算「解析出了机型候选」）。
 */
export function parseDeviceIdentity(deviceName: string): DeviceIdentity {
  const name = (deviceName || '').trim().toLowerCase()
  const m = /^(.+?)_v(\d+)/i.exec(name)
  if (m) return { model: m[1], gen: `v${m[2]}` }
  return { model: name, gen: '' }
}

/**
 * 从固件版本串解析设备真实机型+代际："QL-r1q-2026.v0.8.9.202611020224-v2" →
 * {model:"r1q", gen:"v2"}。model 取段1（归一小写），gen 复用 parseFirmwareGen
 * （尾部 -vN）。设备 UDP 广播名可能与真实机型不符（设备端命名混乱，实测
 * q1_v2 广播名实为 r1q 设备）——版本串才是权威来源。两者取不到返回 null。
 */
export function parseFirmwareVersionIdentity(version: string): DeviceIdentity | null {
  const v = (version || '').trim()
  if (!v) return null
  const m = /^QL-([a-z0-9]+)-/i.exec(v)
  if (!m) return null
  return { model: m[1].toLowerCase(), gen: parseFirmwareGen(v) }
}

/**
 * 最终设备身份（三级兜底，固件页唯一计算点——列表匹配/面板/标题三处同源）：
 * 固件版本串（get_host_ver 成功解析出）→ device_name 解析 → 空身份。
 * versionIdentity 解析失败（null）按无版本串处理，落到 device_name。
 */
export function resolveFinalIdentity(
  versionIdentity: DeviceIdentity | null | undefined,
  nameIdentity: DeviceIdentity | null | undefined,
): DeviceIdentity {
  if (versionIdentity) return versionIdentity
  if (nameIdentity) return nameIdentity
  return { model: '', gen: '' }
}

/** 字节数格式化（MB/GB，一位小数；<1MB 按 KB） */
export function formatFileSize(bytes: number): string {
  if (!bytes || bytes <= 0) return '-'
  const mb = bytes / 1048576
  if (mb >= 1024) return `${(mb / 1024).toFixed(1)} GB`
  if (mb >= 1) return `${mb.toFixed(1)} MB`
  return `${(bytes / 1024).toFixed(0)} KB`
}
