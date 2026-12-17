import { useTranslation } from 'react-i18next'
import * as SdkApiService from '../../../../../../bindings/github.com/moyunteng/myt/services/sdkapi/sdkapiservicewrapper'
import { AndroidInfo } from '../../../../../types/index'
import { getDeviceId } from '../../../../../utils/device/deviceId'
import { useDeployMode } from '../../../../../hooks/ui/useDeployMode'
import { AskFn } from '../../../../../hooks/ui/useConfirm'
import { doSdk } from '../../../../../utils/sdk/sdkHelper'
import { isRunnableStatus } from '../../../../../utils/device/containerStatus'
import { blowOnce } from '../../screenshot/detail/blowAction'
import AndroidContextMenu from '../../../../../components/device/AndroidContextMenu'
import type { CardMenuGroup, CardMenuItem } from '../../screenshot/detail/hooks/cardMenuTypes'
import { filterCardMenuGroups } from '../../screenshot/detail/hooks/cardMenuTypes'
import { buildQuickActions } from '../../screenshot/detail/hooks/quickActions'
import { FolderOpen, Smartphone, RefreshCw, ArrowUpCircle, MoveRight, Copy, Upload, UploadCloud, Pencil, Network, RadioTower, MapPin, Vibrate, KeyRound, Shield, Trash2, Info, AlertTriangle, ClipboardPaste, IdCard, Settings2, Tags, Wind, Database } from 'lucide-react'

/** 列表模式（SlotView）「...」按钮菜单项/组：与卡片右键（ScreenshotCard）完全同源，
 *  在 MenuItemConfig/MenuGroup 上扩展 v4Hide/v2Hide 标记并统一走 filterCardMenuGroups
 *  裁剪（cardMenuTypes.ts）。
 *  （2026-10-28）补齐 V4 专属两项（粘贴本机剪贴板/设备档案）并去掉「切换云机」，
 *  （2026-10-30）终端去 v4Hide（V4 走实例 ADB 直连）+ 补「设置标签」「设置备注」，
 *  V4 下可见项与 ScreenshotCard 右键完全一致。切换云机弹窗（SwitchAndroidModal）
 *  组件保留，其余入口（SlotPlaceholderCard 点击占位区等）不受影响。
 *  （2026-11）Win11 风格改造：快捷区四按钮（重命名移入「名称与标签」子菜单）+ 二级子菜单，
 *  结构与卡片右键（cardMenu.ts）完全同源。 */

type SlotMenuGroup = CardMenuGroup

/** 坑位模式操作菜单：setter 由父组件透传，统一模式 setX(a)+close。 */
export interface SlotContextMenuProps {
  target: { android: AndroidInfo; x: number; y: number }
  ask: AskFn
  onClose: () => void
  onCast: (ip: string, slot: number) => void
  onTerminal: (a: AndroidInfo) => void
  onFileManager: (a: AndroidInfo) => void
  /** 上传文件（复用 BatchUploadModal 带目录框）；父组件实现 */
  onUploadFile: (a: AndroidInfo) => void
  onSwitchModel: (a: AndroidInfo) => void
  onSwitchBackup: (a: AndroidInfo) => void
  onUpgrade: (a: AndroidInfo) => void
  onMove: (a: AndroidInfo) => void
  onCopy: (a: AndroidInfo) => void
  onExport: (a: AndroidInfo) => void
  onRename: (a: AndroidInfo) => void
  onVpc: (a: AndroidInfo) => void
  onStream: (a: AndroidInfo) => void
  onGps: (a: AndroidInfo) => void
  onGoogleCert: (a: AndroidInfo) => void
  onS5: (a: AndroidInfo) => void
  onReset: (a: AndroidInfo) => void
  onApiDetail: (a: AndroidInfo) => void
  /** 粘贴本机剪贴板（V4 专属，POST /android/clipboard paste=true）；父组件实现 */
  onPasteClipboard: (a: AndroidInfo) => void
  /** 设备档案（V4 专属，POST /android/configure）；父组件打开 DeviceProfileModal */
  onDeviceProfile: (a: AndroidInfo) => void
  /** 修改配置（V4 专属，POST /android/update，仅停止态可用）；父组件打开 UpdateConfigModal */
  onUpdateConfig: (a: AndroidInfo) => void
  /** 设置标签（POST /android/label，不要求容器运行）；父组件打开 SlotTagEditor 浮层 */
  onEditTags: (a: AndroidInfo) => void
  /** 设置备注（SetAndroidNote）；父组件打开 AndroidNoteModal */
  onSetNote: (a: AndroidInfo) => void
}

/** 坑位表行右键菜单：与卡片右键同源的快捷按钮区 + 全量操作项（v4Hide/v2Hide 裁剪）。 */
export function SlotContextMenu({ target, ask, onClose, onCast, onTerminal, onFileManager, onUploadFile, onSwitchModel, onSwitchBackup, onUpgrade, onMove, onCopy, onExport, onRename, onVpc, onStream, onGps, onGoogleCert, onS5, onReset, onApiDetail, onPasteClipboard, onDeviceProfile, onUpdateConfig, onEditTags, onSetNote }: SlotContextMenuProps) {
  const { t } = useTranslation()
  const { mode } = useDeployMode()
  const isV4 = mode === 'v4'
  const isV2 = mode === 'v2'
  const a = target.android
  const id = getDeviceId(a, mode)
  const close = () => { onClose() }
  const act = (fn: () => void) => () => { fn(); close() }
  const runnable = isRunnableStatus(a.status)
  // V2 无 8000 端口，壳子（V2 Web）也没有对应方法——与卡片右键同一口径
  // （切换备份/更新/移动/复制/导出/重命名/新机/设流/GPS/摇一摇/Google 证书/S5 代理/上传文件/文件管理/标签，
  // 审计见 discuss/V2右键菜单功能清单.md；VPC 不在砍除之列：依赖链经 v2 8000 /mytVpc 透传已通）
  const cut = mode === 'v2'
  const notV2 = <T,>(list: T[]): T[] => (cut ? [] : list)
  const groups: SlotMenuGroup[] = [
    {
      items: [
        { icon: FolderOpen, label: t('host:screenshot.contextMenu.fileManager'), disabled: !runnable, onClick: act(() => onFileManager(a)), v4Hide: true },
        { icon: UploadCloud, label: t('host:screenshot.contextMenu.uploadFile'), onClick: act(() => onUploadFile(a)), v4Hide: true, v2Hide: true },
      ],
    },
    {
      items: [
        // 「实例与镜像」子菜单（平铺）：镜像与备份 + 传输 + V4 专属（与卡片右键同源）
        {
          icon: Database,
          label: t('host:screenshot.contextMenu.instanceMirror'),
          children: [
            { items: notV2([
              { icon: RefreshCw, label: t('host:screenshot.contextMenu.switchBackup'), onClick: act(() => onSwitchBackup(a)), v4Hide: true },
              { icon: ArrowUpCircle, label: t('host:screenshot.contextMenu.update'), onClick: act(() => onUpgrade(a)), v4Hide: true },
              { icon: MoveRight, label: t('host:screenshot.contextMenu.move'), onClick: act(() => onMove(a)), v4Hide: true },
              { icon: Copy, label: t('host:screenshot.contextMenu.copy'), onClick: act(() => onCopy(a)), v4Hide: true },
              { icon: Upload, label: t('host:screenshot.contextMenu.export'), onClick: act(() => onExport(a)), v4Hide: true },
            ]) },
            { items: isV4 ? [
              { icon: ClipboardPaste, label: t('host:screenshot.contextMenu.pasteClipboard'), onClick: act(() => onPasteClipboard(a)) },
              { icon: IdCard, label: t('host:screenshot.contextMenu.deviceProfile'), onClick: act(() => onDeviceProfile(a)) },
              // 修改配置（V4 专属）：SDK 语义 applied on next start，全状态可提交（running 时下次开机生效）
              { icon: Settings2, label: t('host:screenshot.contextMenu.updateConfig'), onClick: act(() => onUpdateConfig(a)) },
            ] : [] },
          ],
        },
        // 「机型与环境」子菜单（两个分组小标题）：硬件与坑位 / 证书与推流
        {
          icon: Smartphone,
          label: t('host:screenshot.contextMenu.modelEnv'),
          children: [
            {
              title: t('host:screenshot.contextMenu.hwSlot'),
              items: notV2([
                // 新机（切换机型）：壳子标记 v3-only（V2 Web 无此项）→ v2 砍；V4 无端点 → v4Hide
                { icon: Smartphone, label: t('host:screenshot.contextMenu.newMachine'), onClick: act(() => onSwitchModel(a)), v4Hide: true },
                { icon: MapPin, label: t('host:screenshot.contextMenu.gpsLocation'), onClick: act(() => onGps(a)), v4Hide: true },
                { icon: Vibrate, label: t('host:screenshot.contextMenu.shake'), onClick: act(() => doSdk(t('host:actionBar.shake'), () => SdkApiService.Shake(id, a.name), id, a.indexNum, 'shake')()), v4Hide: true },
                // 自动吹一吹：合成吹气注入云机麦克风（依赖投屏播放器，未投屏时 toast 引导；tebox 不支持）
                { icon: Wind, label: t('host:screenshot.contextMenu.blow'), onClick: () => { void blowOnce(t, id, a.indexNum); close() }, v4Hide: true },
              ]),
            },
            {
              title: t('host:screenshot.contextMenu.certStream'),
              items: notV2([
                { icon: KeyRound, label: t('host:screenshot.contextMenu.googleCert'), onClick: act(() => onGoogleCert(a)), v4Hide: true },
                { icon: RadioTower, label: t('host:screenshot.contextMenu.setStream'), onClick: act(() => onStream(a)), v4Hide: true },
              ]),
            },
          ],
        },
        // 「网络与代理」子菜单（平铺）：VPC + S5 代理（S5 开/关合并为一个入口，2026-09-27）
        {
          icon: Network,
          label: t('host:screenshot.contextMenu.networkProxy'),
          children: [
            { items: [
              { icon: Network, label: t('host:screenshot.contextMenu.vpc'), onClick: act(() => onVpc(a)), v4Hide: true } as CardMenuItem,
              { icon: Shield, label: t('host:screenshot.contextMenu.s5Proxy'), onClick: act(() => onS5(a)), v4Hide: true } as CardMenuItem,
            ] },
          ],
        },
        // 「名称与标签」子菜单（平铺）：重命名（原快捷区第 3 项，v2 砍）+ 标签 + 备注
        {
          icon: Tags,
          label: t('host:screenshot.contextMenu.nameTags'),
          children: [
            { items: notV2([
              { icon: Pencil, label: t('host:screenshot.contextMenu.rename'), onClick: act(() => onRename(a)), v4Hide: true },
              // 设置标签：v4Hide——V4 无 tags 写入端点；v2Hide——V2 Web 无标签接口（G1 审计）
              { icon: Tags, label: t('host:tags.setTags'), onClick: act(() => onEditTags(a)), v4Hide: true, v2Hide: true },
              { icon: Pencil, label: t('host:deviceList.setNote'), onClick: act(() => onSetNote(a)) },
            ]) },
          ],
        },
        { icon: Info, label: t('host:screenshot.contextMenu.apiDetail'), onClick: act(() => onApiDetail(a)) },
      ],
    },
    {
      danger: true,
      items: [
        { icon: AlertTriangle, label: t('host:screenshot.contextMenu.reset'), onClick: act(() => onReset(a)) },
        { icon: Trash2, label: t('host:screenshot.contextMenu.delete'), onClick: () => { ask(t('host:confirm.deleteInstance.title'), t('host:confirm.deleteInstance.message'), doSdk(t('host:actionBar.delete'), () => SdkApiService.DeleteAndroid(id, a.name), id, a.indexNum, 'delete')); close() } },
      ],
    },
  ]

  // 顶部横排快捷按钮区（Win11 风格四操作：投屏/终端/重启/关机）。
  // 重命名入口移入「名称与标签」子菜单（hideRename 恒 true）；v2 下终端禁用口径不变。
  // 结构抽共享（screenshot/detail/hooks/quickActions.ts，与卡片右键 ScreenshotCard 同源），
  // disabled 口径与 handler 按坑位表上下文注入（cast 由父级 onCast 回调发起）。
  const quickActions = buildQuickActions({
    t,
    castDisabled: !runnable,
    terminalDisabled: !runnable,
    hideRename: true,
    onCast: act(() => onCast(id, a.indexNum)),
    onTerminal: act(() => onTerminal(a)),
    onRestart: () => { ask(t('host:confirm.restart.title'), t('host:confirm.restart.message', { name: a.name }), doSdk(t('host:actionBar.restart'), () => SdkApiService.RestartAndroid(id, a.name), id, a.indexNum, 'restart')); close() },
    onStop: () => { ask(t('host:confirm.stop.title'), t('host:confirm.stop.message', { name: a.name }), doSdk(t('host:actionBar.stop'), () => SdkApiService.StopAndroid(id, a.name), id, a.indexNum, 'stop')); close() },
  })

  return (
    <AndroidContextMenu x={target.x} y={target.y} onClose={onClose}
      /* V4/V2 部署模式裁剪：v4Hide/v2Hide 项递归过滤（含子菜单），空子菜单/空父项不渲染
         （filterCardMenuGroups，cardMenuTypes.ts）；其余模式原样全量渲染。 */
      groups={filterCardMenuGroups(groups, isV4, isV2)}
      quickActions={quickActions.filter(it => !(isV4 && it.v4Hide))}
      width={280}
    />
  )
}
