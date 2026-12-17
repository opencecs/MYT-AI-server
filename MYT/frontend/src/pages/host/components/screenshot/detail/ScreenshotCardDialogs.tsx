import { AndroidInfo, SlotExpiry, DeviceState, MirrorItem } from '../../../../../types/index'
import ScreenCastModal from '../../../screencast/ScreenCastModal'
import SetStreamModal from '../../../screencast/SetStreamModal'
import MoveModal from '../../../operations/data/move/MoveModal'
import ExportModal from '../../../operations/data/ExportModal'
import UpdateImageModal from '../../../create/updateImage/UpdateImageModal'
import TerminalModal from '../../../terminal/TerminalModal'
import VpcModal from '../../../vpc/VpcModal'
import FileManagerModal from '../../../terminal/FileManagerModal'
import BatchUploadModal from '../../../operations/data/BatchUploadModal'
import SwitchModelSingleModal from '../../../operations/model/single/SwitchModelSingleModal'
import RenameModal from '../../../operations/system/RenameModal'
import SwitchAndroidModal from '../../../operations/system/SwitchAndroidModal'
import SwitchBackupModal from '../../../operations/model/SwitchBackupModal'
import ResetModal from '../../../operations/system/ResetModal'
import S5ProxyModal from '../../../operations/network/S5ProxyModal'
import GpsModal from '../../../operations/network/GpsModal'
import DeviceProfileModal from '../../../operations/profile/DeviceProfileModal'
import UpdateConfigModal from '../../../operations/config/UpdateConfigModal'
import GoogleCertModal from '../../../operations/system/GoogleCertModal'
import ApiDetailModal from '../../../diagnose/ApiDetailModal'
import CopyModal from '../../../operations/data/CopyModal'
import { containerDisplayName } from '../../../../../utils/device/containerName'
import AndroidNoteModal from './cards/AndroidNoteModal'

/** 各弹窗的目标状态与 setter（由 ScreenshotCard 主文件持有并传入） */
export interface CardDialogTargets {
  castTarget: { ip: string; slot: number } | null
  setCastTarget: (v: { ip: string; slot: number } | null) => void
  moveTarget: boolean; setMoveTarget: (v: boolean) => void
  exportTarget: boolean; setExportTarget: (v: boolean) => void
  upgradeTarget: AndroidInfo | null; setUpgradeTarget: (v: AndroidInfo | null) => void
  terminalTarget: boolean; setTerminalTarget: (v: boolean) => void
  switchModelTarget: boolean; setSwitchModelTarget: (v: boolean) => void
  vpcTarget: boolean; setVpcTarget: (v: boolean) => void
  fileManagerTarget: boolean; setFileManagerTarget: (v: boolean) => void
  uploadTarget: boolean; setUploadTarget: (v: boolean) => void
  apiDetailTarget: boolean; setApiDetailTarget: (v: boolean) => void
  copyTarget: boolean; setCopyTarget: (v: boolean) => void
  streamTarget: boolean; setStreamTarget: (v: boolean) => void
  renameTarget: boolean; setRenameTarget: (v: boolean) => void
  switchAndroidTarget: boolean; setSwitchAndroidTarget: (v: boolean) => void
  switchBackupTarget: boolean; setSwitchBackupTarget: (v: boolean) => void
  resetTarget: boolean; setResetTarget: (v: boolean) => void
  s5Target: boolean; setS5Target: (v: boolean) => void
  gpsTarget: boolean; setGpsTarget: (v: boolean) => void
  profileTarget: boolean; setProfileTarget: (v: boolean) => void
  updateConfigTarget: boolean; setUpdateConfigTarget: (v: boolean) => void
  googleCertTarget: boolean; setGoogleCertTarget: (v: boolean) => void
  noteTarget: boolean; setNoteTarget: (v: boolean) => void
  /** 切换新机中的本地标记 setter（弹窗 onSwitched 回调消费） */
  setSwitchingModel: (v: boolean) => void
}

interface Props extends CardDialogTargets {
  android: AndroidInfo
  allAndroids: AndroidInfo[]
  deviceId: string
  deviceIP: string
  deviceInfo: DeviceState | undefined
  devices: DeviceState[]
  slotExpiry: SlotExpiry[]
  mirrors: MirrorItem[]
  isV4: boolean
  v2Mode: boolean
  /** V4 投屏身份（android.id 拆分结果） */
  v4Backend: string
  v4InstanceID: string
  note: string
  isPortrait: boolean
  orientation: 'portrait' | 'landscape'
  /** useConfirm 的 ask（确认对话框，ResetModal 等消费） */
  ask: (title: string, message: string, onConfirm: () => void) => void
  saveNote: (id: string, value: string) => Promise<void>
}

/**
 * 截图卡片的弹窗群（从 ScreenshotCard.tsx 拆出）：
 * 投屏/移动/导出/复制/更新镜像/终端/切换机型/VPC/文件管理/批量上传/API 详情/
 * 设流/重命名/切换实例/切换备份/重置/S5/GPS/设备档案/修改配置/Google 证书/备注。
 * 纯渲染层：所有交互数据经 props 传入，行为与原内联实现逐行等价。
 */
export function ScreenshotCardDialogs(p: Props) {
  return (
    <>
      {p.castTarget && (
        <ScreenCastModal
          deviceIP={p.castTarget.ip} slot={p.castTarget.slot}
          orientation={p.orientation}
          v4Backend={p.v4Backend} v4InstanceID={p.v4InstanceID} v4Title={p.note || containerDisplayName(p.android.name, p.android.deviceId, p.android.indexNum)}
          onClose={() => p.setCastTarget(null)}
        />
      )}
      {p.moveTarget && <MoveModal deviceIP={p.deviceIP} deviceID={p.deviceId} android={p.android} slotExpiry={p.slotExpiry} androids={p.allAndroids} devices={p.devices} displayName={p.note || p.android.name} onClose={() => p.setMoveTarget(false)} />}
      {p.exportTarget && <ExportModal deviceIP={p.deviceIP} androidName={p.android.name} onClose={() => p.setExportTarget(false)} />}
      {p.copyTarget && <CopyModal deviceIP={p.deviceIP} deviceID={p.deviceId} android={p.android} slotExpiry={p.slotExpiry} androids={p.allAndroids} onClose={() => p.setCopyTarget(false)} />}
      {p.upgradeTarget && p.deviceInfo && <UpdateImageModal device={p.deviceInfo} android={p.upgradeTarget} onClose={() => p.setUpgradeTarget(null)} onUpdated={() => p.setUpgradeTarget(null)} />}
      {p.terminalTarget && (
        <TerminalModal deviceIP={p.deviceIP} containerName={p.android.name} displayName={p.note || p.android.name}
          isV2={p.v2Mode} isV4={p.isV4} onClose={() => p.setTerminalTarget(false)} />
      )}
      {p.switchModelTarget && <SwitchModelSingleModal android={p.android} mirrors={p.mirrors} onClose={() => p.setSwitchModelTarget(false)} onSwitched={() => p.setSwitchingModel(true)} />}
      {p.vpcTarget && <VpcModal deviceIP={p.deviceIP} androidName={p.android.name} displayName={p.note || p.android.name} androids={p.allAndroids} onClose={() => p.setVpcTarget(false)} />}
      {p.fileManagerTarget && <FileManagerModal deviceIP={p.deviceIP} androidName={p.android.name} displayName={p.note || p.android.name} onClose={() => p.setFileManagerTarget(false)} />}
      {p.uploadTarget && <BatchUploadModal selectedAndroids={[p.android]} notes={{ [p.android.id]: p.note }} onClose={() => p.setUploadTarget(false)} />}
      {p.apiDetailTarget && <ApiDetailModal android={p.android} deviceIP={p.deviceIP} onClose={() => p.setApiDetailTarget(false)} />}
      {p.streamTarget && <SetStreamModal deviceIP={p.deviceIP} android={p.android} onClose={() => p.setStreamTarget(false)} />}
      {p.renameTarget && <RenameModal android={p.android} onClose={() => p.setRenameTarget(false)} />}
      {p.switchAndroidTarget && (
        <SwitchAndroidModal
          androids={p.allAndroids.filter(a => a.indexNum === p.android.indexNum && a.deviceId === p.android.deviceId)}
          slot={p.android.indexNum}
          onClose={() => p.setSwitchAndroidTarget(false)}
        />
      )}
      {p.switchBackupTarget && <SwitchBackupModal android={p.android} onClose={() => p.setSwitchBackupTarget(false)} />}
      {p.resetTarget && <ResetModal android={p.android} ask={p.ask} onClose={() => p.setResetTarget(false)} />}
      {p.s5Target && <S5ProxyModal android={p.android} onClose={() => p.setS5Target(false)} />}
      {p.gpsTarget && <GpsModal android={p.android} onClose={() => p.setGpsTarget(false)} />}
      {p.profileTarget && <DeviceProfileModal android={p.android} onClose={() => p.setProfileTarget(false)} />}
      {p.updateConfigTarget && <UpdateConfigModal android={p.android} onClose={() => p.setUpdateConfigTarget(false)} />}
      {p.googleCertTarget && <GoogleCertModal android={p.android} onClose={() => p.setGoogleCertTarget(false)} />}
      {p.noteTarget && <AndroidNoteModal android={p.android} note={p.note} onSave={p.saveNote} onClose={() => p.setNoteTarget(false)} />}
    </>
  )
}
