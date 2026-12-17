
// useSlotTargets（detail）：hook文件。
import { useState } from 'react'
import { AndroidInfo } from '../../../../../types/index'

/**
 * 坑位表的弹窗目标状态集（从 SlotView.tsx 拆出）：
 * 每类弹窗一个 target state + onClose 闭包映射（SlotDialogs 消费）。
 * 纯状态聚合，无逻辑；命名与原实现一致。
 */
export function useSlotTargets() {
  const [importTarget, setImportTarget] = useState<number | null>(null)
  // 右键/操作菜单 + 单机弹窗目标
  const [menuAndroid, setMenuAndroid] = useState<{ android: AndroidInfo; x: number; y: number } | null>(null)
  const [castTarget, setCastTarget] = useState<{ ip: string; slot: number } | null>(null)
  const [moveTarget, setMoveTarget] = useState<AndroidInfo | null>(null)
  const [exportTarget, setExportTarget] = useState<AndroidInfo | null>(null)
  const [copyTarget, setCopyTarget] = useState<AndroidInfo | null>(null)
  const [upgradeTarget, setUpgradeTarget] = useState<AndroidInfo | null>(null)
  const [terminalTarget, setTerminalTarget] = useState<AndroidInfo | null>(null)
  const [switchModelTarget, setSwitchModelTarget] = useState<AndroidInfo | null>(null)
  const [vpcTarget, setVpcTarget] = useState<AndroidInfo | null>(null)
  const [fileManagerTarget, setFileManagerTarget] = useState<AndroidInfo | null>(null)
  const [uploadTarget, setUploadTarget] = useState<AndroidInfo | null>(null)
  const [apiDetailTarget, setApiDetailTarget] = useState<AndroidInfo | null>(null)
  const [streamTarget, setStreamTarget] = useState<AndroidInfo | null>(null)
  const [renameTarget, setRenameTarget] = useState<AndroidInfo | null>(null)
  const [switchBackupTarget, setSwitchBackupTarget] = useState<AndroidInfo | null>(null)
  const [resetTarget, setResetTarget] = useState<AndroidInfo | null>(null)
  const [s5Target, setS5Target] = useState<AndroidInfo | null>(null)
  const [gpsTarget, setGpsTarget] = useState<AndroidInfo | null>(null)
  const [googleCertTarget, setGoogleCertTarget] = useState<AndroidInfo | null>(null)
  // V4 专属：设备档案弹窗（POST /android/configure，与卡片右键 DeviceProfileModal 同款）
  const [profileTarget, setProfileTarget] = useState<AndroidInfo | null>(null)
  // V4 专属：修改配置弹窗（POST /android/update，仅停止态实例；入口置灰校验 + Go 侧状态兜底）
  const [updateConfigTarget, setUpdateConfigTarget] = useState<AndroidInfo | null>(null)
  // 标签编辑浮层目标（容器 + 触发坐标）
  const [tagEditor, setTagEditor] = useState<{ android: AndroidInfo; x: number; y: number } | null>(null)
  // 备注弹窗目标（右键「设置备注」入口，AndroidNoteModal）
  const [noteTarget, setNoteTarget] = useState<AndroidInfo | null>(null)

  // SlotDialogs 的 onClose 映射（与原内联对象逐项一致）
  const dialogClosers = {
    cast: () => setCastTarget(null),
    move: () => setMoveTarget(null),
    exportA: () => setExportTarget(null),
    copy: () => setCopyTarget(null),
    upgrade: () => setUpgradeTarget(null),
    terminal: () => setTerminalTarget(null),
    switchModel: () => setSwitchModelTarget(null),
    vpc: () => setVpcTarget(null),
    fileManager: () => setFileManagerTarget(null),
    uploadFile: () => setUploadTarget(null),
    apiDetail: () => setApiDetailTarget(null),
    stream: () => setStreamTarget(null),
    rename: () => setRenameTarget(null),
    switchBackup: () => setSwitchBackupTarget(null),
    reset: () => setResetTarget(null),
    s5: () => setS5Target(null),
    gps: () => setGpsTarget(null),
    googleCert: () => setGoogleCertTarget(null),
    profile: () => setProfileTarget(null),
    updateConfig: () => setUpdateConfigTarget(null),
  }

  return {
    importTarget, setImportTarget,
    menuAndroid, setMenuAndroid,
    castTarget, setCastTarget,
    moveTarget, setMoveTarget,
    exportTarget, setExportTarget,
    copyTarget, setCopyTarget,
    upgradeTarget, setUpgradeTarget,
    terminalTarget, setTerminalTarget,
    switchModelTarget, setSwitchModelTarget,
    vpcTarget, setVpcTarget,
    fileManagerTarget, setFileManagerTarget,
    uploadTarget, setUploadTarget,
    apiDetailTarget, setApiDetailTarget,
    streamTarget, setStreamTarget,
    renameTarget, setRenameTarget,
    switchBackupTarget, setSwitchBackupTarget,
    resetTarget, setResetTarget,
    s5Target, setS5Target,
    gpsTarget, setGpsTarget,
    googleCertTarget, setGoogleCertTarget,
    profileTarget, setProfileTarget,
    updateConfigTarget, setUpdateConfigTarget,
    tagEditor, setTagEditor, noteTarget, setNoteTarget,
    dialogClosers,
  }
}

export type SlotTargets = ReturnType<typeof useSlotTargets>
