// 设备维护操作菜单 hook（重启/清理/格式化等弹窗编排）。

import { useState, type ReactNode } from 'react'
import { useDeployMode } from '../ui/useDeployMode'
import { getDeviceId } from '../../utils/device/deviceId'
import { useSdkUpgradeConfirm } from '../sdk/useSdkUpgradeConfirm'
import RebootDeviceDialog from '../../components/device/RebootDeviceDialog'
import ConfirmDialog from '../../components/ui/ConfirmDialog'
import { MaintenanceModal } from '../../pages/maintenance/MaintenanceModal'
import { useTranslation } from 'react-i18next'
import type { DeviceState } from '../../types/index'
import type { ModalType } from '../../pages/maintenance/maintenanceTypes'

type OpsModalType = Exclude<ModalType, 'cache' | null>

/**
 * 设备右键「维护类」操作统一状态：重启 / 魔云互联 / 镜像清理 / 日志清理 / 格式化 /
 * SDK 升级 / tebox 插件 / 删除设备。调用方把返回的 callbacks 传给 DeviceContextMenu，
 * dialogs 挂在页面末尾。
 *
 * 删除链路：onDeleteDevice 记确认目标 → ConfirmDialog 确认 → onDeleteDeviceConfirmed
 * （调用方注入，调 Go DeleteDevice + 刷新列表）。
 */
export function useDeviceOpsMenu(onDeleteDeviceConfirmed?: (device: DeviceState) => void) {
  const { mode } = useDeployMode()
  const { t } = useTranslation()
  const { requestUpgrade, upgradeDialog } = useSdkUpgradeConfirm()
  const [rebootTarget, setRebootTarget] = useState<DeviceState | null>(null)
  const [ops, setOps] = useState<{ device: DeviceState; type: OpsModalType } | null>(null)
  // 删除设备确认弹窗目标（菜单点击只记目标，确认后才真正删除）
  const [deleteTarget, setDeleteTarget] = useState<DeviceState | null>(null)

  const open = (type: OpsModalType) => (device: DeviceState) => setOps({ device, type })

  // SDK 升级：公共 hook 统一处理 SdkCheckUpgrade → 确认弹窗（含版本说明）→
  // 提交（v2 走 SubmitSdkInstallTask，local/public 走 addTask sdkUpgrade）
  const onSdkUpgrade = (device: DeviceState) => { void requestUpgrade(device.ip) }

  // tebox 插件弹窗（单设备：安装/状态/卸载均在弹窗内，local/v2 模式，DeviceContextMenu 控制显隐）
  const onTeboxPlugin = (device: DeviceState) => setOps({ device, type: 'tebox' })

  const dialogs: ReactNode = (
    <>
      <RebootDeviceDialog device={rebootTarget} onClose={() => setRebootTarget(null)} />
      {ops && (
        <MaintenanceModal
          type={ops.type}
          // v2 模式 getDeviceId 返回的是序列号，SSH 链路需要真实 IP；local 保持 getDeviceId
          deviceIP={mode === 'v2' ? ops.device.ip : (getDeviceId(ops.device, mode) || ops.device.ip)}
          hostIP={ops.device.ip}
          androidName=""
          logMode="device"
          onClose={() => setOps(null)}
        />
      )}
      {deleteTarget && onDeleteDeviceConfirmed && (
        <ConfirmDialog
          title={t('host:deviceList.confirmDeleteTitle')}
          message={t('host:deviceList.confirmDeleteMessage', { ip: deleteTarget.ip || deleteTarget.device_id })}
          confirmLabel={t('button.delete')}
          onConfirm={() => { onDeleteDeviceConfirmed(deleteTarget); setDeleteTarget(null) }}
          onCancel={() => setDeleteTarget(null)}
        />
      )}
      {upgradeDialog}
    </>
  )

  return {
    onRebootDevice: setRebootTarget,
    onMytPanel: open('mytPanel'),
    onTunnel: open('tunnel'),
    onVpnTunnel: open('vpn'),
    onDockerCleanup: open('docker'),
    onLogCleanup: open('log'),
    onFormatDisk: open('formatDisk'),
    onSdkUpgrade,
    sdkUpgradeV2: mode === 'v2',
    onTeboxPlugin,
    onDeleteDevice: setDeleteTarget,
    dialogs,
  }
}
