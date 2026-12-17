// V4 创建云机弹窗（资源配置/镜像/内核参数/GPU/端口映射）。

import { useCallback, useRef, useState } from 'react'
import { useTranslation } from 'react-i18next'
import { Loader2, Plus, Trash2, X } from 'lucide-react'
import { useModalEnter } from '../../../../hooks/ui/anim/useModalAnimation'
import * as V4Service from '../../../../../bindings/github.com/moyunteng/myt/services/v4hostsvc/v4servicewrapper'
import type { CloudMachinePortMappingParam, V4CreateCloudMachineParams } from '../../../../../bindings/github.com/moyunteng/myt/services/v4hostsvc/models'
import Select from '../../../../components/ui/Select'
import { showToast } from '../../../../components/ui/Toast'
import { emptyOverrides, type AdvancedOverrides } from '../../operations/config/AdvancedOptionsSection'
import { tokenizeCmdline } from '../../operations/config/cmdlineTokenize'
import { DEFAULT_CMDLINE_TEXT } from './defaultCmdline'
import { useV4CreateOptions } from './useV4CreateOptions'

interface Props {
  /** 目标主机 IP（多主机时由调用方指定；单主机可传空由 Go 侧兜底） */
  host: string
  onClose: () => void
  /** 创建成功后回调：页面据此刷新列表 */
  onCreated: () => void
}

/** 默认资源配置（与 tobox_player 服务端默认值一致：4 核 / 4096MB / 8192MB） */
const DEFAULT_CPU = 4
const DEFAULT_MEMORY = 4096
const DEFAULT_DISK = 8192

/** 端口映射行的协议选项（与 y4 web-admin 对齐：tcp/udp，默认 tcp） */
const PROTOCOL_OPTIONS = [
  { value: 'tcp', label: 'TCP' },
  { value: 'udp', label: 'UDP' },
]

/**
 * 创建云机弹窗（V4 模式）。
 *
 * 链路：POST /cloudmachine/create（CreateCloudMachine，不走 /android/create——
 * 该接口没有端口参数）。字段对齐 tobox_player api/cloudmachine/v1.CreateReq：
 * name（必填）/cpu_cores/memory_mb/disk_mb 必填；三件套宿主路径由 Go 侧经
 * /image/list 的 root 从 variant 解析（ResolveVariantImages，未就绪/缺文件
 * 明确报错）。端口：自定义映射列表（容器端口必填 + 宿主端口可空=docker 随机 +
 * tcp/udp）、adb 宿主端口（空=自动，冲突 +1 顺延）、端口块起点（可选，
 * 5 对齐须整块空闲，空=自动分配）。
 *
 * 创建即自启：/cloudmachine/create 建容器即 TEBOX_AUTOSTART（一云机一容器），
 * 没有独立的 start 步骤——没有「创建后开机」勾选框，也不发 /android/start。
 *
 * 布局：640px 两列分区（基础区 / 高级区常开分区），镜像与内核下拉直接平铺，
 * 不藏在二级折叠里（AdvancedOptionsSection 仅复用其表单控件，不复用折叠）。
 */
export default function CreateInstanceV4Dialog({ host, onClose, onCreated }: Props) {
  const { t } = useTranslation()
  const rootRef = useRef<HTMLDivElement>(null)
  useModalEnter(rootRef)

  const [name, setName] = useState('')
  const [cpu, setCpu] = useState(String(DEFAULT_CPU))
  const [memory, setMemory] = useState(String(DEFAULT_MEMORY))
  const [disk, setDisk] = useState(String(DEFAULT_DISK))
  // 内核参数：默认开启，SDK 示范 cmdline 作为完整内核命令行整体替换；
  // 勾选后 textarea 原地展开（grid-rows 折叠动画），无第二层折叠
  const [injectCmdline, setInjectCmdline] = useState(true)
  const [cmdlineText, setCmdlineText] = useState(DEFAULT_CMDLINE_TEXT)
  // 高级选项：仅 GPU 后端（GPU 初始 virgl，'' = 服务端默认）
  const [advanced, setAdvanced] = useState<AdvancedOverrides>(() => ({ ...emptyOverrides(), gpu: 'virgl' }))
  // 内核：值 = kernel_path（创建时直接作为 kernel 下发；'' = 不传，走镜像默认内核）

  // --- 端口（仅 /cloudmachine/create 支持）---
  // 自定义端口映射列表：容器端口必填(1-65535) + 宿主端口可空(=docker 随机) + 协议
  const [portMappings, setPortMappings] = useState<CloudMachinePortMappingParam[]>([])
  // adb 宿主端口：空 = 自动（冲突 +1 顺延）
  const [adbPort, setAdbPort] = useState('')
  // 端口块起点：空 = 自动分配（5 对齐，30000-59995，整块须空闲）
  const [portsStart, setPortsStart] = useState('')

  const [submitting, setSubmitting] = useState(false)

  // 镜像/内核选项（并行拉取 + 默认选中 + 下拉 options + numOrZero）。
  // backend 不再下拉：上游 v0.9.0 起单套 tebox 栈（/backend/list 已删除），
  // 恒传空 = 服务端默认后端。抽至 useV4CreateOptions.ts
  const {
    images, variant, setVariant, kernel, setKernel,
    loadingOptions, optionsError, imageOptions, kernelOptions, numOrZero,
  } = useV4CreateOptions(host)

  const fieldCls = 'w-full rounded-md border border-gray-300 bg-white px-2.5 py-1.5 text-sm text-gray-700 outline-none placeholder:text-gray-400 focus:border-blue-400 disabled:bg-gray-50 disabled:text-gray-400'

  /** 端口映射行增删 */
  const addMapping = () => setPortMappings(m => [...m, { containerPort: 0, hostPort: 0, protocol: 'tcp' }])
  const removeMapping = (idx: number) => setPortMappings(m => m.filter((_, i) => i !== idx))
  const updateMapping = (idx: number, patch: Partial<CloudMachinePortMappingParam>) =>
    setPortMappings(m => m.map((row, i) => (i === idx ? { ...row, ...patch } : row)))

  /** 提交前把「空值=自动」的端口输入归一为 0（0 = omitempty 不下发/服务端自动） */
  const portOrZero = (raw: string): number => {
    const v = Number(raw.trim())
    return Number.isFinite(v) && v > 0 ? Math.floor(v) : 0
  }

  const submit = useCallback(async () => {
    if (submitting) return
    // name 可选：留空由 Go 服务层自动生成（cm-<时间戳>），前端不再拦截
    // 资源配置必填（服务端 required 校验，0 会被 400 拒绝）且必须是正整数
    for (const [raw, label] of [[cpu, t('instances.create.cpu')], [memory, t('instances.create.memory')], [disk, t('instances.create.disk')]] as const) {
      if (numOrZero(raw) === 0) {
        showToast(t('instances.create.invalidNumber', { field: label }), 'error')
        return
      }
    }
    // 端口块起点可选：填了须在 30000-59995（服务端 5 对齐 + 整块空闲校验）
    const ports = portOrZero(portsStart)
    if (portsStart.trim() !== '' && (ports === 0 || ports < 30000 || ports > 59995)) {
      showToast(t('instances.create.portsRange'), 'error')
      return
    }
    // adb 宿主端口可选：填了须 1-65535
    const adb = portOrZero(adbPort)
    if (adbPort.trim() !== '' && (adb === 0 || adb > 65535)) {
      showToast(t('instances.create.invalidPort'), 'error')
      return
    }
    // 端口映射行：容器端口必填 1-65535；宿主端口可空（=docker 随机分配）
    const mappings: CloudMachinePortMappingParam[] = []
    for (const m of portMappings) {
      const cp = portOrZero(String(m.containerPort || ''))
      if (cp === 0 || cp > 65535) {
        showToast(t('instances.create.containerPortRequired'), 'error')
        return
      }
      const hp = portOrZero(String(m.hostPort || ''))
      if (m.hostPort && hp > 65535) {
        showToast(t('instances.create.invalidPort'), 'error')
        return
      }
      mappings.push({ containerPort: cp, hostPort: hp, protocol: m.protocol === 'udp' ? 'udp' : 'tcp' })
    }
    // 内核参数：tokenize 失败（引号不配对）先拦截
    let cmdline = ''
    if (injectCmdline) {
      const toks = tokenizeCmdline(cmdlineText)
      if (toks === null) {
        showToast(t('instances.create.tokenizeFailed'), 'error')
        return
      }
      // /cloudmachine/create 的 cmdline 是单个字符串（透传 TEBOX_CMDLINE），
      // token 数组以空格拼回（token 内已无空白歧义，tokenize 已处理引号）
      cmdline = toks.join(' ')
    }
    setSubmitting(true)
    try {
      const { gpu, kernel: advancedKernel } = advanced
      const params: V4CreateCloudMachineParams = {
        host,
        name: name.trim(),
        cpuCores: numOrZero(cpu),
        memoryMB: numOrZero(memory),
        diskMB: numOrZero(disk),
        variant,
        // gpu: '' = 服务端默认；其余为显式后端（virgl/gfxstream/mali）
        gpu,
        // 内核：选中项的 kernel_path 直接下发（默认第一项）；'' = 不传，走镜像默认内核
        kernel: advanced.kernel ? advancedKernel : kernel,
        // 内核参数：开关开 → 示范参数作为完整 cmdline 下发；关 → 不传（走镜像默认）
        cmdline,
        ports,
        adbPort: adb,
        portMappings: mappings,
      }
      const res = await V4Service.CreateCloudMachine(params)
      if (!res) {
        showToast(t('instances.create.failed', { message: t('instances.create.noResult') }), 'error')
        return
      }
      // 创建即自启（TEBOX_AUTOSTART），成功提示给 adb connect 信息（对齐 y4）
      showToast(t('instances.create.cloudMachineCreated', {
        name: res.name || res.id,
        adb: res.adbPort || '?',
      }))
      onCreated()
      onClose()
    } catch (e) {
      showToast(t('instances.create.failed', { message: String(e) }), 'error')
    } finally {
      setSubmitting(false)
    }
  }, [submitting, cpu, memory, disk, host, name, variant, kernel, injectCmdline, cmdlineText, advanced, portMappings, adbPort, portsStart, numOrZero, t, onCreated, onClose])

  const labelCls = 'text-xs text-gray-500 mb-1 block'

  return (
    <div
      className="fixed inset-0 bg-black/30 flex items-center justify-center z-50 modal-overlay"
      ref={rootRef}
      role="dialog"
      aria-modal="true"
      onKeyDown={e => { if (e.key === 'Escape' && !submitting) onClose() }}
    >
      <div className="bg-white rounded-lg shadow-xl w-[680px] max-w-[calc(100vw-32px)] max-h-[calc(100vh-48px)] flex flex-col modal-content" onClick={e => e.stopPropagation()}>
        {/* 头部 */}
        <div className="flex items-center px-5 pt-4 pb-3 border-b border-gray-100">
          <h3 className="text-sm font-semibold text-gray-800">{t('instances.create.title')}</h3>
          <button
            onClick={onClose}
            disabled={submitting}
            className="ml-auto text-gray-400 hover:text-gray-600 disabled:opacity-40 cursor-pointer"
            aria-label={t('button.cancel')}
          >
            <X size={16} />
          </button>
        </div>

        {/* 表单（可滚动）：640px 两列分区 */}
        <div className="px-5 py-4 flex flex-col gap-4 overflow-y-auto">
          {/* ── 基础区 ── */}
          <section className="flex flex-col gap-3">
            <h4 className="text-xs font-medium text-gray-400 uppercase tracking-wide">{t('instances.create.sectionBasic')}</h4>

            <div className="grid grid-cols-2 gap-3">
              <label className="flex flex-col gap-1">
                <span className={labelCls}>{t('instances.create.name')}</span>
                <input
                  className={fieldCls}
                  value={name}
                  onChange={e => setName(e.target.value)}
                  placeholder={t('instances.create.namePlaceholderCloud')}
                  disabled={submitting}
                  autoFocus
                />
              </label>
              <label className="flex flex-col gap-1">
                <span className={labelCls}>{t('instances.create.image')}</span>
                <Select
                  value={variant}
                  onChange={setVariant}
                  options={imageOptions}
                  disabled={submitting || loadingOptions}
                  buttonClassName="h-8"
                  searchable
                />
              </label>
            </div>
            {loadingOptions && (
              <span className="flex items-center gap-1 text-[11px] text-gray-400">
                <Loader2 size={11} className="animate-spin" />
                {t('instances.create.loadingImages')}
              </span>
            )}
            {!loadingOptions && optionsError && (
              <span className="text-[11px] text-amber-600">{optionsError}</span>
            )}
            {!loadingOptions && !optionsError && images.length === 0 && (
              <span className="text-[11px] text-gray-400">{t('instances.create.noImages')}</span>
            )}

            <div className="grid grid-cols-3 gap-3">
              <label className="flex flex-col gap-1">
                <span className={labelCls}>{t('instances.create.cpu')}</span>
                <input className={fieldCls} value={cpu} onChange={e => setCpu(e.target.value)} inputMode="numeric" disabled={submitting} />
              </label>
              <label className="flex flex-col gap-1">
                <span className={labelCls}>{t('instances.create.memory')}</span>
                <input className={fieldCls} value={memory} onChange={e => setMemory(e.target.value)} inputMode="numeric" disabled={submitting} />
              </label>
              <label className="flex flex-col gap-1">
                <span className={labelCls}>{t('instances.create.disk')}</span>
                <input className={fieldCls} value={disk} onChange={e => setDisk(e.target.value)} inputMode="numeric" disabled={submitting} />
              </label>
            </div>
          </section>

          {/* ── 高级区（常开分区，镜像/内核不再藏在二级折叠里）── */}
          <section className="flex flex-col gap-3 border-t border-gray-100 pt-3">
            <h4 className="text-xs font-medium text-gray-400 uppercase tracking-wide">{t('host:updateConfig.advanced')}</h4>
            <p className="text-[11px] text-gray-400 leading-relaxed -mt-1">{t('instances.create.cloudAdvancedHint')}</p>

            <div className="grid grid-cols-2 gap-3">
              {/* GPU 下拉（create 三态：默认/三种后端），直接平铺不折叠 */}
              <label className="flex flex-col gap-1">
                <span className={labelCls}>{t('host:updateConfig.gpu')}</span>
                <Select
                  value={advanced.gpu}
                  onChange={v => setAdvanced({ ...advanced, gpu: v })}
                  options={[
                    { value: '', label: t('host:updateConfig.gpuServerDefault') },
                    { value: 'gfxstream', label: 'gfxstream' },
                    { value: 'virgl', label: 'virgl' },
                    { value: 'mali', label: 'mali' },
                  ]}
                  disabled={submitting}
                  buttonClassName="h-8"
                />
              </label>
              {/* 内核下拉：并行拉取 GET /android/kernels，默认选第一项；拉取失败/列表为空时
                  只剩「镜像默认」一项（不传 kernel 参数，走镜像内置内核） */}
              <label className="flex flex-col gap-1">
                <span className={labelCls}>{t('instances.create.kernel')}</span>
                <Select
                  value={kernel}
                  onChange={setKernel}
                  options={kernelOptions}
                  disabled={submitting || loadingOptions}
                  buttonClassName="h-8"
                />
              </label>
            </div>

            {/* 内核参数（开关 + 原地展开编辑区） */}
            <div className="flex flex-col gap-1">
              <label className="flex items-center gap-2 text-xs text-gray-600">
                <input
                  type="checkbox"
                  checked={injectCmdline}
                  onChange={e => setInjectCmdline(e.target.checked)}
                  disabled={submitting}
                />
                {t('instances.create.kernelParams')}
              </label>
              <div
                className={`grid transition-[grid-template-rows,opacity] duration-200 ease-out ${
                  injectCmdline ? 'grid-rows-[1fr] opacity-100' : 'grid-rows-[0fr] opacity-0'
                } ${injectCmdline ? '' : 'invisible'}`}
              >
                <div className="overflow-hidden">
                  <textarea
                    rows={5}
                    className={fieldCls + ' font-mono text-[11px] leading-5'}
                    value={cmdlineText}
                    onChange={e => setCmdlineText(e.target.value)}
                    placeholder={t('instances.create.kernelParamsPlaceholder')}
                    disabled={submitting}
                    tabIndex={injectCmdline ? 0 : -1}
                    spellCheck={false}
                  />
                </div>
              </div>
            </div>

            {/* 端口区（仅 /cloudmachine/create 支持） */}
            <div className="grid grid-cols-2 gap-3">
              <label className="flex flex-col gap-1">
                <span className={labelCls}>{t('instances.create.adbPort')}</span>
                <input
                  className={fieldCls}
                  value={adbPort}
                  onChange={e => setAdbPort(e.target.value)}
                  inputMode="numeric"
                  placeholder={t('instances.create.autoPlaceholder')}
                  disabled={submitting}
                />
                <span className="text-[11px] text-gray-400">{t('instances.create.adbPortHint')}</span>
              </label>
              <label className="flex flex-col gap-1">
                <span className={labelCls}>{t('instances.create.portsStart')}</span>
                <input
                  className={fieldCls}
                  value={portsStart}
                  onChange={e => setPortsStart(e.target.value)}
                  inputMode="numeric"
                  placeholder={t('instances.create.autoPlaceholder')}
                  disabled={submitting}
                />
                <span className="text-[11px] text-gray-400">{t('instances.create.portsStartHint')}</span>
              </label>
            </div>

            {/* 自定义端口映射列表 */}
            <div className="flex flex-col gap-1.5">
              <span className={labelCls}>{t('instances.create.portMappings')}</span>
              {portMappings.map((m, idx) => (
                <div key={idx} className="flex items-center gap-2">
                  <input
                    className={fieldCls + ' flex-1'}
                    value={m.containerPort || ''}
                    onChange={e => updateMapping(idx, { containerPort: portOrZero(e.target.value) })}
                    inputMode="numeric"
                    placeholder={t('instances.create.containerPortPlaceholder')}
                    disabled={submitting}
                  />
                  <input
                    className={fieldCls + ' flex-1'}
                    value={m.hostPort || ''}
                    onChange={e => updateMapping(idx, { hostPort: portOrZero(e.target.value) })}
                    inputMode="numeric"
                    placeholder={t('instances.create.hostPortPlaceholder')}
                    disabled={submitting}
                  />
                  <div className="w-24">
                    <Select
                      value={m.protocol === 'udp' ? 'udp' : 'tcp'}
                      onChange={v => updateMapping(idx, { protocol: v })}
                      options={PROTOCOL_OPTIONS}
                      disabled={submitting}
                      buttonClassName="h-8"
                    />
                  </div>
                  <button
                    onClick={() => removeMapping(idx)}
                    disabled={submitting}
                    className="p-1.5 text-gray-400 hover:text-red-500 disabled:opacity-40 cursor-pointer"
                    aria-label={t('instances.create.removeMapping')}
                  >
                    <Trash2 size={14} />
                  </button>
                </div>
              ))}
              <button
                onClick={addMapping}
                disabled={submitting}
                className="w-full flex items-center justify-center gap-1 py-1.5 border border-dashed border-gray-300 rounded-md text-xs text-gray-500 hover:border-blue-400 hover:text-blue-500 disabled:opacity-40 cursor-pointer"
              >
                <Plus size={13} />
                {t('instances.create.addMapping')}
              </button>
            </div>
          </section>
        </div>

        {/* 底部 */}
        <div className="flex justify-end gap-2 px-5 py-3 border-t border-gray-100">
          <button
            onClick={onClose}
            disabled={submitting}
            className="px-3 py-1.5 text-xs bg-gray-100 rounded hover:bg-gray-200 text-gray-700 disabled:opacity-50 cursor-pointer"
          >
            {t('button.cancel')}
          </button>
          <button
            onClick={submit}
            disabled={submitting}
            className="flex items-center gap-1 px-3 py-1.5 text-xs bg-blue-500 rounded hover:bg-blue-600 text-white disabled:opacity-60 cursor-pointer"
          >
            {submitting && <Loader2 size={12} className="animate-spin" />}
            {submitting ? t('instances.create.submitting') : t('instances.create.submit')}
          </button>
        </div>
      </div>
    </div>
  )
}
