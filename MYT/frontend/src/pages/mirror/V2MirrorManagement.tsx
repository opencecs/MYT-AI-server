import { useState, useEffect, useCallback, useRef, memo } from 'react'
import { useTranslation } from 'react-i18next'
import { Events } from '@wailsio/runtime'
import { RefreshCw, Download, Trash2, Eraser, Loader2, AlertCircle } from 'lucide-react'
import { useConfirm } from '../../hooks/ui/useConfirm'
import * as V2Service from '../../../bindings/github.com/moyunteng/myt/services/v2hostsvc/v2servicewrapper'
import * as DiscoverService from '../../../bindings/github.com/moyunteng/myt/services/discover/discoverservicewrapper'
import * as MirrorService from '../../../bindings/github.com/moyunteng/myt/services/mirrorimg/mirrorservicewrapper'
import type { DeviceState } from '../../types/index'
import { getDeviceId } from '../../utils/device/deviceId'
import DeviceSidebar from '../../components/sidebar/DeviceSidebar'
import ConfirmDialog from '../../components/ui/ConfirmDialog'
import { showToast } from '../../components/ui/Toast'
import { isEmulatorMirror } from './constants'
import { useActiveTab } from '../../hooks/ui/useNavigation'
import type { MirrorItem } from '../../../bindings/github.com/moyunteng/myt/internal/util/models'

// V2 镜像管理页（v2 模式「镜像」tab）：按主机管理镜像。
//   镜像源 tab   = 81 /get_img_list（云端镜像源，与 V2 客户端同源）→「拉取到主机」
//   主机镜像 tab = 2375 /images/json →「删除」（2375 DELETE）+「清理悬空」（81 prune）

interface V2SourceImage { id: string; image: string; name: string }
interface HostImage { id: string; repoTags: string[]; size: number; created: number; containers: number }

type Tab = 'source' | 'host'

/** 字节数转 GB/MB 可读文本（V2 镜像列表容量展示）。 */
function formatSize(mb: number): string {
  if (mb >= 1024) return `${(mb / 1024).toFixed(2)} GB`
  return `${mb} MB`
}

/** 镜像管理页（V2 主机版）：v2 通道的镜像源与主机镜像列表。 */
function V2MirrorManagement() {
  const { t } = useTranslation()
  const activeTab = useActiveTab()
  const activeTabRef = useRef(activeTab)
  activeTabRef.current = activeTab
  const [devices, setDevices] = useState<DeviceState[]>([])
  const [selectedIP, setSelectedIP] = useState('')
  const [tab, setTab] = useState<Tab>('source')
  const [sources, setSources] = useState<V2SourceImage[]>([])
  const [hostImages, setHostImages] = useState<HostImage[]>([])
  const [loading, setLoading] = useState(false)
  const [loadError, setLoadError] = useState<string | null>(null) // 列表拉取失败信息（非空时列表区显示错误态+重试）
  const [busy, setBusy] = useState<string | null>(null) // 正在操作的对象标识
  // 删除/清理悬空二次确认（useConfirm 收编，原两个 confirm state 合并）
  const { confirmAction, setConfirmAction, ask } = useConfirm()
  const askDelete = (tag: string) => ask(t('mirror:v2.deleteTitle'), t('mirror:v2.deleteConfirm', { tag }), () => doDelete(tag), t('mirror:v2.delete'))
  const askPrune = () => ask(t('mirror:v2.pruneTitle'), t('mirror:v2.pruneConfirm'), () => doPrune(), t('mirror:v2.prune'))

  // 主机列表（在线/离线，同维护页口径）；选中默认取第一台。
  // M2 失活门控：keep-alive 失活时丢弃 devicelist:updated（订阅保留，处理短路）——
  // 本页失活后列表推送不再触发 setState；列表陈旧由「切入沿补拉」自愈（见下）。
  const loadDevices = useCallback(() => {
    DiscoverService.GetDeviceList().then(list => {
      const visible = (list as DeviceState[]).filter(d => d.state === 0 || d.state === 1)
      setDevices(visible)
      setSelectedIP(prev => {
        if (prev && visible.some(d => getDeviceId(d, 'v2') === prev)) return prev
        return visible.length > 0 ? getDeviceId(visible[0], 'v2') : ''
      })
    }).catch(() => {})
  }, [])
  useEffect(() => {
    loadDevices()
    const off = Events.On('devicelist:updated', (ev: unknown) => {
      if (activeTabRef.current !== 'mirror') return
      const arr = (((ev as { data?: unknown })?.data ?? ev) as DeviceState[]) || []
      if (Array.isArray(arr)) setDevices(arr.filter(d => d.state === 0 || d.state === 1))
    })
    return () => { off() }
  }, [loadDevices])

  // 切入沿补拉（keep-alive 失活期间列表陈旧自愈，参照 useVpcData 同款模式）
  const prevActiveTabRef = useRef(activeTab)
  useEffect(() => {
    if (activeTab === prevActiveTabRef.current) return
    prevActiveTabRef.current = activeTab
    if (activeTab !== 'mirror') return
    loadDevices()
  }, [activeTab, loadDevices])

  const selectedDevice = devices.find(d => getDeviceId(d, 'v2') === selectedIP)
  const deviceId = selectedDevice?.device_id ?? ''

  // 镜像源 = 云端镜像中心 get_mirror_list（壳子同源：创建容器时 mirror_list[id].url
  // 就是镜像地址）。此前误调不存在的 V2Service.GetV2Images → TypeError 被静默
  // catch → 列表恒空。现走 MirrorService.FetchMirrors（V1 带 token / V2 匿名降级），
  // 过滤掉模拟器镜像（拉到主机是给容器用的）
  const loadSource = useCallback(async (id: string) => {
    setLoading(true)
    setLoadError(null)
    try {
      const all = (await MirrorService.FetchMirrors() ?? []) as MirrorItem[]
      setSources(all.filter(m => !isEmulatorMirror(m)).map(m => ({
        id: m.id, image: m.url, name: m.name,
      })))
    } catch (e: unknown) {
      setSources([])
      setLoadError(String(e).replace(/^Error:\s*/, ''))
    } finally { setLoading(false) }
  }, [])

  const loadHost = useCallback(async (id: string) => {
    setLoading(true)
    setLoadError(null)
    try {
      const list = (await V2Service.GetV2HostImages(id) ?? []) as HostImage[]
      setHostImages(list.map(im => ({
        id: im.id ?? '', repoTags: im.repoTags ?? [], size: Math.round((im.size ?? 0) / (1024 * 1024)),
        created: im.created ?? 0, containers: im.containers ?? 0,
      })))
    } catch (e: unknown) { setLoadError(String(e).replace(/^Error:\s*/, '')) } finally { setLoading(false) }
  }, [])

  useEffect(() => {
    setSources([]); setHostImages([]); setLoadError(null)
    if (!deviceId) return
    if (tab === 'source') loadSource(deviceId)
    else loadHost(deviceId)
  }, [deviceId, tab, loadSource, loadHost])

  const reload = () => { if (deviceId) (tab === 'source' ? loadSource(deviceId) : loadHost(deviceId)) }

  const pull = async (img: V2SourceImage) => {
    if (!deviceId || busy) return
    setBusy(`pull:${img.id}`)
    try {
      await V2Service.PullV2Image(deviceId, img.image)
      showToast(t('mirror:v2.pullDone', { name: img.name || img.image }), 'success')
      if (tab === 'host') await loadHost(deviceId)
    } catch (e: unknown) {
      showToast(String(e).replace(/^Error:\s*/, ''), 'error')
    } finally { setBusy(null) }
  }

  const doDelete = async (tag: string) => {
    if (!deviceId) return
    setBusy(`del:${tag}`)
    try {
      await V2Service.DeleteV2HostImage(deviceId, tag)
      showToast(t('mirror:v2.deleteDone'), 'success')
      await loadHost(deviceId)
    } catch (e: unknown) {
      showToast(String(e).replace(/^Error:\s*/, ''), 'error')
    } finally { setBusy(null) }
  }

  const doPrune = async () => {
    if (!deviceId) return
    setBusy('prune')
    try {
      await V2Service.PruneV2Images(deviceId)
      showToast(t('mirror:v2.pruneDone'), 'success')
      await loadHost(deviceId)
    } catch (e: unknown) {
      showToast(String(e).replace(/^Error:\s*/, ''), 'error')
    } finally { setBusy(null) }
  }

  return (
    <div className="flex h-full">
      <DeviceSidebar selectedIP={selectedIP} onSelect={setSelectedIP} hideSearch activeTab="mirror" />
      <div className="flex-1 flex flex-col overflow-hidden">
        {!selectedDevice ? (
          <div className="flex-1 flex items-center justify-center text-sm text-gray-400">{t('mirror:v2.selectHost')}</div>
        ) : (
          <>
            <div className="px-5 pt-4 flex items-center justify-between">
              <div className="flex gap-4 border-b border-gray-100 w-full">
                {(['source', 'host'] as Tab[]).map(tb => (
                  <button key={tb} onClick={() => setTab(tb)}
                    className={`pb-2 text-sm transition-colors ${tab === tb ? 'text-blue-600 border-b-2 border-blue-500 font-medium' : 'text-gray-400 hover:text-gray-600'}`}>
                    {t(`mirror:v2.tab_${tb}`)}
                  </button>
                ))}
              </div>
            </div>
            <div className="px-5 py-2 flex items-center gap-2">
              {tab === 'host' && (
                <button className="text-xs text-gray-500 hover:text-red-600 flex items-center gap-1 border border-gray-200 rounded px-2 py-1 hover:border-red-200"
                  disabled={!!busy} onClick={askPrune}>
                  <Eraser size={12} />{t('mirror:v2.prune')}
                </button>
              )}
              <button className="text-xs text-gray-500 hover:text-blue-600 flex items-center gap-1 ml-auto" disabled={loading} onClick={reload}>
                {loading ? <Loader2 size={12} className="animate-spin" /> : <RefreshCw size={12} />}{t('button.refresh')}
              </button>
            </div>
            <div className="flex-1 overflow-y-auto px-5 pb-5">
              {loading ? (
                <div className="flex items-center gap-2 text-sm text-gray-400 py-8"><Loader2 size={14} className="animate-spin" />{t('common:status.loading')}</div>
              ) : loadError ? (
                <LoadError message={loadError} onRetry={reload} />
              ) : tab === 'source' ? (
                <SourceList sources={sources} busy={busy} onPull={pull} />
              ) : (
                <HostList images={hostImages} busy={busy} onDelete={askDelete} />
              )}
            </div>
          </>
        )}
      </div>
      {confirmAction && (
        <ConfirmDialog
          title={confirmAction.title}
          message={confirmAction.message}
          confirmLabel={confirmAction.confirmLabel}
          onConfirm={() => { confirmAction.onConfirm(); setConfirmAction(null) }}
          onCancel={() => setConfirmAction(null)}
        />
      )}
    </div>
  )
}

/** 镜像源列表区（注册表地址与状态展示）。 */
function SourceList({ sources, busy, onPull }: { sources: V2SourceImage[]; busy: string | null; onPull: (img: V2SourceImage) => void }) {
  const { t } = useTranslation()
  if (sources.length === 0) return <div className="text-sm text-gray-400 py-8">{t('mirror:v2.emptySource')}</div>
  return (
    <div className="space-y-2">
      {sources.map(img => (
        <div key={img.id} className="flex items-center gap-3 border border-gray-100 rounded-lg px-3 py-2 hover:border-gray-200">
          <div className="flex-1 min-w-0">
            <div className="text-sm text-gray-700 truncate">{img.name || img.image}</div>
            <div className="text-[11px] text-gray-400 truncate">{img.image}</div>
          </div>
          <button className="text-xs text-blue-600 hover:text-blue-700 flex items-center gap-1 border border-blue-100 rounded px-2 py-1 hover:bg-blue-50 disabled:opacity-40"
            disabled={busy !== null} onClick={() => onPull(img)}>
            {busy === `pull:${img.id}` ? <Loader2 size={12} className="animate-spin" /> : <Download size={12} />}
            {busy === `pull:${img.id}` ? t('mirror:v2.pulling') : t('mirror:v2.pull')}
          </button>
        </div>
      ))}
    </div>
  )
}

/** 主机镜像列表区（每台主机的镜像占用与删除入口）。 */
function HostList({ images, busy, onDelete }: { images: HostImage[]; busy: string | null; onDelete: (tag: string) => void }) {
  const { t } = useTranslation()
  if (images.length === 0) return <div className="text-sm text-gray-400 py-8">{t('mirror:v2.emptyHost')}</div>
  return (
    <div className="space-y-2">
      {images.map(img => {
        const tag = img.repoTags[0] || `<none> (${img.id.replace('sha256:', '').slice(0, 12)})`
        return (
          <div key={img.id || tag} className="flex items-center gap-3 border border-gray-100 rounded-lg px-3 py-2 hover:border-gray-200">
            <div className="flex-1 min-w-0">
              <div className="text-sm text-gray-700 truncate">{img.repoTags.length > 0 ? img.repoTags.join(', ') : `<none> (${img.id.replace('sha256:', '').slice(0, 12)})`}</div>
              <div className="text-[11px] text-gray-400">
                {formatSize(img.size)} · {t('mirror:v2.containersUsing', { count: img.containers })} · {new Date(img.created * 1000).toLocaleDateString()}
              </div>
            </div>
            <button className="text-xs text-gray-500 hover:text-red-600 flex items-center gap-1 border border-gray-200 rounded px-2 py-1 hover:border-red-200 disabled:opacity-40"
              disabled={busy !== null} onClick={() => onDelete(tag)}>
              {busy === `del:${tag}` ? <Loader2 size={12} className="animate-spin" /> : <Trash2 size={12} />}
              {t('mirror:v2.delete')}
            </button>
          </div>
        )
      })}
    </div>
  )
}

export default memo(V2MirrorManagement)

/** 列表加载失败错误态：错误信息 + 重试按钮（拉取失败不再伪装成「空列表」）。
 *  文案复用现有 key（common:status.failed / button.refresh），不新增语言包条目。 */
function LoadError({ message, onRetry }: { message: string; onRetry: () => void }) {
  const { t } = useTranslation()
  return (
    <div className="flex flex-col items-center justify-center py-8 gap-2 text-gray-400">
      <div className="flex items-center gap-1.5 text-sm text-red-500">
        <AlertCircle size={16} />
        <span>{t('common:status.failed')}</span>
      </div>
      <span className="text-[11px] text-gray-400 max-w-[480px] truncate" title={message}>{message}</span>
      <button onClick={onRetry} className="text-xs text-blue-600 hover:text-blue-700 flex items-center gap-1 border border-blue-100 rounded px-2 py-1 hover:bg-blue-50">
        <RefreshCw size={12} />{t('button.refresh')}
      </button>
    </div>
  )
}
