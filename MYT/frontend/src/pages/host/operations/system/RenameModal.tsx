// 容器重命名弹窗（保留容器名前缀，只替换后面的用户可读部分）。

import { useState } from 'react'
import { useTranslation } from 'react-i18next'
import * as SdkApiService from '../../../../../bindings/github.com/moyunteng/myt/services/sdkapi/sdkapiservicewrapper'
import { AndroidInfo } from '../../../../types/index'
import { getErrorMessage } from '../../../../utils/ui/error'
import { showToast } from '../../../../components/ui/Toast'
import Modal from '../../../../components/ui/Modal'
import { useDeployMode } from '../../../../hooks/ui/useDeployMode'
import { getDeviceId } from '../../../../utils/device/deviceId'
import { splitContainerName } from '../../../../utils/device/containerName'

interface Props {
  android: AndroidInfo
  onClose: () => void
  onRenamed?: (newName: string) => void
}

const inputCls = 'w-full bg-gray-50 text-sm px-3 py-1.5 rounded-lg border border-gray-200 focus:border-blue-400 focus:outline-none'

/** 重命名云机弹窗（Modal 壳收编；px-6 头尾/rounded-lg 卡片经 props 对齐原样式）。 */
function RenameModal({ android, onClose, onRenamed }: Props) {
  const { t } = useTranslation()
  const { mode } = useDeployMode()
  const [prefix] = splitContainerName(android.name)
  const [newName, setNewName] = useState('')
  const [loading, setLoading] = useState(false)

  const isValid = !!newName.trim()

  const handleRename = async () => {
    if (!isValid) return
    setLoading(true)
    try {
      const finalName = prefix + newName.trim()
      await SdkApiService.RenameAndroid(getDeviceId(android, mode), android.name, finalName)
      showToast(t('host:toast.renameSuccess'), 'success')
      onRenamed?.(finalName)
      onClose()
    } catch (err) {
      showToast(getErrorMessage(err), 'error')
    } finally {
      setLoading(false)
    }
  }

  return (
    <Modal
      onClose={onClose}
      contentClass="bg-white rounded-lg shadow-xl w-[400px]"
      bodyClass="px-6 py-4 space-y-2"
      titleClass="text-base font-semibold text-gray-800"
      title={t('host:rename.title')}
      footer={
        <>
          <button onClick={onClose} className="px-4 py-1.5 text-sm bg-gray-100 text-gray-700 rounded-lg hover:bg-gray-200">{t('button.cancel')}</button>
          <button onClick={handleRename} disabled={!isValid || loading}
            className="px-4 py-1.5 text-sm bg-blue-500 text-white rounded-lg hover:bg-blue-600 disabled:opacity-50"
          >{loading ? t('host:rename.renaming') : t('button.confirm')}</button>
        </>
      }
    >
        <label className="text-xs text-gray-500">{t('host:rename.oldName')}</label>
        <input type="text" value={android.name} disabled className={inputCls + ' opacity-60'} />
        <label className="text-xs text-gray-500">{t('host:rename.newName')}</label>
        <input
          type="text" value={newName} onChange={e => setNewName(e.target.value)} autoFocus
          placeholder={t('host:rename.newNamePlaceholder')} className={inputCls}
          onKeyDown={e => { if (e.key === 'Enter') handleRename() }}
        />
        {prefix && <p className="text-xs text-gray-400">{t('host:rename.keepPrefix', { prefix })}</p>}
    </Modal>
  )
}

export default RenameModal
