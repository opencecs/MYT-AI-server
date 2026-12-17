import { useState, useEffect } from 'react'
import { setAuthDialogRenderer } from '../utils/auth/authRetry'

/** 设备认证弹窗条目（authRetry 的 renderer 注入） */
interface AuthDialogEntry {
  ip: string
  resolve: (pwd: string) => void
  createdAt: number
}

const MAX_AUTH_DIALOGS = 10
const AUTH_DIALOG_TIMEOUT_MS = 5 * 60_000

/**
 * 设备认证弹窗队列 hook（从 App.tsx 拆出）：
 * L5 收敛 + 滞留超时。设备认证失败风暴时 dialogs 会不断堆积（每条都持有
 * promise resolver），且用户不点确认/取消就永远不消失。
 */
export function useAppAuthDialogs() {
  const [authDialogs, setAuthDialogs] = useState<AuthDialogEntry[]>([])

  useEffect(() => {
    // L5：认证弹窗收敛 + 滞留超时。
    setAuthDialogRenderer((dialogs) => {
      setAuthDialogs(prev => {
        // cap：超过 MAX_AUTH_DIALOGS 时挤掉最早的条目（resolve('') = 取消语义，
        // 调用方 authRetry 按密码为空继续流程，不会悬挂）
        const merged = [...prev, ...dialogs.map(d => ({ ...d, createdAt: Date.now() }))]
        if (merged.length <= MAX_AUTH_DIALOGS) return merged
        merged.slice(0, merged.length - MAX_AUTH_DIALOGS).forEach(d => d.resolve(''))
        return merged.slice(merged.length - MAX_AUTH_DIALOGS)
      })
    })
    // 滞留超时：每 30s 扫一遍，5 分钟前入列仍无人应答的弹窗自动 resolve('') 移除。
    // （勾选大量设备触发逐个重试时，后面的弹窗排队等用户处理可能远超 5 分钟；
    // 超时只影响「一直没人理的弹窗」——队列前进时条目正常被消费，不受影响。）
    const sweeper = setInterval(() => {
      setAuthDialogs(prev => {
        const deadline = Date.now() - AUTH_DIALOG_TIMEOUT_MS
        const alive = prev.filter(d => d.createdAt > deadline)
        if (alive.length === prev.length) return prev
        prev.filter(d => d.createdAt <= deadline).forEach(d => d.resolve(''))
        return alive
      })
    }, 30_000)
    return () => clearInterval(sweeper)
  }, [])

  const closeDialog = (index: number, pwd: string) => {
    setAuthDialogs(prev => {
      prev[index]?.resolve(pwd)
      return prev.filter((_, idx) => idx !== index)
    })
  }

  return { authDialogs, closeDialog }
}
