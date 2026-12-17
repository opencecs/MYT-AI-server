import { useCallback, useMemo } from 'react'
import { useTranslation } from 'react-i18next'
import { Archive, HardDrive, RefreshCw, Search, Server, Upload } from 'lucide-react'
import * as V4Service from '../../../bindings/github.com/moyunteng/myt/services/v4hostsvc/v4servicewrapper'
import ConfirmDialog from '../../components/ui/ConfirmDialog'
import { useConfirm } from '../../hooks/ui/useConfirm'
import { showToast } from '../../components/ui/Toast'
import { useNavigation } from '../../hooks/ui/useNavigation'
import DeviceList from '../host/components/deviceList/DeviceList'
import RomPullDialog from './dialogs/RomPullDialog'
import RomUploadDialog from './dialogs/RomUploadDialog'
import RomLocalPanel from './RomLocalPanel'
import { useRomPage } from './hooks/useRomPage'
import { useRomDevices } from './hooks/useRomDevices'
import { useRomZipCompletion } from './dialogs/useRomZipCompletion'
import { useRomTaskCompletion } from './dialogs/useRomTaskCompletion'
import { recordRomInstalled, listRomInstalled, removeRomInstalledByVariant } from './lists/romInstalled'
import { useReleaseCatalog } from './release/useReleaseCatalog'
import ChannelGrid, { buildInstalledIndex, ChannelGridHeader } from './release/ChannelGrid'
import PackageTimeline from './release/PackageTimeline'
import TeboxBaseStatus from './release/TeboxBaseStatus'
import type { RomVariantRow } from './romShared'

/**
 * ROM 管理页（V4 模式专用）——左侧设备列表（单选）+ 右侧两个 tab：
 *
 * ① 在线镜像（默认）：tebox-release 通道/版本浏览与下载。数据不依赖已选主机——
 *    未选主机也能浏览（ChannelGrid/PackageTimeline），仅下载动作需要主机
 *    （单主机场景 Go resolveRomHost 回退唯一主机；多主机须先选，按钮禁用引导）。
 * ② 本机镜像：tobox_player 8088 的镜像管理（GET /image/list）。一个变体 =
 *    system.img + vendor.img + initramfs.img 三件套，ready=true 才能用于创建
 *    该变体的云机实例。镜像目录是每台主机各自的——所有本机操作按选中主机执行，
 *    未选中时显示引导空态。
 *
 * 左侧 DeviceList（singleSelect 单选）：点行写跨 Tab 共享选中 store，与 host 页
 * （云机）双向互通——host 页选的这里立即可见，这里选的 host 页也读到；v4 单主机
 * 自动选中两侧都有（兜底直接进本页时 host 页未挂载的情况）。
 */
/** singleSelect 模式下 DeviceList 不会用到的多选/容器链路回调：统一空实现 */
const noop = () => {}
const noopToggle = (_deviceId: string) => {}
const noopCreate = (_device: unknown) => {}
const noopExclude = (_androidId: string, _deviceId: string) => {}
const EMPTY_IDS: Set<string> = new Set()
const EMPTY_EXPANDED: Set<string> = new Set()
const EMPTY_GROUPS: Record<string, never[]> = {}

/** ROM 管理页（V4）：发布目录 + 已装变体列表 + 上传/拉取入口。 */
export default function RomPage() {
  const { t } = useTranslation()
  const { confirmAction, setConfirmAction, ask } = useConfirm()
  const navigate = useNavigation()
  const rom = useRomPage()
  // 左侧设备列表（V4 单选）：选中写共享 store（与 host 页互通）
  const devicePanel = useRomDevices()
  const {
    host, root, visible, loading, error,
    searchKw, setSearchKw,
    busyVariant, setBusyVariant,
    pullTarget, setPullTarget,
    uploadOpen, setUploadOpen, uploadVariant, setUploadVariant,
    tab, setTab, activeSlug, setActiveSlug,
    refresh,
  } = rom
  // reload 时同步重置外层 activeSlug（用户停在 timeline 时刷新回到通道网格）
  const catalog = useReleaseCatalog(useCallback(() => setActiveSlug(''), [setActiveSlug]))

  // 已装记录按通道索引（仅 release 来源参与「可更新」比较）；variants 变化/刷新后重算
  const installedIndex = useMemo(() => buildInstalledIndex(listRomInstalled()), [rom.variants])

  // 发布站拉取成功（逐文件或整包任务完成）：记已装 + 刷新本机列表
  const handlePulled = useCallback((channelSlug: string, variant: string, version: string) => {
    recordRomInstalled(host, variant, channelSlug, version)
    showToast(t('rom:release.allDone', { variant }), 'success')
    void refresh()
  }, [host, refresh, t])

  // 整包任务终态消费（RomPage 级）：romZipPull completed/failed/canceled 的记已装/
  // toast/刷新在此统一处理——PackageTimeline 只挂载于时间线视图，切 tab/退回通道
  // 网格即卸载，终态消费放那里会断链（下载完成但已装记录/徽标不更新）。
  // completed 分支里 recordRomInstalled 按 target.host 写入（可能与当前选中主机不同），
  // onCompleted 只负责 toast + 刷新（记录已由 hook 按 target.host 写过，不再重复写）。
  const handleZipCompleted = useCallback((channelSlug: string, variant: string, version: string) => {
    showToast(t('rom:release.allDone', { variant }), 'success')
    void refresh()
  }, [refresh, t])
  useRomZipCompletion(host, handleZipCompleted)

  // 本地上传补缺成功（RomPullDialog 场景除外）：上传弹窗 ready 后记本地上传事实
  const handleUploaded = useCallback(() => {
    void refresh()
  }, [refresh])

  // 逐文件拉取（romFilePull）/ 本地上传（romUpload）任务终态消费（RomPage 级）：
  // 队列化后进度/终态都经 task:updated 回流，RomPullDialog/RomUploadDialog 关闭
  // 弹窗/切 tab 不断链——completed 分支 toast + 刷新（romUpload 另记本地上传事实）
  useRomTaskCompletion(host, handleUploaded)

  const handleDelete = useCallback((v: RomVariantRow) => {
    ask(
      t('rom:confirmDelete.title'),
      t('rom:confirmDelete.message', { variant: v.variant }),
      async () => {
        setBusyVariant(v.variant)
        try {
          await V4Service.DeleteRomImage(host, v.variant)
          removeRomInstalledByVariant(host, v.variant)
          showToast(t('rom:toastDeleted', { variant: v.variant }))
          await refresh()
        } catch (e) {
          showToast(t('rom:toastDeleteFailed', { message: String(e) }), 'error')
        } finally {
          setBusyVariant('')
        }
      },
    )
  }, [ask, host, refresh, t, setBusyVariant])

  const handleSelectChannel = useCallback((slug: string) => {
    setActiveSlug(slug)
    catalog.selectChannel(slug)
  }, [catalog])

  const activeChannel = catalog.channels.find(c => c.slug === activeSlug) ?? null

  // 通道 slug → 封面绝对 URL（变体行首封面按已装记录的 channelSlug 反查；无 cover 不入表）
  const channelCovers = useMemo(() => {
    const map: Record<string, string> = {}
    if (!catalog.base) return map
    for (const ch of catalog.channels) {
      if (ch.cover) map[ch.slug] = `${catalog.base}${ch.cover}`
    }
    return map
  }, [catalog.base, catalog.channels])

  const selectedDev = devicePanel.selectedDevice
  const selectedOnline = selectedDev?.state === 0

  const topHeader = (
    <div className="flex items-center justify-between gap-3 pb-3 mb-3 border-b border-slate-200/80">
      {/* 分段式 Tab 切换 */}
      <div className="inline-flex items-center p-0.5 rounded-lg bg-slate-200/70 border border-slate-200/80">
        {(['release', 'local'] as const).map(key => {
          const active = tab === key
          return (
            <button
              key={key}
              onClick={() => setTab(key)}
              className={`inline-flex items-center gap-1.5 px-3 py-1.5 rounded-md text-xs font-medium cursor-pointer transition-all ${
                active
                  ? 'bg-white text-slate-900 shadow-[0_1px_2px_rgba(15,23,42,0.08)]'
                  : 'text-slate-500 hover:text-slate-800'
              }`}
            >
              {key === 'release' ? <Archive size={13} className={active ? 'text-blue-600' : ''} /> : <HardDrive size={13} className={active ? 'text-blue-600' : ''} />}
              <span>{t(key === 'release' ? 'rom:tabs.release' : 'rom:tabs.base')}</span>
              {key === 'local' && host && (
                <span className={`ml-0.5 px-1.5 py-px rounded-full text-[10px] font-mono ${
                  active ? 'bg-blue-50 text-blue-600' : 'bg-slate-200/80 text-slate-500'
                }`}>
                  {rom.variants.length}
                </span>
              )}
            </button>
          )
        })}
      </div>

      {/* 当前目标主机上下文指示 */}
      {host && (
        <div className="inline-flex items-center gap-2 px-2.5 py-1 rounded-lg bg-white border border-slate-200/80 text-xs text-slate-600 shadow-[0_1px_2px_rgba(15,23,42,0.02)]">
          <span className={`w-1.5 h-1.5 rounded-full shrink-0 ${selectedOnline ? 'bg-emerald-500' : 'bg-slate-300'}`} />
          <Server size={12} className="text-slate-400 shrink-0" />
          <span className="font-mono font-medium text-slate-700">{host}</span>
        </div>
      )}
    </div>
  )

  // 本机镜像 tab 的工具行（概要 + 路径 + 搜索 + 上传 + 刷新）
  const localToolbar = (
    <div className="flex items-center gap-2.5 pb-3 flex-wrap">
      <span className="inline-flex items-center gap-1.5 text-xs font-medium text-slate-700">
        <HardDrive size={14} className="text-slate-400" />
        {t('rom:summary', { count: visible.length })}
      </span>
      {root && (
        <span
          className="text-[11px] text-slate-500 bg-slate-100 border border-slate-200/70 px-2 py-0.5 rounded-md font-mono truncate max-w-[280px]"
          title={root}
        >
          {root}
        </span>
      )}
      <div className="ml-auto flex items-center gap-2">
        <div className="relative">
          <Search size={13} className="absolute left-2.5 top-1/2 -translate-y-1/2 text-slate-400 pointer-events-none" />
          <input
            type="text"
            className="w-52 rounded-lg border border-slate-200 bg-white pl-8 pr-3 py-1.5 text-xs text-slate-700 outline-none placeholder:text-slate-400 focus:border-blue-400 focus:ring-2 focus:ring-blue-50 transition-all"
            placeholder={t('rom:searchPlaceholder')}
            value={searchKw}
            onChange={e => setSearchKw(e.target.value)}
          />
        </div>
        <button
          onClick={() => { setUploadVariant(''); setUploadOpen(true) }}
          disabled={!host}
          className="inline-flex items-center gap-1.5 px-3 py-1.5 rounded-lg bg-blue-600 hover:bg-blue-700 text-white text-xs font-medium shadow-sm disabled:opacity-40 disabled:cursor-not-allowed transition-colors cursor-pointer"
          title={t('rom:upload.title')}
        >
          <Upload size={13} />
          {t('rom:upload.entry')}
        </button>
        <button
          onClick={refresh}
          disabled={!host || loading}
          className="w-8 h-8 rounded-lg border border-slate-200 bg-white hover:bg-slate-50 hover:border-slate-300 text-slate-500 hover:text-slate-700 inline-flex items-center justify-center disabled:opacity-40 transition-colors cursor-pointer"
          title={t('rom:refresh')}
        >
          <RefreshCw size={13} className={loading ? 'animate-spin' : ''} />
        </button>
      </div>
    </div>
  )

  const emptyHostState = (
    <div className="flex-1 flex flex-col items-center justify-center gap-2.5 text-center px-8">
      <div className="w-12 h-12 rounded-2xl bg-white border border-slate-200/80 shadow-sm flex items-center justify-center text-slate-400">
        <Server size={22} />
      </div>
      <div className="text-sm font-medium text-slate-700">{t('rom:selectDeviceTitle')}</div>
      <div className="text-xs text-slate-400 max-w-sm leading-relaxed">{t('rom:selectDeviceHint')}</div>
    </div>
  )

  // —— 在线镜像 tab 内容 ——
  const releaseContent = !host ? emptyHostState : (
    <div className="flex-1 overflow-auto flex flex-col gap-4 min-h-0 pr-0.5">
      <TeboxBaseStatus host={host} />
      {catalog.state === 'error' && (
        <div className="px-3.5 py-2.5 rounded-xl border border-red-200/80 bg-red-50/80 text-xs text-red-600">
          {t('rom:release.loadFailed', { message: catalog.loadError })}
        </div>
      )}
      {!activeChannel && (
        <ChannelGridHeader
          count={catalog.channels.length}
          onRefresh={catalog.reload}
          refreshing={catalog.state === 'loading'}
        />
      )}
      {activeChannel ? (
        <PackageTimeline
          channel={activeChannel}
          packages={catalog.packages}
          pkgLoading={catalog.pkgLoading}
          pkgError={catalog.pkgError}
          host={host}
          onPulled={handlePulled}
          installed={installedIndex[activeChannel.slug] ?? null}
          onBack={() => setActiveSlug('')}
        />
      ) : (
        <ChannelGrid
          channels={catalog.channels}
          activeSlug={activeSlug}
          installedIndex={installedIndex}
          base={catalog.base}
          noBase={catalog.noBase}
          onSelect={handleSelectChannel}
          onOpenSettings={() => navigate('settings')}
        />
      )}
    </div>
  )

  // —— 本机镜像 tab 内容 ——
  const localContent = !host ? emptyHostState : (
    <RomLocalPanel
      host={host}
      rows={visible}
      loading={loading}
      error={error}
      searchKw={searchKw}
      root={root}
      busyVariant={busyVariant}
      channelCovers={channelCovers}
      onPull={setPullTarget}
      onUpload={v => { setUploadVariant(v.variant); setUploadOpen(true) }}
      onDelete={handleDelete}
    />
  )

  return (
    <div className="flex h-full">
      <DeviceList
        devices={devicePanel.devices}
        selectedDevice={devicePanel.selectedDevice}
        selectedDeviceIds={EMPTY_IDS}
        viewMode={undefined}
        scanning={devicePanel.scanning}
        pendingDevices={[]}
        onSelect={devicePanel.onSelect}
        onToggleSelect={noopToggle}
        onSelectAll={noop}
        onDeselectAll={noop}
        onCreateInstance={noopCreate}
        onRefresh={devicePanel.refresh}
        onAuthEntry={null}
        onDeleteEntry={null}
        androidGroups={EMPTY_GROUPS}
        expandedDeviceIds={EMPTY_EXPANDED}
        onToggleDeviceExpand={noop}
        onToggleAndroidSelect={noop}
        onExcludeAndroidFromDevice={noopExclude}
        selectedAndroidIds={EMPTY_IDS}
        singleSelect
      />
      <div className="flex-1 flex flex-col px-5 py-4 min-w-0 bg-slate-50/70">
        {topHeader}
        {tab === 'release' ? releaseContent : (
          <>
            {host && localToolbar}
            {localContent}
          </>
        )}

        {confirmAction && (
          <ConfirmDialog
            title={confirmAction.title}
            message={confirmAction.message}
            confirmLabel={t('button.confirm')}
            onConfirm={() => { confirmAction.onConfirm(); setConfirmAction(null) }}
            onCancel={() => setConfirmAction(null)}
          />
        )}

        {pullTarget && (
          <RomPullDialog
            host={host}
            variant={pullTarget}
            onClose={() => setPullTarget(null)}
            onDone={handleUploaded}
          />
        )}

        {uploadOpen && (
          <RomUploadDialog
            host={host}
            initialVariant={uploadVariant || undefined}
            onClose={() => setUploadOpen(false)}
            onDone={handleUploaded}
          />
        )}
      </div>
    </div>
  )
}
