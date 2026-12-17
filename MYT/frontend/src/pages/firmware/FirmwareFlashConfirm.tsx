import { useTranslation } from 'react-i18next'
import ConfirmDialog from '../../components/ui/ConfirmDialog'
import type { DeviceState } from '../../types/index'
import type { FirmwareItem } from '../../api/firmwareApi'

/** 确认弹窗单台条目：跨模式设备在批量列表里逐台红字警示 */
export interface FlashConfirmDevice {
  device: DeviceState
  deviceGen: string
  crossMode: boolean
}

/**
 * 刷写确认弹窗：确认 → FirmwarePage.handleFlashConfirm 提交 SubmitFlashTask
 * （firmwareFlash 任务，全走任务队列，设备重启生效）。
 *
 * 单台：跨模式刷写（targetGen ≠ deviceGen，v2↔v3 双向）追加红字警示（清空主机
 * 全部数据，云机容器按新环境重建）；确认强度与删除操作一致（普通 ConfirmDialog）。
 *
 * 批量（任务队列化后多台并发提交）：正文按台列出，跨模式台逐台独立红字警示
 * （混杂场景必要——单台警示文案放一条会让用户漏看某台是跨模式）。
 */
export default function FirmwareFlashConfirm({
  devices,
  fw,
  targetGen,
  open,
  onClose,
  onConfirm,
}: {
  devices: FlashConfirmDevice[]
  fw: FirmwareItem | null
  targetGen: string
  open: boolean
  onClose: () => void
  onConfirm: () => void
}) {
  const { t } = useTranslation('firmware')
  if (!open || !fw || devices.length === 0) return null

  const hasCross = devices.some(d => d.crossMode)
  const message = [
    t('confirm.batchHeader', { count: devices.length, version: fw.version, targetGen: targetGen.toUpperCase() }),
    ...devices.map(d => d.crossMode
      ? t('confirm.batchCrossItem', {
          device: d.device.device_name || d.device.ip,
          targetGen: targetGen.toUpperCase(),
          deviceGen: (d.deviceGen || '?').toUpperCase(),
        })
      : t('confirm.batchItem', {
          device: d.device.device_name || d.device.ip,
          deviceGen: (d.deviceGen || '?').toUpperCase(),
        })),
    hasCross ? t('confirm.batchCrossWarning') : '',
    t('confirm.batchFooter'),
  ].filter(Boolean).join('\n')

  return (
    <ConfirmDialog
      title={t('confirm.title')}
      message={message}
      confirmLabel={t('panel.flash')}
      onConfirm={() => {
        onClose()
        onConfirm()
      }}
      onCancel={onClose}
    />
  )
}
