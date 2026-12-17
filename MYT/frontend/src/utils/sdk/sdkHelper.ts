// SDK 调用包装（doSdk：统一 toast 错误处理）。

import * as ScreenshotService from '../../../bindings/github.com/moyunteng/myt/services/devicesvc/screenshotservicewrapper'
import { emitSlotStatus } from '../net/wailsEvent'
import { clearStatusIntent } from '../ui/statusIntent'
import { showToast } from '../../components/ui/Toast'
import { getErrorMessage } from '../ui/error'
import i18n from '../../i18n/index'

type SlotStatus = 'starting' | 'stopped' | 'resetting' | 'restarting' | 'removing'

/** 操作类型稳定标识（与 UI 文案解耦：label 用于 toast 展示，op 用于状态语义判断）。 */
export type SdkOp = 'shake' | 'restart' | 'start' | 'stop' | 'delete' | 'reset'

// 操作 → 乐观状态：开机类 → starting；关机类 → stopped；删除 → removing；重置 → resetting；
// 重启 → restarting；摇一摇 → null（不改变云机电源状态）。
// 按 op 稳定标识匹配（不解析 i18n 文案——原中文/英文正则匹配在换语言/换文案时会漏判）。
const statusAfterOp = (op: SdkOp): SlotStatus | null => {
  if (op === 'shake') return null
  switch (op) {
    case 'restart': return 'restarting'
    case 'start': return 'starting'
    case 'stop': return 'stopped'
    case 'delete': return 'removing'
    case 'reset': return 'resetting'
  }
}

export const doSdk = (label: string, fn: () => Promise<void>, deviceIP?: string, indexNum?: number, op?: SdkOp) => async () => {
  try {
    await fn()
    if (deviceIP && indexNum !== undefined) {
      ScreenshotService.InvalidateSlot(deviceIP, indexNum).catch(() => {})
      // 立即通知前端设置过渡状态，不等安卓列表刷新；
      // op 未传或无状态变化（摇一摇）则跳过，避免误显「开机中」
      const status = op ? statusAfterOp(op) : null
      // 乐观状态层已禁用（2026-11-18）：emitSlotStatus 内部短路（不发事件、不记意图），
      // 此处调用保留仅为改动最小化；status 仍用于下方清意图分支的语义判断
      if (status) emitSlotStatus(`${deviceIP}_${indexNum}`, status)
      // 删除类操作成功即清意图：v4 下删除后序号立即释放，新建实例撞同一 key 时
      // 残留 removing 意图会把新实例的 starting 遮蔽成「删除中」（详见 statusIntent.ts）
      // （清意图在禁用态是空操作，同上保留调用）
      if (status === 'removing') clearStatusIntent(deviceIP, indexNum)
    }
    // 成功也要有反馈（摇一摇这类无可见效果的操作，成功后毫无感知）
    showToast(String(i18n.t('host:toast.opSuccess', { op: label })), 'success')
  } catch (err) {
    // 失败必须有反馈（此前静默吞掉，摇一摇等点了一下毫无反应）
    console.error(`[sdk] ${label} failed:`, err)
    showToast(String(i18n.t('host:toast.opFailed', { op: label, error: getErrorMessage(err) })), 'error')
  }
}
