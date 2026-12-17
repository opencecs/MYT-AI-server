import { useState, useEffect, useCallback } from 'react'
import { useTranslation } from 'react-i18next'
import { Download, Trash2 } from 'lucide-react'
import { Events } from '@wailsio/runtime'
import * as MaintenanceService from '../../../../bindings/github.com/moyunteng/myt/services/maintsvc/maintenanceservicewrapper'
import ConfirmDialog from '../../../components/ui/ConfirmDialog'
import { useConfirm } from '../../../hooks/ui/useConfirm'
import { useTaskQueue } from '../../../hooks/taskQueue/useTaskQueue'
import { isTerminal } from '../../../hooks/taskQueue/taskQueueHelpers'
import type { TaskQueueItem } from '../../../hooks/taskQueue/types'
import { makeArithmeticChallenge } from '../../../utils/auth/arithmeticChallenge'
import { showToast } from '../../../components/ui/Toast'
import { btnPrimary, btnDanger, StatusLine, InfoCard, InfoRow, FeedbackBar } from './maintenanceUi'

/**
 * tebox 插件（单设备面板）：查询设备 tebox SDK（tobox_player，8088）状态，
 * 提供安装/卸载（走任务队列 SubmitTebox*Task，与右键旧入口语义一致）。
 *
 * 形态对齐 VpnSection（远控插件）：StatusLine + InfoCard + FeedbackBar + 底部操作行。
 * 与 VpnSection 的差异：tebox 安装/卸载是 SSH 长任务（2-5 分钟），走任务队列，
 * 订阅 task:updated 显示阶段文案，任务终态自动重查状态刷新面板；重复提交被
 * 后端锁拒绝时 toast 报错（不静默）。任务进度详情可在任务面板查看。
 */

/** CheckTeboxSdkInstalled 返回（Go TeboxSdkStatus 的 map）。
 *  version 为发布站 /hosts/latest 的版本字符串（D-2 版本只看发布站；发布站
 *  未配置/不可达时为空 + message 说明）。 */
interface TeboxSdkStatus {
  installed?: boolean
  version?: string
  instanceCount?: number
  message?: string
}

type TeboxAction = 'install' | 'clean'

/** tebox 插件面板：单设备安装/状态/卸载（SSH 凭据与主程序同源）。 */
function TeboxSection({ deviceIP }: { deviceIP: string }) {
  const { t } = useTranslation()
  const { openPanel } = useTaskQueue()
  const [status, setStatus] = useState<TeboxSdkStatus | null>(null)
  const [loading, setLoading] = useState(true)
  const [error, setError] = useState<string | null>(null)
  // 确认弹窗（useConfirm 收编）；删除走算术确认（对齐格式化主机），题目在
  // ask 时现场生成一次，提交后弹窗关闭
  const { confirmAction, setConfirmAction, ask } = useConfirm()
  const askInstall = () => ask(t('maintenance:tebox.installConfirmTitle'), t('maintenance:tebox.installConfirmMsg', { ip: deviceIP }), () => void submit('install'), t('maintenance:tebox.installConfirmBtn'))
  // 删除 = 机器级根除（基座容器 + 全部云机容器 + 镜像 + 数据目录，不可恢复），
  // 算术确认防误触；answer 传 challenge，ConfirmDialog 答对才可点确认
  const askClean = () => ask(
    t('maintenance:tebox.cleanConfirmTitle'),
    t('maintenance:tebox.cleanConfirmMsg', { ip: deviceIP, count: instanceCount }),
    () => void submit('clean'),
    t('maintenance:tebox.cleanConfirmBtn'),
    makeArithmeticChallenge(),
  )
  const [submitting, setSubmitting] = useState(false)
  /** 本设备进行中的 tebox 任务（同一时刻至多一条：后端按设备加锁） */
  const [activeTask, setActiveTask] = useState<{ id: string; stage: string; detail: string } | null>(null)

  const refresh = useCallback(async () => {
    try {
      const s = await MaintenanceService.CheckTeboxSdkInstalled(deviceIP) as TeboxSdkStatus | null
      setStatus(s ?? { installed: false })
      setError(null)
    } catch (e) {
      // 查询失败按未安装展示（8088 不可达多半就是没装），错误进反馈条
      setStatus({ installed: false })
      setError(String(e))
    } finally {
      setLoading(false)
    }
  }, [deviceIP])

  useEffect(() => { void refresh() }, [refresh])

  // 进行中任务：从任务队列派生本设备（按任务 deviceIps 匹配）的阶段文案
  const { tasks } = useTaskQueue()
  useEffect(() => {
    const mine = tasks.find(x =>
      (x.type === 'teboxInstall' || x.type === 'teboxUninstall' || x.type === 'teboxClean')
      && !isTerminal(x.status)
      && (x.deviceIps?.includes(deviceIP) ?? false),
    )
    if (!mine) { setActiveTask(null); return }
    const dp = mine.deviceProgress?.[deviceIP]
    const stage = dp?.stage && dp.stage !== 'pending' ? dp.stage : t('taskQueue.processing')
    setActiveTask({ id: mine.id, stage, detail: dp?.error ?? '' })
  }, [tasks, deviceIP, t])

  // 任务终态 → 自动重查状态刷新面板（监听事件而非渲染期副作用）
  useEffect(() => {
    const off = Events.On('task:updated', (evt: unknown) => {
      const task = evt as { data?: unknown[] | TaskQueueItem }
      // Wails 事件 payload 兼容：data 数组包裹或直接是对象
      const item = (Array.isArray(task.data) ? task.data[0] : task.data) as TaskQueueItem | undefined
      if (!item || !item.id) return
      if (item.type !== 'teboxInstall' && item.type !== 'teboxUninstall' && item.type !== 'teboxClean') return
      if (!isTerminal(item.status)) return
      if (!(item.deviceIps ?? []).includes(deviceIP)) return
      void refresh()
    })
    return () => { off() }
  }, [deviceIP, refresh])

  /** 提交安装/删除任务：后端按设备加锁（装/卸/根除互斥），重复提交会被拒绝
   *  （toast 报错不静默）。submitting 作内部防重入（弹窗「提交中禁取消」语义
   *  由 ConfirmDialog 一次性确认保护接管）。 */
  const submit = async (action: TeboxAction) => {
    if (submitting) return
    setSubmitting(true)
    try {
      const taskId = action === 'install'
        ? await MaintenanceService.SubmitTeboxInstallTask(deviceIP)
        : await MaintenanceService.SubmitTeboxCleanTask(deviceIP)
      if (taskId) {
        showToast(t(`maintenance:tebox.${action}.queued`), 'success')
        openPanel(taskId)
      }
      setConfirmAction(null)
      void refresh()
    } catch (e) {
      showToast(t('maintenance:tebox.submitFailed', { message: String(e) }), 'error')
    } finally {
      setSubmitting(false)
    }
  }

  const installed = !!status?.installed
  const version = status?.version
  const instanceCount = status?.instanceCount ?? 0
  const installing = activeTask?.id != null

  return (
    <div className="flex flex-col space-y-3">
      {loading && <StatusLine tone="busy" label={t('maintenance:tebox.querying')} />}
      {!loading && installed && (
        <StatusLine tone="on" label={t('maintenance:tebox.statusInstalled')} />
      )}
      {!loading && !installed && (
        <StatusLine tone="off" label={t('maintenance:tebox.statusNotInstalled')} />
      )}

      <p className="text-xs text-gray-500 leading-relaxed">{t('maintenance:tebox.desc')}</p>

      <InfoCard>
        <InfoRow label={t('maintenance:tebox.labelStatus')} value={t(
          loading
            ? 'maintenance:tebox.valueDetecting'
            : installed ? 'maintenance:tebox.valueInstalled' : 'maintenance:tebox.valueNotInstalled',
        )} />
        <InfoRow label={t('maintenance:tebox.labelVersion')} value={
          installed
            ? (version ? version : t('maintenance:tebox.valueUnknown'))
            : t('maintenance:tebox.valueDash')
        } />
        <InfoRow label={t('maintenance:tebox.labelInstances')} value={
          installed ? String(instanceCount) : t('maintenance:tebox.valueDash')
        } />
      </InfoCard>

      {activeTask && (
        <FeedbackBar tone="success">
          {t('maintenance:tebox.taskActive', {
            stage: activeTask.stage,
            detail: activeTask.detail ? ` · ${activeTask.detail}` : '',
          })}
        </FeedbackBar>
      )}
      {error && <FeedbackBar tone="error">{error}</FeedbackBar>}

      <div className="flex flex-wrap items-center gap-2 pt-0.5">
        {!installed && (
          <button
            onClick={askInstall}
            disabled={loading || installing}
            className={btnPrimary}
          >
            <Download size={13} />
            {t('maintenance:tebox.action.install')}
          </button>
        )}
        {installed && (
          <button
            onClick={askClean}
            disabled={loading || installing}
            className={btnDanger}
          >
            <Trash2 size={13} />
            {t('maintenance:tebox.action.clean')}
          </button>
        )}
      </div>

      {confirmAction && (
        <ConfirmDialog
          title={confirmAction.title}
          message={confirmAction.message}
          confirmLabel={confirmAction.confirmLabel}
          onConfirm={() => { confirmAction.onConfirm(); setConfirmAction(null) }}
          onCancel={() => setConfirmAction(null)}
        />
      )}
    </div>
  )
}

export default TeboxSection
