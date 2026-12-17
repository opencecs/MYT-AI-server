// 智能体历史操作 hook（加载/翻页/撤回/清空/搜索）。

import { useCallback, useRef, useState } from 'react'
import * as MytAgentService from '../../../../bindings/github.com/moyunteng/myt/services/mytagent/mytagentservice'
import type { ChatMessage, HistoryRecord } from '../agentTypes'
import { recordToMessage } from '../useMytAgentHelpers'

interface Params {
  clientRef: React.MutableRefObject<unknown>
  connInfoRef: React.MutableRefObject<unknown>
  messagesRef: React.MutableRefObject<ChatMessage[]>
  /** 发送中标志（recall 生成中禁止撤回） */
  isSending: () => boolean
  refreshContext: () => Promise<void>
  setMessages: React.Dispatch<React.SetStateAction<ChatMessage[]>>
}

type HistoryClient = {
  send: (method: string, params?: Record<string, unknown>) => Promise<unknown>
  sendNoWait: (method: string, params?: Record<string, unknown>) => void
}

/**
 * 智能体历史操作 hook（从 useMytAgent.ts 拆出）：
 * loadHistory / loadMoreHistory（翻页）/ recall（撤回）/ clearHistory / searchHistory。
 * refs 由 useMytAgent 持有传入（同一份 client/messages 单一事实源）；
 * hasMoreHistory 状态在本 hook 内自持。
 * 行为与原内联实现逐行等价。
 */
export function useAgentHistory(p: Params) {
  const [hasMoreHistory, setHasMoreHistory] = useState(false)
  const oldestIdRef = useRef<number>(0)
  const loadingMoreRef = useRef(false)
  const client = () => p.clientRef.current as HistoryClient | null

  // 加载历史（首次连接后）
  const loadHistory = useCallback(async () => {
    if (!client()) return
    try {
      const res = await client()!.send('session.history', { limit: 15 }) as { messages?: HistoryRecord[]; has_more?: boolean } | null
      const records = res?.messages || []
      setHasMoreHistory(res?.has_more ?? records.length >= 15)
      if (records.length > 0) {
        const firstId = parseInt(records[0].id, 10)
        if (!isNaN(firstId)) oldestIdRef.current = firstId
        const msgs: ChatMessage[] = []
        for (const rec of records) {
          const m = recordToMessage(rec)
          if (m) msgs.push(m)
        }
        p.setMessages(msgs)
      }
    } catch (e) { console.error('[loadHistory] failed:', e) }
  }, [])

  // 加载更多历史（向上翻页）
  const loadMoreHistory = useCallback(async () => {
    if (loadingMoreRef.current || !hasMoreHistory || !client()) return
    loadingMoreRef.current = true
    try {
      const beforeId = oldestIdRef.current
      if (!beforeId) return
      const res = await client()!.send('session.history', { limit: 15, before_id: beforeId }) as { messages?: HistoryRecord[]; has_more?: boolean } | null
      const records = res?.messages || []
      setHasMoreHistory(res?.has_more ?? records.length >= 15)
      if (records.length === 0) return
      const firstId = parseInt(records[0].id, 10)
      if (!isNaN(firstId)) oldestIdRef.current = firstId
      const newMsgs: ChatMessage[] = []
      for (const rec of records) {
        const m = recordToMessage(rec)
        if (m) newMsgs.push(m)
      }
      p.setMessages((prev) => [...newMsgs, ...prev])
    } catch (e) { console.error('[loadMoreHistory] failed:', e) }
    finally { loadingMoreRef.current = false }
  }, [hasMoreHistory])

  // 撤回指定用户消息及其后的所有消息（默认撤回最后一条用户消息）
  const recall = useCallback(async (msgId?: string) => {
    if (p.isSending()) return  // 生成中不能撤回
    const prev = p.messagesRef.current
    let targetIdx = -1
    if (msgId) {
      for (let i = 0; i < prev.length; i++) {
        if (prev[i].id === msgId && prev[i].role === 'user') { targetIdx = i; break }
      }
    } else {
      for (let i = prev.length - 1; i >= 0; i--) {
        if (prev[i].role === 'user') { targetIdx = i; break }
      }
    }
    if (targetIdx < 0) return

    // 统计从 targetIdx 到末尾的用户消息数（chat.recall 一次只撤一条）
    let recallCount = 0
    for (let i = targetIdx; i < prev.length; i++) {
      if (prev[i].role === 'user') recallCount++
    }

    // 先发 RPC，成功后再更新 UI
    try {
      for (let i = 0; i < recallCount; i++) {
        await client()?.send('chat.recall')
      }
    } catch (e) {
      console.warn('[recall] failed:', e)
      return
    }

    // 删除 DB 历史记录（chat_messages 表），否则网页端仍能看到
    const recalled = prev[targetIdx]
    if (recalled.dbId) {
      try { await client()?.send('chat.deleteHistory', { from_id: recalled.dbId }) }
      catch (e) { console.warn('[recall] delete DB record failed:', e) }
    }

    p.setMessages(prev.slice(0, targetIdx))
    // 通知输入框退回撤回的文本
    window.dispatchEvent(new CustomEvent('message-recalled', { detail: prev[targetIdx]?.text || '' }))
    await p.refreshContext()
  }, [])

  // 清空聊天记录（本地 + 后端）
  const clearHistory = useCallback(async () => {
    p.setMessages([])
    setHasMoreHistory(false)
    oldestIdRef.current = 0
    const info = p.connInfoRef.current
    if (info) {
      try { await MytAgentService.HttpProxy('DELETE', '/api/chat/history', '') } catch { /* ignore */ }
    }
    await p.refreshContext()
  }, [])

  // 搜索聊天记录（REST GET /api/chat/history）
  const searchHistory = useCallback(async (query: string, page: number, dateFrom?: string, dateTo?: string) => {
    const info = p.connInfoRef.current
    if (!info) return { messages: [] as HistoryRecord[], total: 0 }
    const params = new URLSearchParams()
    if (query) params.set('q', query)
    params.set('page', String(page))
    params.set('limit', '20')
    if (dateFrom) params.set('from', dateFrom)
    if (dateTo) params.set('to', dateTo)
    try {
      const res = await MytAgentService.HttpProxy('GET', `/api/chat/history?${params}`, '')
      const data = JSON.parse(res)
      return { messages: (data.messages || data.list || []) as HistoryRecord[], total: data.total || 0 }
    } catch { return { messages: [], total: 0 } }
  }, [])

  return { hasMoreHistory, setHasMoreHistory, oldestIdRef, loadHistory, loadMoreHistory, recall, clearHistory, searchHistory }
}
