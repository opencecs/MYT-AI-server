import { useCallback, useEffect, useMemo, useState } from 'react'
import * as V4Service from '../../../../bindings/github.com/moyunteng/myt/services/v4hostsvc/v4servicewrapper'
import { useSharedSelectedDevice } from '../../../hooks/device/useSharedDeviceSelection'
import type { RomVariantRow } from '../romShared'
import { listRomInstalled, type RomInstalledEntry } from '../lists/romInstalled'

/** 归一为纯 IP（V4 缓存 DeviceID/IP 字段都用纯 IP，与 Go v4HostIP 同口径）。 */
function v4HostIP(ident: string): string {
  const i = ident.lastIndexOf(':')
  return i > 0 ? ident.slice(0, i) : ident
}

/**
 * ROM 页数据 hook（从 RomPage 抽出，保持页面文件 ≤300 行）。
 *
 * 选中主机：跨 Tab 共享选中 store（hooks/useSharedDeviceSelection）——本页左侧
 * DeviceList（singleSelect）点行写入，host 页单击选中/自动选中同样写入（双向互通）。
 * host 由选中设备派生（ip || device_id 归一为纯 IP），所有本机操作按它执行；
 * 未选中时 variants 为空，两个 tab 都显示空态引导。
 */
export function useRomPage() {
  const selectedDevice = useSharedSelectedDevice()
  const [root, setRoot] = useState('')
  const [variants, setVariants] = useState<RomVariantRow[]>([])
  const [loading, setLoading] = useState(false)
  const [error, setError] = useState('')
  const [searchKw, setSearchKw] = useState('')
  // 操作中的变体名（按钮禁用）
  const [busyVariant, setBusyVariant] = useState('')
  // 弹窗
  const [pullTarget, setPullTarget] = useState<RomVariantRow | null>(null)
  const [uploadOpen, setUploadOpen] = useState(false)
  // 上传弹窗预填的变体名（行内上传带入；工具栏/空态打开时为空 = 新建变体）
  const [uploadVariant, setUploadVariant] = useState('')
  // 本机 tab / 发布站 tab（默认：浏览不依赖已选主机，仅动作需要）
  const [tab, setTab] = useState<'release' | 'local'>('release')
  // 发布站目录当前选中通道（与 useReleaseCatalog.selectChannel 对接， RomPage 转发）
  const [activeSlug, setActiveSlug] = useState('')

  // 选中主机：由选中设备派生（与 Go ListRomHosts 的 v4HostIP 归一口径一致）
  const host = useMemo(() => {
    if (!selectedDevice) return ''
    const ident = selectedDevice.ip || selectedDevice.device_id
    return ident ? v4HostIP(ident) : ''
  }, [selectedDevice])

  const load = useCallback(async (targetHost: string, silent = false) => {
    if (!targetHost) {
      setVariants([])
      setLoading(false)
      return
    }
    if (!silent) setLoading(true)
    setError('')
    try {
      const res = await V4Service.ListRomImages(targetHost)
      if (!res) {
        setVariants([])
        return
      }
      setRoot(res.root ?? '')
      // 已装记录（localStorage）：按 host+variant 索引注入 source/installedVersion
      const installedIdx = new Map<string, RomInstalledEntry>()
      for (const r of listRomInstalled()) {
        if (r.host === targetHost) installedIdx.set(r.variant, r)
      }
      const rows: RomVariantRow[] = ((res.variants ?? []) as RomVariantRow[]).map(v => {
        const rec = installedIdx.get(v.variant)
        return {
          ...v,
          missing: v.missing ?? [],
          files: v.files ?? [],
          totalSize: v.totalSize ?? 0,
          source: rec?.source ?? null,
          installedVersion: rec?.version ?? '',
          channelSlug: rec?.channelSlug ?? '',
        }
      })
      setVariants(rows)
    } catch (e) {
      setError(String(e))
      setVariants([])
    } finally {
      setLoading(false)
    }
  }, [])

  // 主机变化即拉列表
  useEffect(() => { load(host) }, [host, load])

  // 静默刷新（不闪 loading——RefreshCw 按钮本地转圈）
  const refresh = useCallback(() => load(host, true), [host, load])

  const visible = useMemo(() => {
    const kw = searchKw.trim().toLowerCase()
    if (!kw) return variants
    return variants.filter(v => v.variant.toLowerCase().includes(kw))
  }, [variants, searchKw])

  return {
    host, root, variants, visible, loading, error,
    searchKw, setSearchKw,
    busyVariant, setBusyVariant,
    pullTarget, setPullTarget,
    uploadOpen, setUploadOpen, uploadVariant, setUploadVariant,
    tab, setTab, activeSlug, setActiveSlug,
    refresh,
  }
}
