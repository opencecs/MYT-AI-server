// 恢复/切换备份弹窗（主机页卡片与坑位右键入口），复用统一的 AndroidImportModal。

import { useState } from 'react'
import { useTranslation } from 'react-i18next'
import * as SdkApiService from '../../../../../bindings/github.com/moyunteng/myt/services/sdkapi/sdkapiservicewrapper'
import { AndroidInfo } from '../../../../types/index'
import { getErrorMessage } from '../../../../utils/ui/error'
import { showToast } from '../../../../components/ui/Toast'
import { useTaskQueue } from '../../../../hooks/taskQueue/useTaskQueue'
import { useDeployMode } from '../../../../hooks/ui/useDeployMode'
import { useAndroidNotes } from '../../../../hooks/device/useNoteSync'
import { getDeviceId } from '../../../../utils/device/deviceId'
import { AndroidImportModal, type AndroidImportPayload } from '../../../../components/backup/AndroidImportModal'

interface Props {
  android: AndroidInfo
  onClose: () => void
  onSwitched?: () => void
}

/** 恢复备份：支持设备备份与本地文件（任意文件上传 / 默认备份目录），导入到当前坑位并开机。 */
function SwitchBackupModal({ android, onClose, onSwitched }: Props) {
  const { t } = useTranslation()
  const { notes } = useAndroidNotes()
  const { mode } = useDeployMode()
  const deviceId = getDeviceId(android, mode)
  const [submitting, setSubmitting] = useState(false)
  const { addTask, updateTask, openPanel } = useTaskQueue()

  const handleConfirm = async (p: AndroidImportPayload) => {
    setSubmitting(true)
    const taskId = await addTask({
      type: 'importAndroid',
      deviceIps: [deviceId],
      total: 1,
      machineName: p.displayName,
      slotIndex: android.indexNum,
    })
    updateTask(taskId, { status: 'running', startTime: Date.now() })
    onClose()
    openPanel(taskId)
    try {
      if (p.source === 'device') {
        await SdkApiService.ImportAndroidWithType(deviceId, p.target, android.indexNum, p.newName, true, p.keepMac, p.androidType, taskId)
      } else {
        await SdkApiService.ImportAndroidFromFileWithType(deviceId, p.target, android.indexNum, p.newName, true, p.keepMac, p.androidType, taskId)
      }
      updateTask(taskId, { status: 'completed', progress: 100, completed: 1 })
      showToast(t('host:toast.switchBackupSuccess'), 'success')
      onSwitched?.()
    } catch (err) {
      const msg = getErrorMessage(err)
      updateTask(taskId, {
        status: 'failed',
        failed: 1,
        error: msg,
        failedTargets: [{ deviceIp: deviceId, machineName: p.displayName, slot: android.indexNum, error: msg }],
        endTime: Date.now(),
      })
      showToast(msg, 'error')
    } finally {
      setSubmitting(false)
    }
  }

  return (
    <AndroidImportModal
      deviceId={deviceId}
      slot={android.indexNum}
      mode="switch"
      defaultSource="device"
      subtitle={notes[android.id] || android.name}
      submitting={submitting}
      onConfirm={handleConfirm}
      onClose={onClose}
    />
  )
}

export default SwitchBackupModal
