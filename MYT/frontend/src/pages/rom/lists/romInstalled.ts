
// romInstalled（lists）：模块文件。
/**
 * ROM 已装版本记录（localStorage，key myt.romInstalled）。
 *
 * 拉取成功时记录 (host, variant, channelSlug, version)；通道卡「可更新」角标与
 * 版本卡「已装」标记都从这份记录派生。localStorage 简单方案：无版本迁移负担，
 * 丢失（清缓存/换机器）只影响角标展示，不影响功能。
 */

/** 记录来源：release = 发布站下载；upload = 本地上传 */
export type RomInstalledSource = 'release' | 'upload'

export interface RomInstalledEntry {
  /** 目标主机（纯 IP，与 useRomPage 的 host 口径一致） */
  host: string
  /** 变体名（8088 目录名，slug 安全化后的形态） */
  variant: string
  /** 发布站通道 slug（upload 来源为空） */
  channelSlug: string
  /** 已安装的发布版本号（upload 来源为空） */
  version: string
  /** 记录时间（ISO 字符串，仅展示用） */
  installedAt: string
  /** 来源标识（旧记录无此字段 → 缺省 'release'） */
  source: RomInstalledSource
}

const STORAGE_KEY = 'myt.romInstalled'

/** 查询主机的 ROM 已安装清单（变体→版本映射）。 */
export function listRomInstalled(): RomInstalledEntry[] {
  try {
    const raw = localStorage.getItem(STORAGE_KEY)
    if (!raw) return []
    const parsed: unknown = JSON.parse(raw)
    if (!Array.isArray(parsed)) return []
    // 旧记录无 source 字段 → 缺省 'release' 兜底
    return parsed.map(e => ({ source: 'release' as const, ...(e as Omit<RomInstalledEntry, 'source'>) }))
  } catch {
    return []
  }
}

/** 按 host+variant 覆盖式写入（同一 variant 目录只反映最新事实：同 key 旧记录全部移除） */
function writeEntry(entry: RomInstalledEntry): void {
  const list = listRomInstalled().filter(e => !(e.host === entry.host && e.variant === entry.variant))
  list.push(entry)
  try {
    localStorage.setItem(STORAGE_KEY, JSON.stringify(list))
  } catch {
    // 存储满/隐私模式：记录失败不影响下载/上传本身
  }
}

/** 记录发布站拉取成功（同 host+variant 覆盖旧记录——含旧的上传记录，本地事实以最新为准） */
export function recordRomInstalled(host: string, variant: string, channelSlug: string, version: string): void {
  if (!host || !variant || !channelSlug || !version) return
  writeEntry({ host, variant, channelSlug, version, source: 'release', installedAt: new Date().toISOString() })
}

/** 记录本地上传成功（同 host+variant 覆盖：移除该 variant 全部旧记录，清掉失真的发布站「已装/可更新」标记） */
export function recordRomUploaded(host: string, variant: string): void {
  if (!host || !variant) return
  writeEntry({ host, variant, channelSlug: '', version: '', source: 'upload', installedAt: new Date().toISOString() })
}

/** 查询某主机某变体在某通道上的已装记录（无则 null） */
export function getRomInstalled(host: string, variant: string, channelSlug: string): RomInstalledEntry | null {
  return listRomInstalled().find(
    e => e.host === host && e.variant === variant && e.channelSlug === channelSlug,
  ) ?? null
}

/** 删除某主机某变体的全部已装记录（变体删除时调用，防止「已装」标记残留） */
export function removeRomInstalledByVariant(host: string, variant: string): void {
  const list = listRomInstalled().filter(e => !(e.host === host && e.variant === variant))
  try {
    localStorage.setItem(STORAGE_KEY, JSON.stringify(list))
  } catch {
    // 忽略：清理失败只影响标记展示
  }
}

/**
 * 版本号可比较性：发布站版本号形态未定稿（可能是 "1.0.0" / "20240601" / "v3"），
 * 严格数字比较不可靠。这里的比较规则：能整体解析为数字按数字比；否则按字符串
 * 比（相等才算同一版本，「可更新」判定 = 记录版本 !== 最新版本——宁多提示不漏更新）。
 */
export function romVersionDiffers(installed: string, latest: string): boolean {
  if (!installed || !latest) return false // 任一未知：不标「可更新」
  if (installed === latest) return false
  const a = Number(installed)
  const b = Number(latest)
  if (Number.isFinite(a) && Number.isFinite(b)) return a !== b
  return true
}
