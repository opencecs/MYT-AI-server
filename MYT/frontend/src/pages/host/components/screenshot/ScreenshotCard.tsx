// 截图卡片（memo 深比较 + 右键菜单 + 弹窗群）。

import { useState, useRef, useEffect, memo } from 'react'
import { useTranslation } from 'react-i18next'
import AndroidContextMenu from '../../../../components/device/AndroidContextMenu'
import * as DiscoverService from '../../../../../bindings/github.com/moyunteng/myt/services/discover/discoverservicewrapper'
import * as SdkApiService from '../../../../../bindings/github.com/moyunteng/myt/services/sdkapi/sdkapiservicewrapper'
import { AndroidInfo, SlotExpiry, DeviceState, MirrorItem } from '../../../../types/index'
import ConfirmDialog from '../../../../components/ui/ConfirmDialog'
import { showToast } from '../../../../components/ui/Toast'
import ScreenshotInfoTip, { useInfoTipHover } from './detail/cards/ScreenshotInfoTip'
import CardActionBar from './detail/cards/CardActionBar'
import CardHeader from './detail/cards/CardHeader'
import { useStableImageSrc } from './detail/hooks/useStableScreenshot'
import { castClickBlocked } from '../../../../utils/screencast/castGuard'
import { useConfirm } from '../../../../hooks/ui/useConfirm'

import { doSdk } from '../../../../utils/sdk/sdkHelper'
import { useDeployMode } from '../../../../hooks/ui/useDeployMode'
import { getDeviceId } from '../../../../utils/device/deviceId'
import { type SlotTagMap } from '../../../../hooks/slots/useSlotTags'
import { type CardStatus, statusLabel, isRunnableStatus } from '../../../../utils/device/containerStatus'
import { buildQuickActions } from './detail/hooks/quickActions'
import { type CardMenuItem, type CardMenuGroup, filterCardMenuGroups } from './detail/hooks/cardMenuTypes'
import { buildCardMenuGroups } from './detail/cardMenu'
import { ScreenshotCardDialogs, type CardDialogTargets } from './detail/ScreenshotCardDialogs'

export interface ScreenshotCardProps {
  android: AndroidInfo
  androids: AndroidInfo[]
  /** 完整云机列表（含非 running，切换云机弹窗用）。默认空数组（群控等场景不切换）。 */
  allAndroids?: AndroidInfo[]
  deviceId: string
  deviceInfo: DeviceState | undefined
  devices: DeviceState[]
  slotExpiry: SlotExpiry[]
  mirrors: MirrorItem[]
  /** 截图区容器宽高比（宽/高），由宿主按「本页主流截图比例」统一下发，保证整页卡片等高 */
  aspectRatio: number
  isPortrait: boolean
  note: string
  onNoteChange: (id: string, value: string) => void
  dataUrl: string | null
  status: CardStatus
  selected: boolean
  onToggleSelect: (id: string) => void
  /** 单击截图直接投屏（云机页面用），与选中功能互斥 */
  clickToCast?: boolean
  /** 坑位标签映射（key = 设备ID#坑位号）。不传则不显示标签条（群控页等场景）。 */
  slotTags?: SlotTagMap
  /** 打开标签编辑浮层（写入设备端，不依赖容器运行）；不传则标签条只读 */
  onEditTags?: (x: number, y: number, android: AndroidInfo) => void
  /** 打开「创建云机」弹窗（宿主层持有弹窗状态，复用 CreateInstanceModal）；不传则不显示创建按钮 */
  onCreateInstance?: (device: DeviceState, slot: number) => void
  /** 云机 Tab 紧凑场景：整条不渲染底部按钮条（2026-10-16 用户要求：卡片只剩 header +
      截图区，ADB 也砍）；主机 Tab（device 布局）不传，保持三按钮 */
  compact?: boolean
  /** 缩放系数（滑条值/100）：卡片内字号/间距按源码 calc(px*scale) 缩放；不传 = 1 */
  scale?: number
  /**
   * 截图 `<img>` 加载完成回调（naturalWidth/naturalHeight）：宿主据此统计本页主流比例，
   * 决定容器 aspectRatio（见 screenshot/detail/hooks/useDominantAspect.ts）。
   */
  onImageLoad?: (key: string, w: number, h: number) => void
  /**
   * 截图二进制 URL（http://wails.localhost/screenshots/{key}?v={version}，非空 = 后端已有图）。
   * 与 dataUrl 同源同真（版本号驱动换 URL → 浏览器按 URL 缓存新图）；二者都为 null 时无图。
   * 传入后 img src 优先用本字段（去 base64 IPC 通道），dataUrl 作为回落。
   */
  imageUrl?: string | null
}

/** 截图卡片（memo 深比较器见文件尾）：header + 截图区 + 操作按钮条 + 右键菜单/弹窗群。 */
export const ScreenshotCard = memo(function ScreenshotCard({ android, androids, allAndroids = [], deviceId, deviceInfo, devices, slotExpiry, mirrors, aspectRatio, isPortrait, note, onNoteChange, dataUrl, imageUrl, status, selected, onToggleSelect, clickToCast, slotTags, onEditTags, onCreateInstance, onImageLoad, compact, scale = 1 }: ScreenshotCardProps) {
  const { t } = useTranslation()
  const { mode } = useDeployMode()
  const id = getDeviceId(android, mode)
  // V4 投屏身份 = (host, backend, instanceID)：android.id 是 "backend/id" 联合主键，
  // 坑位号（indexNum）在 V4 是客户端派生序号，服务端不认识。拆分逻辑与 useV4InstanceOps 同源。
  const isV4 = mode === 'v4'
  const isV2 = mode === 'v2'
  const v4Slash = isV4 ? android.id.indexOf('/') : -1
  const v4Backend = v4Slash > 0 ? android.id.slice(0, v4Slash) : ''
  const v4InstanceID = isV4 ? (v4Slash > 0 ? android.id.slice(v4Slash + 1) : android.id) : ''
  // 弹窗目标状态集（懒初始化，避免每次卡片重渲染都重新构造 23 个函数闭包对象）
  const [targets, setTargets] = useState<CardDialogTargets>(() => ({
    castTarget: null, setCastTarget: v => setTargets(s => ({ ...s, castTarget: v })),
    moveTarget: false, setMoveTarget: v => setTargets(s => ({ ...s, moveTarget: v })),
    exportTarget: false, setExportTarget: v => setTargets(s => ({ ...s, exportTarget: v })),
    upgradeTarget: null, setUpgradeTarget: v => setTargets(s => ({ ...s, upgradeTarget: v })),
    terminalTarget: false, setTerminalTarget: v => setTargets(s => ({ ...s, terminalTarget: v })),
    switchModelTarget: false, setSwitchModelTarget: v => setTargets(s => ({ ...s, switchModelTarget: v })),
    vpcTarget: false, setVpcTarget: v => setTargets(s => ({ ...s, vpcTarget: v })),
    fileManagerTarget: false, setFileManagerTarget: v => setTargets(s => ({ ...s, fileManagerTarget: v })),
    uploadTarget: false, setUploadTarget: v => setTargets(s => ({ ...s, uploadTarget: v })),
    apiDetailTarget: false, setApiDetailTarget: v => setTargets(s => ({ ...s, apiDetailTarget: v })),
    copyTarget: false, setCopyTarget: v => setTargets(s => ({ ...s, copyTarget: v })),
    streamTarget: false, setStreamTarget: v => setTargets(s => ({ ...s, streamTarget: v })),
    renameTarget: false, setRenameTarget: v => setTargets(s => ({ ...s, renameTarget: v })),
    switchAndroidTarget: false, setSwitchAndroidTarget: v => setTargets(s => ({ ...s, switchAndroidTarget: v })),
    switchBackupTarget: false, setSwitchBackupTarget: v => setTargets(s => ({ ...s, switchBackupTarget: v })),
    resetTarget: false, setResetTarget: v => setTargets(s => ({ ...s, resetTarget: v })),
    s5Target: false, setS5Target: v => setTargets(s => ({ ...s, s5Target: v })),
    gpsTarget: false, setGpsTarget: v => setTargets(s => ({ ...s, gpsTarget: v })),
    profileTarget: false, setProfileTarget: v => setTargets(s => ({ ...s, profileTarget: v })),
    updateConfigTarget: false, setUpdateConfigTarget: v => setTargets(s => ({ ...s, updateConfigTarget: v })),
    googleCertTarget: false, setGoogleCertTarget: v => setTargets(s => ({ ...s, googleCertTarget: v })),
    noteTarget: false, setNoteTarget: v => setTargets(s => ({ ...s, noteTarget: v })),
    setSwitchingModel: v => setSwitchingModel(v),
  }))
  const { confirmAction, setConfirmAction, ask } = useConfirm()
  const [contextMenu, setContextMenu] = useState<{ x: number; y: number } | null>(null)
  // 截图显示：换图防闪（预加载+decode 成功后才替换 src）。
  // 详见 screenshot/detail/hooks/useStableScreenshot.ts。
  // 容器比例 = 宿主下发的「本页主流截图比例」（整页统一 → 卡片等高）；图片 object-cover
  // 填满容器：比例一致时零黑边零裁切，个别不同分辨率的 ROM 极轻微裁切（远优于左右黑边）。
  // 历史：曾用固定 9:16 + object-contain，V4 的 9:20 图在 9:16 容器里左右留黑边（用户否决）；
  // 也曾按单图真实比例改容器高度，但各 ROM 分辨率不同 → 卡片墙高度参差不齐（用户否决）。
  // 截图显示源：imageUrl（asset server 二进制通道，版本号在 URL 里）优先，
  // dataUrl（base64 dataURL 过 IPC）回落——imageUrl 是新主通道，dataUrl 保留兜底
  //（HTTP 通道异常时按需补拉仍走 IPC 拿 dataURL，卡片不因通道切换而无图）。
  const stableDataUrl = useStableImageSrc(imageUrl ?? dataUrl)
  // 双保险：缓存侧已用「渲染保护集」保证正在显示的图不被清理（screenshotLru.ts），
  // 这里再兜一层——dataUrl 短暂变 null（poll 失败写 null 等场景）时，显示层保留上一张
  // 成功的图，等按需补拉回来再换，避免整块闪「加载中」。注意只对「有截图状态但缺图」
  // 生效：切模式/关机/空坑位走 status 变化路径，不受此 ref 影响（stableDataUrl 为 null
  // 时渲染分支会正确切换到占位文案）。
  const lastScreenshotRef = useRef<string | null>(null)
  if (imageUrl ?? dataUrl) lastScreenshotRef.current = (imageUrl ?? dataUrl) as string
  const displayDataUrl = stableDataUrl ?? (status === 'screenshot' ? lastScreenshotRef.current : null)
  // 切换新机中的本地标记：确认切换后设为true，显示黑屏；截图源内容变化时解除
  const [switchingModel, setSwitchingModel] = useState(false)
  const prevDataUrlRef = useRef<string | null>(null)
  useEffect(() => {
    const src = imageUrl ?? dataUrl
    if (switchingModel && src && src !== prevDataUrlRef.current) {
      setSwitchingModel(false)
    }
    if (!switchingModel && src) {
      prevDataUrlRef.current = src
    }
  }, [imageUrl, dataUrl, switchingModel])
  // 备注：入口=右键菜单「设置备注」（AndroidNoteModal；备注行已删——2026-10-10 用户要求）。
  // 投屏窗口标题由 Go 侧 SetAndroidNote 统一同步（discover 的 onAndroidNoteChanged 回调）。
  const saveNote = async (noteId: string, value: string) => {
    await DiscoverService.SetAndroidNote(noteId, value)
    onNoteChange(noteId, value)
  }
  // 标签绑容器（设备端 /android/label）：写入不依赖容器运行/截图就绪，
  // 截图未就绪（开机中/关机）的云机同样可打标——编辑入口已上移 CardHeader。
  const canEditTags = true
  // 悬停信息卡：停 300ms 弹出基本信息
  const infoTip = useInfoTipHover()
  // V4 剪贴板：读本机剪贴板 → POST /android/clipboard（paste=true 直贴云机焦点输入框）。
  // readText 需要 WebView2 的 clipboard-read 权限，被拒/失败时 toast 明确提示。
  const pasteLocalClipboard = async () => {
    try {
      const text = await navigator.clipboard.readText()
      if (!text) { showToast(t('host:screenshot.contextMenu.clipboardEmpty'), 'error'); return }
      await SdkApiService.SetAndroidClipboard(id, android.name, text, true)
      showToast(t('host:toast.opSuccess', { op: t('host:screenshot.contextMenu.pasteClipboard') }), 'success')
    } catch (err) {
      showToast(String(t('host:screenshot.contextMenu.clipboardReadFailed', { error: String(err) })), 'error')
    }
  }
  // 有实例即显示「切换」（仅非 compact 主机 Tab 的底部按钮条消费；云机 Tab compact 模式跳过 O(N) 扫描）
  const hasInstance = !compact && allAndroids.some(a => a.indexNum === android.indexNum && a.deviceId === android.deviceId)
  // 空坑位：坑位无任何实例数据（android.status 为空 = 占位数据），只显示「创建」，
  // 截图区显示源码 .screenshot-empty 占位
  const isEmptySlot = !android.status

  // 右键菜单与顶部快捷操作改为懒构建：仅右键菜单打开时才构造 24 个闭包与分组数组，
  // 避免常规截图刷新期间每张卡片白白创建数十个临时对象。
  const act = (fn: () => void) => () => { fn(); setContextMenu(null) }
  const menuGroups: CardMenuGroup[] = contextMenu ? buildCardMenuGroups({
    t, mode, isV4, id, android, status, canEditTags, onEditTags,
    contextMenu, closeMenu: () => setContextMenu(null), ask,
    open: {
      fileManager: () => targets.setFileManagerTarget(true),
      upload: () => targets.setUploadTarget(true),
      rename: () => targets.setRenameTarget(true),
      note: () => targets.setNoteTarget(true),
      stream: () => targets.setStreamTarget(true),
      gps: () => targets.setGpsTarget(true),
      switchModel: () => targets.setSwitchModelTarget(true),
      switchBackup: () => targets.setSwitchBackupTarget(true),
      upgrade: (a) => targets.setUpgradeTarget(a),
      move: () => targets.setMoveTarget(true),
      copy: () => targets.setCopyTarget(true),
      export: () => targets.setExportTarget(true),
      vpc: () => targets.setVpcTarget(true),
      s5: () => targets.setS5Target(true),
      googleCert: () => targets.setGoogleCertTarget(true),
      paste: () => { pasteLocalClipboard() },
      profile: () => targets.setProfileTarget(true),
      updateConfig: () => targets.setUpdateConfigTarget(true),
      reset: () => targets.setResetTarget(true),
      apiDetail: () => targets.setApiDetailTarget(true),
    },
  }) : []

  const quickActions: CardMenuItem[] = contextMenu ? buildQuickActions({
    t,
    castDisabled: isV4 ? !isRunnableStatus(android.status) : status !== 'screenshot',
    terminalDisabled: !(mode === 'v2' || isV4) && status !== 'screenshot',
    hideRename: true, // 重命名入口移入「名称与标签」子菜单（2026-11 快捷区改四按钮）
    onCast: act(() => targets.setCastTarget({ ip: id, slot: android.indexNum })),
    onTerminal: act(() => targets.setTerminalTarget(true)),
    onRename: act(() => targets.setRenameTarget(true)),
    onRestart: act(() => ask(t('host:confirm.restart.title'), t('host:confirm.restart.message', { name: android.name }), doSdk(t('host:actionBar.restart'), () => SdkApiService.RestartAndroid(id, android.name), id, android.indexNum, 'restart'))),
    onStop: act(() => ask(t('host:confirm.stop.title'), t('host:confirm.stop.message', { name: android.name }), doSdk(t('host:actionBar.stop'), () => SdkApiService.StopAndroid(id, android.name), id, android.indexNum, 'stop'))),
  }) : []

  // 弹窗群懒挂载：23 个弹窗均关闭时跳过整个子组件调用与 props 展开
  const hasOpenDialog = Boolean(
    targets.castTarget || targets.moveTarget || targets.exportTarget || targets.upgradeTarget ||
    targets.terminalTarget || targets.switchModelTarget || targets.vpcTarget || targets.fileManagerTarget ||
    targets.uploadTarget || targets.apiDetailTarget || targets.copyTarget || targets.streamTarget ||
    targets.renameTarget || targets.switchAndroidTarget || targets.switchBackupTarget || targets.resetTarget ||
    targets.s5Target || targets.gpsTarget || targets.profileTarget || targets.updateConfigTarget ||
    targets.googleCertTarget || targets.noteTarget,
  )

  return (
    <>
      <div className="group" onMouseEnter={infoTip.handlers.onMouseEnter} onMouseMove={infoTip.handlers.onMouseMove} onMouseLeave={infoTip.handlers.onMouseLeave} onContextMenu={e => { e.preventDefault(); infoTip.hide(); setContextMenu({ x: e.clientX, y: e.clientY }) }}>
        {/* 外框：hover 阴影过渡（收窄为 transition-shadow 避免非必要 transform 亚像素重采样导致小字发糊）；
            圆角随缩放（源码 border-radius: calc(8px*scale)） */}
        <div
          className="rounded-lg border border-gray-200 bg-white shadow-sm overflow-hidden transition-shadow duration-200 hover:shadow-lg"
          style={{ ['--card-scale' as string]: scale, borderRadius: `calc(8px * var(--card-scale))` }}
        >
        {/* ① header 信息条：勾选圈+坑位号 / 实例名 / 标签chips+备份tag（勾选点击区整体可点；
            名称+标签回到 header（源码 .cloud-machine-card-header-light 形态，2026-10-10 用户定稿） */}
        <CardHeader
          android={android}
          selected={selected}
          onEditTags={onEditTags}
          status={android.status}
          scale={scale}
          note={note}
          onToggleSelect={onToggleSelect}
        />
        {/* ② 截图区：内嵌（源码 el-card body padding 0，截图区贴边但上下被 header/按钮条包住）。
            容器比例由 style.aspectRatio 给（宿主下发的本页主流截图比例，整页统一 → 卡片等高） */}
        <div className={`relative bg-gray-900 overflow-hidden transition-colors ${clickToCast ? 'cursor-pointer' : selected ? 'cursor-pointer outline outline-2 outline-blue-400 outline-offset-1' : 'cursor-pointer'}`}
          style={{ aspectRatio: String(aspectRatio) }}
          onClick={clickToCast
            ? (isV4
              /* V4 没有截图，「截图就绪」这个门槛永远不成立 → 用「可运行」代替
                 （starting 阶段已能握手出帧，与 V3 的 castable 口径一致） */
              ? (isRunnableStatus(android.status) && !switchingModel
                ? () => { if (!castClickBlocked()) targets.setCastTarget({ ip: id, slot: android.indexNum }) }
                : undefined)
              : (status === 'screenshot' && displayDataUrl && !switchingModel
                ? () => { if (!castClickBlocked()) targets.setCastTarget({ ip: id, slot: android.indexNum }) }
                : undefined))
            : undefined
          }>
          {!switchingModel && status === 'screenshot' && displayDataUrl ? (
            <img src={displayDataUrl} alt={android.name}
              /* 截图卡片数量随勾选设备数线性增长（实测 115 台 = 数百张）。
                 decoding=async 把 JPEG 解码挪出主线程，避免一轮推送几十张图时
                 同步解码把 UI 卡住；loading=lazy 让滚出视口的卡片不参与渲染。
                 注意 src 用的是 useStableImageSrc 的「已解码」地址：轮询新图先预加载
                 decode，成功后才切换——直接换 src 会让浏览器先丢旧帧再解码，
                 期间 displayDataUrl 在缺图瞬间会回落到 lastScreenshotRef 的上一张成功图
                 （上方注释），同样是为了不闪。
                 object-cover：填满容器、不留黑边。容器比例取自本页主流截图比例
                 （宿主统计后下发），比例一致时零裁切；个别分辨率不同的 ROM 极轻微裁切。 */
              loading="lazy" decoding="async"
              /* 横屏：容器宽 W、高 H=W/aspectRatio（aspectRatio 为横屏值 = 1/竖屏比例）。
                 旋转后视觉宽 = 元素高、视觉高 = 元素宽，要铺满容器需 元素高=W、元素宽=H：
                 width = (1/aspectRatio)*100%（= H/W）、height = aspectRatio*100%（= W/H）。
                 元素自身比例 = (W/aspectRatio):W = 竖屏比例，object-cover 下零裁切。
                 与原先 9:16 硬编码的 w-[56.25%] h-[177.78%] 等价，只是跟随 aspectRatio 参数化。 */
              className={isPortrait ? 'w-full h-full object-cover' : 'absolute top-1/2 left-1/2 -translate-x-1/2 -translate-y-1/2 object-cover -rotate-90'}
              style={isPortrait ? undefined : { width: `${(1 / aspectRatio) * 100}%`, height: `${aspectRatio * 100}%` }}
              onLoad={onImageLoad
                ? e => onImageLoad(`${android.ip}_${android.indexNum}`, e.currentTarget.naturalWidth, e.currentTarget.naturalHeight)
                : undefined}
              onDoubleClick={clickToCast ? undefined : () => targets.setCastTarget({ ip: id, slot: android.indexNum })} />
          ) : isEmptySlot ? (
            /* 空坑位占位（源码 .screenshot-empty：#f0f2f5 底、#909399 字、max(8px,14px*scale)），
               无图标无交互——点击不投屏、按钮区只有「创建」（与源码一致） */
            <div className="absolute inset-0 flex items-center justify-center text-gray-400"
              style={{ background: '#f0f2f5', color: '#909399', fontSize: Math.max(8, Math.round(14 * scale)) }}>
              {t('host:slotView.emptySlot')}
            </div>
          ) : (
            <div className="absolute inset-0 flex flex-col items-center justify-center text-gray-400 gap-1">
              {/* 截图区状态文案：按容器真实状态显示（starting「开机中」/ created「已创建」/
                  restarting「重启中」/ resetting「重置中」/ removing「删除中」），过渡中状态
                  与 created 用 spinner（截图链路仍在进行），running 无截图保持「加载中」。
                  文案复用 containerStatus.statusLabel（与 header 状态 tag / 占位卡同源） */}
              {status === 'stopped' ? (<><svg className="w-5 h-5 text-gray-300" viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="2"><circle cx="12" cy="12" r="10"/><line x1="4.93" y1="4.93" x2="19.07" y2="19.07"/></svg><span className="text-xs">{t('host:screenshot.stopped')}</span></>)
              : (status === 'starting' || switchingModel) ? (<><svg className="w-5 h-5 text-blue-400 animate-spin" viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="2"><path d="M21 12a9 9 0 1 1-6.219-8.56"/></svg><span className="text-xs text-blue-400">{t('host:screenshot.starting')}</span></>)
              : (status === 'created' || status === 'restarting' || status === 'resetting' || status === 'removing') ? (<><svg className="w-5 h-5 text-blue-400 animate-spin" viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="2"><path d="M21 12a9 9 0 1 1-6.219-8.56"/></svg><span className="text-xs text-blue-400">{statusLabel(status, t)}</span></>)
              : <span className="text-xs">{t('host:screenshot.loading')}</span>}
            </div>
          )}
        </div>
        {/* 备注/标签行已删（2026-10-10 用户要求）：备注入口=右键菜单「设置备注」，
            名称在 header，标签在 header（icon+数量 chip）。空坑位与正常卡均无此行，
            卡片段落结构（header/截图区/按钮条）天然等高 */}
        {/* ③ 底部按钮条：compact（云机 Tab）整条不渲染（2026-10-16 用户要求：卡片只剩
            header + 截图区，ADB 也砍——终端入口保留右键菜单）；主机 Tab（不传 compact）
            保持 创建/ADB/切换 三按钮 */}
        {!compact && (
          <CardActionBar
            status={status}
            androidStatus={isEmptySlot ? '' : android.status}
            running={false}
            hasInstance={hasInstance && !isEmptySlot}
            v2Mode={mode === 'v2'}
            scale={scale}
            onCreate={deviceInfo && onCreateInstance ? () => onCreateInstance(deviceInfo, android.indexNum) : undefined}
            onAdb={() => targets.setTerminalTarget(true)}
            // 卡片底部「切换」= 实例切换（SwitchAndroidModal，与 android-client 真实行为对齐）；
            // 备份恢复入口只剩右键菜单「恢复备份」（switchBackupTarget）
            onSwitch={() => targets.setSwitchAndroidTarget(true)}
          />
        )}
        </div>
      </div>

      {infoTip.tipPos && (
        <ScreenshotInfoTip android={android} note={note} mirrors={mirrors} x={infoTip.tipPos.x} y={infoTip.tipPos.y} />
      )}

      {contextMenu && (
        <AndroidContextMenu x={contextMenu.x} y={contextMenu.y} onClose={() => setContextMenu(null)}
          /* V4/V2 部署模式裁剪：v4Hide/v2Hide 项递归过滤（含子菜单），空子菜单/空父项不渲染
             （filterCardMenuGroups，cardMenuTypes.ts）；其余模式原样全量渲染。 */
          groups={filterCardMenuGroups(menuGroups, isV4, isV2)}
          quickActions={quickActions
            .filter(it => !(isV4 && it.v4Hide))}
          width={280}
        />
      )}

      {confirmAction && <ConfirmDialog title={confirmAction.title} message={confirmAction.message} confirmLabel={t('button.confirm')} onConfirm={() => { confirmAction.onConfirm(); setConfirmAction(null) }} onCancel={() => setConfirmAction(null)} />}

      {/* 弹窗群（投屏/移动/导出/复制/更新/终端/切换机型/VPC/文件管理/上传/API 详情/
          设流/重命名/切换实例/切换备份/重置/S5/GPS/档案/改配置/Google 证书/备注） */}
      {hasOpenDialog && (
        <ScreenshotCardDialogs
          {...targets}
          android={android} allAndroids={allAndroids} deviceId={deviceId} deviceIP={id}
          deviceInfo={deviceInfo} devices={devices} slotExpiry={slotExpiry} mirrors={mirrors}
          isV4={isV4} v2Mode={mode === 'v2'}
          v4Backend={v4Backend} v4InstanceID={v4InstanceID}
          note={note} isPortrait={isPortrait}
          orientation={isPortrait ? 'portrait' : 'landscape'}
          ask={ask}
          saveNote={saveNote}
        />
      )}
    </>
  )
}, (prev, next) => {
  // 只在影响渲染的关键 props 变化时重渲染
  // androids/devices/slotExpiry/mirrors 等大数组引用变化但内容不变时跳过。
  // android 内容比对（浅层逐字段）：tags/CPU/Mem 等字段随设备端推送每轮换引用，
  // 仅引用不同才做逐字段比对（旧版误写 `if (prev.android === next.android) return false`
  // 导致 memo 反向击穿，每次截图更新全页几百张卡全量重渲染）。
  if (prev.android !== next.android) {
    if (prev.android.id !== next.android.id || prev.android.status !== next.android.status ||
        prev.android.name !== next.android.name ||
        prev.android.indexNum !== next.android.indexNum || prev.android.ip !== next.android.ip) return false
    // cpuUsage/memUsage 不比对：卡片 UI 不展示这两个字段
    const prevTags = prev.android.tags ?? []
    const nextTags = next.android.tags ?? []
    if (prevTags.length !== nextTags.length || prevTags.some((t, i) => t !== nextTags[i])) return false
  }
  if (prev.dataUrl !== next.dataUrl) return false
  if (prev.imageUrl !== next.imageUrl) return false
  if (prev.status !== next.status) return false
  if (prev.selected !== next.selected) return false
  if (prev.note !== next.note) return false
  if (prev.onEditTags !== next.onEditTags) return false
  if (prev.aspectRatio !== next.aspectRatio) return false
  if (prev.isPortrait !== next.isPortrait) return false
  if (prev.onImageLoad !== next.onImageLoad) return false
  if (prev.onNoteChange !== next.onNoteChange) return false
  if (prev.onToggleSelect !== next.onToggleSelect) return false
  if (prev.onCreateInstance !== next.onCreateInstance) return false
  if (prev.deviceInfo !== next.deviceInfo) return false
  if (prev.mirrors !== next.mirrors) return false
  if (prev.compact !== next.compact) return false
  if (prev.scale !== next.scale) return false
  // 仅非 compact（主机 Tab 渲染底部「切换」按钮）才检查 allAndroids 长度变化，
  // 避免云机 Tab 数百张卡在每次列表刷新时做 O(N²) 全表遍历。
  if (!next.compact) {
    const prevAll = prev.allAndroids ?? []
    const nextAll = next.allAndroids ?? []
    if (prevAll.length !== nextAll.length) return false
  }
  // slotExpiry 仅长度变化或同设备授权状态变化时触发（单设备槽位数通常 ≤ 20，开销极小）
  const prevSlots = prev.slotExpiry
  const nextSlots = next.slotExpiry
  if (prevSlots !== nextSlots) {
    if (prevSlots.length !== nextSlots.length) return false
    for (let i = 0; i < prevSlots.length; i++) {
      if (prevSlots[i].index !== nextSlots[i].index || prevSlots[i].state !== nextSlots[i].state || prevSlots[i].expire_time !== nextSlots[i].expire_time) return false
    }
  }
  return true
})
