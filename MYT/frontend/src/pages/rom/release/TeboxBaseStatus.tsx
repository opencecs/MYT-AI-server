import { useCallback, useEffect, useState } from 'react'
import { useTranslation } from 'react-i18next'
import {
  ArrowRight, ArrowUpCircle, CircleCheck, Loader2, RefreshCw, ServerCog, Settings, TriangleAlert,
} from 'lucide-react'
import * as MaintenanceService from '../../../../bindings/github.com/moyunteng/myt/services/maintsvc/maintenanceservicewrapper'
import { useDeployMode } from '../../../hooks/ui/useDeployMode'
import { useNavigation } from '../../../hooks/ui/useNavigation'
import { useTaskQueue, waitForTaskEnd } from '../../../hooks/taskQueue/useTaskQueue'
import { showToast } from '../../../components/ui/Toast'

/** 统一基座版本检查结果（Go maintenance.TeboxBaseCheckResult，V4 / local 共用） */
interface TeboxBaseCheck {
  current: string
  currentVersion?: string
  latest: string
  latestVersion: string
  hasUpdate: boolean
  changelog?: string
  sdkVersion?: number
  message: string
  notConfigured?: boolean
}

interface Props {
  /** 当前选中主机（空 = 未选） */
  host: string
}

function formatVer(v?: string): string {
  const s = (v ?? '').trim()
  if (!s) return ''
  return /^v/i.test(s) ? s : `v${s}`
}

/**
 * Tebox 统一基座版本状态横幅（V4 与 local 共用同一套四合一基座版本与更新链路）：
 * - 版本来源：8088 /info（baseVersion / baseImage）+ 发布站 /api/v1/hosts/latest?slug=qemu
 * - 更新动作：拉取发布站最新基座镜像（:latest 强制 pull）+ 重建 tebox 容器 + 写入版本标记
 */
export default function TeboxBaseStatus({ host }: Props) {
  const { t } = useTranslation()
  const navigate = useNavigation()
  const { mode } = useDeployMode()
  const { openPanel, addTask } = useTaskQueue()
  const [check, setCheck] = useState<TeboxBaseCheck | null>(null)
  const [loading, setLoading] = useState(false)
  const [submitting, setSubmitting] = useState(false)

  const isV4 = mode === 'v4'
  const active = mode === 'local' || isV4

  const run = useCallback(async (ip: string) => {
    setLoading(true)
    try {
      const res = await MaintenanceService.TeboxBaseUpdateCheck(ip) as TeboxBaseCheck | null
      setCheck(res ?? null)
    } catch (e) {
      console.warn('[rom] 基座版本检查失败:', e)
      setCheck(null)
    } finally {
      setLoading(false)
    }
  }, [])

  useEffect(() => {
    if (!active || !host) {
      if (!active) setCheck(null)
      return
    }
    void run(host)
  }, [active, host, run])

  // 更新基座：v4 走 teboxSdkUpgrade 任务（底层同样调用 InstallTeboxSdk），local 走 SubmitTeboxInstallTask
  const submitUpdate = async () => {
    if (!host || submitting) return
    setSubmitting(true)
    try {
      let taskId = ''
      if (isV4) {
        taskId = await addTask({
          type: 'teboxSdkUpgrade',
          targets: [{ deviceIp: host }],
          deviceIps: [host],
          total: 1,
        })
      } else {
        taskId = (await MaintenanceService.SubmitTeboxInstallTask(host)) ?? ''
      }
      if (taskId) {
        showToast(t('rom:base.sdkUpdateQueued'), 'success')
        openPanel(taskId)
        void waitForTaskEnd(taskId).then(() => { if (host) void run(host) })
      }
    } catch (e) {
      showToast(t('rom:base.submitFailed', { message: String(e) }), 'error')
    } finally {
      setSubmitting(false)
    }
  }

  if (!active) return null

  const hasUpdate = check?.hasUpdate ?? false
  const notConfigured = check?.notConfigured ?? false
  const curVer = formatVer(check?.currentVersion)
  const latestVer = formatVer(check?.latestVersion)
  const upToDate = !!check && !loading && !hasUpdate && !notConfigured && (!!curVer || !!check.current) && !!check.latest
  const errMsg = !host
    ? t('rom:base.selectHostHint')
    : loading
      ? t('rom:base.checking')
      : !check
        ? t('rom:base.checkFailed')
        : (!upToDate && !hasUpdate ? check.message : '')

  const containerTone = hasUpdate
    ? 'border-amber-200/90 bg-gradient-to-r from-amber-50/70 via-white to-white'
    : upToDate
      ? 'border-slate-200/90 bg-white'
      : 'border-slate-200/80 bg-white'

  const iconTone = hasUpdate
    ? 'bg-amber-100/80 text-amber-600'
    : upToDate
      ? 'bg-emerald-50 text-emerald-600'
      : 'bg-slate-100 text-slate-500'

  return (
    <div className={`rounded-xl border px-4 py-3 shadow-[0_1px_2px_rgba(15,23,42,0.03)] transition-colors ${containerTone}`}>
      <div className="flex items-center gap-3.5 min-w-0">
        {/* 左侧图标 */}
        <div className={`w-9 h-9 rounded-lg flex items-center justify-center shrink-0 ${iconTone}`}>
          <ServerCog size={18} />
        </div>

        {/* 主体信息 */}
        <div className="min-w-0 flex-1">
          <div className="flex items-center gap-2 flex-wrap">
            <span className="text-[13px] font-semibold text-slate-900 tracking-[-0.01em]">
              Tebox {t('rom:base.title')}
            </span>

            {loading ? (
              <span className="inline-flex items-center gap-1 text-[11px] px-2 py-0.5 rounded-full bg-slate-100 text-slate-500">
                <Loader2 size={10} className="animate-spin" />
                {t('rom:base.checking')}
              </span>
            ) : hasUpdate ? (
              <span className="inline-flex items-center gap-1 text-[11px] font-medium px-2 py-0.5 rounded-full bg-amber-100/90 text-amber-700">
                <TriangleAlert size={11} />
                {t('rom:base.hasUpdate')}
              </span>
            ) : upToDate ? (
              <span className="inline-flex items-center gap-1 text-[11px] font-medium px-2 py-0.5 rounded-full bg-emerald-50 text-emerald-700 border border-emerald-200/60">
                <CircleCheck size={11} />
                {t('rom:base.upToDate')}
              </span>
            ) : null}

            {/* 版本胶囊对比 */}
            {!loading && check && (curVer || latestVer || check.current || check.latest) && (
              <div className="flex items-center gap-1.5 text-[11px] ml-0.5">
                <span
                  className="inline-flex items-center gap-1 px-2 py-0.5 rounded-md bg-slate-100 text-slate-700 font-mono"
                  title={check.current || curVer || undefined}
                >
                  <span className="text-slate-400 font-sans">当前</span>
                  <span className="font-medium">{curVer || (check.current ? '未标记' : '—')}</span>
                </span>
                {latestVer && (
                  <>
                    <ArrowRight size={11} className={hasUpdate ? 'text-amber-500' : 'text-slate-300'} />
                    <span
                      className={`inline-flex items-center gap-1 px-2 py-0.5 rounded-md font-mono ${
                        hasUpdate
                          ? 'bg-blue-50 text-blue-700 border border-blue-200/70 font-medium'
                          : 'bg-slate-50 text-slate-500 border border-slate-200/60'
                      }`}
                      title={check.latest || latestVer}
                    >
                      <span className={hasUpdate ? 'text-blue-400 font-sans' : 'text-slate-400 font-sans'}>最新</span>
                      <span>{latestVer}</span>
                    </span>
                  </>
                )}
              </div>
            )}
          </div>

          {/* 次级说明：有更新展示更新日志/说明，异常时展示原因 */}
          {!loading && hasUpdate && (check?.changelog || check?.message) && (
            <div
              className="mt-1 text-[11px] text-slate-500 truncate"
              title={check.changelog || check.message}
            >
              {check.changelog || check.message}
            </div>
          )}
          {!loading && errMsg && (
            <div className="mt-1 text-[11px] text-slate-400 truncate" title={errMsg}>
              {errMsg}
            </div>
          )}
        </div>

        {/* 右侧操作区 */}
        <div className="flex items-center gap-2 shrink-0">
          {notConfigured && !loading && (
            <button
              onClick={() => navigate('settings')}
              className="inline-flex items-center gap-1.5 px-3 py-1.5 rounded-lg bg-blue-600 hover:bg-blue-700 text-white text-xs font-medium shadow-sm transition-colors cursor-pointer"
              title={t('rom:base.goSettings')}
            >
              <Settings size={13} />
              {t('rom:base.goSettings')}
            </button>
          )}
          {hasUpdate && !loading && (
            <button
              onClick={submitUpdate}
              disabled={submitting}
              className="inline-flex items-center gap-1.5 px-3 py-1.5 rounded-lg bg-blue-600 hover:bg-blue-700 text-white text-xs font-medium shadow-sm disabled:opacity-50 disabled:cursor-not-allowed transition-colors cursor-pointer"
            >
              {submitting ? <Loader2 size={13} className="animate-spin" /> : <ArrowUpCircle size={13} />}
              {t('rom:base.updateBtn')}
            </button>
          )}
          <button
            onClick={() => host && void run(host)}
            disabled={!host || loading}
            className="w-8 h-8 rounded-lg border border-slate-200 bg-white hover:bg-slate-50 hover:border-slate-300 text-slate-500 hover:text-slate-700 inline-flex items-center justify-center disabled:opacity-40 transition-colors cursor-pointer"
            title={t('rom:refresh')}
          >
            <RefreshCw size={13} className={loading ? 'animate-spin' : ''} />
          </button>
        </div>
      </div>
    </div>
  )
}
