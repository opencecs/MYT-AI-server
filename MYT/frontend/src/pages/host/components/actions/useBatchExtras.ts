// 群控矩阵投屏 + 批量 ADB 逻辑（从群控 tab 移植）。

import { useState } from 'react'
import { useTranslation } from 'react-i18next'
import { useDeployMode } from '../../../../hooks/ui/useDeployMode'
import { getDeviceId } from '../../../../utils/device/deviceId'
import * as SdkApiService from '../../../../../bindings/github.com/moyunteng/myt/services/sdkapi/sdkapiservicewrapper'
import * as ScreencastService from '../../../../../bindings/github.com/moyunteng/myt/services/screencastsvc/screencastservicewrapper'
import { AndroidInfo, AdbResultItem, Orientation } from '../../../../types/index'
import { showToast } from '../../../../components/ui/Toast'
import { cast } from '../../../../utils/screencast/cast'
import { countAdbSkipped, filterAdbTargets } from '../screenshot/detail/hooks/batchSelectGate'

interface Params {
  batchTargets: AndroidInfo[]
  orientation: Orientation
  matrixScale: number
}

/**
 * ActionBar 的群控矩阵投屏 + 批量 ADB 逻辑（从 ActionBar.tsx 拆出，
 * 两块均从群控 tab 移植而来）。返回状态与回调供工具栏按钮与弹窗消费。
 */
export function useBatchExtras(p: Params) {
  const { t } = useTranslation()
  const { mode } = useDeployMode()

  // ====== 群控矩阵投屏（主控窗口 + CtrlList 广播控制，从群控 tab 移植）======
  const [matrixCasting, setMatrixCasting] = useState(false)
  const [matrixPrimaryIP, setMatrixPrimaryIP] = useState('')
  const [matrixPrimaryIdx, setMatrixPrimaryIdx] = useState(-1)

  const runMatrixControl = async () => {
    if (p.batchTargets.length === 0 || matrixCasting) return
    // V4（tobox_player）：群控矩阵依赖 V3 的 RTSP 投屏窗口 + CtrlList 广播控制协议，
    // V4 的投屏是 tebox 协议（无被控窗口概念）。按钮保留（与其他模式视觉一致），
    // 点击给出明确提示而不是静默无反应。
    if (mode === 'v4') {
      showToast(t('host:toast.v4MatrixUnsupported'), 'error')
      return
    }
    setMatrixCasting(true)
    try {
      const items = p.batchTargets.map(a => ({ deviceIP: getDeviceId(a, mode), indexNum: a.indexNum, orientation: p.orientation }))
      await ScreencastService.StartMatrixProjection(items, p.matrixScale)
    } catch (err) {
      showToast(t('groupcontrol:batchControlFailed', { error: String(err) }), 'error')
    }
    setMatrixCasting(false)
  }

  const switchMatrixPrimary = async (ip: string, index: number) => {
    if (p.batchTargets.length < 2 || matrixCasting) return
    setMatrixCasting(true)
    setMatrixPrimaryIP(ip); setMatrixPrimaryIdx(index)
    try {
      const items = p.batchTargets.map(a => ({ deviceIP: getDeviceId(a, mode), indexNum: a.indexNum, orientation: p.orientation }))
      await ScreencastService.SwitchMatrixPrimary(items, ip, index, p.matrixScale)
    } catch (err) {
      showToast(t('groupcontrol:switchPrimaryFailed', { error: String(err) }), 'error')
    }
    setMatrixCasting(false)
  }

  // ====== 批量 ADB（从群控 tab 移植）======
  const [showAdbPanel, setShowAdbPanel] = useState(false)
  const [adbCommand, setAdbCommand] = useState('')
  const [adbExecution, setAdbExecution] = useState({ running: false, command: '', results: [] as AdbResultItem[] })

  const executeAdb = async (command: string) => {
    if (!command.trim() || p.batchTargets.length === 0 || adbExecution.running) return
    // ADB 批量是唯一无 Go 逐台兜底的路径（BatchDockerExec 无逐台 failed 明细）：
    // 关机容器混入会整组报错回退——执行前过滤跳过并提示（其余批量操作不过滤，
    // 上传等有 Go 侧护栏逐台返回 failed 明细，见 batchSelectGate 注释）。
    const skipped = countAdbSkipped(p.batchTargets)
    const targets = skipped > 0 ? filterAdbTargets(p.batchTargets) : p.batchTargets
    if (skipped > 0 && targets.length === 0) {
      showToast(t('host:batchSelect.batchAdbSkipped', { count: skipped }), 'warning')
      return
    }
    setAdbExecution({ running: true, command, results: [] })
    if (skipped > 0) showToast(t('host:batchSelect.batchAdbSkipped', { count: skipped }), 'warning')
    try {
      const ips = targets.map(a => getDeviceId(a, mode))
      const names = targets.map(a => a.name)
      const results = cast<AdbResultItem[]>(await SdkApiService.BatchDockerExec(ips, names, command))
      setAdbExecution({ running: false, command, results: results ?? [] })
    } catch (err) {
      setAdbExecution({ running: false, command, results: [] })
      showToast(t('groupcontrol:batchExecFailed', { error: String(err) }), 'error')
    }
  }

  return {
    matrixCasting, matrixPrimaryIP, matrixPrimaryIdx,
    runMatrixControl, switchMatrixPrimary,
    showAdbPanel, setShowAdbPanel, adbCommand, setAdbCommand, adbExecution, executeAdb,
  }
}
