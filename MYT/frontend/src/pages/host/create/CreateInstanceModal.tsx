// 创建云机弹窗（V3 容器/模拟器 + v2 主机）。

import { useEffect, useRef } from 'react'
import { useTranslation } from 'react-i18next'
import Select from '../../../components/ui/Select'
import type { DeviceState, SlotExpiry } from '../../../types/index'
import { useDeployMode } from '../../../hooks/ui/useDeployMode'
import { getDeviceId } from '../../../utils/device/deviceId'
import { useCreateInstanceForm } from './useCreateInstanceForm'
import { useDerivedState } from './lib/useCreateInstanceDerived'
import { useCreateInstanceData } from './useCreateInstanceData'
import { useCreateInstance } from './useCreateInstance'
import { useSlotMemory } from '../../../hooks/slots/useSlotMemory'
import { useFormMemoryRestore } from './lib/useFormMemoryRestore'
import { DNS_OPTIONS, SANDBOX_OPTIONS, resolutionOptions, inputCls, labelCls, toggleCls, toggleDotCls } from './lib/CreateInstanceConstants'
import { CountryAndBridge } from './parts/CountryAndBridge'
import { NetworkSection, VpcSection, CustomResolutionFields, ContainerToggleOptions } from './parts/ContainerFormFields'
import { SlotPicker } from './parts/SlotPicker'
import { CreateProgress, SlotConfirmDialog } from './parts/CreateDialogParts'
import { CreateImageDropdown } from './parts/CreateImageDropdown'
import { useModalEnter } from '../../../hooks/ui/anim/useModalAnimation'
import { useNavigation } from '../../../hooks/ui/useNavigation'

interface Props {
  device: DeviceState
  slotExpiry: SlotExpiry[]
  defaultSlot?: number
  onClose: () => void
  onCreated: () => void
}

type F = ReturnType<typeof useCreateInstanceForm>
type D = ReturnType<typeof useDerivedState>

/** 创建云机弹窗（V3 容器/模拟器 + v2 主机）：表单 + 坑位选择 + 任务队列化创建。 */
function CreateInstanceModal({ device, slotExpiry, defaultSlot, onClose, onCreated }: Props) {
  const { t } = useTranslation()
  const navigate = useNavigation()
  const { mode } = useDeployMode()
  const isV2 = mode === 'v2'
  const deviceId = getDeviceId(device, mode)
  const form = useCreateInstanceForm(device.device_type)
  // v2 固定容器类型（81 create 只有容器体系；模拟器 A1 创建不适用）
  useEffect(() => { if (isV2 && form.createType !== 'container') form.setCreateType('container') }, [isV2])
  useCreateInstanceData(form, deviceId, device.device_id, device.ip)
  // 「坑位记忆」开关（设置页）：开启时表单默认回填上一次创建选择的坑位
  const [slotMemoryEnabled] = useSlotMemory()
  // v2 创建容器与容器列表均已直连主机 2375 Docker API，不再依赖 81 超级 SDK，
  // 无需因 super_sdk_ready === false 锁死创建按钮。
  const derived = useDerivedState(form, device.device_type, slotExpiry, defaultSlot, device.device_name, slotMemoryEnabled, device.host_type)
  // 表单记忆回填（非坑位字段；坑位走 derived 的坑位 effect，defaultSlot 优先）
  useFormMemoryRestore(form, device.ip, isV2, slotMemoryEnabled, derived.displayMirrors, derived.filteredModels)
  const { handleCreate, handleClose, canCreate } = useCreateInstance({ form, derived, device, deviceId, onCreated, onClose })

  // ===== 购买提醒横幅（只提醒不拦截，2026-11-21）：照 needSuperSdk 模板 =====
  // 条件①未购买：bind_status 严格 === 0（可选字段/undefined 跳过——未登录无数据不算未购买）
  // 条件②已勾选坑位过期：expiryMap state===2（state=1 即将到期已有提交时 SlotConfirmDialog 覆盖）
  // 两条并存只显示未购买（合并为一条，视觉干净）；host/maintenance 两条创建路径共用本弹窗。
  const unbound = device.bind_status === 0
  const expiredSlots = form.selectedSlots.filter(idx => derived.expiryMap.get(idx)?.state === 2)
  const buyReminder = unbound
    ? { text: t('host:create.buyReminderUnbound') }
    : expiredSlots.length > 0
      ? { text: t('host:create.buyReminderExpired', { slots: expiredSlots.join(', ') }) }
      : null

  const rootRef = useRef<HTMLDivElement>(null)
  useModalEnter(rootRef)
  return (
    <div className="fixed inset-0 bg-black/30 flex items-center justify-center z-50 modal-overlay" ref={rootRef}>
      <div className="bg-white rounded-lg shadow-xl w-[920px] max-h-[85vh] flex flex-col modal-content" onClick={e => e.stopPropagation()}>
        <Header device={device} anySlotHasRunning={derived.anySlotHasRunning} onClose={handleClose} />
        {/* 购买提醒横幅：未购买/勾选实例已过期——右侧「去授权页」跳转，只提醒不拦截 */}
        {buyReminder && (
          <div className="mx-6 mt-3 mb-1 flex items-center gap-2 px-3 py-2 rounded-lg bg-amber-50 text-xs text-amber-700">
            <span className="flex-1">{buyReminder.text}</span>
            <button onClick={() => { onClose(); navigate('payment') }}
              className="shrink-0 px-2.5 py-1 rounded-md bg-blue-600 text-white text-xs font-medium
                hover:bg-blue-700 transition-colors">
              {t('host:confirm.bindPrompt.goPayment')}
            </button>
          </div>
        )}
        {!isV2 && <CreateTypeTab form={form} />}
        {form.loadErrors.length > 0 && <LoadErrors errors={form.loadErrors} />}
        <div className="flex flex-1 overflow-hidden">
          <FormFields form={form} derived={derived} isV2={isV2} />
          <SlotPicker form={form} derived={derived} />
        </div>
        {form.error && <div className="mx-6 mb-2 text-xs text-red-500 bg-red-50 p-2 rounded-lg">{form.error}</div>}
        <CreateProgress form={form} />
        <Footer form={form} handleCreate={handleCreate} handleClose={handleClose} canCreate={canCreate} />
      </div>
      {form.slotConfirm && <SlotConfirmDialog form={form} onCloseForNavigate={onClose} />}
    </div>
  )
}

/** 弹窗头：设备标识 + 坑位运行提示 + 关闭按钮。 */
function Header({ device, anySlotHasRunning, onClose }: { device: DeviceState; anySlotHasRunning: boolean; onClose: () => void }) {
  const { t } = useTranslation()
  return (
    <div className="px-6 py-3 border-b border-gray-100 flex items-center justify-between">
      <div>
        <h2 className="text-base font-semibold text-gray-800">{t('host:create.title')}</h2>
        <p className="text-xs text-gray-400">{device.ip} - {device.device_type.toUpperCase()}</p>
      </div>
      <div className="flex items-center gap-3">
        {anySlotHasRunning && <span className="text-xs text-amber-600 bg-amber-50 px-2 py-0.5 rounded">{t('host:create.slotRunningHint')}</span>}
        <button onClick={onClose} className="text-gray-400 hover:text-gray-600 text-lg leading-none">&times;</button>
      </div>
    </div>
  )
}

/** 数据加载失败提示条（镜像/机型列表部分失败仍可用）。 */
function LoadErrors({ errors }: { errors: string[] }) {
  const { t } = useTranslation()
  return <div className="mx-6 mt-2 text-xs text-amber-700 bg-amber-50 p-2 rounded-lg">{t('host:create.loadErrors', { errors: errors.join(', ') })}</div>
}

const tabCls = 'flex-1 text-center text-xs py-1.5 cursor-pointer transition-colors'
const tabActiveCls = 'text-blue-600 border-b-2 border-blue-500 font-medium'
const tabInactiveCls = 'text-gray-400 hover:text-gray-600 border-b-2 border-transparent'

/** 创建类型切换 Tab（模拟器/容器）；v2 固定容器不渲染。 */
function CreateTypeTab({ form }: { form: F }) {
  const { t } = useTranslation()
  return (
    <div className="mx-6 mt-2 flex gap-4 border-b border-gray-100">
      <div className={tabCls + (form.createType === 'simulator' ? ` ${tabActiveCls}` : ` ${tabInactiveCls}`)} onClick={() => form.setCreateType('simulator')}>{t('host:create.simulator')}</div>
      <div className={tabCls + (form.createType === 'container' ? ` ${tabActiveCls}` : ` ${tabInactiveCls}`)} onClick={() => form.setCreateType('container')}>{t('host:create.container')}</div>
    </div>
  )
}

/** 表单左栏：名称/DNS/沙箱/分辨率/镜像/机型/网络/开关项，按创建类型裁剪。 */
function FormFields({ form, derived, isV2 }: { form: F; derived: D; isV2: boolean }) {
  const { t } = useTranslation()
  const isSimulator = form.createType === 'simulator'
  return (
    <div className="flex-1 p-5 space-y-3 overflow-y-auto border-r border-gray-100">
      <div className="flex gap-3">
        <div className="flex-1">
          <label className={labelCls}>{t('host:create.name')}</label>
          <input type="text" value={form.name} onChange={e => form.setName(e.target.value)} placeholder={t('host:create.namePlaceholder')} className={inputCls} />
        </div>
        <div className="flex-1">
          <label className={labelCls}>{t('host:create.remark')} <span className="text-gray-300 font-normal">{t('host:create.remarkHint')}</span></label>
          <input type="text" value={form.remark} onChange={e => form.setRemark(e.target.value)} placeholder={t('host:create.remarkPlaceholder')} className={inputCls} />
        </div>
      </div>
      <div className="flex gap-3 flex-wrap">
        <div className="flex-1">
          <label className={labelCls}>{t('host:create.dnsAddress')}</label>
          <Select value={form.dnsType} onChange={form.setDnsType} options={DNS_OPTIONS.map(o => ({ value: o.value, label: t(`host:create.${o.labelKey}`) }))} />
        </div>
        {form.dnsType === 'custom' && (
          <div className="flex-1">
            <label className={labelCls}>{t('host:create.customDns')}</label>
            <input type="text" value={form.customDns} onChange={e => form.setCustomDns(e.target.value)} placeholder={t('host:create.customDnsPlaceholder')} className={inputCls} />
          </div>
        )}
        {!isSimulator && (
          <div className="flex-1">
            <label className={labelCls}>{t('host:create.sandboxMode')}</label>
            <Select
              value={form.sandboxMode ? form.sandboxSize : ''}
              onChange={v => {
                if (v === '') { form.setSandboxMode(false); form.setSandboxSize('16GB') }
                else { form.setSandboxMode(true); form.setSandboxSize(v) }
              }}
              options={[
                { value: '', label: t('host:create.sandboxOff') },
                ...SANDBOX_OPTIONS.map(s => ({ value: s, label: s })),
              ]}
            />
          </div>
        )}
        {isSimulator && (
          <div className="flex-1">
            <label className={labelCls}>{t('host:create.sandboxSize')}</label>
            <Select value={form.sandboxSize} onChange={form.setSandboxSize} options={SANDBOX_OPTIONS.map(s => ({ value: s, label: s }))} />
          </div>
        )}
      </div>
      <ResolutionAndVersion form={form} isSimulator={isSimulator} />
      {form.resolution === 'custom' && <CustomResolutionFields form={form} />}
      <MirrorSelect form={form} derived={derived} isV2={isV2} />
      {isV2 && (
        // v2 表单对齐 V2 Web：安全模式（enforce）开关——81 create 的 enforce 参数
        <label className="flex items-center gap-2 cursor-pointer w-fit">
          <input type="checkbox" checked={form.enforce} onChange={e => form.setEnforce(e.target.checked)} className="w-3.5 h-3.5 rounded border-gray-300 text-blue-500 focus:ring-blue-400" />
          <span className="text-xs text-gray-600">{t('host:create.safeMode')} <span className="text-gray-300">{t('host:create.safeModeHint')}</span></span>
        </label>
      )}
      {isSimulator && <ModelSelect form={form} derived={derived} />}
      {isSimulator && form.modelKind === 'local' && (
        <div className="grid grid-cols-2 gap-3">
          <KeepCard checked={form.keepIdentity} onToggle={() => form.setKeepIdentity(!form.keepIdentity)}
            title={t('host:create.keepIdentity')} hint={t('host:create.keepIdentityHint')} />
          <KeepCard checked={form.keepMac} onToggle={() => form.setKeepMac(!form.keepMac)}
            title={t('host:create.keepMac')} hint={t('host:create.keepMacHint')} />
        </div>
      )}
      {isSimulator && <CountryAndBridge form={form} />}
      {isSimulator && <ToggleOptions form={form} />}
      {!isSimulator && !isV2 && <NetworkSection form={form} />}
      {!isSimulator && !isV2 && <VpcSection form={form} />}
      {!isSimulator && !isV2 && <ContainerToggleOptions form={form} />}
    </div>
  )
}

/** 分辨率选择 + 创建数量（数量上限与坑位数联动）。 */
function ResolutionAndVersion({ form, isSimulator }: { form: F; isSimulator: boolean }) {
  const { t } = useTranslation()
  return (
    <div className="flex gap-3">
      <div className="flex-1">
        <label className={labelCls}>{t('host:create.resolution')}</label>
        <Select value={form.resolution} onChange={form.setResolution} options={resolutionOptions(isSimulator).map(o => ({ value: o.value, label: t(`host:create.${o.labelKey}`) }))} />
      </div>
      <div className="w-20">
        <label className={labelCls}>{t('host:create.count')}</label>
        <input type="number" min={1} max={form.slotCountFallback} value={form.count} onChange={e => form.setCount(Math.max(1, Number(e.target.value)))} className={inputCls} />
      </div>
    </div>
  )
}

/** 镜像选择器（含本地/在线/自定义镜像，版本过滤由派生层完成）。 */
function MirrorSelect({ form, derived, isV2 }: { form: F; derived: D; isV2: boolean }) {
  const { t } = useTranslation()
  return (
    <CreateImageDropdown
      value={form.selectedImage}
      onChange={v => form.setSelectedImage(v)}
      mirrors={derived.displayMirrors}
      hasLoadError={form.loadErrors.includes(t('host:create.errLocalImage'))}
      customUrl={form.customImageUrl}
      onCustomUrlChange={form.setCustomImageUrl}
      isV2={isV2}
      androidVersion={form.androidVersion}
      onAndroidVersionChange={form.setAndroidVersion}
      availableVersions={derived.availableVersions}
      versionMirrorCount={derived.versionMirrorCount}
    />
  )
}

/** 机型选择器：在线机型/本地机型双源，随机选项 + 加载失败兜底项。 */
function ModelSelect({ form, derived }: { form: F; derived: D }) {
  const { t } = useTranslation()
  const loadErrModel = derived.filteredModels.length === 0 && form.loadErrors.includes(t('host:create.errModelList'))
  const loadErrLocal = form.localModelNames.length === 0 && form.loadErrors.includes(t('host:create.errLocalModel'))
  return (
    <div className="flex gap-3">
      <div className="flex-1">
        <label className={labelCls}>{t('host:create.modelSource')}</label>
        <Select value={form.modelKind} onChange={v => form.setModelKind(v as 'online' | 'local')} options={[
          { value: 'online', label: t('host:create.onlineModel') },
          { value: 'local', label: t('host:create.localModel') },
        ]} />
      </div>
      <div className="flex-1">
        {form.modelKind === 'online' ? (
          <>
            <label className={labelCls}>{t('host:create.onlineModel')}</label>
            <Select value={form.selectedModelId} onChange={v => { form.setSelectedModelId(v); if (v !== 'random') form.setSelectedLocalModel('') }} options={[
              { value: 'random', label: t('host:create.random') },
              ...derived.filteredModels.map(m => ({ value: m.id, label: `${m.name} (安卓 ${m.android_version})` })),
              ...(loadErrModel ? [{ value: '', label: t('host:create.loadFailed'), disabled: true }] : []),
            ]} />
          </>
        ) : (
          <>
            <label className={labelCls}>{t('host:create.localModel')}</label>
            <Select value={form.selectedLocalModel} onChange={v => { form.setSelectedLocalModel(v); if (v) form.setSelectedModelId('random') }} options={[
              { value: '', label: t('host:create.notUsed') },
              { value: '__random__', label: t('host:create.random') },
              ...form.localModelNames.map(n => ({ value: n, label: n })),
              ...(loadErrLocal ? [{ value: '', label: t('host:create.loadFailed'), disabled: true }] : []),
            ]} />
          </>
        )}
      </div>
    </div>
  )
}

/** 模拟器开关项组：Magisk/GMS/安全模式/随机文件/兼容模式（单行开关组）。 */
function ToggleOptions({ form }: { form: F }) {
  const { t } = useTranslation()
  return (
    <div className="flex gap-6 items-center pt-1">
      <label className="flex items-center gap-2 cursor-pointer">
        <div className={toggleCls + (form.enableMagisk ? ' bg-blue-500' : ' bg-gray-200')} onClick={() => form.setEnableMagisk(!form.enableMagisk)}>
          <div className={toggleDotCls + (form.enableMagisk ? ' translate-x-4' : '')} />
        </div>
        <div className="flex flex-col leading-tight"><span className="text-xs text-gray-600">{t('host:create.magisk')}</span><span className="text-[10px] text-gray-300">{t('host:create.magiskHint')}</span></div>
      </label>
      <label className="flex items-center gap-2 cursor-pointer">
        <div className={toggleCls + (form.enableGMS ? ' bg-blue-500' : ' bg-gray-200')} onClick={() => form.setEnableGMS(!form.enableGMS)}>
          <div className={toggleDotCls + (form.enableGMS ? ' translate-x-4' : '')} />
        </div>
        <div className="flex flex-col leading-tight"><span className="text-xs text-gray-600">{t('host:create.gms')}</span><span className="text-[10px] text-gray-300">{t('host:create.gmsHint')}</span></div>
      </label>
      <label className="flex items-center gap-2 cursor-pointer">
        <input type="checkbox" checked={form.enforce} onChange={e => form.setEnforce(e.target.checked)} className="w-3.5 h-3.5 rounded border-gray-300 text-blue-500 focus:ring-blue-400" />
        <span className="text-xs text-gray-600">{t('host:create.safeMode')} <span className="text-gray-300">{t('host:create.safeModeHint')}</span></span>
      </label>
      <label className="flex items-center gap-2 cursor-pointer">
        <input type="checkbox" checked={form.randomFile} onChange={e => form.setRandomFile(e.target.checked)} className="w-3.5 h-3.5 rounded border-gray-300 text-blue-500 focus:ring-blue-400" />
        <span className="text-xs text-gray-600">{t('host:create.randomFile')}</span>
      </label>
      <label className="flex items-center gap-2 cursor-pointer">
        <div className={toggleCls + (form.compatMode ? ' bg-blue-500' : ' bg-gray-200')} onClick={() => form.setCompatMode(!form.compatMode)}>
          <div className={toggleDotCls + (form.compatMode ? ' translate-x-4' : '')} />
        </div>
        <div className="flex flex-col leading-tight"><span className="text-xs text-gray-600">{t('host:create.compatMode')}</span><span className="text-[10px] text-gray-300">{t('host:create.compatModeHint')}</span></div>
      </label>
    </div>
  )
}

/** 卡片式开关（保留设备身份/保留 MAC 地址）：左侧标题+说明，右侧标准 Toggle，整卡可点。 */
function KeepCard({ checked, onToggle, title, hint }: { checked: boolean; onToggle: () => void; title: string; hint: string }) {
  return (
    <label
      onClick={onToggle}
      className={`flex items-center gap-3 rounded-lg border px-3.5 py-3 cursor-pointer transition-colors ${
        checked ? 'border-blue-200 bg-blue-50/40' : 'border-gray-200 bg-gray-50/50'
      }`}
    >
      <div className="flex-1 flex flex-col leading-tight min-w-0">
        <span className="text-xs text-gray-700">{title}</span>
        <span className="text-[10px] text-gray-400 mt-0.5">{hint}</span>
      </div>
      <div className={toggleCls + (checked ? ' bg-blue-500' : ' bg-gray-200')}>
        <div className={toggleDotCls + (checked ? ' translate-x-4' : '')} />
      </div>
    </label>
  )
}

/** 弹窗底栏：取消/创建按钮（创建中显示进度文案并禁用）。 */
function Footer({ form, handleCreate, handleClose, canCreate }: { form: F; handleCreate: () => void; handleClose: () => void; canCreate: boolean }) {
  const { t } = useTranslation()
  return (
    <div className="flex justify-end gap-2 px-6 py-3 border-t border-gray-100">
      <button onClick={handleClose} className="px-4 py-1.5 text-sm bg-gray-100 text-gray-700 rounded-lg hover:bg-gray-200">{form.creating ? t('host:create.cancelCreate') : t('button.cancel')}</button>
      <button onClick={handleCreate} disabled={form.creating || !canCreate} className="px-4 py-1.5 text-sm bg-blue-500 text-white rounded-lg hover:bg-blue-600 disabled:opacity-50">
        {form.creating ? (form.createStep ? `${form.createStep}${form.createProgress >= 0 ? ` ${form.createProgress}%` : ''}` : t('host:create.creating')) : t('host:create.create')}
      </button>
    </div>
  )
}

export default CreateInstanceModal
