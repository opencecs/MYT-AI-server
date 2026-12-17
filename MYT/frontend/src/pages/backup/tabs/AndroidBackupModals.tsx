// 安卓备份弹窗群（备份选择/恢复确认 + 数据 hooks）。

import { useState, useEffect, useRef } from 'react'
import { useTranslation } from 'react-i18next'
import * as SdkApiService from '../../../../bindings/github.com/moyunteng/myt/services/sdkapi/sdkapiservicewrapper'
import { AndroidInfo } from '../../../types/index'
import { showToast } from '../../../components/ui/Toast'
import ConfirmDialog from '../../../components/ui/ConfirmDialog'
import { getErrorMessage } from '../../../utils/ui/error'
import { cast } from '../../../utils/screencast/cast'
import { formatSize } from '../../../utils/ui/format'
import { useTaskQueue } from '../../../hooks/taskQueue/useTaskQueue'
import { useModalEnter } from '../../../hooks/ui/anim/useModalAnimation'
import { useAndroidNotes } from '../../../hooks/device/useNoteSync'
import { AndroidImportModal } from '../../../components/backup/AndroidImportModal'
import { File, Inbox, X, HardDrive, Cloud, RefreshCw, Download, Archive, AlertCircle } from 'lucide-react'

interface DeviceBackup { name: string; size: string; mtimestamp: number }
interface LocalBackup { name: string; size: number }

// --- 共享 UI 片段 ---

function ModeToggle({ tabMode, onChange }: { tabMode: 'device' | 'local'; onChange: (m: 'device' | 'local') => void }) {
  const { t } = useTranslation()
  return (
    <div className="flex items-center bg-gray-100 rounded-md p-0.5">
      <button onClick={() => onChange('device')}
        className={`flex items-center gap-1 text-xs px-2.5 py-1 rounded ${tabMode === 'device' ? 'bg-white text-blue-600 shadow-sm' : 'text-gray-500'}`}>
        <HardDrive size={12} />{t('backup:android.deviceMode')}
      </button>
      <button onClick={() => onChange('local')}
        className={`flex items-center gap-1 text-xs px-2.5 py-1 rounded ${tabMode === 'local' ? 'bg-white text-blue-600 shadow-sm' : 'text-gray-500'}`}>
        <Cloud size={12} />{t('backup:android.localMode')}
      </button>
    </div>
  )
}

/** 空列表占位提示。 */
function EmptyState() {
  const { t } = useTranslation()
  return <div className="flex flex-col items-center justify-center py-8 text-gray-300 gap-2"><Inbox size={28} /><span className="text-xs">{t('backup:android.empty')}</span></div>
}

/** 备份列表加载失败错误态（区别于「空列表」；文案复用现有 key，不新增语言包条目）。 */
function LoadErrorState({ message, onRetry }: { message: string; onRetry: () => void }) {
  const { t } = useTranslation()
  return (
    <div className="flex flex-col items-center justify-center py-8 gap-2">
      <div className="flex items-center gap-1.5 text-sm text-red-500">
        <AlertCircle size={16} /><span>{t('common:status.failed')}</span>
      </div>
      <span className="text-[11px] text-gray-400 max-w-[360px] truncate" title={message}>{message}</span>
      <button onClick={onRetry} className="text-xs text-blue-600 hover:text-blue-700 flex items-center gap-1 border border-blue-100 rounded px-2 py-1 hover:bg-blue-50">
        <RefreshCw size={12} />{t('button.refresh')}
      </button>
    </div>
  )
}

/** 设备端备份列表加载 hook（按当前设备拉取云机备份）。error 非空表示拉取失败（不再伪装空列表）。 */
function useDeviceBackups(deviceId: string) {
  const [backups, setBackups] = useState<DeviceBackup[]>([])
  const [error, setError] = useState<string | null>(null)
  const load = async () => {
    setError(null)
    try { setBackups(cast<DeviceBackup[]>(await SdkApiService.ListBackups(deviceId) || [])) } catch (e) {
      setBackups([])
      setError(String(e).replace(/^Error:\s*/, ''))
    }
  }
  useEffect(() => { load() }, [deviceId])
  return { backups, error, load }
}

/** 本机备份目录扫描 hook（列出已下载到本地的备份文件）。error 非空表示扫描失败。 */
function useLocalBackups() {
  const [backups, setBackups] = useState<LocalBackup[]>([])
  const [error, setError] = useState<string | null>(null)
  const load = async () => {
    setError(null)
    try { setBackups(cast<LocalBackup[]>(await SdkApiService.ListLocalBackupMachines() || [])) } catch (e) {
      setBackups([])
      setError(String(e).replace(/^Error:\s*/, ''))
    }
  }
  useEffect(() => { load() }, [])
  return { backups, error, load }
}

const fmtBackupSize = (b: DeviceBackup | LocalBackup) => formatSize(typeof b.size === 'string' ? parseInt(b.size) || 0 : b.size)

// --- 导出确认弹窗（内部有设备/本地切换） ---
export function ExportConfirmModal({ android, onConfirm, onClose }: {
  android: AndroidInfo
  onConfirm: (mode: 'device' | 'local', exportName: string) => void
  onClose: () => void
}) {
  const { t } = useTranslation()
  const { notes } = useAndroidNotes()
  const [tabMode, setTabMode] = useState<'device' | 'local'>('device')
  const [exportName, setExportName] = useState('')
  const rootRef = useRef<HTMLDivElement>(null)
  useModalEnter(rootRef)
  const confirm = () => {
    // 设备端约定 exportName 不含 .tar.gz 后缀，用户误带后缀时剔除
    onConfirm(tabMode, exportName.trim().replace(/\.tar\.gz$/i, ''))
  }
  return (
    <div className="fixed inset-0 bg-black/30 backdrop-blur-sm flex items-center justify-center z-50 modal-overlay" ref={rootRef} onClick={onClose}>
      <div className="bg-white rounded-2xl shadow-xl w-[360px] modal-content" onClick={e => e.stopPropagation()}>
        <div className="px-5 py-4 border-b border-gray-100"><h2 className="text-base font-semibold text-gray-800">{t('backup:android.exportTitle')}</h2></div>
        <div className="p-5 space-y-3">
          <div className="flex items-center gap-2 text-sm text-gray-700"><File size={15} className="text-gray-400 shrink-0" /><span className="truncate">{notes[android.id] || android.name}</span></div>
          <ModeToggle tabMode={tabMode} onChange={setTabMode} />
          <div>
            <label className="text-xs text-gray-500">{t('backup:android.exportNameLabel')}</label>
            <input type="text" value={exportName} onChange={e => setExportName(e.target.value)}
              placeholder={t('backup:android.exportNamePlaceholder')}
              className="w-full text-xs px-3 py-1.5 bg-gray-50 border border-gray-200 rounded-lg mt-1 focus:outline-none focus:border-blue-400 placeholder:text-gray-300" />
          </div>
          <p className="text-xs text-gray-400 leading-relaxed">{tabMode === 'local' ? t('backup:android.exportLocalHint') : t('backup:android.exportDeviceHint')}</p>
        </div>
        <div className="flex justify-end gap-2 px-5 py-3 border-t border-gray-50">
          <button onClick={onClose} className="px-4 py-2 text-sm text-gray-600 bg-gray-50 rounded-full hover:bg-gray-100 transition-colors">{t('button.cancel')}</button>
          <button onClick={confirm} className="px-4 py-2 text-sm text-white bg-blue-500 rounded-full hover:bg-blue-600 transition-colors">{t('button.confirm')}</button>
        </div>
      </div>
    </div>
  )
}

// --- 导入弹窗（复用统一 AndroidImportModal：支持设备备份 + 本地文件自选上传 + 常驻导入类型选择） ---
export function ImportModal({ slot, deviceId, onConfirmDevice, onConfirmLocal, onClose }: {
  slot: number; deviceId: string
  onConfirmDevice: (name: string, newName: string, start: boolean, keepMac: boolean, androidType: string) => void
  onConfirmLocal: (target: string, displayName: string, newName: string, start: boolean, keepMac: boolean, androidType: string) => void
  onClose: () => void
}) {
  return (
    <AndroidImportModal
      deviceId={deviceId}
      slot={slot}
      mode="import"
      defaultSource="device"
      onConfirm={p => {
        if (p.source === 'device') {
          onConfirmDevice(p.target, p.newName, p.start, p.keepMac, p.androidType)
        } else {
          onConfirmLocal(p.target, p.displayName, p.newName, p.start, p.keepMac, p.androidType)
        }
      }}
      onClose={onClose}
    />
  )
}

// --- 切换备份弹窗（复用统一 AndroidImportModal，start=true 固定） ---
export function SwitchBackupModal({ slot, deviceId, onConfirmDevice, onConfirmLocal, onClose }: {
  slot: number; deviceId: string
  onConfirmDevice: (name: string, newName: string, keepMac: boolean, androidType: string) => void
  onConfirmLocal: (target: string, displayName: string, newName: string, keepMac: boolean, androidType: string) => void
  onClose: () => void
}) {
  return (
    <AndroidImportModal
      deviceId={deviceId}
      slot={slot}
      mode="switch"
      defaultSource="device"
      onConfirm={p => {
        if (p.source === 'device') {
          onConfirmDevice(p.target, p.newName, p.keepMac, p.androidType)
        } else {
          onConfirmLocal(p.target, p.displayName, p.newName, p.keepMac, p.androidType)
        }
      }}
      onClose={onClose}
    />
  )
}

// --- 备份列表弹窗（内部有设备/本地切换） ---
export function BackupListModal({ deviceId, onClose }: { deviceId: string; onClose: () => void }) {
  const { t } = useTranslation()
  const [tabMode, setTabMode] = useState<'device' | 'local'>('device')
  const { backups: deviceBackups, error: deviceErr, load: loadDevice } = useDeviceBackups(deviceId)
  const { backups: localBackups, error: localErr, load: loadLocal } = useLocalBackups()
  const [downloadTarget, setDownloadTarget] = useState<DeviceBackup | null>(null)
  const [downloading, setDownloading] = useState('')
  // 删除二次确认目标（备份文件名）：删除不可恢复，与项目删除类操作惯例一致
  const [deleteTarget, setDeleteTarget] = useState<string | null>(null)
  const { addTask, updateTask } = useTaskQueue()
  const rootRef = useRef<HTMLDivElement>(null)
  useModalEnter(rootRef)

  const handleDownload = async (backup: DeviceBackup, deleteAfter: boolean) => {
    const taskId = await addTask({ type: 'exportAndroid', deviceIps: [deviceId], total: 1, machineName: backup.name })
    updateTask(taskId, { status: 'running', startTime: Date.now(), exportStage: 'downloading' })
    setDownloading(backup.name); setDownloadTarget(null)
    try {
      const localPath = await SdkApiService.DownloadBackup(deviceId, backup.name, deleteAfter, taskId)
      updateTask(taskId, { status: 'completed', progress: 100, completed: 1, exportStage: 'done', savedPath: localPath || '' })
      showToast(t('backup:android.downloadSuccess'), 'success'); loadDevice()
    } catch (err) {
      updateTask(taskId, { status: 'failed', error: getErrorMessage(err), endTime: Date.now() })
      showToast(getErrorMessage(err), 'error')
    } finally { setDownloading('') }
  }

  const handleDelete = async (name: string) => {
    try { await SdkApiService.DeleteBackup(deviceId, name); showToast(t('backup:android.deleteSuccess'), 'success'); loadDevice() }
    catch (err) { showToast(getErrorMessage(err), 'error') }
  }

  return (
    <div className="fixed inset-0 bg-black/30 backdrop-blur-sm flex items-center justify-center z-50 modal-overlay" ref={rootRef} onClick={onClose}>
      <div className="bg-white rounded-2xl shadow-xl w-[460px] max-h-[70vh] flex flex-col modal-content" onClick={e => e.stopPropagation()}>
        <div className="flex items-center justify-between px-5 py-4 border-b border-gray-100">
          <h2 className="text-base font-semibold text-gray-800">{t('backup:android.backupList')}</h2>
          <button onClick={onClose} className="text-gray-300 hover:text-gray-500 transition-colors"><X size={18} /></button>
        </div>
        <div className="px-4 pt-3 pb-2"><ModeToggle tabMode={tabMode} onChange={setTabMode} /></div>
        <div className="flex-1 overflow-y-auto p-4 space-y-1.5">
          {tabMode === 'device' ? (
            deviceErr ? <LoadErrorState message={deviceErr} onRetry={loadDevice} /> : deviceBackups.length === 0 ? <EmptyState /> : deviceBackups.map(b => (
              <div key={b.name} className="flex items-center gap-2.5 px-3 py-2.5 rounded-xl hover:bg-gray-50 transition-colors group">
                <File size={16} className="text-gray-300 shrink-0" />
                <div className="min-w-0 flex-1">
                  <span className="text-sm text-gray-700 truncate block">{b.name}</span>
                  <span className="text-xs text-gray-400">{fmtBackupSize(b)}{b.mtimestamp > 0 && ' · ' + new Date(b.mtimestamp * 1000).toLocaleString()}</span>
                </div>
                <div className="flex items-center gap-1 shrink-0 opacity-0 group-hover:opacity-100 transition-opacity">
                  <button onClick={() => setDownloadTarget(b)} disabled={downloading === b.name}
                    className="w-7 h-7 flex items-center justify-center text-gray-400 hover:text-blue-500 hover:bg-blue-50 rounded-full transition-colors disabled:opacity-50" title={t('backup:android.download')}>
                    {downloading === b.name ? <RefreshCw size={14} className="animate-spin" /> : <Download size={14} />}
                  </button>
                  <button onClick={() => setDeleteTarget(b.name)}
                    className="w-7 h-7 flex items-center justify-center text-gray-400 hover:text-red-500 hover:bg-red-50 rounded-full transition-colors" title={t('backup:android.delete')}>
                    <Archive size={14} />
                  </button>
                </div>
              </div>
            ))
          ) : (
            localErr ? <LoadErrorState message={localErr} onRetry={loadLocal} /> : localBackups.length === 0 ? <EmptyState /> : localBackups.map(b => (
              <div key={b.name} className="flex items-center gap-2.5 px-3 py-2.5 rounded-xl hover:bg-gray-50 transition-colors">
                <File size={16} className="text-gray-300 shrink-0" />
                <span className="text-sm text-gray-700 truncate flex-1">{b.name}</span>
                <span className="text-xs text-gray-400 shrink-0">{fmtBackupSize(b)}</span>
              </div>
            ))
          )}
        </div>
        {downloadTarget && (
          <DownloadConfirmModal name={downloadTarget.name} onConfirm={(del) => handleDownload(downloadTarget, del)} onClose={() => setDownloadTarget(null)} />
        )}
        {/* 删除二次确认：与批量移除设备/删除云机同款 ConfirmDialog（portal 到 body，z-[60]） */}
        {deleteTarget && (
          <ConfirmDialog
            title={t('backup:android.deleteConfirmTitle')}
            message={t('backup:android.deleteConfirmMessage', { name: deleteTarget })}
            confirmLabel={t('backup:android.delete')}
            onConfirm={() => { handleDelete(deleteTarget); setDeleteTarget(null) }}
            onCancel={() => setDeleteTarget(null)}
          />
        )}
      </div>
    </div>
  )
}

// --- 下载确认弹窗 ---
function DownloadConfirmModal({ name, onConfirm, onClose }: { name: string; onConfirm: (deleteAfter: boolean) => void; onClose: () => void }) {
  const { t } = useTranslation()
  const rootRef = useRef<HTMLDivElement>(null)
  useModalEnter(rootRef)
  return (
    <div className="fixed inset-0 bg-black/30 backdrop-blur-sm flex items-center justify-center z-[60] modal-overlay" ref={rootRef} onClick={onClose}>
      <div className="bg-white rounded-2xl shadow-xl w-[360px] modal-content" onClick={e => e.stopPropagation()}>
        <div className="px-5 py-4 border-b border-gray-100"><h2 className="text-base font-semibold text-gray-800">{t('backup:android.downloadTitle')}</h2></div>
        <div className="p-5 space-y-3">
          <div className="flex items-center gap-2 text-sm text-gray-700"><File size={15} className="text-gray-400 shrink-0" /><span className="truncate">{name}</span></div>
          <p className="text-xs text-gray-400 leading-relaxed">{t('backup:android.deleteAfterDownloadHint')}</p>
        </div>
        <div className="flex justify-end gap-2 px-5 py-3 border-t border-gray-50">
          <button onClick={onClose} className="px-4 py-2 text-sm text-gray-600 bg-gray-50 rounded-full hover:bg-gray-100 transition-colors">{t('button.cancel')}</button>
          <button onClick={() => onConfirm(true)} className="px-4 py-2 text-sm text-white bg-red-500 rounded-full hover:bg-red-600 transition-colors">{t('backup:android.downloadAndDelete')}</button>
          <button onClick={() => onConfirm(false)} className="px-4 py-2 text-sm text-white bg-blue-500 rounded-full hover:bg-blue-600 transition-colors">{t('backup:android.downloadOnly')}</button>
        </div>
      </div>
    </div>
  )
}