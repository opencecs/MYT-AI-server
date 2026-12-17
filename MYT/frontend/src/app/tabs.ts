// 导航 Tab 清单与各部署模式的可见性规则（唯一来源）。

import type { TabId } from '../hooks/ui/useNavigation'
import type { DeployMode } from '../hooks/ui/useDeployMode'
import { Monitor, Bot, RadioTower, Disc, CreditCard, Globe, Smartphone, Server, HardDrive, Archive, Cpu, type LucideIcon } from 'lucide-react'

export const tabs: { id: TabId; label: string; icon: LucideIcon; beta?: boolean }[] = [
  // maintenance = 主机（设备维护：截图/坑位模式）；host = 云机（实例墙）。
  // 默认 Tab = maintenance（见 AppContent 的 useState）——因此 maintenance 必须排在 host 前面。
  { id: 'maintenance', label: 'nav.maintenance', icon: Server },
  // host = 云机：各部署模式共用同一套页面（设备侧栏 + 工具条 + 卡片/列表视图），
  // 数据源由 useHostManagement / useHostEvents 按模式切换（V4 走 v4ws + 8088 REST）
  { id: 'host', label: 'nav.host', icon: Monitor },
  // rom = ROM/镜像管理，v4(tebox) 专属（2026-11-23 用户拍板：本机镜像走 8088、
  // 在线通道也是 tebox release 体系，非 v4 模式隐藏，见 tabVisible）
  { id: 'rom', label: 'nav.rom', icon: Disc },
  { id: 'backup', label: 'nav.backup', icon: Archive },
  // firmware = 固件管理（r1q 设备）：2026-11-30 用户拍板暂时全模式隐藏（版本
  // 查看/下载一起不可见）——仅改 tabVisible，本条目与 FirmwarePage 挂载保留，
  // 恢复时改回各模式分支即可
  { id: 'firmware', label: 'nav.firmware', icon: Cpu },
  { id: 'agent', label: 'nav.agent', icon: Bot },
  { id: 'stream', label: 'nav.stream', icon: RadioTower },
  { id: 'mirror', label: 'nav.mirror', icon: Disc },
  { id: 'payment', label: 'nav.payment', icon: CreditCard },
  { id: 'vpc', label: 'nav.vpc', icon: Globe },
  { id: 'model', label: 'nav.model', icon: Smartphone },
  { id: 'diskless', label: 'nav.diskless', icon: HardDrive },
]

/**
 * Tab 可见性（唯一来源，导航渲染与模式回落 effect 共用）：
 * - v4（tebox）：白名单显示（云机 + ROM；固件 2026-11-30 用户拍板全模式隐藏）；
 * - v2：白名单显示（云机/主机维护/镜像/授权/VPC；固件同上隐藏）——v2 设备端
 *   8000 自带与 V3 同构的 /mytVpc/*（v2route 反向白名单直连透传），VPC 全功能可用；
 * - diskless：公网模式隐藏；firmware 全模式隐藏（2026-11-30 用户拍板，恢复时
 *   改回对应分支）
 */
export function tabVisible(id: TabId, mode: DeployMode): boolean {
  // rom 是 v4(tebox) 专属功能（本机镜像走 tobox_player 8088，在线通道也是 tebox
  // release 体系）——非 v4 模式隐藏（用户拍板 2026-11-23，纠正此前误放开）。
  // firmware 全模式隐藏（用户拍板 2026-11-30，恢复时改回对应分支）。
  if (mode !== 'v4') return id === 'rom' || id === 'firmware' ? false
    : mode === 'v2'
      ? id === 'host' || id === 'maintenance' || id === 'mirror' || id === 'payment' || id === 'vpc'
      : !(id === 'diskless' && mode === 'public')
  // firmware 暂时全模式隐藏（用户拍板 2026-11-30，原 2026-11-23 放开已回退）；
  // 页面走 Go 固件服务（无模式分支），设备列表按机型白名单自过滤。
  return id === 'host' || id === 'rom'
}
