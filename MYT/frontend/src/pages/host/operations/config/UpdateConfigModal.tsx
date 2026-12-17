// 修改配置弹窗（V4 POST /android/update）。

import { useState, useRef } from 'react'
import { useTranslation } from 'react-i18next'
import * as SdkApiService from '../../../../../bindings/github.com/moyunteng/myt/services/sdkapi/sdkapiservicewrapper'
import type { UpdateAndroidArgs } from '../../../../../bindings/github.com/moyunteng/myt/services/sdkapi/models'
import { AndroidInfo } from '../../../../types/index'
import { getErrorMessage } from '../../../../utils/ui/error'
import { showToast } from '../../../../components/ui/Toast'
import { useModalEnter } from '../../../../hooks/ui/anim/useModalAnimation'
import AdvancedOptionsSection, { emptyOverrides, type AdvancedOverrides } from './AdvancedOptionsSection'
import { tokenizeCmdline, stringListToWire } from './cmdlineTokenize'

interface Props {
  android: AndroidInfo
  onClose: () => void
}

const inputCls = 'w-full bg-gray-50 text-sm px-3 py-1.5 rounded-lg border border-gray-200 focus:border-blue-400 focus:outline-none'
const labelCls = 'text-xs text-gray-500 mb-1 block'

/**
 * V4 修改云机配置弹窗（POST /android/update）。
 *
 * 字段：CPU / 内存 / 磁盘 + 可选改名 + 高级启动覆盖项（已精简为仅 GPU 后端，
 * AdvancedOptionsSection 折叠区，changeMode 三态：保持不变/清除覆盖/显式指定；
 * kernel/cmdline/append/三件套 UI 暂未暴露，advanced 里恒为空 → 不下发）。
 * 预填当前配额（WS snapshot / REST 列表随实例下发到 androidList）。
 * 部分更新语义：留空 = 不改该字段。
 *
 * SDK 语义 applied on the next StartInstance：全状态可提交（2026-10 放开）——
 * 停止态提示「下次开机生效」，running 态提示「重启实例后生效」，由前端控制文案。
 */
export default function UpdateConfigModal({ android, onClose }: Props) {
  const rootRef = useRef<HTMLDivElement>(null)
  useModalEnter(rootRef)
  const { t } = useTranslation()
  const [name, setName] = useState(android.name)
  const [cpu, setCpu] = useState(android.cpuQuota ? String(android.cpuQuota) : '')
  const [memory, setMemory] = useState(android.memLimit ? String(Math.round(android.memLimit / 1048576)) : '')
  const [disk, setDisk] = useState(android.diskQuotaMB ? String(android.diskQuotaMB) : '')
  const [advanced, setAdvanced] = useState<AdvancedOverrides>(() => emptyOverrides())
  const [saving, setSaving] = useState(false)
  const running = android.status === 'running'

  // 正整数或空（空 = 不改该字段，部分更新）
  const numOrNull = (raw: string): number | null => {
    const trimmed = raw.trim()
    if (trimmed === '') return null
    const v = Number(trimmed)
    return Number.isFinite(v) && v > 0 ? Math.floor(v) : NaN
  }

  /** 高级字段 → UpdateAndroidArgs 的覆盖项三态（UI 已精简为仅 GPU，其余字段恒空 → 不下发）；tokenize 失败返回错误 key */
  const buildOverrides = (args: UpdateAndroidArgs): string | null => {
    const { gpu, kernel, cmdline, append, systemImage, vendorImage, initramfsImage, cleared } = advanced
    // GPU：'' = 不变；'__default__' = 清除（回退变体默认）；否则显式值
    if (gpu === '__default__') args.gpu = ''
    else if (gpu !== '') args.gpu = gpu
    const str = (v: string, key: 'kernel' | 'systemImage' | 'vendorImage' | 'initramfsImage') => {
      if (cleared[key]) (args[key] as string | null) = ''
      else if (v.trim() !== '') (args[key] as string | null) = v.trim()
    }
    str(kernel, 'kernel'); str(systemImage, 'systemImage'); str(vendorImage, 'vendorImage'); str(initramfsImage, 'initramfsImage')
    // cmdline/append：cleared = "[]" 清空；有 token = wire JSON；否则不下发
    for (const [text, key] of [[cmdline, 'cmdline'], [append, 'append']] as const) {
      if (cleared[key]) { (args[key] as string | null) = '[]'; continue }
      if (text.trim() === '') continue
      const toks = tokenizeCmdline(text)
      if (toks === null) return key
      ;(args[key] as string | null) = stringListToWire(toks)
    }
    return null
  }

  const handleSubmit = async () => {
    if (saving) return
    const cpuV = numOrNull(cpu)
    const memV = numOrNull(memory)
    const diskV = numOrNull(disk)
    for (const [label, v] of [
      [t('host:updateConfig.cpu'), cpuV],
      [t('host:updateConfig.memory'), memV],
      [t('host:updateConfig.disk'), diskV],
    ] as [string, number | null][]) {
      if (v !== null && Number.isNaN(v)) {
        showToast(t('host:updateConfig.invalidNumber', { field: label }), 'error')
        return
      }
    }
    const trimmedName = name.trim()
    const nameArg = trimmedName === android.name ? null : trimmedName
    if (nameArg !== null && nameArg === '') {
      showToast(t('host:updateConfig.nameEmpty'), 'error')
      return
    }
    const args: UpdateAndroidArgs = {
      name: nameArg, cpuCores: cpuV, memoryMB: memV, diskMB: diskV,
      systemImage: null, vendorImage: null, initramfsImage: null,
      gpu: null, kernel: null, cmdline: null, append: null,
    }
    const badKey = buildOverrides(args)
    if (badKey !== null) {
      showToast(t('host:updateConfig.tokenizeFailed'), 'error')
      return
    }
    const hasChange = [args.name, args.cpuCores, args.memoryMB, args.diskMB, args.gpu, args.kernel,
      args.systemImage, args.vendorImage, args.initramfsImage, args.cmdline, args.append].some(v => v != null)
    if (!hasChange) {
      showToast(t('host:updateConfig.noChange'), 'warning')
      return
    }
    setSaving(true)
    try {
      await SdkApiService.UpdateAndroid(android.ip, android.name, args)
      showToast(running ? t('host:updateConfig.savedRunning') : t('host:updateConfig.saved'), 'success')
      onClose()
    } catch (err) {
      showToast(getErrorMessage(err), 'error')
    } finally {
      setSaving(false)
    }
  }

  return (
    <div className="fixed inset-0 bg-black/30 flex items-center justify-center z-50 modal-overlay" ref={rootRef} onClick={onClose}>
      <div className="bg-white rounded-lg shadow-xl w-[420px] max-h-[86vh] flex flex-col modal-content" onClick={e => e.stopPropagation()}>
        <div className="px-6 py-3 border-b border-gray-100 flex items-center justify-between shrink-0">
          <h2 className="text-base font-semibold text-gray-800">{t('host:updateConfig.title')}</h2>
          <button onClick={onClose} className="text-gray-400 hover:text-gray-600 text-lg leading-none">&times;</button>
        </div>
        <div className="px-6 py-4 space-y-3 overflow-y-auto">
          <p className="text-xs text-amber-600 bg-amber-50 border border-amber-100 rounded-lg px-3 py-2">
            {running ? t('host:updateConfig.hintRunning') : t('host:updateConfig.hint')}
          </p>
          <div>
            <label className={labelCls}>{t('host:updateConfig.name')}</label>
            <input type="text" value={name} onChange={e => setName(e.target.value)} className={inputCls} />
          </div>
          <div className="flex gap-3">
            <div className="flex-1">
              <label className={labelCls}>{t('host:updateConfig.cpu')}</label>
              <input type="text" value={cpu} onChange={e => setCpu(e.target.value)} inputMode="numeric"
                placeholder={t('host:updateConfig.unchanged')} className={inputCls} />
            </div>
            <div className="flex-1">
              <label className={labelCls}>{t('host:updateConfig.memory')}</label>
              <input type="text" value={memory} onChange={e => setMemory(e.target.value)} inputMode="numeric"
                placeholder={t('host:updateConfig.unchanged')} className={inputCls} />
            </div>
            <div className="flex-1">
              <label className={labelCls}>{t('host:updateConfig.disk')}</label>
              <input type="text" value={disk} onChange={e => setDisk(e.target.value)} inputMode="numeric"
                placeholder={t('host:updateConfig.unchanged')} className={inputCls} />
            </div>
          </div>

          {/* 高级选项已精简为仅 GPU 后端（changeMode 三态），共享组件 */}
          <AdvancedOptionsSection changeMode value={advanced} onChange={setAdvanced} disabled={saving} />
        </div>
        <div className="flex justify-end gap-2 px-6 py-3 border-t border-gray-100 shrink-0">
          <button onClick={onClose} className="px-4 py-1.5 text-sm bg-gray-100 text-gray-700 rounded-lg hover:bg-gray-200">{t('button.cancel')}</button>
          <button onClick={handleSubmit} disabled={saving}
            className="px-4 py-1.5 text-sm bg-blue-500 text-white rounded-lg hover:bg-blue-600 disabled:opacity-50">
            {saving ? t('host:updateConfig.saving') : t('host:updateConfig.save')}
          </button>
        </div>
      </div>
    </div>
  )
}
