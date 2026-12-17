import { ChevronDown } from 'lucide-react'
import { useState, type ReactNode } from 'react'
import { useTranslation } from 'react-i18next'
import Select from '../../../../components/ui/Select'

/**
 * V4 启动覆盖项（高级选项）的共享表单控件：Create / UpdateConfig 两个弹窗复用。
 *
 * 字段语义（对齐服务端 optional / StringList 协议，见 internal/v4host/update.go）：
 *   - GPU：下拉三态 —— 不变（仅 update）/ 默认（清除覆盖）/ 显式指定
 *   - Kernel / 三件套：文本框 + 可选「清除」勾选框（勾选 = 显式回退变体默认）
 *   - cmdline / append：文本框 + 可选「清除」勾选框（勾选 = 下发 "[]" 清空）
 *
 * 【2026-XX 精简】UI 暂只暴露 GPU 后端一项（create 默认 virgl）；Kernel / cmdline /
 * append / 三件套的字段结构与编辑逻辑（AdvancedOverrides / emptyOverrides /
 * ClearableField）原样保留但未在 UI 渲染，待后续开放时把下方被注释的
 * ClearableField 块恢复渲染即可，i18n key（host:updateConfig.kernel 等）未删。
 */

export interface AdvancedOverrides {
  /** GPU 覆盖值；undefined = 不变（update）/ 走默认（create 由调用方转空串） */
  gpu: string
  kernel: string
  cmdline: string
  append: string
  systemImage: string
  vendorImage: string
  initramfsImage: string
  /** 「清除」勾选组：勾选 = 显式下发清除（回退变体默认），未勾 = 留空即不变 */
  cleared: Record<'kernel' | 'cmdline' | 'append' | 'systemImage' | 'vendorImage' | 'initramfsImage', boolean>
}

/** update 弹窗初始态：全部不变（gpu 用 '' 表示不变，gpuUseDefault 表示清除覆盖） */
export function emptyOverrides(): AdvancedOverrides {
  return {
    gpu: '', kernel: '', cmdline: '', append: '',
    systemImage: '', vendorImage: '', initramfsImage: '',
    cleared: { kernel: false, cmdline: false, append: false, systemImage: false, vendorImage: false, initramfsImage: false },
  }
}

interface Props {
  /** change 模式：true = 带「保持不变 / 清除覆盖」语义（update）；false = 纯可选（create） */
  changeMode: boolean
  value: AdvancedOverrides
  onChange: (v: AdvancedOverrides) => void
  disabled?: boolean
  /** 额外的折叠区内容，渲染在 GPU 字段之后。按模式差异由调用方决定是否传入
   *  （如 create 弹窗传内核参数块；update 不传 = 折叠区保持 GPU-only）。 */
  children?: ReactNode
}

// 【2026-XX 精简】fieldCls 目前仅被注释掉的 ClearableField 使用，保留待恢复
// const fieldCls = 'w-full rounded-md border border-gray-300 bg-white px-2.5 py-1.5 text-sm text-gray-700 outline-none placeholder:text-gray-400 focus:border-blue-400 disabled:bg-gray-50 disabled:text-gray-400'
const labelCls = 'text-xs text-gray-500 mb-1 block'

/** 带可选「清除」勾选的文本字段（kernel / 三件套 / cmdline / append 通用）。
 *  【2026-XX 精简】UI 暂未暴露，整体注释保留；恢复时连同组件内 setCleared 与
 *  渲染区的 ClearableField JSX 一起取消注释。 */
/* function ClearableField(props: {
  label: string
  placeholder: string
  value: string
  cleared: boolean
  changeMode: boolean
  disabled?: boolean
  multiline?: boolean
  onValue: (v: string) => void
  onCleared: (v: boolean) => void
}) {
  const { t } = useTranslation()
  const { label, placeholder, value, cleared, changeMode, disabled, multiline, onValue, onCleared } = props
  return (
    <div className="flex flex-col gap-1">
      <div className="flex items-center justify-between">
        <span className={labelCls + ' mb-0'}>{label}</span>
        {changeMode && (
          <label className="flex items-center gap-1 text-[11px] text-gray-500 cursor-pointer">
            <input type="checkbox" checked={cleared} onChange={e => onCleared(e.target.checked)} disabled={disabled} />
            {t('host:updateConfig.clearCheckbox')}
          </label>
        )}
      </div>
      {multiline ? (
        <textarea rows={2} className={fieldCls} value={value} placeholder={placeholder}
          onChange={e => onValue(e.target.value)} disabled={disabled || cleared} />
      ) : (
        <input type="text" className={fieldCls} value={value} placeholder={placeholder}
          onChange={e => onValue(e.target.value)} disabled={disabled || cleared} />
      )}
    </div>
  )
} */

export default function AdvancedOptionsSection({ changeMode, value, onChange, disabled, children }: Props) {
  const { t } = useTranslation()
  const [open, setOpen] = useState(false)
  const set = (patch: Partial<AdvancedOverrides>) => onChange({ ...value, ...patch })
  // 【2026-XX 精简】UI 暂未暴露「清除」勾选，setCleared 暂注释；恢复时与 ClearableField 一起放开
  // const setCleared = (k: keyof AdvancedOverrides['cleared'], v: boolean) =>
  //   onChange({ ...value, cleared: { ...value.cleared, [k]: v } })

  const gpuOptions = changeMode
    ? [
        { value: '', label: t('host:updateConfig.gpuUnset') },
        { value: '__default__', label: t('host:updateConfig.gpuDefault') },
        { value: 'gfxstream', label: 'gfxstream' },
        { value: 'virgl', label: 'virgl' },
        { value: 'mali', label: 'mali' },
      ]
    : [
        // create 模式：'' = 服务端默认（不传 gpu）；默认选中值由调用方（CreateInstanceV4Dialog）给 virgl
        { value: '', label: t('host:updateConfig.gpuServerDefault') },
        { value: 'gfxstream', label: 'gfxstream' },
        { value: 'virgl', label: 'virgl' },
        { value: 'mali', label: 'mali' },
      ]

  return (
    <div className="border border-gray-200 rounded-lg overflow-hidden">
      <button
        type="button"
        onClick={() => setOpen(o => !o)}
        className="w-full flex items-center gap-1 px-3 py-2 text-xs text-gray-600 hover:bg-gray-50 cursor-pointer"
        disabled={disabled}
      >
        <ChevronDown
          size={13}
          className={`transition-transform duration-200 ${open ? '' : '-rotate-90'}`}
        />
        <span className="font-medium">{t('host:updateConfig.advanced')}</span>
      </button>
      {/* 折叠动画：grid-template-rows 0fr→1fr 过渡（高度自适应，无 max-height 硬编码），
          内容区 opacity + visibility 同步过渡；visibility 延迟保证收起完成后不可聚焦/不可见。
          注意内容必须常驻 DOM——卸载重建会丢掉表单聚焦态，且 transition 需要稳定的 DOM 节点。 */}
      <div
        className={`grid transition-[grid-template-rows,opacity] duration-200 ease-out ${
          open ? 'grid-rows-[1fr] opacity-100' : 'grid-rows-[0fr] opacity-0'
        } ${open ? '' : 'invisible'}`}
      >
        <div className="overflow-hidden">
          <div className="px-3 pb-3 flex flex-col gap-3 border-t border-gray-100 pt-2.5">
          {/* 精简后只暴露 GPU；提示文案按模式区分 */}
          <p className="text-[11px] text-gray-400 leading-relaxed">
            {changeMode ? t('host:updateConfig.advancedHint') : t('host:updateConfig.advancedHintGpuOnly')}
          </p>

          <label className="flex flex-col gap-1">
            <span className={labelCls}>{t('host:updateConfig.gpu')}</span>
            <Select value={value.gpu} onChange={v => set({ gpu: v })} options={gpuOptions} disabled={disabled} buttonClassName="h-8" />
          </label>

          {children}

          {/* 以下字段 UI 暂未暴露（只保留 GPU 后端）；结构/i18n/逻辑已保留，恢复时直接取消注释 */}
          {/* <ClearableField
            label={t('host:updateConfig.kernel')}
            placeholder={t('host:updateConfig.kernelPlaceholder')}
            value={value.kernel} cleared={value.cleared.kernel} changeMode={changeMode} disabled={disabled}
            onValue={v => set({ kernel: v })} onCleared={v => setCleared('kernel', v)}
          />

          <ClearableField
            label={t('host:updateConfig.cmdline')}
            placeholder={t('host:updateConfig.cmdlinePlaceholder')}
            value={value.cmdline} cleared={value.cleared.cmdline} changeMode={changeMode} disabled={disabled} multiline
            onValue={v => set({ cmdline: v })} onCleared={v => setCleared('cmdline', v)}
          />

          <ClearableField
            label={t('host:updateConfig.append')}
            placeholder={t('host:updateConfig.appendPlaceholder')}
            value={value.append} cleared={value.cleared.append} changeMode={changeMode} disabled={disabled} multiline
            onValue={v => set({ append: v })} onCleared={v => setCleared('append', v)}
          />

          <ClearableField
            label={t('host:updateConfig.systemImage')}
            placeholder={t('host:updateConfig.imagePlaceholder')}
            value={value.systemImage} cleared={value.cleared.systemImage} changeMode={changeMode} disabled={disabled}
            onValue={v => set({ systemImage: v })} onCleared={v => setCleared('systemImage', v)}
          />
          <ClearableField
            label={t('host:updateConfig.vendorImage')}
            placeholder={t('host:updateConfig.imagePlaceholder')}
            value={value.vendorImage} cleared={value.cleared.vendorImage} changeMode={changeMode} disabled={disabled}
            onValue={v => set({ vendorImage: v })} onCleared={v => setCleared('vendorImage', v)}
          />
          <ClearableField
            label={t('host:updateConfig.initramfsImage')}
            placeholder={t('host:updateConfig.imagePlaceholder')}
            value={value.initramfsImage} cleared={value.cleared.initramfsImage} changeMode={changeMode} disabled={disabled}
            onValue={v => set({ initramfsImage: v })} onCleared={v => setCleared('initramfsImage', v)}
          /> */}
          </div>
        </div>
      </div>
    </div>
  )
}
