// 单台「切换机型」表单弹窗（模拟器方向 /android/switchModel 流程，需重启）。
// 数据加载与提交链路复用 modelSwitchUtils / BatchSwitchModelEmulator 的既有语义。
// i18n 词条位于 src/i18n/locales/{zh-CN,en-US}/host.json 的 batchSwitchModel.singleModal。

import { useState, useEffect, useMemo, useRef } from 'react'
import { useTranslation } from 'react-i18next'
import {
  X, Smartphone, HardDrive, Archive, Shuffle, Search, AlertTriangle, Check,
} from 'lucide-react'
import * as SdkApiService from '../../../../../../bindings/github.com/moyunteng/myt/services/sdkapi/sdkapiservicewrapper'
import * as ScreenshotService from '../../../../../../bindings/github.com/moyunteng/myt/services/devicesvc/screenshotservicewrapper'
import * as PhoneModelService from '../../../../../../bindings/github.com/moyunteng/myt/services/phonemodel/phonemodelservice'
import { emitSlotStatus } from '../../../../../utils/net/wailsEvent'
import { useDeployMode } from '../../../../../hooks/ui/useDeployMode'
import { getDeviceId } from '../../../../../utils/device/deviceId'
import type { AndroidInfo, MirrorItem, PhoneModel } from '../../../../../types/index'
import { getErrorMessage } from '../../../../../utils/ui/error'
import { showToast } from '../../../../../components/ui/Toast'
import { useTaskQueue } from '../../../../../hooks/taskQueue/useTaskQueue'
import { useModalEnter } from '../../../../../hooks/ui/anim/useModalAnimation'
import {
  getAndroidVerFromImage, loadModelSourceData, filterOnlineModelsByVersions,
} from '../modelSwitchUtils'

const RANDOM = '__random__'

type ModelType = 'online' | 'local' | 'backup'

interface Props {
  android: AndroidInfo
  mirrors: MirrorItem[]
  onClose: () => void
  /** 单个云机切换成功后的回调（截图卡用于打「切换新机中」标记），成功即关弹窗 */
  onSwitched?: (android: AndroidInfo) => void
}

interface Row {
  key: string
  icon: typeof Smartphone
  name: string
  tag: string
}

export function SwitchModelSingleModal({ android, mirrors, onClose, onSwitched }: Props) {
  const { t } = useTranslation()
  const { mode: deployMode } = useDeployMode()
  const rootRef = useRef<HTMLDivElement>(null)
  useModalEnter(rootRef)
  const deviceId = getDeviceId(android, deployMode)
  const { addTask, updateTask } = useTaskQueue()

  const [onlineModels, setOnlineModels] = useState<PhoneModel[]>([])
  const [localModelNames, setLocalModelNames] = useState<string[]>([])
  const [backupModelNames, setBackupModelNames] = useState<string[]>([])
  const [modelType, setModelType] = useState<ModelType>('online')
  // 三个 tab 独立选择状态，默认均为随机型
  const [selected, setSelected] = useState<Record<ModelType, string>>({ online: RANDOM, local: RANDOM, backup: RANDOM })
  const [search, setSearch] = useState('')
  // 本地/备份页签生效的开关（线上机型下发即随机，不适用）
  const [keepMac, setKeepMac] = useState(false)
  const [restoreOriginal, setRestoreOriginal] = useState(false)
  const [submitting, setSubmitting] = useState(false)

  const androidVersion = useMemo(() => getAndroidVerFromImage(android.image, mirrors), [android.image, mirrors])
  const displayName = android.name

  useEffect(() => {
    let cancelled = false
    loadModelSourceData(deviceId).then(d => {
      if (cancelled) return
      setOnlineModels(d.onlineModels)
      setLocalModelNames(d.localModelNames)
      setBackupModelNames(d.backupModelNames)
    }).catch(() => {})
    return () => { cancelled = true }
  }, [deviceId])

  const filteredOnline = useMemo(
    () => filterOnlineModelsByVersions(onlineModels, androidVersion ? [androidVersion] : []),
    [onlineModels, androidVersion],
  )

  // 通用过滤：按名称 substring（不区分大小写）；随机型行始终保留在首行
  const useFiltered = (names: string[]) => {
    const kw = search.trim().toLowerCase()
    return kw ? names.filter(n => n.toLowerCase().includes(kw)) : names
  }
  const filteredLocal = useFiltered(localModelNames)
  const filteredBackup = useFiltered(backupModelNames)
  const filteredOnlineByName = useMemo(() => {
    const kw = search.trim().toLowerCase()
    return kw ? filteredOnline.filter(m => m.name.toLowerCase().includes(kw)) : filteredOnline
  }, [filteredOnline, search])

  const counts: Record<ModelType, number> = {
    online: filteredOnline.length,
    local: localModelNames.length,
    backup: backupModelNames.length,
  }

  const rows: Record<ModelType, Row[]> = {
    online: filteredOnlineByName.map(m => ({
      key: m.id, icon: Smartphone, name: m.name,
      tag: m.android_version ? `Android ${m.android_version}` : '',
    })),
    local: filteredLocal.map(n => ({ key: n, icon: HardDrive, name: n, tag: t('host:batchSwitchModel.singleModal.localModelTag', { defaultValue: '本地模板' }) })),
    backup: filteredBackup.map(n => ({ key: n, icon: Archive, name: n, tag: t('host:batchSwitchModel.singleModal.backupModelTag', { defaultValue: '设备备份' }) })),
  }
  const currentRows = rows[modelType]
  const currentValue = selected[modelType]

  // 当前 tab 池（提交时随机型从这里挑）
  const currentPool: string[] = modelType === 'online'
    ? filteredOnline.map(m => m.id)
    : modelType === 'local' ? localModelNames : backupModelNames

  const tabs: { type: ModelType; label: string; icon: typeof Smartphone }[] = [
    { type: 'online', label: t('host:batchSwitchModel.singleModal.tabOnline', { defaultValue: '线上机型' }), icon: Smartphone },
    { type: 'local', label: t('host:batchSwitchModel.singleModal.tabLocal', { defaultValue: '本地机型' }), icon: HardDrive },
    { type: 'backup', label: t('host:batchSwitchModel.singleModal.tabBackup', { defaultValue: '备份机型' }), icon: Archive },
  ]

  const pickRandom = (): string => {
    const arr = currentPool
    return arr.length > 0 ? arr[Math.floor(Math.random() * arr.length)] : ''
  }

  const handleSubmit = async () => {
    if (submitting) return
    setSubmitting(true)
    const taskId = await addTask({
      type: 'switchModel',
      targets: [{ deviceIp: deviceId, name: android.name }],
      deviceIps: [deviceId],
      total: 1,
    })
    updateTask(taskId, { status: 'running', progress: 15, startTime: Date.now(), targetProgress: { '0': { status: 'running', progress: 15, stage: 'switching' } } })
    try {
      let modelId = ''
      let localModel = ''
      let modelStatic = ''
      let name = selected[modelType]
      if (name === RANDOM) name = pickRandom()
      if (modelType === 'online') {
        modelId = name
      } else if (modelType === 'local') {
        // 本地机型需先 Push 到设备，用设备端注册名提交
        if (name) {
          const registered = await PhoneModelService.PushPhoneModel(deviceId, name) as string
          localModel = registered || name
        }
      } else {
        modelStatic = name
      }
      await SdkApiService.SwitchModel(deviceId, {
        Name: android.name, ModelID: modelId, LocalModel: localModel, ModelStatic: modelStatic,
        Latitude: 0, Longitude: 0, CountryCode: '',
        RestoreOriginal: modelType === 'online' ? false : restoreOriginal,
        KeepMac: modelType === 'online' ? false : keepMac,
      })
      ScreenshotService.InvalidateSlot(deviceId, android.indexNum).catch(() => {})
      emitSlotStatus(`${deviceId}_${android.indexNum}`, 'starting')
      updateTask(taskId, {
        status: 'completed',
        progress: 100,
        completed: 1,
        targetProgress: { '0': { status: 'done', progress: 100, stage: 'done' } },
        endTime: Date.now(),
      })
      onSwitched?.(android)
      onClose()
    } catch (err) {
      const msg = getErrorMessage(err)
      updateTask(taskId, {
        status: 'failed',
        failed: 1,
        error: msg,
        failedTargets: [{ deviceIp: deviceId, machineName: android.name, slot: android.indexNum, error: msg }],
        targetProgress: { '0': { status: 'failed', progress: 0, stage: 'failed', error: msg } },
        endTime: Date.now(),
      })
      showToast(msg, 'error')
    } finally {
      setSubmitting(false)
    }
  }

  // 本地/备份页签共用开关行（Toggle 样式）
  const toggleRow = (label: string, hint: string, checked: boolean, onToggle: () => void) => (
    <div className="flex items-center justify-between gap-3 py-2.5">
      <div className="min-w-0">
        <div className="text-xs text-gray-700">{label}</div>
        <div className="text-[11px] text-gray-400 mt-0.5">{hint}</div>
      </div>
      <button role="switch" aria-checked={checked} onClick={onToggle}
        className={`relative w-9 h-5 rounded-full transition-colors shrink-0 ${checked ? 'bg-blue-500' : 'bg-gray-200'}`}>
        <span className={`absolute top-0.5 left-0.5 w-4 h-4 rounded-full bg-white shadow transition-transform ${checked ? 'translate-x-4' : ''}`} />
      </button>
    </div>
  )

  const tabBtn = (item: { type: ModelType; label: string; icon: typeof Smartphone }) => {
    const active = modelType === item.type
    const Icon = item.icon
    return (
      <button key={item.type} onClick={() => setModelType(item.type)}
        className={`flex items-center gap-1.5 px-3 py-1.5 text-xs rounded-md whitespace-nowrap transition-colors ${active ? 'bg-white text-blue-600 shadow-sm font-medium' : 'text-gray-500 hover:text-gray-700'}`}>
        <Icon size={13} />
        {item.label}
        <span className={`text-[10px] px-1 rounded ${active ? 'bg-blue-50 text-blue-500' : 'bg-gray-200/70 text-gray-400'}`}>{counts[item.type]}</span>
      </button>
    )
  }

  return (
    <div className="fixed inset-0 bg-black/30 backdrop-blur-sm flex items-center justify-center z-50 modal-overlay" ref={rootRef} onClick={onClose}>
      <div className="bg-white rounded-2xl shadow-xl w-[560px] max-h-[85vh] flex flex-col modal-content" onClick={e => e.stopPropagation()}>
        {/* 头部：图标 + 标题 + 实例名 chip + 模拟器·需重启 标记 */}
        <div className="px-5 pt-4 pb-3">
          <div className="flex items-start justify-between">
            <div className="flex items-center gap-2.5">
              <div className="w-9 h-9 rounded-xl bg-blue-50 flex items-center justify-center shrink-0">
                <Smartphone size={18} className="text-blue-500" />
              </div>
              <div className="flex items-center gap-2 flex-wrap">
                <h2 className="text-base font-semibold text-gray-800">{t('host:batchSwitchModel.singleTitle')}</h2>
                <span className="text-xs text-gray-600 bg-gray-100 rounded-full px-2 py-0.5 truncate max-w-[140px]">{displayName}</span>
                <span className="text-[11px] text-orange-600 bg-orange-50 rounded-full px-2 py-0.5">{t('host:batchSwitchModel.singleModal.emulatorBadge', { defaultValue: '模拟器 · 需重启' })}</span>
              </div>
            </div>
            <button onClick={onClose} className="text-gray-300 hover:text-gray-500 transition-colors shrink-0"><X size={18} /></button>
          </div>
          <p className="text-xs text-gray-400 mt-2 truncate">{deviceId} · {t('host:batchSwitchModel.singleModal.slotNo', { defaultValue: '坑位 #{{index}}', index: android.indexNum })} · {android.image || (androidVersion ? `Android ${androidVersion}` : t('host:batchSwitchModel.unknownVersion'))}</p>
        </div>

        {/* 分段 Tab 行 + 当前 Android 版本 chip */}
        <div className="px-5 pb-3 flex items-center justify-between gap-2">
          <div className="flex items-center bg-gray-100 rounded-lg p-0.5">
            {tabs.map(tabBtn)}
          </div>
          {androidVersion && (
            <span className="text-[11px] text-gray-500 bg-gray-100 rounded-full px-2 py-0.5 shrink-0">Android {androidVersion}</span>
          )}
        </div>

        {/* 选择机型 + 搜索框 */}
        <div className="px-5 pb-2 flex items-center justify-between gap-3">
          <span className="text-xs text-gray-500 shrink-0">{t('host:batchSwitchModel.selectModelLabel')}</span>
          <div className="relative w-52">
            <Search size={13} className="absolute left-2.5 top-1/2 -translate-y-1/2 text-gray-300" />
            <input type="text" value={search} onChange={e => setSearch(e.target.value)}
              placeholder={t('host:batchSwitchModel.singleModal.filterPlaceholder', { defaultValue: '过滤机型名称...' })}
              className="w-full text-xs pl-7 pr-2.5 py-1.5 bg-gray-50 border border-gray-200 rounded-lg focus:outline-none focus:border-blue-400 placeholder:text-gray-300" />
          </div>
        </div>

        {/* 机型列表（随机型首行 + 机型行） */}
        <div className="h-[280px] overflow-y-auto px-5 pb-2 space-y-1.5 scrollbar-thin">
          {currentRows.length === 0 && currentValue !== RANDOM ? (
            <div className="flex flex-col items-center justify-center h-full py-8 text-gray-300 gap-1.5">
              <Smartphone size={26} />
              <span className="text-xs">{t('host:batchSwitchModel.noModels')}</span>
            </div>
          ) : (
            <>
              <button onClick={() => setSelected(s => ({ ...s, [modelType]: RANDOM }))}
                className={`w-full flex items-center gap-2.5 px-3 py-2.5 rounded-xl text-left border-2 transition-all ${currentValue === RANDOM ? 'border-blue-400 bg-blue-50' : 'border-transparent hover:bg-gray-50'}`}>
                <Shuffle size={16} className={currentValue === RANDOM ? 'text-blue-500' : 'text-gray-300'} />
                <span className={`text-sm flex-1 ${currentValue === RANDOM ? 'text-blue-700' : 'text-gray-700'}`}>{t('host:batchSwitchModel.randomModelOption')}</span>
                <span className="text-[11px] text-blue-600 bg-blue-50 rounded-full px-2 py-0.5">{t('host:batchSwitchModel.singleModal.fromCurrentPool', { defaultValue: '从当前池随机抽取' })}</span>
                {currentValue === RANDOM && <Check size={14} className="text-blue-500 shrink-0" />}
              </button>
              {currentRows.map(r => {
                const Icon = r.icon
                const active = currentValue === r.key
                return (
                  <button key={r.key} onClick={() => setSelected(s => ({ ...s, [modelType]: r.key }))}
                    className={`w-full flex items-center gap-2.5 px-3 py-2.5 rounded-xl text-left border-2 transition-all ${active ? 'border-blue-400 bg-blue-50' : 'border-transparent hover:bg-gray-50'}`}>
                    <Icon size={16} className={active ? 'text-blue-500' : 'text-gray-300'} />
                    <span className={`text-sm truncate flex-1 ${active ? 'text-blue-700' : 'text-gray-700'}`}>{r.name}</span>
                    {r.tag && <span className="text-[11px] text-gray-500 bg-gray-100 rounded-full px-2 py-0.5 shrink-0">{r.tag}</span>}
                    {active && <Check size={14} className="text-blue-500 shrink-0" />}
                  </button>
                )
              })}
            </>
          )}
        </div>

        {/* 本地机型警示条（仅本地 tab） */}
        {modelType === 'local' && (
          <div className="mx-5 mb-2 flex items-start gap-2 text-xs text-amber-700 bg-amber-50 border border-amber-100 rounded-lg p-2.5">
            <AlertTriangle size={14} className="text-amber-400 shrink-0 mt-0.5" />
            <span>{t('host:batchSwitchModel.localWarning')}</span>
          </div>
        )}

        {/* 本地/备份页签附加区：保留 MAC + 按机型包原始数据恢复开关 */}
        {(modelType === 'local' || modelType === 'backup') && (
          <div className="mx-5 mb-2 border border-gray-200 rounded-xl px-3 divide-y divide-gray-100">
            {toggleRow(t('host:batchSwitchModel.keepMac'), t('host:batchSwitchModel.keepMacHint'), keepMac, () => setKeepMac(v => !v))}
            {toggleRow(t('host:batchSwitchModel.restoreOriginal'), t('host:batchSwitchModel.restoreOriginalHint'), restoreOriginal, () => setRestoreOriginal(v => !v))}
          </div>
        )}

        {/* 底部固定栏：警示 + 取消 + 确认切换 */}
        <div className="flex items-center justify-between gap-3 px-5 py-3 border-t border-gray-50">
          <div className="flex items-center gap-1.5 text-xs text-gray-400 min-w-0">
            <span className="w-1.5 h-1.5 rounded-full bg-orange-400 shrink-0" />
            <span className="truncate">{t('host:batchSwitchModel.switchWarning')}</span>
          </div>
          <div className="flex gap-2 shrink-0">
            <button onClick={onClose} className="h-8 px-3.5 text-xs rounded-md border border-gray-200 bg-white text-gray-600 hover:bg-gray-50 transition-colors">{t('button.cancel')}</button>
            <button onClick={handleSubmit} disabled={submitting}
              className="h-8 px-3.5 text-xs rounded-md bg-blue-500 text-white hover:bg-blue-600 transition-colors disabled:opacity-40 disabled:cursor-not-allowed">
              {submitting ? t('host:batchSwitchModel.switching') : t('host:batchSwitchModel.singleModal.confirmSwitch', { defaultValue: '确认切换' })}
            </button>
          </div>
        </div>
      </div>
    </div>
  )
}

export default SwitchModelSingleModal
