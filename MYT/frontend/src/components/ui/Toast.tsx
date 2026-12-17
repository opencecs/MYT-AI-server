// 全局 toast 容器与命令式入口。

import { useState, useEffect, useCallback } from 'react'

export type ToastType = 'success' | 'error' | 'warning'

interface ToastState {
  message: string
  type: ToastType
}

let showToastFn: (message: string, type: ToastType) => void = () => {}

/** 命令式 toast 入口（模块级转发到 Toast 组件挂载的实例；组件未挂载时静默丢弃）。 */
export function showToast(message: string, type: ToastType = 'success') {
  showToastFn(message, type)
}

/** 全局 toast 容器：挂载后接管 showToast 转发，3s 自动消失。 */
export default function Toast() {
  const [toast, setToast] = useState<ToastState | null>(null)

  showToastFn = useCallback((message: string, type: ToastType) => {
    setToast({ message, type })
  }, [])

  useEffect(() => {
    if (!toast) return
    const t = setTimeout(() => setToast(null), toast.type === 'warning' ? 4000 : 2000)
    return () => clearTimeout(t)
  }, [toast])

  if (!toast) return null

  const bgMap: Record<ToastType, string> = {
    success: 'bg-green-500',
    error: 'bg-red-500',
    warning: 'bg-amber-500',
  }
  const bg = bgMap[toast.type]

  return (
    <div className="fixed top-6 left-1/2 -translate-x-1/2 z-[100]" role="status" aria-live="polite">
      <div className={`${bg} text-white text-xs px-4 py-2 rounded-lg shadow-lg animate-fade-in`}>
        {toast.message}
      </div>
    </div>
  )
}
