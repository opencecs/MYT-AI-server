import { useCallback, useEffect, useMemo, useRef, useState } from 'react'
import { useTranslation } from 'react-i18next'
import {
  AlertCircle,
  Check,
  FileArchive,
  FolderOpen,
  FolderUp,
  HardDrive,
  Inbox,
  RefreshCw,
  Search,
  Upload,
  X,
} from 'lucide-react'
import * as SdkApiService from '../../../bindings/github.com/moyunteng/myt/services/sdkapi/sdkapiservicewrapper'
import { useModalEnter, animateModalOut } from '../../hooks/ui/anim/useModalAnimation'
import { showToast } from '../ui/Toast'
import { getErrorMessage } from '../../utils/ui/error'
import { cast } from '../../utils/screencast/cast'
import { formatSize } from '../../utils/ui/format'
import { ImportTypeSelector, toApiAndroidType, type ImportAndroidType } from './ImportTypeSelector'

interface DeviceBackup {
  name: string
  size: string
  mtimestamp: number
}

interface LocalBackup {
  name: string
  size: number
}

interface PickedFile {
  path: string
  name: string
  size: number
  detectedType?: string
}

export interface AndroidImportPayload {
  source: 'device' | 'local'
  /** 设备备份为文件名；本地自选文件为绝对路径，默认目录备份为名称 */
  target: string
  /** 任务队列与 UI 展示用名称 */
  displayName: string
  newName: string
  start: boolean
  keepMac: boolean
  /** ""（自动）| "V2"（容器）| "V3"（模拟器） */
  androidType: string
}

interface Props {
  deviceId: string
  slot: number
  /** import = 导入安卓到坑位；switch = 恢复/切换备份（start 固定为 true） */
  mode?: 'import' | 'switch'
  /** 默认选中的来源 Tab */
  defaultSource?: 'device' | 'local'
  /** 可选副标题（如当前云机名称） */
  subtitle?: string
  /** 提交中状态（外部控制时可用） */
  submitting?: boolean
  onConfirm: (payload: AndroidImportPayload) => void | Promise<void>
  onClose: () => void
}

const fmtBackupSize = (b: DeviceBackup | LocalBackup) =>
  formatSize(typeof b.size === 'string' ? parseInt(b.size, 10) || 0 : b.size)

/**
 * 统一的安卓云机导入 / 恢复备份弹窗（全客户端 5 处入口共用）：
 * - 支持「本地文件（直接浏览电脑任意路径上传 + 默认备份目录快选）」与「设备备份」双来源切换；
 * - 「导入类型（自动识别 / 容器 / 模拟器）」与表单参数区常驻展示，无需先点中文件才出现；
 * - 统一圆角、间距、色阶与交互反馈。
 */
export function AndroidImportModal({
  deviceId,
  slot,
  mode = 'import',
  defaultSource = 'local',
  subtitle,
  submitting = false,
  onConfirm,
  onClose,
}: Props) {
  const { t } = useTranslation()
  const rootRef = useRef<HTMLDivElement>(null)
  const closingRef = useRef(false)
  useModalEnter(rootRef)

  const [tabMode, setTabMode] = useState<'local' | 'device'>(defaultSource)
  const [deviceBackups, setDeviceBackups] = useState<DeviceBackup[]>([])
  const [deviceLoading, setDeviceLoading] = useState(false)
  const [deviceErr, setDeviceErr] = useState<string | null>(null)
  const [localBackups, setLocalBackups] = useState<LocalBackup[]>([])
  const [localLoading, setLocalLoading] = useState(false)
  const [localErr, setLocalErr] = useState<string | null>(null)

  const [selectedName, setSelectedName] = useState('')
  const [pickedFile, setPickedFile] = useState<PickedFile | null>(null)
  const [picking, setPicking] = useState(false)
  const [search, setSearch] = useState('')

  const [importType, setImportType] = useState<ImportAndroidType>('auto')
  const [newName, setNewName] = useState('')
  const [start, setStart] = useState(true)
  const [keepMac, setKeepMac] = useState(false)

  const requestClose = useCallback(() => {
    if (closingRef.current) return
    closingRef.current = true
    animateModalOut(rootRef.current, () => {
      closingRef.current = false
      onClose()
    })
  }, [onClose])

  const loadDevice = useCallback(async () => {
    setDeviceLoading(true)
    setDeviceErr(null)
    try {
      setDeviceBackups(cast<DeviceBackup[]>(await SdkApiService.ListBackups(deviceId) || []))
    } catch (e) {
      setDeviceBackups([])
      setDeviceErr(String(e).replace(/^Error:\s*/, ''))
    } finally {
      setDeviceLoading(false)
    }
  }, [deviceId])

  const loadLocal = useCallback(async () => {
    setLocalLoading(true)
    setLocalErr(null)
    try {
      setLocalBackups(cast<LocalBackup[]>(await SdkApiService.ListLocalBackupMachines() || []))
    } catch (e) {
      setLocalBackups([])
      setLocalErr(String(e).replace(/^Error:\s*/, ''))
    } finally {
      setLocalLoading(false)
    }
  }, [])

  useEffect(() => {
    loadDevice()
    loadLocal()
  }, [loadDevice, loadLocal])

  const switchTab = (next: 'local' | 'device') => {
    if (next === tabMode) return
    setTabMode(next)
    setSelectedName('')
    setSearch('')
    setImportType('auto')
  }

  const handlePickLocalFile = async () => {
    if (picking) return
    setPicking(true)
    try {
      const picked = await SdkApiService.SelectLocalBackupFile()
      if (picked && picked.path) {
        setPickedFile({
          path: picked.path,
          name: picked.name,
          size: picked.size,
          detectedType: picked.detectedType,
        })
        setSelectedName('')
        setImportType('auto')
      }
    } catch (e) {
      const msg = getErrorMessage(e)
      if (!/cancel/i.test(msg)) {
        showToast(msg, 'error')
      }
    } finally {
      setPicking(false)
    }
  }

  const handleOpenDir = async () => {
    try {
      await SdkApiService.OpenBackupDirectory()
    } catch (e: unknown) {
      showToast(getErrorMessage(e) || t('host:toast.openDirFailed'), 'error')
    }
  }

  const kw = search.trim().toLowerCase()
  const filteredLocal = useMemo(
    () => (kw ? localBackups.filter(b => b.name.toLowerCase().includes(kw)) : localBackups),
    [localBackups, kw]
  )
  const filteredDevice = useMemo(
    () => (kw ? deviceBackups.filter(b => b.name.toLowerCase().includes(kw)) : deviceBackups),
    [deviceBackups, kw]
  )

  const activeTarget = tabMode === 'local' ? (pickedFile?.path || selectedName) : selectedName
  const activeDisplayName = tabMode === 'local' ? (pickedFile?.name || selectedName) : selectedName
  const canSubmit = Boolean(activeTarget) && !submitting

  const handleSubmit = () => {
    if (!canSubmit) return
    onConfirm({
      source: tabMode,
      target: activeTarget,
      displayName: activeDisplayName,
      newName: newName.trim(),
      start: mode === 'switch' ? true : start,
      keepMac,
      androidType: toApiAndroidType(importType),
    })
  }

  const titleText = mode === 'switch'
    ? t('host:switchBackup.title', { defaultValue: '恢复备份' })
    : t('host:slotView.importAndroid', { defaultValue: '导入安卓' })
  const confirmLabel = submitting
    ? t('status.loading')
    : mode === 'switch'
      ? t('host:switchBackup.confirmSwitch', { defaultValue: '确认恢复' })
      : t('host:import.import', { defaultValue: '开始导入' })

  return (
    <div
      ref={rootRef}
      onClick={requestClose}
      className="fixed inset-0 z-50 flex items-center justify-center bg-black/30 backdrop-blur-[2px] modal-overlay"
    >
      <div
        role="dialog"
        aria-modal="true"
        onClick={e => e.stopPropagation()}
        className="bg-white rounded-[16px] shadow-[0_0_0_1px_rgba(15,23,42,0.06),0_20px_56px_-12px_rgba(15,23,42,0.25)] w-[490px] max-w-[calc(100vw-32px)] max-h-[85vh] flex flex-col modal-content overflow-hidden"
      >
        {/* 头部 */}
        <div className="px-5 py-4 border-b border-[#f0f2f5] flex items-center justify-between gap-3 shrink-0">
          <div className="min-w-0">
            <div className="flex items-center gap-2">
              <h2 className="text-[15.5px] font-semibold text-[#111827] leading-tight">{titleText}</h2>
              <span className="text-[11px] font-medium px-2 py-0.5 rounded-full bg-[#eaf3ff] text-[#1677ff] shrink-0">
                坑位 #{slot}
              </span>
            </div>
            {subtitle && (
              <p className="text-[12px] text-[#8c95a4] mt-0.5 truncate" title={subtitle}>{subtitle}</p>
            )}
          </div>
          <button
            type="button"
            onClick={requestClose}
            aria-label={t('button.close')}
            className="w-7 h-7 flex items-center justify-center rounded-lg text-[#6b7280] hover:text-[#111827] hover:bg-[#f3f4f6] cursor-pointer transition-colors shrink-0"
          >
            <X size={16} />
          </button>
        </div>

        {/* 来源切换 + 快捷操作 */}
        <div className="px-5 pt-3.5 pb-2.5 flex items-center justify-between gap-3 shrink-0">
          <div className="inline-flex items-center bg-[#f3f4f6] p-[3px] rounded-[10px]">
            <button
              type="button"
              onClick={() => switchTab('local')}
              className={`flex items-center gap-1.5 px-3 py-1.5 text-[12.5px] rounded-[7px] transition-all cursor-pointer ${
                tabMode === 'local'
                  ? 'bg-white text-[#1677ff] font-medium shadow-[0_1px_2px_rgba(0,0,0,0.06)]'
                  : 'text-[#6b7280] hover:text-[#374151]'
              }`}
            >
              <FolderUp size={13.5} />
              <span>{t('backup:android.localMode', { defaultValue: '本地备份' })}</span>
            </button>
            <button
              type="button"
              onClick={() => switchTab('device')}
              className={`flex items-center gap-1.5 px-3 py-1.5 text-[12.5px] rounded-[7px] transition-all cursor-pointer ${
                tabMode === 'device'
                  ? 'bg-white text-[#1677ff] font-medium shadow-[0_1px_2px_rgba(0,0,0,0.06)]'
                  : 'text-[#6b7280] hover:text-[#374151]'
              }`}
            >
              <HardDrive size={13.5} />
              <span>{t('backup:android.deviceMode', { defaultValue: '设备备份' })}</span>
            </button>
          </div>

          <div className="flex items-center gap-1.5">
            {tabMode === 'local' && (
              <button
                type="button"
                onClick={handleOpenDir}
                className="h-7 px-2.5 inline-flex items-center gap-1 text-[12px] text-[#6b7280] hover:text-[#111827] hover:bg-[#f3f4f6] rounded-lg transition-colors cursor-pointer"
                title={t('button.openDirectory')}
              >
                <FolderOpen size={13} />
                <span>{t('button.openDirectory')}</span>
              </button>
            )}
            <button
              type="button"
              onClick={tabMode === 'local' ? loadLocal : loadDevice}
              disabled={tabMode === 'local' ? localLoading : deviceLoading}
              className="w-7 h-7 flex items-center justify-center rounded-lg text-[#6b7280] hover:text-[#1677ff] hover:bg-[#f3f4f6] transition-colors cursor-pointer disabled:opacity-40"
              title={t('button.refresh')}
            >
              <RefreshCw size={13.5} className={(tabMode === 'local' ? localLoading : deviceLoading) ? 'animate-spin' : ''} />
            </button>
          </div>
        </div>

        {/* 主体内容区 */}
        <div className="px-5 pb-4 space-y-3.5 flex-1 overflow-y-auto scrollbar-thin min-h-0">
          {tabMode === 'local' ? (
            <div className="space-y-3">
              {/* 直接选择本地任意文件上传 */}
              {pickedFile ? (
                <div className="rounded-[12px] border border-[#93c5fd] bg-[#f0f7ff] px-3.5 py-2.5 flex items-center gap-3">
                  <span className="w-9 h-9 rounded-[9px] bg-[#dbeafe] text-[#1677ff] flex items-center justify-center shrink-0">
                    <FileArchive size={18} />
                  </span>
                  <div className="min-w-0 flex-1">
                    <div className="flex items-center gap-2">
                      <span className="text-[13px] font-medium text-[#111827] truncate" title={pickedFile.name}>
                        {pickedFile.name}
                      </span>
                      <span className="text-[11px] text-[#6b7280] shrink-0">{formatSize(pickedFile.size)}</span>
                    </div>
                    <div className="text-[11px] text-[#6b7280] truncate mt-0.5" title={pickedFile.path}>
                      {pickedFile.path}
                    </div>
                  </div>
                  <button
                    type="button"
                    onClick={handlePickLocalFile}
                    disabled={picking}
                    className="text-[12px] font-medium text-[#1677ff] hover:text-[#0958d9] shrink-0 cursor-pointer"
                  >
                    更换
                  </button>
                  <button
                    type="button"
                    onClick={() => { setPickedFile(null); setImportType('auto') }}
                    className="w-6 h-6 flex items-center justify-center rounded-md text-[#6b7280] hover:text-[#111827] hover:bg-white/70 shrink-0 cursor-pointer"
                    title={t('button.remove')}
                  >
                    <X size={14} />
                  </button>
                </div>
              ) : (
                <button
                  type="button"
                  onClick={handlePickLocalFile}
                  disabled={picking}
                  className="w-full rounded-[12px] border border-dashed border-[#cbd5e1] hover:border-[#1677ff] hover:bg-[#f5f9ff] px-3.5 py-3 flex items-center gap-3 text-left transition-colors cursor-pointer disabled:opacity-50 group"
                >
                  <span className="w-9 h-9 rounded-[9px] bg-[#eaf3ff] text-[#1677ff] flex items-center justify-center shrink-0 group-hover:bg-[#dbeafe] transition-colors">
                    <Upload size={17} />
                  </span>
                  <div className="min-w-0 flex-1">
                    <div className="text-[13px] font-medium text-[#111827]">
                      {picking ? '正在打开文件选择器...' : '选择本地备份文件上传'}
                    </div>
                    <div className="text-[11.5px] text-[#8c95a4] mt-0.5 truncate">
                      从电脑任意目录选取 .tar.gz / .tar 备份包，无需放到指定文件夹
                    </div>
                  </div>
                  <span className="px-2.5 py-1 rounded-[7px] text-[12px] font-medium text-[#1677ff] bg-[#eaf3ff] group-hover:bg-[#1677ff] group-hover:text-white transition-colors shrink-0">
                    浏览文件
                  </span>
                </button>
              )}

              {/* 默认备份目录快选列表 */}
              <div className="space-y-1.5">
                <div className="flex items-center justify-between gap-2">
                  <span className="text-[12px] font-medium text-[#6b7280]">
                    默认备份目录 ({localBackups.length})
                  </span>
                  {localBackups.length > 3 && (
                    <div className="relative w-44">
                      <Search size={12.5} className="absolute left-2.5 top-1/2 -translate-y-1/2 text-[#9ca3af]" />
                      <input
                        type="text"
                        value={search}
                        onChange={e => setSearch(e.target.value)}
                        placeholder={t('backup:android.searchPlaceholder')}
                        className="w-full h-7 pl-7 pr-2.5 text-[11.5px] bg-[#f3f4f6] rounded-lg border border-transparent focus:bg-white focus:border-[#93c5fd] focus:outline-none"
                      />
                    </div>
                  )}
                </div>

                <div className="border border-[#edf0f5] rounded-[11px] overflow-hidden bg-white">
                  <div className="max-h-[148px] overflow-y-auto scrollbar-thin divide-y divide-[#f3f4f6]">
                    {localErr ? (
                      <div className="py-5 px-3 flex flex-col items-center gap-1.5 text-center">
                        <div className="flex items-center gap-1 text-[12px] text-[#ef4444]">
                          <AlertCircle size={14} /><span>{localErr}</span>
                        </div>
                        <button type="button" onClick={loadLocal} className="text-[12px] text-[#1677ff] hover:underline cursor-pointer">
                          {t('button.refresh')}
                        </button>
                      </div>
                    ) : filteredLocal.length === 0 ? (
                      <div className="py-5 px-3 text-center text-[12px] text-[#9ca3af]">
                        {localBackups.length === 0
                          ? '默认备份目录暂无文件，可直接点上方「浏览文件」上传'
                          : t('empty.noMatch')}
                      </div>
                    ) : (
                      filteredLocal.map(b => {
                        const isSelected = !pickedFile && selectedName === b.name
                        return (
                          <button
                            key={b.name}
                            type="button"
                            onClick={() => {
                              setPickedFile(null)
                              setSelectedName(b.name)
                              setImportType('auto')
                            }}
                            className={`w-full flex items-center gap-2.5 px-3 py-2 text-left transition-colors cursor-pointer ${
                              isSelected ? 'bg-[#f0f7ff]' : 'hover:bg-[#f9fafb]'
                            }`}
                          >
                            <FileArchive size={15} className={isSelected ? 'text-[#1677ff] shrink-0' : 'text-[#9ca3af] shrink-0'} />
                            <span className={`text-[12.5px] truncate flex-1 ${isSelected ? 'text-[#1677ff] font-medium' : 'text-[#374151]'}`} title={b.name}>
                              {b.name}
                            </span>
                            <span className="text-[11.5px] text-[#9ca3af] tabular-nums shrink-0">{fmtBackupSize(b)}</span>
                            {isSelected && <Check size={14} className="text-[#1677ff] shrink-0" />}
                          </button>
                        )
                      })
                    )}
                  </div>
                </div>
              </div>
            </div>
          ) : (
            /* 设备端备份列表 */
            <div className="space-y-2">
              <div className="relative">
                <Search size={13.5} className="absolute left-3 top-1/2 -translate-y-1/2 text-[#9ca3af]" />
                <input
                  type="text"
                  value={search}
                  onChange={e => setSearch(e.target.value)}
                  placeholder={t('backup:android.searchPlaceholder')}
                  className="w-full h-8 pl-8 pr-3 text-[12.5px] bg-[#f3f4f6] rounded-[9px] border border-transparent focus:bg-white focus:border-[#93c5fd] focus:outline-none transition-colors"
                />
              </div>

              <div className="border border-[#edf0f5] rounded-[11px] overflow-hidden bg-white">
                <div className="max-h-[195px] overflow-y-auto scrollbar-thin divide-y divide-[#f3f4f6]">
                  {deviceErr ? (
                    <div className="py-7 px-4 flex flex-col items-center gap-2 text-center">
                      <div className="flex items-center gap-1.5 text-[12.5px] text-[#ef4444]">
                        <AlertCircle size={15} /><span>{t('common:status.failed')}</span>
                      </div>
                      <span className="text-[11.5px] text-[#9ca3af] max-w-[360px] truncate" title={deviceErr}>{deviceErr}</span>
                      <button
                        type="button"
                        onClick={loadDevice}
                        className="text-[12px] text-[#1677ff] hover:text-[#0958d9] inline-flex items-center gap-1 px-2.5 py-1 rounded-md border border-[#dbeafe] hover:bg-[#f0f7ff] cursor-pointer"
                      >
                        <RefreshCw size={12} />{t('button.refresh')}
                      </button>
                    </div>
                  ) : filteredDevice.length === 0 ? (
                    <div className="py-8 flex flex-col items-center gap-1.5 text-[#9ca3af]">
                      <Inbox size={24} className="text-[#d1d5db]" />
                      <span className="text-[12px]">{t('backup:android.empty')}</span>
                    </div>
                  ) : (
                    filteredDevice.map(b => {
                      const isSelected = selectedName === b.name
                      return (
                        <button
                          key={b.name}
                          type="button"
                          onClick={() => {
                            setSelectedName(b.name)
                            setImportType('auto')
                          }}
                          className={`w-full flex items-center gap-2.5 px-3.5 py-2.5 text-left transition-colors cursor-pointer ${
                            isSelected ? 'bg-[#f0f7ff]' : 'hover:bg-[#f9fafb]'
                          }`}
                        >
                          <FileArchive size={15} className={isSelected ? 'text-[#1677ff] shrink-0' : 'text-[#9ca3af] shrink-0'} />
                          <div className="min-w-0 flex-1">
                            <div className={`text-[13px] truncate ${isSelected ? 'text-[#1677ff] font-medium' : 'text-[#374151]'}`} title={b.name}>
                              {b.name}
                            </div>
                            {b.mtimestamp > 0 && (
                              <div className="text-[11px] text-[#9ca3af] mt-0.5 tabular-nums">
                                {new Date(b.mtimestamp * 1000).toLocaleString()}
                              </div>
                            )}
                          </div>
                          <span className="text-[11.5px] text-[#9ca3af] tabular-nums shrink-0">{fmtBackupSize(b)}</span>
                          {isSelected && <Check size={14} className="text-[#1677ff] shrink-0" />}
                        </button>
                      )
                    })
                  )}
                </div>
              </div>
            </div>
          )}

          {/* 常驻参数配置卡：无需选中文件即可直接查看与设置 */}
          <div className="rounded-[12px] bg-[#f8fafc] border border-[#edf0f5] p-3.5 space-y-3">
            <ImportTypeSelector
              source={tabMode}
              machineName={tabMode === 'local' ? (pickedFile?.path || selectedName) : selectedName}
              detectedHint={tabMode === 'local' ? pickedFile?.detectedType : undefined}
              value={importType}
              onChange={setImportType}
            />

            <div className="space-y-1">
              <label className="block text-[12px] font-medium text-[#374151]">
                {t('backup:android.newName', { defaultValue: '导入后名称' })}
              </label>
              <input
                type="text"
                value={newName}
                onChange={e => setNewName(e.target.value)}
                placeholder={t('backup:android.newNamePlaceholder', { defaultValue: '留空使用原始名称' })}
                className="w-full h-8 px-3 text-[12.5px] bg-white text-[#111827] placeholder:text-[#9ca3af] border border-[#e2e8f0] rounded-[8px] focus:outline-none focus:border-[#1677ff] transition-colors"
              />
            </div>

            <div className="flex items-center gap-5 flex-wrap pt-0.5">
              {mode === 'import' && (
                <label className="inline-flex items-center gap-1.5 text-[12.5px] text-[#4b5563] cursor-pointer select-none">
                  <input
                    type="checkbox"
                    checked={start}
                    onChange={e => setStart(e.target.checked)}
                    className="w-3.5 h-3.5 rounded accent-[#1677ff]"
                  />
                  <span>{t('backup:android.startAfterImport', { defaultValue: '导入后开机' })}</span>
                </label>
              )}
              <label className="inline-flex items-center gap-1.5 text-[12.5px] text-[#4b5563] cursor-pointer select-none">
                <input
                  type="checkbox"
                  checked={keepMac}
                  onChange={e => setKeepMac(e.target.checked)}
                  className="w-3.5 h-3.5 rounded accent-[#1677ff]"
                />
                <span>{t('backup:android.keepMac', { defaultValue: '保持原始 MAC 地址' })}</span>
              </label>
            </div>
          </div>
        </div>

        {/* 底部操作条 */}
        <div className="px-5 py-3.5 border-t border-[#f0f2f5] bg-white flex items-center justify-between gap-3 shrink-0">
          <div className="min-w-0 flex-1 text-[12px] text-[#8c95a4] truncate" title={activeDisplayName || undefined}>
            {activeDisplayName ? `已选：${activeDisplayName}` : '请选择备份文件'}
          </div>
          <div className="flex items-center gap-2 shrink-0">
            <button
              type="button"
              onClick={requestClose}
              className="h-[34px] px-4 rounded-[8px] text-[13px] font-medium text-[#374151] bg-white border border-[#d1d5db] hover:bg-[#f9fafb] active:scale-[0.98] transition-all cursor-pointer"
            >
              {t('button.cancel')}
            </button>
            <button
              type="button"
              onClick={handleSubmit}
              disabled={!canSubmit}
              className="h-[34px] px-5 rounded-[8px] text-[13px] font-medium text-white bg-[#1677ff] hover:bg-[#0958d9] active:scale-[0.98] transition-all disabled:opacity-40 disabled:cursor-not-allowed cursor-pointer"
            >
              {confirmLabel}
            </button>
          </div>
        </div>
      </div>
    </div>
  )
}
