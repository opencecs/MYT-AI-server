import { useCallback, useState, type ReactNode } from 'react'
import { useTranslation } from 'react-i18next'
import * as SdkApiService from '../../../bindings/github.com/moyunteng/myt/services/sdkapi/sdkapiservicewrapper'
import { useDeployMode } from '../ui/useDeployMode'
import { useTaskQueueActions } from '../taskQueue/useTaskQueue'
import SdkUpgradeConfirmDialog from '../../pages/maintenance/SdkUpgradeConfirmDialog'
import { showToast } from '../../components/ui/Toast'

/** 点分版本号逐段数值比较（支持 V3 纯数字如 "244"、V4 基座如 "1.0.1" 与 V2 四段如 "5.3.10.2"）。 */
export function compareVersion(a: string, b: string): number {
  const pa = a.trim().replace(/^v/i, '').split('.').map(s => Number.parseInt(s, 10))
  const pb = b.trim().replace(/^v/i, '').split('.').map(s => Number.parseInt(s, 10))
  const len = Math.max(pa.length, pb.length)
  for (let i = 0; i < len; i++) {
    const na = Number.isFinite(pa[i]) ? pa[i] : 0
    const nb = Number.isFinite(pb[i]) ? pb[i] : 0
    if (na !== nb) return na > nb ? 1 : -1
  }
  return 0
}

/** 升级确认弹窗数据：SdkCheckUpgrade 结果里弹窗要展示的字段 */
interface UpgradeConfirmInfo {
  deviceIp: string
  currentVersion: string
  latestVersion: string
  description: string
}

/**
 * SDK 升级确认流程（右键菜单 / 维护页信息簇共用）：
 * SdkCheckUpgrade → 无新版 toast 提示 / 有新版弹确认（展示当前→最新版本 + 版本说明）
 * → 确认后按部署模式提交升级（v2 走 SubmitSdkInstallTask 指定版本安装，
 * local/public 走设备自升级任务 sdkUpgrade）。
 *
 * 用法：调用 requestUpgrade(device) 启动流程；把返回的 dialog 挂到页面末尾。
 */
export function useSdkUpgradeConfirm() {
  const { t } = useTranslation()
  const { mode } = useDeployMode()
  const { addTask, openPanel } = useTaskQueueActions()
  const [info, setInfo] = useState<UpgradeConfirmInfo | null>(null)
  const [submitting, setSubmitting] = useState(false)
  const tp = (k: string, opts?: Record<string, unknown>) => t(`maintenance:sdkUpgradeConfirm.${k}`, opts)

  /** 版本显示：空值显示「未知」（弹窗内处理，这里不再需要） */

  const submit = async () => {
    if (!info || submitting) return
    setSubmitting(true)
    try {
      if (mode === 'v2') {
        await SdkApiService.SubmitSdkInstallTask([info.deviceIp], info.latestVersion)
      } else if (mode === 'v4') {
        await addTask({ type: 'teboxSdkUpgrade', targets: [{ deviceIp: info.deviceIp }], deviceIps: [info.deviceIp], total: 1 })
      } else {
        await addTask({ type: 'sdkUpgrade', targets: [{ deviceIp: info.deviceIp }], deviceIps: [info.deviceIp], total: 1 })
      }
      showToast(tp('queued', { ip: info.deviceIp }), 'success')
      openPanel()
      setInfo(null)
    } catch (err) {
      console.error('SDK upgrade submit failed:', err)
      showToast(t('maintenance:devicePwd.upgradeFailed'), 'error')
    } finally {
      setSubmitting(false)
    }
  }

  const requestUpgrade = useCallback(async (deviceIp: string) => {
    try {
      const raw = await SdkApiService.SdkCheckUpgrade(deviceIp)
      const i = raw as {
        currentVersion?: number
        latestVersion?: number
        stringCurrentVersion?: string
        stringLatestVersion?: string
        description?: string
      } | null
      if (!i) { showToast(tp('checkFailed'), 'error'); return }
      // 版本判定与 DeviceInfoBar 一致：v2 版本号是 string（int 字段为空），
      // V3 走 int。解析不出（如 v2 版本串非数字）按未知处理，不弹窗
      const cur = i.stringCurrentVersion || (mode !== 'v4' && typeof i.currentVersion === 'number' && i.currentVersion > 0 ? String(i.currentVersion) : '')
      const latest = i.stringLatestVersion || (mode !== 'v4' && typeof i.latestVersion === 'number' && i.latestVersion > 0 ? String(i.latestVersion) : '')
      if (!latest) { showToast(tp('checkFailed'), 'error'); return }
      if ((mode === 'v4' || mode === 'v2') && !cur) {
        setInfo({
          deviceIp,
          currentVersion: mode === 'v4' ? '未标记' : '未安装',
          latestVersion: latest,
          description: (i.description ?? '').trim(),
        })
        return
      }
      if (!cur) { showToast(tp('checkFailed'), 'error'); return }
      if (compareVersion(latest, cur) <= 0) { showToast(tp('noUpgrade'), 'success'); return }
      setInfo({ deviceIp, currentVersion: cur, latestVersion: latest, description: (i.description ?? '').trim() })
    } catch (err) {
      // v2 模式设备 8000 尚未安装/未运行：SdkCheckUpgrade 会连接拒绝，降级查云端最新 v2_box_sdk，
      // 允许用户直接确认安装（后端 SubmitSdkInstallTask 会自动走 SSH 降级部署 8000 SDK）。
      if (mode === 'v2') {
        try {
          const latestV2 = (await SdkApiService.GetLatestV2SdkVersion() || '').trim()
          if (latestV2) {
            setInfo({ deviceIp, currentVersion: '未安装', latestVersion: latestV2, description: '' })
            return
          }
        } catch { /* ignore and fall through */ }
      }
      console.error('SdkCheckUpgrade failed:', err)
      showToast(tp('checkFailed'), 'error')
    }
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [mode])

  const dialog: ReactNode = info ? (
    <SdkUpgradeConfirmDialog
      deviceIp={info.deviceIp}
      currentVersion={info.currentVersion}
      latestVersion={info.latestVersion}
      description={info.description}
      submitting={submitting}
      onConfirm={submit}
      onCancel={() => { if (!submitting) setInfo(null) }}
    />
  ) : null

  return { requestUpgrade, upgradeDialog: dialog }
}
