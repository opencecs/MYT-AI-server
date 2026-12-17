import { useCallback, useEffect, useRef, useState } from 'react'
import { System } from '@wailsio/runtime'
import type { Owner } from '../../../../utils/ui/ownerData'
import { ownerData, onOwnerScreenshotUpdated, onOwnerScreenshotInvalidated } from '../../../../utils/ui/ownerData'
import { isScreenshotPollPaused } from './detail/hooks/useVisibilityGate'
import { onEvent } from '../../../../utils/net/wailsEvent'
import { markCastExit } from '../../../../utils/screencast/castGuard'
import type { CardStatus } from '../../../../utils/device/containerStatus'

const EMPTY_SCREENSHOT_MAP: Record<string, string> = {}

/**
 * 截图数据同步核心 hook（纯 HTTP 二进制 URL 通道）：
 *  - 彻底退役前端 Base64 dataURL 缓存（screenshotMap / LRU / screenshotOnDemand），
 *    所有截图（含首图）直走 asset server 二进制通道 `/owner-screenshots/{owner}/{key}?v={ver}`；
 *  - 后端 screenshot:updated 直接推送增量 `{ key: version }` 映射，常规刷新零额外 IPC 往返；
 *  - 仅在首次挂载、Tab 失活恢复、10s 缺图兜底或旧数组载荷时调用一次 GetScreenshotVersions 对账。
 */
export function useScreenshotSync(
  owner: Owner,
  tabActiveRef: React.MutableRefObject<boolean>,
  tabActive: boolean,
  tabActiveChanges: number,
  needsFallbackRef: React.MutableRefObject<boolean>,
) {
  const [versionMap, setVersionMap] = useState<Record<string, number>>({})
  const [statusMap, setStatusMap] = useState<Record<string, CardStatus>>({})
  const versionRef = useRef<Record<string, number>>({})

  const imageUrlOf = useCallback((key: string): string | null => {
    const ver = versionMap[key]
    if (!ver) return null
    const base = System.IsWindows() ? 'http://wails.localhost' : 'wails://localhost'
    return `${base}/owner-screenshots/${owner}/${encodeURIComponent(key)}?v=${ver}`
  }, [owner, versionMap])

  const pollRef = useRef<() => void>(() => {})

  useEffect(() => {
    let polling = false
    let pending = false

    // 应用增量版本映射（来自 screenshot:updated 事件，零额外 IPC）
    const applyIncremental = (delta: Record<string, number>) => {
      if (isScreenshotPollPaused() || !tabActiveRef.current) return
      const nextVers: Record<string, number> = {}
      const readyKeys: string[] = []
      for (const [key, ver] of Object.entries(delta)) {
        if (!ver) continue
        if (versionRef.current[key] !== ver) {
          versionRef.current[key] = ver
          nextVers[key] = ver
          readyKeys.push(key)
        }
      }
      if (readyKeys.length === 0) return
      setVersionMap(prev => ({ ...prev, ...nextVers }))
      setStatusMap(prev => {
        let changed = false
        for (const k of readyKeys) {
          if (prev[k] !== 'screenshot') { changed = true; break }
        }
        if (!changed) return prev
        const next = { ...prev }
        for (const k of readyKeys) next[k] = 'screenshot'
        return next
      })
    }

    // 全量版本对账（挂载初拉 / 失活切回 / 10s 兜底）
    const poll = async () => {
      if (isScreenshotPollPaused() || !tabActiveRef.current) return
      if (polling) { pending = true; return }
      polling = true
      try {
        const versions = await ownerData.GetScreenshotVersions(owner) as Record<string, number>
        if (!versions) return
        const nextVers: Record<string, number> = {}
        const addedOrChanged: string[] = []
        for (const [key, ver] of Object.entries(versions)) {
          if (!ver) continue
          if (versionRef.current[key] !== ver) {
            versionRef.current[key] = ver
            nextVers[key] = ver
            addedOrChanged.push(key)
          }
        }
        const pruned: string[] = []
        for (const key of Object.keys(versionRef.current)) {
          if (!(key in versions) || !versions[key]) {
            delete versionRef.current[key]
            pruned.push(key)
          }
        }
        if (addedOrChanged.length > 0 || pruned.length > 0) {
          setVersionMap(prev => {
            const next = { ...prev, ...nextVers }
            for (const key of pruned) delete next[key]
            return next
          })
          setStatusMap(prev => {
            const next = { ...prev }
            for (const key of pruned) delete next[key]
            for (const key of addedOrChanged) next[key] = 'screenshot'
            return next
          })
        }
      } catch { /* 失败不致命：下一轮事件会重试 */ } finally {
        polling = false
        if (pending) { pending = false; poll() }
      }
    }

    poll()
    pollRef.current = poll

    const off1 = onOwnerScreenshotUpdated(owner, (delta) => {
      if (!tabActiveRef.current) return
      if (delta) applyIncremental(delta)
      else poll()
    })

    const off2 = onOwnerScreenshotInvalidated(owner, (key) => {
      if (!tabActiveRef.current) return
      delete versionRef.current[key]
      setVersionMap(prev => {
        if (!(key in prev)) return prev
        const next = { ...prev }
        delete next[key]
        return next
      })
      setStatusMap(prev => {
        if (!(key in prev)) return prev
        const next = { ...prev }
        delete next[key]
        return next
      })
    })
    return () => { off1(); off2() }
  }, [owner])

  // 兜底定时轮询：仅当仍有 running 卡片尚无 screenshot 状态时每 10s 对账一次版本号
  useEffect(() => {
    const timer = setInterval(() => {
      if (tabActiveRef.current && needsFallbackRef.current) pollRef.current()
    }, 10_000)
    return () => clearInterval(timer)
  }, [])

  // 失活→激活恢复：补拉一次全量版本号收敛失活期间丢弃的事件
  useEffect(() => {
    if (tabActiveChanges === 0) return
    if (!tabActive) return
    pollRef.current()
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [tabActiveChanges])

  // 投屏退出守卫：关窗后 500ms 内丢弃杂散点击
  useEffect(() => {
    const off = onEvent('screencast:exited', () => markCastExit())
    return off
  }, [])

  return {
    screenshotMap: EMPTY_SCREENSHOT_MAP,
    versionMap,
    statusMap,
    imageUrlOf,
  }
}
