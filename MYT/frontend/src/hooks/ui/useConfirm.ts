// 确认弹窗状态 hook（ask() 压入，ConfirmDialog 消费）。

import { useState } from 'react'
import type { ConfirmChallenge } from '../../components/ui/ConfirmDialog'

export interface ConfirmAction {
  title: string
  message: string
  /** 可选确认按钮文案（缺省用 t('button.confirm')；删除类确认按钮语义为「删除」时传入） */
  confirmLabel?: string
  /** 可选算术挑战（高危操作防误触，透传给 ConfirmDialog） */
  challenge?: ConfirmChallenge
  onConfirm: () => void | Promise<void>
}

/** ask 的独立签名：供常驻宿主（渲染 ConfirmDialog 的组件）经 props 下传给子组件（弹窗/右键菜单）。
 *  子组件绝不能自己 useConfirm——弹窗类子组件 ask 后即卸载、菜单类不渲染 ConfirmDialog，
 *  state 会随实例销毁/无人消费，确认框永不出现（坑位右键静默失败事故的根因）。 */
export type AskFn = (title: string, msg: string, fn: () => void | Promise<void>, confirmLabel?: string, challenge?: ConfirmChallenge) => void

/** 确认弹窗状态 hook：ask() 压入待确认动作，ConfirmDialog 渲染并消费。 */
export function useConfirm() {
  const [confirmAction, setConfirmAction] = useState<ConfirmAction | null>(null)
  const ask: AskFn = (title, msg, fn, confirmLabel, challenge) =>
    setConfirmAction({ title, message: msg, onConfirm: fn, confirmLabel, challenge })
  return { confirmAction, setConfirmAction, ask }
}
