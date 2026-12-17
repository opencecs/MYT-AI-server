import { Pencil, Info, RotateCw, Monitor, Trash2, ClipboardList, HardDrive, Globe, ShieldCheck, ArrowUpCircle, Boxes } from 'lucide-react'
import { useTranslation } from 'react-i18next'
import { DeviceState } from '../../types/index'

/** DeviceMenuItems 的入参（从 DeviceContextMenu.tsx 拆出，避免长参数表） */
export interface DeviceMenuItemsProps {
  device: DeviceState | undefined
  note?: string
  v2: boolean
  v4: boolean
  mode: string
  sdkUpgradeV2?: boolean
  itemCls: string
  onClose: () => void
  onSetNote: (device: DeviceState) => void
  onDeviceInfo: (device: DeviceState) => void
  onRebootDevice?: (device: DeviceState) => void
  onMytPanel?: (device: DeviceState) => void
  onTunnel?: (device: DeviceState) => void
  onVpnTunnel?: (device: DeviceState) => void
  onDockerCleanup?: (device: DeviceState) => void
  onLogCleanup?: (device: DeviceState) => void
  onFormatDisk?: (device: DeviceState) => void
  onSdkUpgrade?: (device: DeviceState) => void
  onTeboxPlugin?: (device: DeviceState) => void
  onDeleteDevice?: (device: DeviceState) => void
}

/**
 * 设备右键菜单的「设备操作」段（设置备注/设备信息/维护操作/SDK 升级/tebox 插件/
 * 删除设备）。分组段（flyout）留在 DeviceContextMenu 主文件。
 * 渲染与条件与原内联实现逐行等价。
 */
export function DeviceMenuItems(p: DeviceMenuItemsProps) {
  const { t } = useTranslation()
  const { device, itemCls, onClose } = p
  return (
    <>
      {/* 设置备注 */}
      <button className={itemCls} onClick={() => { if (device) p.onSetNote(device); onClose() }} title={p.note || undefined}>
        <Pencil size={14} className="shrink-0" />
        <span className="truncate">{t('groupcontrol:contextMenu.setNote')}</span>
        {p.note && <span className="ml-auto text-[10px] text-gray-400 truncate max-w-14 shrink-0" title={p.note}>{p.note}</span>}
      </button>
      {/* 设备信息 */}
      <button className={itemCls} onClick={() => { if (device) p.onDeviceInfo(device); onClose() }}>
        <Info size={14} className="shrink-0" />
        <span className="truncate">{t('groupcontrol:contextMenu.deviceInfo')}</span>
      </button>
      {/* 维护操作：仅在线 ARM 主机；确认/弹窗由调用方处理。v2 魔云互联已并入
          SSH 链路（2026-09-22），入口与其他模式一致 */}
      {device?.state === 0 && (p.onRebootDevice || p.onMytPanel || p.onTunnel || p.onDockerCleanup || p.onLogCleanup || p.onFormatDisk) && (
        <div className="border-t border-gray-100 my-1" />
      )}
      {p.onRebootDevice && device?.state === 0 && (
        <button className={itemCls} onClick={() => { p.onRebootDevice!(device!); onClose() }}>
          <RotateCw size={14} className="shrink-0" />
          <span className="truncate">{t('maintenance:rebootDevice')}</span>
        </button>
      )}
      {p.onMytPanel && device?.state === 0 && (
        <button className={itemCls} onClick={() => { p.onMytPanel!(device!); onClose() }}>
          <Monitor size={14} className="shrink-0" />
          <span className="truncate">{t('maintenance:mytPanel')}</span>
        </button>
      )}
      {p.onTunnel && !p.v2 && !p.v4 && device?.state === 0 && (
        <button className={itemCls} onClick={() => { p.onTunnel!(device!); onClose() }}>
          <Globe size={14} className="shrink-0" />
          <span className="truncate">{t('maintenance:penetration.title')}</span>
        </button>
      )}
      {p.onVpnTunnel && !p.v2 && !p.v4 && device?.state === 0 && (
        <button className={itemCls} onClick={() => { p.onVpnTunnel!(device!); onClose() }}>
          <ShieldCheck size={14} className="shrink-0" />
          <span className="truncate">{t('maintenance:vpnTunnel.title')}</span>
        </button>
      )}
      {p.onDockerCleanup && !p.v2 && device?.state === 0 && (
        <button className={itemCls} onClick={() => { p.onDockerCleanup!(device!); onClose() }}>
          <Trash2 size={14} className="shrink-0" />
          <span className="truncate">{t('maintenance:dockerCleanup')}</span>
        </button>
      )}
      {p.onLogCleanup && !p.v2 && device?.state === 0 && (
        <button className={itemCls} onClick={() => { p.onLogCleanup!(device!); onClose() }}>
          <ClipboardList size={14} className="shrink-0" />
          <span className="truncate">{t('maintenance:logCleanup')}</span>
        </button>
      )}
      {p.onFormatDisk && !p.v2 && device?.state === 0 && (
        <button className={`${itemCls} text-red-500 hover:bg-red-50 hover:text-red-600`} onClick={() => { p.onFormatDisk!(device!); onClose() }}>
          <HardDrive size={14} className="shrink-0" />
          <span className="truncate">{t('maintenance:formatDisk')}</span>
        </button>
      )}
      {/* SDK 升级：仅在线设备（离线升级无意义）；v2 明确标为「更新 V2 SDK (8000)」，与 81 超级 SDK 区分 */}
      {p.onSdkUpgrade && device?.state === 0 && (
        <button className={itemCls} onClick={() => { p.onSdkUpgrade!(device!); onClose() }}>
          <ArrowUpCircle size={14} className="shrink-0" />
          <span className="truncate">{p.sdkUpgradeV2 ? '更新 V2 SDK (8000)' : t('maintenance:devicePwd.sdkUpgrade')}</span>
        </button>
      )}
      {/* tebox 插件（local/v2 模式 + 在线设备）：单设备弹窗（安装/状态/卸载）；v2 SSH 凭据同套 user/myt */}
      {p.onTeboxPlugin && (p.mode === 'local' || p.v2) && device?.state === 0 && (
        <button className={itemCls} onClick={() => { if (device) { p.onTeboxPlugin!(device); onClose() } }}>
          <Boxes size={14} className="shrink-0" />
          <span className="truncate">{t('maintenance:tebox.menuItem')}</span>
        </button>
      )}
      {/* 删除设备（所有模式 + 离线设备也可删；确认弹窗由调用方处理） */}
      {p.onDeleteDevice && device && (
        <>
          <div className="border-t border-gray-100 my-1" />
          <button className={`${itemCls} text-red-500 hover:bg-red-50 hover:text-red-600`} onClick={() => { p.onDeleteDevice!(device); onClose() }}>
            <Trash2 size={14} className="shrink-0" />
            <span className="truncate">{t('host:deviceList.deleteDevice')}</span>
          </button>
        </>
      )}
    </>
  )
}
