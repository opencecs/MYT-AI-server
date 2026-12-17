import { FolderOpen, Smartphone, RefreshCw, ArrowUpCircle, MoveRight, Copy, Upload, Pencil, Network, RadioTower, MapPin, Vibrate, KeyRound, Shield, Trash2, Info, AlertTriangle, ClipboardPaste, IdCard, Settings2, Wind, Database, Tags } from 'lucide-react'
import * as SdkApiService from '../../../../../../bindings/github.com/moyunteng/myt/services/sdkapi/sdkapiservicewrapper'
import { doSdk } from '../../../../../utils/sdk/sdkHelper'
import { blowOnce } from './blowAction'
import type { CardMenuGroup, CardMenuItem } from './hooks/cardMenuTypes'
import { AndroidInfo } from '../../../../../types/index'

/** useCardMenu 的入参（避免长参数表） */
export interface CardMenuParams {
  t: (key: string, opts?: Record<string, unknown>) => string
  mode: string
  isV4: boolean
  id: string
  android: AndroidInfo
  status: string
  canEditTags: boolean
  onEditTags?: (x: number, y: number, android: AndroidInfo) => void
  contextMenu: { x: number; y: number } | null
  closeMenu: () => void
  ask: (title: string, message: string, onConfirm: () => void) => void
  /** 各弹窗目标的 opener（与 ScreenshotCard 主文件的 state setter 一一对应） */
  open: {
    fileManager: () => void
    upload: () => void
    rename: () => void
    note: () => void
    stream: () => void
    gps: () => void
    switchModel: () => void
    switchBackup: () => void
    upgrade: (a: AndroidInfo) => void
    move: () => void
    copy: () => void
    export: () => void
    vpc: () => void
    s5: () => void
    googleCert: () => void
    paste: () => void
    profile: () => void
    updateConfig: () => void
    reset: () => void
    apiDetail: () => void
  }
}

/**
 * 卡片右键菜单数据（从 ScreenshotCard.tsx 抽出）：Win11 风格「快捷区 + 精简列表 + 二级子菜单」，
 * 顶部快捷按钮（投屏/终端/重命名/重启/关机）由 buildQuickActions 提供（重命名已移入
 * 「名称与标签」子菜单，调用方 hideRename 恒 true），此处只列主菜单：
 * 文件传输/上传文件 + 实例与镜像▸/机型与环境▸/网络与代理▸/名称与标签▸ + 容器详情 + 危险区。
 * v4Hide 标记 V4 无对应 SDK 端点的项（V4 下隐藏，v2/local/public 不受影响）；
 * v2Hide：V2 Web 无对应接口的项。裁剪统一走 filterCardMenuGroups（cardMenuTypes.ts）。
 * （2026-10-28 用户要求：去掉「切换云机」——底部按钮条「切换」与占位卡入口保留。）
 */
export function buildCardMenuGroups(p: CardMenuParams): CardMenuGroup[] {
  const { t, mode, isV4, id, android, status, canEditTags, onEditTags, contextMenu, closeMenu, ask, open } = p
  // v2 条件 spread：原判断（!(mode === 'v2')）原样保留；v4Hide/v2Hide 只在对应模式生效（filterCardMenuGroups）
  const notV2 = (list: CardMenuItem[]): CardMenuItem[] => (mode === 'v2' ? [] : list)
  return [
    {
      items: [
        // v4Hide：V4 无对应端点
        { icon: FolderOpen, label: t('host:screenshot.contextMenu.fileManager'), disabled: status !== 'screenshot', onClick: () => { open.fileManager(); closeMenu() }, v4Hide: true },
        { icon: Upload, label: t('host:screenshot.contextMenu.uploadFile'), disabled: status !== 'screenshot', onClick: () => { open.upload(); closeMenu() }, v4Hide: true },
      ],
    },
    {
      items: [
        // 「实例与镜像」子菜单（平铺）：镜像与备份 + 传输组 + V4 专属（粘贴本机剪贴板
        // POST /android/clipboard paste=true、设备档案 POST /android/configure、
        // 修改配置 POST /android/update——V3 无端点，v2/local 不显示）
        {
          icon: Database,
          label: t('host:screenshot.contextMenu.instanceMirror'),
          children: [
            { items: notV2([
              { icon: RefreshCw, label: t('host:screenshot.contextMenu.switchBackup'), onClick: () => { open.switchBackup(); closeMenu() }, v4Hide: true },
              { icon: ArrowUpCircle, label: t('host:screenshot.contextMenu.update'), onClick: () => { open.upgrade(android); closeMenu() }, v4Hide: true },
              { icon: MoveRight, label: t('host:screenshot.contextMenu.move'), onClick: () => { open.move(); closeMenu() }, v4Hide: true },
              { icon: Copy, label: t('host:screenshot.contextMenu.copy'), onClick: () => { open.copy(); closeMenu() }, v4Hide: true },
              { icon: Upload, label: t('host:screenshot.contextMenu.export'), onClick: () => { open.export(); closeMenu() }, v4Hide: true },
            ]) },
            { items: isV4 ? [
              { icon: ClipboardPaste, label: t('host:screenshot.contextMenu.pasteClipboard'), onClick: () => { open.paste(); closeMenu() } },
              { icon: IdCard, label: t('host:screenshot.contextMenu.deviceProfile'), onClick: () => { open.profile(); closeMenu() } },
              // 修改配置（V4 专属）：SDK 语义 applied on next start，全状态可提交（running 时下次开机生效）
              { icon: Settings2, label: t('host:screenshot.contextMenu.updateConfig'), onClick: () => { open.updateConfig(); closeMenu() } },
            ] : [] },
          ],
        },
        // 「机型与环境」子菜单（两个分组小标题）：原「镜像与备份」「设备配置」「网络」组的
        // v2 整组砍条件原样保留
        {
          icon: Smartphone,
          label: t('host:screenshot.contextMenu.modelEnv'),
          children: [
            {
              title: t('host:screenshot.contextMenu.hwSlot'),
              items: notV2([
                // 新机（切换机型）：壳子标记 v3-only（V2 Web 无此项）→ v2 砍
                { icon: Smartphone, label: t('host:screenshot.contextMenu.newMachine'), onClick: () => { open.switchModel(); closeMenu() }, v4Hide: true },
                { icon: MapPin, label: t('host:screenshot.contextMenu.gpsLocation'), onClick: () => { open.gps(); closeMenu() }, v4Hide: true },
                { icon: Vibrate, label: t('host:screenshot.contextMenu.shake'), onClick: () => { doSdk(t('host:actionBar.shake'), () => SdkApiService.Shake(id, android.name), id, android.indexNum, 'shake')(); closeMenu() }, v4Hide: true },
                // 自动吹一吹：合成吹气注入云机麦克风（依赖投屏播放器，未投屏时 toast 引导；tebox 不支持）
                { icon: Wind, label: t('host:screenshot.contextMenu.blow'), onClick: () => { void blowOnce(t, id, android.indexNum); closeMenu() }, v4Hide: true },
              ]),
            },
            {
              title: t('host:screenshot.contextMenu.certStream'),
              items: notV2([
                { icon: KeyRound, label: t('host:screenshot.contextMenu.googleCert'), onClick: () => { open.googleCert(); closeMenu() }, v4Hide: true },
                { icon: RadioTower, label: t('host:screenshot.contextMenu.setStream'), onClick: () => { open.stream(); closeMenu() }, v4Hide: true },
              ]),
            },
          ],
        },
        // 「网络与代理」子菜单（平铺）：VPC + S5 代理（S5 开/关合并为一个入口，2026-09-27
        // ——弹窗内查询状态并提供「关闭代理」）
        {
          icon: Network,
          label: t('host:screenshot.contextMenu.networkProxy'),
          children: [
            { items: [
              { icon: Network, label: t('host:screenshot.contextMenu.vpc'), onClick: () => { open.vpc(); closeMenu() }, v4Hide: true } as CardMenuItem,
              { icon: Shield, label: t('host:screenshot.contextMenu.s5Proxy'), onClick: () => { open.s5(); closeMenu() }, v4Hide: true } as CardMenuItem,
            ] },
          ],
        },
        // 「名称与标签」子菜单（平铺）：重命名（原快捷区第 3 项，v2 砍）+ 标签 + 备注
        {
          icon: Tags,
          label: t('host:screenshot.contextMenu.nameTags'),
          children: [
            { items: notV2([
              { icon: Pencil, label: t('host:screenshot.contextMenu.rename'), onClick: () => { open.rename(); closeMenu() }, v4Hide: true },
              // v4Hide：V4 无 tags 写入端点；v2Hide：V2 Web 无标签接口
              { icon: Tags, label: t('host:tags.setTags'), disabled: !canEditTags || !onEditTags, onClick: () => { const cx = contextMenu?.x ?? 0; const cy = contextMenu?.y ?? 0; closeMenu(); onEditTags?.(cx, cy, android) }, v4Hide: true, v2Hide: true },
              { icon: Pencil, label: t('host:deviceList.setNote'), onClick: () => { open.note(); closeMenu() } },
            ]) },
          ],
        },
        { icon: Info, label: t('host:screenshot.contextMenu.apiDetail'), onClick: () => { open.apiDetail(); closeMenu() } },
      ],
    },
    {
      danger: true,
      items: [
        { icon: AlertTriangle, label: t('host:screenshot.contextMenu.reset'), onClick: () => { open.reset(); closeMenu() } },
        { icon: Trash2, label: t('host:screenshot.contextMenu.delete'), onClick: () => { ask(t('host:confirm.deleteInstance.title'), t('host:confirm.deleteInstance.message'), doSdk(t('host:actionBar.delete'), () => SdkApiService.DeleteAndroid(id, android.name), id, android.indexNum, 'delete')); closeMenu() } },
      ],
    },
  ]
}
