import { useState, useEffect, useLayoutEffect, useRef } from 'react'
import { createPortal } from 'react-dom'
import { useTranslation } from 'react-i18next'
import { formatOsVer, labelCls, type DisplayMirror } from '../lib/CreateInstanceConstants'
import { useDropdownEnter } from '../../../../hooks/ui/anim/useModalAnimation'

/** CreateImageDropdown 的入参（从 CreateInstanceModal.tsx 拆出，创建云机的增强版镜像下拉） */
export interface CreateImageDropdownProps {
  value: string
  onChange: (url: string) => void
  mirrors: DisplayMirror[]
  hasLoadError: boolean
  customUrl: string
  onCustomUrlChange: (v: string) => void
  /** v2 模式：面板加高显示「共 N 条」；版本左栏为展示层筛选（v2 的 mirrors 是无版本过滤的全量） */
  isV2?: boolean
  androidVersion: string
  onAndroidVersionChange: (v: string) => void
  availableVersions: string[]
  versionMirrorCount: Record<string, number>
}

/**
 * 创建云机的镜像下拉（左栏安卓版本 + 右栏镜像列表 + 自定义镜像，双栏 portal 面板）。
 * 与 lib/MirrorDropdown（更新云机用的简版）区分；行为与原内联实现逐行等价。
 */
export function CreateImageDropdown(p: CreateImageDropdownProps) {
  const [open, setOpen] = useState(false)
  // v2 左栏选中版本（'' = 全部）；非 v2 的版本过滤走父级 onAndroidVersionChange 链路，与此无关
  const [v2Ver, setV2Ver] = useState('')
  const ref = useRef<HTMLDivElement>(null)
  const panelRef = useRef<HTMLDivElement>(null)
  const [pos, setPos] = useState({ top: 0, left: 0, width: 0 })
  const { t } = useTranslation()
  useDropdownEnter(panelRef, open)

  useEffect(() => {
    if (!open) return
    const handler = (e: MouseEvent) => {
      if (ref.current && !ref.current.contains(e.target as Node) && panelRef.current && !panelRef.current.contains(e.target as Node)) setOpen(false)
    }
    document.addEventListener('mousedown', handler)
    return () => document.removeEventListener('mousedown', handler)
  }, [open])

  useLayoutEffect(() => {
    if (!open || !ref.current) return
    const panelW = 480, panelH = p.isV2 ? 380 : 224
    const update = () => {
      const rect = ref.current!.getBoundingClientRect()
      const spaceBelow = window.innerHeight - rect.bottom
      const top = spaceBelow < panelH + 8 ? rect.top - panelH - 4 : rect.bottom + 4
      // 左右两栏需宽面板；超出右边时右对齐避免溢出屏幕
      let left = rect.left
      if (left + panelW > window.innerWidth - 8) left = window.innerWidth - panelW - 8
      if (left < 8) left = 8
      setPos({ top, left, width: panelW })
    }
    update()
    window.addEventListener('scroll', update, true)
    window.addEventListener('resize', update)
    return () => { window.removeEventListener('scroll', update, true); window.removeEventListener('resize', update) }
  }, [open])

  const selected = p.mirrors.find(m => m.url === p.value)
  const isCustom = p.value === '__custom__'
  // v2：左栏版本为展示层筛选（不回写数据链，保持「全量默认」语义）；非 v2 沿用原 props 列表
  const listed = p.isV2 && v2Ver
    ? p.mirrors.filter(m => m.os_ver === `and${v2Ver}`)
    : p.mirrors

  return (
    <div ref={ref} className="relative">
      <label className={labelCls}>{t('host:create.image')}</label>
      <button type="button" onClick={() => setOpen(!open)}
        className={`w-full flex items-center justify-between bg-gray-50 text-sm px-3 py-1.5 rounded-lg border text-left ${open ? 'border-blue-400' : 'border-gray-200 hover:border-gray-300'}`}>
        <span className={selected || isCustom ? 'text-gray-700' : 'text-gray-400'}>
          {isCustom
            ? t('host:create.customImage')
            : selected ? <>{selected.name} <span className="text-gray-400">({formatOsVer(selected.os_ver)})</span></> : t('host:create.selectImage')}
        </span>
        <svg className={`w-3 h-3 text-gray-400 transition-transform ${open ? 'rotate-180' : ''}`} fill="none" viewBox="0 0 24 24" stroke="currentColor" strokeWidth={2}><path strokeLinecap="round" strokeLinejoin="round" d="M19 9l-7 7-7-7" /></svg>
      </button>
      {open && createPortal(
        <div ref={panelRef} style={{ position: 'fixed', top: pos.top, left: pos.left, width: pos.width, zIndex: 9999 }}
          className={`bg-white border border-gray-200 rounded-lg shadow-xl flex ${p.isV2 ? 'h-[380px]' : 'h-56'}`}>
          {/* 左栏：安卓版本（v2 为组件内展示层筛选；非 v2 走父级 androidVersion 过滤链） */}
          <div className="w-20 border-r border-gray-100 overflow-y-auto shrink-0">
            {p.isV2 && (
              <button type="button"
                className={`w-full px-2 py-1.5 text-left text-sm whitespace-nowrap ${v2Ver === '' ? 'bg-blue-50 text-blue-600 font-medium' : 'text-gray-600 hover:bg-blue-50'}`}
                onClick={() => setV2Ver('')}>
                {t('host:create.allVersions')}
              </button>
            )}
            {p.availableVersions.map(v => {
              const count = p.versionMirrorCount[v] ?? 0
              const disabled = count === 0
              const active = p.isV2 ? v2Ver === v : v === p.androidVersion
              return (
                <button key={v} type="button"
                  disabled={disabled}
                  onClick={() => !disabled && (p.isV2 ? setV2Ver(v) : p.onAndroidVersionChange(v))}
                  className={`w-full px-2 py-1.5 text-left text-sm whitespace-nowrap ${disabled ? 'text-gray-300 cursor-not-allowed' : active ? 'bg-blue-50 text-blue-600 font-medium' : 'text-gray-600 hover:bg-blue-50'}`}>
                  安卓 {v}
                </button>
              )
            })}
          </div>
          {/* 右栏：自定义镜像置顶 + 镜像列表（v2 按左栏展示层筛选，默认全量；非 v2 按版本过滤后） */}
          <div className="flex-1 overflow-y-auto">
            <button type="button"
              onClick={() => { p.onChange('__custom__'); setOpen(false) }}
              className={`w-full px-3 py-1.5 text-left text-sm border-b border-gray-100 hover:bg-blue-50 ${isCustom ? 'bg-blue-50 text-blue-600 font-medium' : 'text-gray-600'}`}>
              {t('host:create.customImage')}
            </button>
            {p.isV2 && (
              <div className="sticky top-0 bg-white px-3 py-1.5 text-[10px] text-gray-400 border-b border-gray-100">
                {t('host:create.mirrorTotal', { count: listed.length })}
              </div>
            )}
            {listed.map(m => (
              <button key={m.id} type="button"
                onClick={() => { p.onChange(m.url); setOpen(false) }}
                className={`w-full px-3 py-1.5 text-left text-sm hover:bg-blue-50 flex items-center gap-2 ${m.url === p.value ? 'bg-blue-50' : ''}`}>
                <span className="truncate flex-1">{m.name}</span>
                <span className={`shrink-0 px-1.5 py-px rounded text-[10px] font-medium ${m.source === 'local' ? 'bg-green-50 text-green-600' : m.source === 'special' ? 'bg-purple-50 text-purple-600' : 'bg-gray-100 text-gray-500'}`}>
                  {m.source === 'local' ? t('host:create.imageLocal') : m.source === 'special' ? t('host:create.imageSpecial') : t('host:create.imageOnline')}
                </span>
              </button>
            ))}
            {p.mirrors.length === 0 && p.hasLoadError && <div className="px-3 py-2 text-xs text-gray-400">{t('host:create.imageLoadFailed')}</div>}
            {p.mirrors.length === 0 && !p.hasLoadError && <div className="px-3 py-2 text-xs text-gray-400">{t('host:create.noCompatibleImage')}</div>}
          </div>
        </div>,
      document.body)}
      {p.value === '__custom__' && (
        <input type="text" value={p.customUrl} onChange={e => p.onCustomUrlChange(e.target.value)}
          placeholder={t('host:create.customImagePlaceholder')}
          className="mt-1 w-full text-sm px-3 py-1.5 rounded-lg border border-gray-200 outline-none focus:border-blue-400 bg-white" />
      )}
    </div>
  )
}
