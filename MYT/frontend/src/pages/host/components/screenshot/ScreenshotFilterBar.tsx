import type { TFunction } from 'i18next'
import Select from '../../../../components/ui/Select'
import TagFilterDropdown from '../tags/TagFilterDropdown'

/**
 * 截图视图筛选区（从 ScreenshotView.tsx 抽出的纯展示组件）：
 * 设备下拉（单选+全部）+ 实例名搜索框 + 标签下拉多选（flat 布局）+ 窗口大小滑动条
 * + 单台投屏大小滑动条。行为与原内联实现逐行等价。
 */
export interface ScreenshotFilterBarProps {
  t: TFunction
  hideDeviceFilter?: boolean
  deviceOptions: string[]
  selectedDeviceKey: string
  onSelectDevice: (k: string) => void
  hideSearch?: boolean
  searchKw: string
  onSearch: (kw: string) => void
  layout: 'device' | 'flat'
  hasFilterBar: boolean
  selectedTags: Set<string>
  allTags: string[]
  onToggleTag: (tag: string) => void
  onClearTags: () => void
  onTagsDropdownOpen?: () => void
  cardScale: number
  onCardScaleChange: (v: number) => void
  singleCastScale?: number
  onSingleCastScaleChange?: (v: number) => void
}

/** 截图视图筛选区：设备下拉 + 实例搜索 + 标签多选（flat 布局）+ 卡片缩放滑条。 */
export function ScreenshotFilterBar(p: ScreenshotFilterBarProps) {
  return (
    <div className="flex items-center gap-3 px-1 pb-3 pt-1">
      {/* 筛选区：设备下拉框（单选+全部，单设备宿主隐藏）+ 实例名搜索框 */}
      {!p.hideDeviceFilter && (
        <Select
          value={p.selectedDeviceKey}
          onChange={p.onSelectDevice}
          placeholder={p.t('host:screenshot.allDevices')}
          options={[
            { value: '', label: p.t('host:screenshot.allDevices') },
            ...p.deviceOptions.map(k => ({ value: k, label: k })),
          ]}
          className="w-[200px]"
        />
      )}
      {!p.hideSearch && (
        <>
          <input
            type="text"
            className="w-56 rounded-md border border-gray-300 bg-white px-3 py-1.5 text-sm text-gray-700 outline-none placeholder:text-gray-400 focus:border-blue-400"
            placeholder={p.t('host:screenshot.searchInstance')}
            value={p.searchKw}
            onChange={e => p.onSearch(e.target.value)}
          />
          {/* 标签下拉多选（2026-10-27，云机 Tab flat 布局）：紧挨搜索框右侧。
              数据源 = 当前视图容器的 android.tags 去重；筛选语义仍是宿主的
              selectedTags（或语义）。可见性口径与原平铺行一致：无标签可筛且
              无选中时按钮隐藏，避免「点了没东西」的死入口。 */}
          {p.layout === 'flat' && (p.hasFilterBar || p.selectedTags.size > 0) && (
            <TagFilterDropdown
              allTags={p.allTags}
              selected={p.selectedTags}
              onToggle={p.onToggleTag}
              onSelectAll={() => { for (const tag of p.allTags) if (!p.selectedTags.has(tag)) p.onToggleTag(tag) }}
              onClear={p.onClearTags}
              /* 打开即拉一次设备端标签字典（GET /android/tags）：视图容器集合未覆盖
                 的标签（其他客户端打的 / 事件未带回的）也进下拉选项。 */
              onOpen={() => { p.onTagsDropdownOpen?.() }}
            />
          )}
        </>
      )}
      {/* 窗口大小滑动条（从 ActionBar 移到筛选区）+ 单台投屏大小（持久化到 Go config）*/}
      <div className="ml-auto flex items-center gap-2">
        <span className="text-[11px] text-gray-400 whitespace-nowrap" title={p.t('host:actionBar.windowSizeTitle')}>{p.t('host:actionBar.windowSize')}</span>
        <input
          type="range" min={25} max={150} step={5}
          value={p.cardScale}
          onChange={e => p.onCardScaleChange(Number(e.target.value))}
          className="w-24 h-1.5 accent-blue-500 cursor-pointer"
        />
        <span className="text-[11px] text-gray-500 w-8 text-right">{p.cardScale}%</span>
        {p.singleCastScale !== undefined && p.onSingleCastScaleChange && (
          <>
            <span className="text-[11px] text-gray-400 whitespace-nowrap ml-2" title={p.t('host:actionBar.singleCastSizeTitle')}>{p.t('host:actionBar.singleCastSize')}</span>
            <input
              type="range" min={35} max={100} step={1}
              value={p.singleCastScale}
              onChange={e => p.onSingleCastScaleChange?.(Number(e.target.value))}
              className="w-24 h-1.5 accent-blue-500 cursor-pointer"
            />
            <span className="text-[11px] text-gray-500 w-8 text-right">{p.singleCastScale}%</span>
          </>
        )}
      </div>
    </div>
  )
}
