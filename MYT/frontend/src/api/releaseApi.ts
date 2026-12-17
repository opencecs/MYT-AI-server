/**
 * tebox-release 发布站 API 客户端（ROM 链路，前端直连——发布站 CORS 已放开）。
 *
 * baseURL 从 Go 侧配置读取（AppService.GetTeboxReleaseURL，设置页可配）。
 * 未配置时 listChannels 抛错，RomReleaseDialog 由调用方禁用入口 + 引导设置。
 *
 * 服务端契约（tebox-release /api/v1，公开接口无鉴权）：
 *   统一响应壳 { code, message, data }，公开接口成功码 = 0；
 *   列表接口 data = { list, pagination }。
 */

import * as AppService from '../../bindings/github.com/moyunteng/myt/appservice'

/** 发布站通道（机型发布线） */
export interface ReleaseChannel {
  id: number
  name: string
  slug: string
  family: string
  android: string
  description: string
  latestVer: string
  /** 通道封面图 URL（可空——前端回退渐变底徽标） */
  cover: string
  /** 通道当前基座 kernel 版本标识（可空） */
  kernel: string
  /** 基座 kernel 在发布站 hosts 模型的 slug（可空） */
  kernelSlug: string
  /** 通道最近一次发布时间（可空） */
  updatedAt: string
}

/** 发布站 artifact：一个远端 zip/img */
export interface ReleaseArtifact {
  kind: string
  filename: string
  url: string
  sha256: string
  size: number
  contains: string[]
}

/** 发布站一次发布（基础包/增量包），artifacts 内嵌 */
export interface ReleasePackage {
  id: number
  channel: string
  channelName: string
  version: string
  kind: string // base | incremental
  title: string
  changelog: string
  publishedAt: string
  artifacts: ReleaseArtifact[]
  /** 该版本基于的基线版本号（kind=base 时为空） */
  basedOn: string
  /** 该版本携带的基座 kernel 版本标识（可空） */
  kernel: string
}

/** 变体名安全化：slug 中的非法字符替换（8088 只收字母数字下划线中划线） */
export function slugToVariant(slug: string): string {
  return slug.replace(/[^A-Za-z0-9_-]/g, '_')
}

/** artifact kind → 三件套文件名映射（与 IMAGE_FILE_NAMES 对齐） */
const KIND_TO_FILENAME: Record<string, string> = {
  system: 'system.img',
  vendor: 'vendor.img',
  initramfs: 'initramfs.img',
}

/** kind 是否为可拆分下载的三件套（images = 整包 zip，kernel 不在 8088 三件套内） */
export function artifactTargetFile(a: ReleaseArtifact): string | null {
  return KIND_TO_FILENAME[a.kind] ?? null
}

let cachedBase: string | null = null

/** 读发布站 baseURL（模块级缓存：设置页修改后整页刷新才重读，ROM 页内足够）。
 *  空字符串（未配置）不缓存——保持 null 待下次重读，设置页保存后无需整页刷新 */
export async function getReleaseBase(): Promise<string> {
  if (cachedBase === null) {
    const val = (((await AppService.GetTeboxReleaseURL()) || '') as string).trim()
    if (val) cachedBase = val
  }
  return cachedBase ?? ''
}

/** 设置变更后清缓存（设置页保存时调用） */
export function invalidateReleaseBase(): void {
  cachedBase = null
}

/** GET {base}{path}，解析统一响应壳，返回 data */
async function apiGet<T>(base: string, path: string): Promise<T> {
  const resp = await fetch(`${base}${path}`)
  if (!resp.ok) throw new Error(`HTTP ${resp.status}`)
  const body = await resp.json()
  if (body.code !== 0) throw new Error(body.message || `code=${body.code}`)
  return body.data as T
}

/** 通道列表（发布线，公开接口只返回已启用通道）；响应缺 list 视为坏响应抛错，避免静默清空旧数据 */
export async function listChannels(base: string): Promise<ReleaseChannel[]> {
  const data = await apiGet<{ list: ReleaseChannel[] }>(base, '/api/v1/channels?size=200')
  if (!data || !Array.isArray(data.list)) throw new Error('响应缺少通道列表')
  return data.list
}

/** 通道下已发布的包列表（基础包/增量包，按发布时间倒序） */
export async function listPackages(base: string, slug: string): Promise<ReleasePackage[]> {
  const data = await apiGet<{ list: ReleasePackage[] }>(
    base,
    `/api/v1/channels/${encodeURIComponent(slug)}/packages?size=200`,
  )
  return data?.list ?? []
}

/** getManifest 返回结构：通道当前发布的元数据（与 /hosts/latest 同构 + 版本清单） */
export interface ReleaseManifest {
  image?: string
  version?: string
  /** 通道全部已发布版本号（发布站时间倒序） */
  versions?: string[]
}

/** 通道 manifest：GET /api/v1/channels/{slug}/manifest（当前发布/版本清单） */
export async function getManifest(base: string, slug: string): Promise<ReleaseManifest | null> {
  try {
    return await apiGet<ReleaseManifest>(
      base,
      `/api/v1/channels/${encodeURIComponent(slug)}/manifest`,
    )
  } catch (e) {
    // manifest 属增强信息：404/解析失败按缺失处理，不阻塞通道浏览
    console.warn('[rom] getManifest 失败:', e)
    return null
  }
}
