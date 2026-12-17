import { useTranslation } from 'react-i18next'
import { Loader2, AlertTriangle, Cpu, MonitorPlay, Rocket, HardDrive } from 'lucide-react'
import { formatFileSize } from '../../api/firmwareApi'
import type { DeviceState } from '../../types/index'
import type { DeviceIdentity, FirmwareItem } from '../../api/firmwareApi'
import { parseFirmwareName } from '../../api/firmwareApi'
import type { FlashProgressView } from './useFirmwareFlashProgress'

/**
 * 刷写面板：选中设备卡片（机型+代际 + 当前固件版本展示）+ 刷写按钮 + 刷写进度。
 *
 * 可点条件：设备在线 + 有匹配固件 + 固件已本地缓存（未缓存 tooltip 提示先下载）。
 * 点击 → FirmwarePage 弹确认框 → SubmitFlashTask 提交 firmwareFlash 任务（全走
 * 任务队列）。刷写进度由任务队列驱动（task:updated → useFirmwareFlashProgress
 * 派生），本面板纯渲染：running 显示阶段文案 + 百分比/字节进度；终态显示结果。
 */
export default function FirmwareFlashPanel({
  device,
  identity,
  currentVersion,
  versionLoading,
  versionError,
  selectedFw,
  cached,
  flashProgress,
  onFlash,
}: {
  device: DeviceState | null
  identity: DeviceIdentity | null
  currentVersion: string
  versionLoading: boolean
  versionError: string
  selectedFw: FirmwareItem | null
  cached: boolean
  flashProgress: FlashProgressView | null
  onFlash: () => void
}) {
  const { t } = useTranslation('firmware')

  // 未选设备：引导空态
  if (!device) {
    return (
      <div className="flex flex-col items-center justify-center gap-2 py-16 text-sm text-gray-400">
        <MonitorPlay size={28} className="text-gray-300" />
        {t('panel.noDevice')}
      </div>
    )
  }

  const currentDisplay = versionLoading
    ? t('panel.currentVersionLoading')
    : versionError
      ? t('panel.currentVersionFailed')
      : currentVersion || t('panel.currentVersionUnknown')

  const running = flashProgress?.status === 'running'
  const online = device.state === 0
  const canFlash = online && !!selectedFw && cached && !running
  const disabledReason = !online
    ? t('device.offline')
    : !selectedFw
      ? t('panel.flashNoFw')
      : !cached
        ? t('panel.flashNeedDownload')
        : ''

  // 阶段文案：running 态翻译 Go 直出的中文 stage；终态显示结果文案
  const stageText = flashProgress?.stage
    ? (STAGE_I18N_KEYS[flashProgress.stage] ? t(STAGE_I18N_KEYS[flashProgress.stage]) : flashProgress.stage)
    : ''

  return (
    <div className="space-y-3">
      <div className="group rounded-lg border border-gray-200 bg-white p-4">
        <div className="flex items-center gap-2">
          <Cpu size={15} className="text-blue-500" />
          <span className="text-sm font-semibold text-gray-800">{device.device_name || device.device_type}</span>
          <span className="font-mono text-xs text-gray-400">{device.ip}</span>
          {device.state !== 0 && (
            <span className="flex items-center gap-1 text-[10.5px] text-amber-600 bg-amber-50 px-1.5 py-px rounded">
              <AlertTriangle size={10} />
              {t('device.offline')}
            </span>
          )}
        </div>
        <div className="mt-2.5 flex items-baseline gap-2 text-xs">
          <span className="text-gray-400 shrink-0">{t('panel.currentVersion')}</span>
          <span className="font-mono text-gray-800 truncate" title={currentDisplay}>{currentDisplay}</span>
        </div>
        <div className="mt-1.5 flex items-baseline gap-2 text-xs">
          <span className="text-gray-400 shrink-0">{t('panel.firmwareGen')}</span>
          <span className="text-gray-700">
            {identity?.model ? identity.model.toUpperCase() : '-'}{identity?.gen ? ` · ${identity.gen.toUpperCase()}` : ''}
          </span>
        </div>
        {selectedFw ? (
          <div className="mt-1.5 flex items-baseline gap-2 text-xs">
            <span className="text-gray-400 shrink-0">{t('panel.targetVersion')}</span>
            <span className="font-mono text-gray-700 truncate">{selectedFw.version}</span>
            {(() => {
              // 目标固件代际徽标 + 跨模式提示（面板侧轻量提示，确认弹窗有完整警示）
              const fwGen = parseFirmwareName(selectedFw.name, selectedFw)?.gen ?? ''
              const devGen = identity?.gen ?? ''
              const cross = !!fwGen && !!devGen && fwGen !== devGen
              if (!fwGen) return null
              return (
                <>
                  <span className={`text-[10.5px] px-1.5 py-px rounded-full font-medium shrink-0 ${
                    cross ? 'text-amber-700 bg-amber-50' : 'text-gray-500 bg-gray-100'
                  }`}>{fwGen.toUpperCase()}</span>
                  {cross && (
                    <span className="text-[10.5px] text-amber-700 bg-amber-50 px-1.5 py-px rounded-full shrink-0">
                      {t('list.crossModeBadge')}
                    </span>
                  )}
                </>
              )
            })()}
            {cached && (
              <span className="flex items-center gap-1 text-[10.5px] text-gray-500 bg-gray-100 px-1.5 py-px rounded-full shrink-0">
                <HardDrive size={10} />
                {t('list.cached')}
              </span>
            )}
          </div>
        ) : (
          <div className="mt-1.5 flex items-baseline gap-2 text-xs text-gray-400">
            <span className="shrink-0">{t('panel.noTarget')}</span>
            <span className="truncate">{t('panel.noTargetHint')}</span>
          </div>
        )}
        <button
          onClick={onFlash}
          disabled={!canFlash}
          title={canFlash ? t('panel.flash') : disabledReason}
          className={`mt-3 w-full flex items-center justify-center gap-1.5 rounded-lg py-2 text-sm font-medium transition-colors duration-150 ${
            canFlash
              ? 'bg-blue-500 text-white hover:bg-blue-600 cursor-pointer'
              : 'bg-gray-100 text-gray-400 cursor-not-allowed'
          }`}
        >
          {running ? <Loader2 size={14} className="animate-spin" /> : <Rocket size={14} />}
          {running ? t('panel.flashing') : t('panel.flash')}
        </button>
        {running && flashProgress && (
          <div className="mt-2">
            <div className="h-1.5 rounded-full bg-gray-100 overflow-hidden">
              <div className="h-full rounded-full bg-blue-500 transition-all duration-300" style={{ width: `${flashProgress.pct}%` }} />
            </div>
            <div className="mt-1 flex items-center justify-center gap-1 text-[10.5px] text-gray-400 tabular-nums">
              <Loader2 size={10} className="animate-spin" />
              {stageText}
              {flashProgress.uploaded != null && flashProgress.totalBytes ? (
                <> · {formatFileSize(flashProgress.uploaded)} / {formatFileSize(flashProgress.totalBytes)}</>
              ) : null}
            </div>
          </div>
        )}
        {flashProgress?.status === 'failed' && (
          <div className="mt-2 text-[11px] text-red-500 truncate" title={flashProgress.message}>
            {t('panel.flashFailed')}：{flashProgress.message}
          </div>
        )}
        {flashProgress?.status === 'canceled' && (
          <div className="mt-2 text-[11px] text-gray-400">{t('panel.flashCanceled')}</div>
        )}
        {flashProgress?.status === 'done' && (
          <div className="mt-2 text-[11px] text-gray-500">
            {t('panel.flashDoneBadge')}
            {flashProgress.message && <span title={flashProgress.message} className="text-amber-600">：{flashProgress.message}</span>}
          </div>
        )}
      </div>
      {versionLoading && (
        <div className="flex justify-center py-1 text-gray-300">
          <Loader2 size={14} className="animate-spin" />
        </div>
      )}
    </div>
  )
}

/** Go 直出中文阶段 → i18n key（与 useFirmwareFlashProgress STAGE_I18N 同源，渲染层消费） */
const STAGE_I18N_KEYS: Record<string, string> = {
  '校验解包固件': 'stage.verifyZip',
  '上传固件包': 'stage.uploading',
  '提交刷写指令': 'stage.submitting',
  '设备重启中·等待模式确认': 'stage.rebooting',
}
