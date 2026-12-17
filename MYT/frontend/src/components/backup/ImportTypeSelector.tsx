import { useEffect, useState } from 'react'
import * as SdkApiService from '../../../bindings/github.com/moyunteng/myt/services/sdkapi/sdkapiservicewrapper'

export type ImportAndroidType = 'auto' | 'V2' | 'V3'

/** 将前端导入类型选项转为后端接口入参（auto → "" 走自动识别）。 */
export function toApiAndroidType(t: ImportAndroidType): string {
  return t === 'auto' ? '' : t
}

interface Props {
  /** 备份来源：local（本地备份/自选文件，支持读包预检）| device（设备端备份） */
  source: 'local' | 'device'
  /** 本机备份名或绝对文件路径（local 模式下用于快速读取包内 myt.json 预检结果） */
  machineName?: string
  /** 外部已预检出的类型（如 SelectLocalBackupFile 已同步返回，避免二次读包） */
  detectedHint?: string
  value: ImportAndroidType
  onChange: (next: ImportAndroidType) => void
}

/**
 * 统一的导入类型选择器（自动识别 / 容器 / 模拟器）：
 * 常驻展示，无需先选中文件；在本地文件模式下选中备份后自动回显识别结果，
 * 在设备备份模式下同样支持手动强制指定容器或模拟器。
 */
export function ImportTypeSelector({ source, machineName, detectedHint, value, onChange }: Props) {
  const [detected, setDetected] = useState<'idle' | 'loading' | 'V2' | 'V3' | 'unknown'>('idle')

  useEffect(() => {
    let cancelled = false
    if (source !== 'local') {
      setDetected('idle')
      return
    }
    if (!machineName) {
      setDetected('idle')
      return
    }
    if (detectedHint === 'V2' || detectedHint === 'V3') {
      setDetected(detectedHint)
      return
    }
    setDetected('loading')
    SdkApiService.DetectLocalBackupType(machineName)
      .then(res => {
        if (cancelled) return
        if (res === 'V2' || res === 'V3') setDetected(res)
        else setDetected('unknown')
      })
      .catch(() => {
        if (!cancelled) setDetected('unknown')
      })
    return () => { cancelled = true }
  }, [source, machineName, detectedHint])

  const options: { key: ImportAndroidType; label: string }[] = [
    { key: 'auto', label: '自动识别' },
    { key: 'V2', label: '容器' },
    { key: 'V3', label: '模拟器' },
  ]

  const renderBadge = () => {
    if (source === 'device') {
      return <span className="text-[11px] text-[#8c95a4]">默认按备份自动识别，可手动指定</span>
    }
    if (detected === 'idle') {
      return <span className="text-[11px] text-[#8c95a4]">选择备份后自动识别</span>
    }
    if (detected === 'loading') {
      return <span className="text-[11px] text-[#8c95a4]">识别中...</span>
    }
    if (detected === 'V2') {
      return <span className="text-[11px] font-medium px-2 py-0.5 rounded-full bg-[#eaf3ff] text-[#1677ff]">已识别：容器</span>
    }
    if (detected === 'V3') {
      return <span className="text-[11px] font-medium px-2 py-0.5 rounded-full bg-[#ecfdf3] text-[#16a34a]">已识别：模拟器</span>
    }
    return <span className="text-[11px] font-medium px-2 py-0.5 rounded-full bg-[#fffbeb] text-[#d97706]">未识别，建议手动选择</span>
  }

  return (
    <div className="space-y-1.5">
      <div className="flex items-center justify-between gap-2">
        <span className="text-[12px] font-medium text-[#374151]">导入类型</span>
        {renderBadge()}
      </div>
      <div className="grid grid-cols-3 bg-[#eef1f6] rounded-[9px] p-[3px] gap-0.5">
        {options.map(opt => {
          const active = value === opt.key
          return (
            <button
              key={opt.key}
              type="button"
              onClick={() => onChange(opt.key)}
              className={`text-[12.5px] py-1.5 rounded-[7px] transition-all cursor-pointer ${
                active
                  ? 'bg-white text-[#1677ff] font-medium shadow-[0_1px_2px_rgba(0,0,0,0.06)]'
                  : 'text-[#6b7280] hover:text-[#111827]'
              }`}
            >
              {opt.label}
            </button>
          )
        })}
      </div>
    </div>
  )
}
