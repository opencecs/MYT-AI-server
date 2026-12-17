import { useEffect, useRef, useCallback } from 'react'
import { useActiveTab, type TabId } from './useNavigation'

/** 定时轮询 hook（回调经 ref 转发，身份变化不重置定时器）。 */
export function usePolling(callback: () => void, intervalMs: number) {
  const savedCallback = useRef(callback)

  useEffect(() => {
    savedCallback.current = callback
  }, [callback])

  useEffect(() => {
    const tick = () => savedCallback.current()
    const id = setInterval(tick, intervalMs)
    return () => clearInterval(id)
  }, [intervalMs])
}

/** 轮询变体：挂载后立即执行一次再进入周期轮询。 */
export function usePollingWithInit(callback: () => void, intervalMs: number) {
  const initRef = useRef(false)

  usePolling(callback, intervalMs)

  const runInit = useCallback(() => {
    if (!initRef.current) {
      initRef.current = true
      callback()
    }
  }, [callback])

  useEffect(() => {
    runInit()
  }, [runInit])
}

/**
 * 失活门控轮询：keep-alive 架构下仅当 activeTab === tab 时运行周期轮询；
 * 失活期间定时器停摆（订阅/定时器本身卸载），**切回本 tab 时立即执行一次**再进入
 * 周期——失活期间数据陈旧由这次补刷自愈（各手搓版既有语义，收编时保留）。
 * enabled 为 false 时等效失活（如条件性轮询：autoRefresh 关闭、client 未连接）。
 */
export function usePollingWhenActive(tab: TabId, callback: () => void, intervalMs: number, enabled = true) {
  const savedCallback = useRef(callback)
  const activeTab = useActiveTab()

  useEffect(() => {
    savedCallback.current = callback
  }, [callback])

  useEffect(() => {
    if (activeTab !== tab || !enabled) return
    savedCallback.current()
    const id = setInterval(() => savedCallback.current(), intervalMs)
    return () => clearInterval(id)
  }, [activeTab, tab, enabled, intervalMs])
}
