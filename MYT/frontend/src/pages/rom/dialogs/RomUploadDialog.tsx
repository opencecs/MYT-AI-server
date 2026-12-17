import { useCallback, useRef, useState } from 'react'
import { useTranslation } from 'react-i18next'
import { Dialogs } from '@wailsio/runtime'
import { FileUp, X } from 'lucide-react'
import { useModalEnter } from '../../../hooks/ui/anim/useModalAnimation'
import { showToast } from '../../../components/ui/Toast'
import Select from '../../../components/ui/Select'
import { IMAGE_FILE_NAMES, isValidVariantName } from '../romShared'
import { useTaskQueue } from '../../../hooks/taskQueue/useTaskQueue'

interface Props {
  host: string
  /** 预填变体名（列表行点「上传」时带入）；空 = 新建变体 */
  initialVariant?: string
  onClose: () => void
  /** 任务提交后回调（页面据此关闭弹窗；进度/终态在任务面板 + RomPage 级消费） */
  onDone: () => void
}

/**
 * ROM 上传弹窗（POST /image/upload/:variant，multipart 字段名 file）——任务队列化：
 *
 * 队列化后本组件退化为表单提交：提交 romUpload 任务（后端执行上传，互斥/取消
 * 语义保留在 v4RomUploadCancels 表），进度经 task:updated → deviceProgress 回流
 * 到任务面板，终态（toast/已装记录/刷新）在 RomPage 级 useRomTaskCompletion 消费
 * ——原 rom:upload-progress 组件级事件监听与弹窗内取消按钮随之移除。
 *
 * 服务端支持 zip 包（一次上传三件套）与单个 img（需显式指定文件名），按文件后缀
 * 自动判断。文件路径由系统文件对话框选取（Wails Dialogs.OpenFile 返回本地绝对
 * 路径），Go 侧流式读文件上传，不经前端内存。
 */
export default function RomUploadDialog({ host, initialVariant, onClose, onDone }: Props) {
  const { t } = useTranslation()
  const rootRef = useRef<HTMLDivElement>(null)
  useModalEnter(rootRef)
  const { addTask, openPanel } = useTaskQueue()

  const [variant, setVariant] = useState(initialVariant ?? '')
  const [filePath, setFilePath] = useState('')
  const [filename, setFilename] = useState<string>(IMAGE_FILE_NAMES[0])
  const [submitting, setSubmitting] = useState(false)

  const isZip = filePath.toLowerCase().endsWith('.zip')

  const pickFile = useCallback(async () => {
    try {
      const picked = await Dialogs.OpenFile({
        Title: t('rom:upload.pickTitle'),
        CanChooseFiles: true,
        CanChooseDirectories: false,
        Filters: [
          { DisplayName: t('rom:upload.filterImage'), Pattern: '*.zip;*.img' },
          { DisplayName: 'ZIP', Pattern: '*.zip' },
          { DisplayName: 'IMG', Pattern: '*.img' },
        ],
      })
      const path = Array.isArray(picked) ? picked[0] : picked
      if (path) {
        setFilePath(path)
        // 单个 img 时按文件名自动选中对应的三件套项（减少误选）
        const base = path.split(/[\\/]/).pop() ?? ''
        if ((IMAGE_FILE_NAMES as readonly string[]).includes(base)) setFilename(base)
      }
    } catch {
      /* 用户取消：忽略 */
    }
  }, [t])

  const submit = useCallback(async () => {
    if (submitting) return
    const name = variant.trim()
    if (!isValidVariantName(name)) {
      showToast(t('rom:upload.invalidVariant'), 'error')
      return
    }
    if (!filePath) {
      showToast(t('rom:upload.noFile'), 'error')
      return
    }
    setSubmitting(true)
    try {
      const taskId = await addTask({
        type: 'romUpload',
        targets: [{ deviceIp: host, host, variant: name, filePath, filename: isZip ? '' : filename }],
        deviceIps: host ? [host] : [],
        total: 1,
      })
      showToast(t('rom:upload.taskQueued'), 'success')
      openPanel(taskId)
      onDone()
      onClose()
    } catch (e) {
      showToast(t('rom:upload.taskSubmitFailed', { message: String(e) }), 'error')
    } finally {
      setSubmitting(false)
    }
  }, [submitting, variant, filePath, isZip, filename, host, t, onDone, onClose, addTask, openPanel])

  const fieldCls = 'w-full rounded-md border border-gray-300 bg-white px-2.5 py-1.5 text-sm text-gray-700 outline-none placeholder:text-gray-400 focus:border-blue-400 disabled:bg-gray-50 disabled:text-gray-400'

  return (
    <div
      className="fixed inset-0 bg-black/30 flex items-center justify-center z-50 modal-overlay"
      ref={rootRef}
      role="dialog"
      aria-modal="true"
      onKeyDown={e => { if (e.key === 'Escape' && !submitting) onClose() }}
    >
      <div className="bg-white rounded-lg shadow-xl w-[480px] max-w-[calc(100vw-32px)] flex flex-col modal-content" onClick={e => e.stopPropagation()}>
        <div className="flex items-center px-5 pt-4 pb-3 border-b border-gray-100">
          <h3 className="text-sm font-semibold text-gray-800">{t('rom:upload.title')}</h3>
          <button
            onClick={onClose}
            className="ml-auto text-gray-400 hover:text-gray-600 cursor-pointer"
            aria-label={t('button.cancel')}
          >
            <X size={16} />
          </button>
        </div>

        <div className="px-5 py-4 flex flex-col gap-3">
          <div className="text-[11px] text-gray-400">{t('rom:upload.targetHost', { host })}</div>

          <label className="flex flex-col gap-1">
            <span className="text-xs text-gray-500">{t('rom:upload.variant')}</span>
            <input
              className={fieldCls}
              value={variant}
              onChange={e => setVariant(e.target.value)}
              placeholder={t('rom:upload.variantPlaceholder')}
              autoFocus={!initialVariant}
            />
            <span className="text-[10px] text-gray-400">{t('rom:upload.variantHint')}</span>
          </label>

          <label className="flex flex-col gap-1">
            <span className="text-xs text-gray-500">{t('rom:upload.file')}</span>
            <div className="flex items-center gap-2">
              <input
                className={`${fieldCls} flex-1 font-mono text-[11px]`}
                value={filePath}
                readOnly
                placeholder={t('rom:upload.filePlaceholder')}
              />
              <button
                onClick={pickFile}
                className="flex items-center gap-1 px-2.5 py-1.5 text-xs bg-gray-100 rounded hover:bg-gray-200 text-gray-700 cursor-pointer shrink-0"
              >
                <FileUp size={12} />
                {t('rom:upload.browse')}
              </button>
            </div>
            <span className="text-[10px] text-gray-400">{t('rom:upload.fileHint')}</span>
          </label>

          {/* zip 包一次上传三件套；单个 img 需指定是哪一件 */}
          {filePath && !isZip && (
            <label className="flex flex-col gap-1">
              <span className="text-xs text-gray-500">{t('rom:upload.filename')}</span>
              <Select
                value={filename}
                onChange={setFilename}
                options={IMAGE_FILE_NAMES.map(n => ({ value: n, label: n }))}
                buttonClassName="h-8"
              />
            </label>
          )}
        </div>

        <div className="flex justify-end gap-2 px-5 pb-4">
          <button
            onClick={onClose}
            className="px-3 py-1.5 text-xs bg-gray-100 rounded hover:bg-gray-200 text-gray-700 cursor-pointer"
          >
            {t('button.cancel')}
          </button>
          <button
            onClick={submit}
            disabled={submitting}
            className="flex items-center gap-1 px-3 py-1.5 text-xs bg-blue-500 rounded hover:bg-blue-600 text-white disabled:opacity-50 cursor-pointer"
          >
            {t('rom:upload.submit')}
          </button>
        </div>
      </div>
    </div>
  )
}
