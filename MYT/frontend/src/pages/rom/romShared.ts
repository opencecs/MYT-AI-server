
// romShared（rom）：模块文件。
import type { RomInstalledSource } from './lists/romInstalled'

/** 三件套文件名（服务端唯一合法集合，见 internal/v4host/image.go 的 ImageFileNames） */
export const IMAGE_FILE_NAMES = ['system.img', 'vendor.img', 'initramfs.img'] as const

/** 变体内单个镜像文件（对应 Go V4RomFile） */
export interface RomVariantFile {
  name: string
  size: number
  ready: boolean
}

/** Go V4RomVariant 的前端类型（bindings 是 JS 模型无类型，这里强类型化） */
interface V4RomVariantFields {
  variant: string
  files: RomVariantFile[]
  ready: boolean
  totalSize: number
  missing: string[]
}

/** ROM 列表行（页面视图模型：在 Go 返回结构上补已装记录与缺失文件） */
export interface RomVariantRow extends V4RomVariantFields {
  /** 缺失或未就绪的文件名（空 = 三件套齐全） */
  missing: string[]
  /** 已装记录来源（release = 发布站下载 / upload = 本地上传；null = 无记录） */
  source: RomInstalledSource | null
  /** 已装记录的发布版本号（release 来源才有值） */
  installedVersion: string
  /** 已装记录的通道 slug（release 来源才有值；变体行封面按它反查通道 cover） */
  channelSlug: string
}

/** Go V4RomList 的前端类型 */
export interface RomListResult {
  host: string
  root: string
  variants: RomVariantRow[]
}

/** Go V4RomUploadResult 的前端类型 */
export interface RomUploadResult {
  variant: string
  filename: string
  size: number
  ready: boolean
}

/** Go V4RomTaskStatus 的前端类型 */
export interface RomTaskStatus {
  taskId: string
  variant: string
  filename: string
  status: string
  downloaded: number
  total: number
  error: string
}

/** 字节数格式化（列表里显示文件大小） */
export function formatBytes(bytes: number): string {
  if (!bytes || bytes <= 0) return '0 B'
  const units = ['B', 'KB', 'MB', 'GB', 'TB']
  let v = bytes
  let i = 0
  while (v >= 1024 && i < units.length - 1) {
    v /= 1024
    i++
  }
  return `${v >= 100 || i === 0 ? Math.round(v) : v.toFixed(1)} ${units[i]}`
}

/** 发布时间格式化：ISO → YYYY-MM-DD HH:mm（空/无效原样返回，不做时区魔法） */
export function formatPublishedAt(iso: string): string {
  if (!iso) return iso
  const d = new Date(iso)
  if (Number.isNaN(d.getTime())) return iso
  const p = (n: number) => String(n).padStart(2, '0')
  return `${d.getFullYear()}-${p(d.getMonth() + 1)}-${p(d.getDate())} ${p(d.getHours())}:${p(d.getMinutes())}`
}

/** 变体名合法性（服务端只允许字母/数字/下划线/中划线） */
export function isValidVariantName(name: string): boolean {
  return /^[A-Za-z0-9_-]+$/.test(name)
}
