/**
 * 发布站目录数据 hook（channels + 选中通道的 packages）。
 *
 * 数据不依赖已选主机——发布站是公网资源，未选主机也能浏览（下载动作才需要主机）。
 * 列表在 RomPage 会话内缓存：切回发布站 tab / 切换通道回看不重复打网络。
 */
import { useCallback, useEffect, useRef, useState } from 'react'
import {
  getReleaseBase, listChannels, listPackages,
  type ReleaseChannel, type ReleasePackage,
} from '../../../api/releaseApi'

export interface ReleaseCatalog {
  base: string
  channels: ReleaseChannel[]
  /** 通道列表加载态：loading / error('' = 未发生) / ready */
  state: 'loading' | 'error' | 'ready'
  loadError: string
  /** 发布站未配置（base 为空）——UI 引导去设置页 */
  noBase: boolean
  reload: () => void
  /** 选中通道的包列表（null = 未选中通道） */
  packages: ReleasePackage[] | null
  pkgLoading: boolean
  pkgError: string
  selectChannel: (slug: string) => void
}

/**
 * 同一 images artifact URL 只保留最新一个版本：发布站部分通道是通道级固定路径
 * （历史多版本指向同一 artifact，下载到的都是同一份内容），全部展示会误导。
 * 列表契约按发布时间倒序，这里兜底按 publishedAt 倒序后取每组首个（最新）。
 * 无 images artifact 的版本不参与去重，原样保留。
 */
function dedupeByImageUrl(list: ReleasePackage[]): ReleasePackage[] {
  const sorted = [...list].sort((a, b) =>
    (b.publishedAt || '').localeCompare(a.publishedAt || ''))
  const seen = new Set<string>()
  return sorted.filter(pkg => {
    const url = pkg.artifacts.find(a => a.kind === 'images' && a.url)?.url
    if (!url) return true
    if (seen.has(url)) return false
    seen.add(url)
    return true
  })
}

/** ROM 发布目录 hook：按通道拉取发布物清单并派生可拉取项。 */
export function useReleaseCatalog(onResetActive?: () => void): ReleaseCatalog {
  const [base, setBase] = useState('')
  const [noBase, setNoBase] = useState(false)
  const [channels, setChannels] = useState<ReleaseChannel[]>([])
  const [state, setState] = useState<'loading' | 'error' | 'ready'>('loading')
  const [loadError, setLoadError] = useState('')
  const [slug, setSlug] = useState('')
  const [pkgCache, setPkgCache] = useState<Record<string, ReleasePackage[]>>({})
  const [pkgLoading, setPkgLoading] = useState(false)
  const [pkgError, setPkgError] = useState('')
  /** load 请求代际：连续 reload 防旧请求乱序覆盖新结果 */
  const loadSeq = useRef(0)

  const load = useCallback(async () => {
    const seq = ++loadSeq.current
    setState('loading')
    setLoadError('')
    try {
      const url = await getReleaseBase()
      if (!url) {
        setNoBase(true)
        setState('ready')
        return
      }
      setNoBase(false)
      const list = await listChannels(url)
      if (seq !== loadSeq.current) return // 已有更新的 reload，丢弃本次结果
      setBase(url)
      // 成功但列表空且已有旧数据：保留旧列表（防坏响应/网关异常清空 UI），仅告警
      if (list.length === 0) console.warn('[rom] 通道列表为空，保留已有数据')
      setChannels(prev => (list.length > 0 || prev.length === 0) ? list : prev)
      setState('ready')
    } catch (e) {
      if (seq !== loadSeq.current) return
      setLoadError(String(e))
      setState('error') // 不清 channels——旧数据保留展示
    }
  }, [])

  useEffect(() => { void load() }, [load])

  // 选通道：拉包列表（会话内缓存）
  const selectChannel = useCallback((s: string) => {
    setSlug(s)
    if (!s || !base || pkgCache[s]) return
    setPkgLoading(true)
    setPkgError('')
    listPackages(base, s)
      .then(list => setPkgCache(prev => ({ ...prev, [s]: dedupeByImageUrl(list) })))
      .catch(e => setPkgError(String(e)))
      .finally(() => setPkgLoading(false))
  }, [base, pkgCache])

  return {
    base,
    channels,
    state,
    loadError,
    noBase,
    reload: () => {
      setPkgCache({})
      setSlug('')
      onResetActive?.() // 外层 activeSlug 一并重置：用户停在 timeline 时刷新回到通道网格
      void load()
    },
    packages: slug ? pkgCache[slug] ?? null : null,
    pkgLoading,
    pkgError,
    selectChannel,
  }
}
