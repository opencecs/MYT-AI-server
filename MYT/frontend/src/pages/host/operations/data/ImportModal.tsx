// 坑位导入安卓弹窗（主机列表/坑位视图入口），复用统一的 AndroidImportModal。

import { useTranslation } from 'react-i18next'
import * as SdkApiService from '../../../../../bindings/github.com/moyunteng/myt/services/sdkapi/sdkapiservicewrapper'
import { showToast } from '../../../../components/ui/Toast'
import { getErrorMessage } from '../../../../utils/ui/error'
import { useTaskQueue } from '../../../../hooks/taskQueue/useTaskQueue'
import { AndroidImportModal, type AndroidImportPayload } from '../../../../components/backup/AndroidImportModal'

interface Props {
  deviceIP: string
  slotIndex: number
  onClose: () => void
}

/** 坑位导入安卓弹窗：支持任意本地文件选择上传、默认目录快选与设备备份导入。 */
function ImportModal({ deviceIP, slotIndex, onClose }: Props) {
  const { t } = useTranslation()
  const { addTask, updateTask, openPanel } = useTaskQueue()

  const handleConfirm = async (p: AndroidImportPayload) => {
    const taskId = await addTask({
      type: 'importAndroid',
      deviceIps: [deviceIP],
      total: 1,
      machineName: p.displayName,
      slotIndex,
    })
    updateTask(taskId, { status: 'running', startTime: Date.now() })
    onClose()
    openPanel(taskId)
    try {
      if (p.source === 'device') {
        await SdkApiService.ImportAndroidWithType(deviceIP, p.target, slotIndex, p.newName, p.start, p.keepMac, p.androidType, taskId)
      } else {
        await SdkApiService.ImportAndroidFromFileWithType(deviceIP, p.target, slotIndex, p.newName, p.start, p.keepMac, p.androidType, taskId)
      }
      updateTask(taskId, { status: 'completed', completed: 1, progress: 100 })
      showToast(t('host:toast.importComplete'), 'success')
    } catch (err) {
      const msg = getErrorMessage(err)
      updateTask(taskId, {
        status: 'failed',
        failed: 1,
        error: msg,
        failedTargets: [{ deviceIp: deviceIP, machineName: p.displayName, slot: slotIndex, error: msg }],
      })
      showToast(t('host:toast.importFailed'), 'error')
    }
  }

  return (
    <AndroidImportModal
      deviceId={deviceIP}
      slot={slotIndex}
      mode="import"
      defaultSource="local"
      onConfirm={handleConfirm}
      onClose={onClose}
    />
  )
}

export default ImportModal
