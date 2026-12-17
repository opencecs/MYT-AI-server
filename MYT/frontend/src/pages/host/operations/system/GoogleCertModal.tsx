// Google 证书安装弹窗（选择文件后 base64 编码上传）。

import { useState } from 'react'
import { useTranslation } from 'react-i18next'
import * as SdkApiService from '../../../../../bindings/github.com/moyunteng/myt/services/sdkapi/sdkapiservicewrapper'
import { AndroidInfo } from '../../../../types/index'
import { getErrorMessage } from '../../../../utils/ui/error'
import { showToast } from '../../../../components/ui/Toast'
import Modal from '../../../../components/ui/Modal'
import { useDeployMode } from '../../../../hooks/ui/useDeployMode'
import { getDeviceId } from '../../../../utils/device/deviceId'

interface Props {
  android: AndroidInfo
  onClose: () => void
}

const labelCls = 'text-xs text-gray-500 mb-1 block'

/** 上传 Google 证书弹窗（Modal 壳收编；px-6 头尾/rounded-lg 卡片经 props 对齐原样式）。 */
function GoogleCertModal({ android, onClose }: Props) {
  const { t } = useTranslation()
  const { mode } = useDeployMode()
  const [fileName, setFileName] = useState('')
  const [base64, setBase64] = useState('')
  const [loading, setLoading] = useState(false)

  const handleFile = (e: React.ChangeEvent<HTMLInputElement>) => {
    const file = e.target.files?.[0]
    if (!file) return
    setFileName(file.name)
    const reader = new FileReader()
    reader.onload = () => {
      // reader.result 形如 "data:application/...;base64,XXXX"，取逗号后部分
      const result = String(reader.result || '')
      const idx = result.indexOf(',')
      setBase64(idx >= 0 ? result.slice(idx + 1) : result)
    }
    reader.readAsDataURL(file)
  }

  const handleUpload = async () => {
    if (!base64) { showToast(t('host:toast.googleCertSelectFile'), 'error'); return }
    setLoading(true)
    try {
      await SdkApiService.UploadGoogleCert(getDeviceId(android, mode), android.name, base64)
      showToast(t('host:toast.googleCertUploadSuccess'), 'success')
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
      contentClass="bg-white rounded-lg shadow-xl w-[420px]"
      bodyClass="px-6 py-4 space-y-3"
      titleClass="text-base font-semibold text-gray-800"
      title={t('host:googleCert.title')}
      footer={
        <>
          <button onClick={onClose} className="px-4 py-1.5 text-sm bg-gray-100 text-gray-700 rounded-lg hover:bg-gray-200">{t('button.cancel')}</button>
          <button onClick={handleUpload} disabled={loading || !base64}
            className="px-4 py-1.5 text-sm bg-blue-500 text-white rounded-lg hover:bg-blue-600 disabled:opacity-50">{loading ? t('host:googleCert.uploading') : t('host:googleCert.upload')}</button>
        </>
      }
    >
      <div>
        <label className={labelCls}>{t('host:googleCert.certFile')}</label>
        <input type="file" onChange={handleFile} className="block w-full text-xs text-gray-500 file:mr-3 file:py-1.5 file:px-3 file:rounded-lg file:border-0 file:bg-blue-50 file:text-blue-600 hover:file:bg-blue-100" />
      </div>
      {fileName && <p className="text-xs text-gray-400">{t('host:googleCert.selected', { fileName })}</p>}
    </Modal>
  )
}

export default GoogleCertModal
