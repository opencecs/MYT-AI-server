// 上传目录快捷选择胶囊（批量上传的目标目录预设选择）。

import { useTranslation } from 'react-i18next'
import { Check } from 'lucide-react'
import { UPLOAD_DEFAULT_DIR, UPLOAD_DIR_PRESETS } from './uploadDirOptions'

interface Props {
  /** 当前输入框值（空串视为默认 /sdcard/upload） */
  value: string
  /** 是否禁用（当所选文件全部为 .apk/.apks/.xapk 安装包时禁用） */
  disabled?: boolean
  /** 点击目录快捷项回填（点默认目录传空串，维持默认不 mv 语义） */
  onPick: (dir: string) => void
}

/**
 * UploadDirChips — 目标目录常用目录快捷选择（带语义名称与路径末段，悬停查看完整路径）。
 * 空串与 /sdcard/upload 统一高亮「默认」项，禁用态明确反馈且不响应点击。
 */
export default function UploadDirChips({ value, disabled = false, onPick }: Props) {
  const { t } = useTranslation()
  const current = value.trim()

  return (
    <div className="flex flex-wrap gap-1.5">
      {UPLOAD_DIR_PRESETS.map(preset => {
        const active = preset.isDefault
          ? current === '' || current === UPLOAD_DEFAULT_DIR
          : current === preset.path
        return (
          <button
            key={preset.path}
            type="button"
            disabled={disabled}
            onClick={() => onPick(preset.isDefault ? '' : preset.path)}
            title={preset.path}
            className={`inline-flex items-center gap-1 h-7 px-2.5 rounded-[8px] text-[11.5px] border transition-all ${
              disabled
                ? 'bg-[#f3f4f6] border-[#e5e7eb] text-[#9ca3af] cursor-not-allowed opacity-70'
                : active
                  ? 'bg-[#eaf3ff] border-[#93c5fd] text-[#1677ff] font-medium shadow-[0_1px_2px_rgba(22,119,255,0.08)] cursor-pointer'
                  : 'bg-white border-[#e5e7eb] text-[#4b5563] hover:border-[#93c5fd] hover:text-[#1677ff] hover:bg-[#f8fbff] cursor-pointer'
            }`}
          >
            {active && !disabled && <Check size={11.5} className="shrink-0" strokeWidth={2.5} />}
            <span>{t(preset.labelKey, { defaultValue: preset.defaultLabel })}</span>
            <span className={`font-mono text-[10.5px] ${active && !disabled ? 'text-[#1677ff]/75' : 'text-[#9ca3af]'}`}>
              {preset.shortDir}
            </span>
          </button>
        )
      })}
    </div>
  )
}
