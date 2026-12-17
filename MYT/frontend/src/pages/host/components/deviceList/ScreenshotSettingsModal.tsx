// 截图设置弹窗（清晰度 + 截图时间四档）。

import { useTranslation } from 'react-i18next'
import { X } from 'lucide-react'

interface Props {
  level: number // 1低质/2中/3原始
  intervalSec: number // 截图时间：1/2/3=轮询间隔秒数，0=关闭
  onChangeLevel: (level: number) => void
  onChangeInterval: (sec: number) => void
  onClose: () => void
}

/** 清晰度三档（9082 level）。 */
const LEVELS = [
  { value: 1, key: 'host:actionBar.screenshotLevelLow' },
  { value: 2, key: 'host:actionBar.screenshotLevelMid' },
  { value: 3, key: 'host:actionBar.screenshotLevelHigh' },
]

/** 截图时间四档（0=关闭，1/2/3=轮询间隔秒数）。 */
const INTERVALS = [
  { value: 1, key: 'host:actionBar.screenshotInterval1s' },
  { value: 2, key: 'host:actionBar.screenshotInterval2s' },
  { value: 3, key: 'host:actionBar.screenshotInterval3s' },
  { value: 0, key: 'host:actionBar.screenshotIntervalOff' },
]

/** 截图设置弹窗：清晰度三档 + 截图时间四档（落 Go config，全局生效）。 */
function ScreenshotSettingsModal({ level, intervalSec, onChangeLevel, onChangeInterval, onClose }: Props) {
  const { t } = useTranslation()
  return (
    <div
      className="fixed inset-0 z-50 flex items-center justify-center bg-black/30"
      onClick={onClose}
    >
      <div
        className="w-[360px] max-w-[calc(100vw-32px)] bg-white rounded-xl shadow-2xl overflow-hidden"
        onClick={e => e.stopPropagation()}
      >
        {/* 标题栏 */}
        <div className="flex items-center justify-between px-5 py-3 border-b border-gray-100">
          <span className="text-sm font-semibold text-gray-800">{t('host:actionBar.screenshotSettings')}</span>
          <button
            onClick={onClose}
            className="p-1 text-gray-400 hover:text-gray-600 hover:bg-gray-100 rounded transition-colors"
          >
            <X size={16} />
          </button>
        </div>

        <div className="px-5 py-4">
          {/* 清晰度三档 */}
          <div className="py-2">
            <div className="text-sm font-medium text-gray-800">{t('host:actionBar.screenshotLevel')}</div>
            <div className="text-xs text-gray-500 mt-0.5">{t('host:actionBar.screenshotLevelTitle')}</div>
            <div className="flex bg-gray-100 rounded-md overflow-hidden mt-2.5">
              {LEVELS.map(item => (
                <button
                  key={item.value}
                  onClick={() => onChangeLevel(item.value)}
                  className={`flex-1 h-8 text-xs transition-colors ${level === item.value ? 'bg-blue-500 text-white' : 'text-gray-600 hover:bg-gray-200'}`}
                >
                  {t(item.key)}
                </button>
              ))}
            </div>
          </div>

          {/* 分隔线 */}
          <div className="h-px bg-gray-100 my-3" />

          {/* 截图时间四档 */}
          <div className="py-2">
            <div className="text-sm font-medium text-gray-800">{t('host:actionBar.screenshotInterval')}</div>
            <div className="text-xs text-gray-500 mt-0.5">{t('host:actionBar.screenshotIntervalTitle')}</div>
            <div className="flex bg-gray-100 rounded-md overflow-hidden mt-2.5">
              {INTERVALS.map(item => (
                <button
                  key={item.value}
                  onClick={() => onChangeInterval(item.value)}
                  className={`flex-1 h-8 text-xs transition-colors ${intervalSec === item.value ? 'bg-blue-500 text-white' : 'text-gray-600 hover:bg-gray-200'}`}
                >
                  {t(item.key)}
                </button>
              ))}
            </div>
            {intervalSec === 0 && (
              <div className="text-xs text-amber-600 mt-1">{t('host:actionBar.screenshotIntervalOffHint')}</div>
            )}
          </div>
        </div>
      </div>
    </div>
  )
}

export default ScreenshotSettingsModal
