import { useState, useEffect, useRef, useCallback } from 'react'
import { useTranslation } from 'react-i18next'
import * as MytAgentService from '../../../bindings/github.com/moyunteng/myt/services/mytagent/mytagentservice'
import { isLoginRequiredError, useAuth } from '../../hooks/useAuth'
import type { AgentConnInfo, ChatMessage, ToolCall, ConnState, ContextInfo, ScreenCastItemData } from './agentTypes'
import { AgentWsClient } from './chat/agentWs'
import { genId } from './useMytAgentHelpers'
import { useHandleScreencast, useSyncScreencastSessions } from './screencast/useScreencastSessions'
import { useAgentEvents } from './chat/useAgentEvents'
import { useAgentHistory } from './history/useAgentHistory'

/** MYT Agent 对话主 hook */
export function useMytAgent() {
  const { t } = useTranslation()
  const auth = useAuth()
  const [messages, setMessages] = useState<ChatMessage[]>([])
  const [connState, setConnState] = useState<ConnState>('idle')
  const [sending, setSending] = useState(false)
  const sendingRef = useRef(false)
  useEffect(() => { sendingRef.current = sending }, [sending])
  const [contextInfo, setContextInfo] = useState<ContextInfo | null>(null)
  const [screencastItems, setScreencastItems] = useState<ScreenCastItemData[]>([])
  const [connInfo, setConnInfo] = useState<AgentConnInfo | null>(null)
  const clientRef = useRef<AgentWsClient | null>(null)
  const connInfoRef = useRef<AgentConnInfo | null>(null)
  const assistantMsgRef = useRef<ChatMessage | null>(null)
  const messagesRef = useRef<ChatMessage[]>([])

  // 保持 messagesRef 同步
  useEffect(() => { messagesRef.current = messages }, [messages])

  // 取新网关连接信息（token），并同步 connInfo 状态（文件链接/TTS/投屏等都在用）
  // Go 端 ensureToken 幂等：10 分钟内直接返回，过期自动 refresh/重登
  const fetchConnInfo = useCallback(async (): Promise<AgentConnInfo> => {
    const info = (await MytAgentService.GetConnectionInfo()) as AgentConnInfo
    connInfoRef.current = info
    setConnInfo(info)
    return info
  }, [])

  // 连接 MYT Agent
  const connect = useCallback(async () => {
    setConnState('connecting')
    const prev = clientRef.current
    if (prev) { prev.close(); clientRef.current = null }
    const client = new AgentWsClient(fetchConnInfo)
    client.onStatus((ok, reason) => {
      if (ok) {
        // 连接成功统一后处理（覆盖首次连接 / 自动重连 / 后台自愈），回调在 events 通道就绪后异步触发
        setConnState('connected')
        loadHistory()
        refreshContext()
        syncScreencastSessions()
      } else if (reason === 'login-required') {
        setConnState('error')
        auth.openLoginPrompt()
      } else {
        setConnState('reconnecting')
      }
    })
    client.onEvent((event) => handleEvent(event))
    // 先入 ref：首次建连失败时客户端仍后台自动重试，网络恢复后自行愈合
    clientRef.current = client
    try {
      // 连接成功后处理由 onStatus 回调统一负责
      await client.connect()
    } catch (e) {
      // login-required：弹登录弹窗（客户端已停止无限重试）；其余失败：客户端已在后台退避重试
      if (isLoginRequiredError(e)) {
        setConnState('error')
        auth.openLoginPrompt()
      }
    }
  }, [])

  // 断开
  useEffect(() => {
    return () => { clientRef.current?.close(); clientRef.current = null }
  }, [])

  // 发送消息（支持附带图片 base64 列表）
  const sendMessage = useCallback(async (text: string, images?: string[]) => {
    if ((!text.trim() && (!images || images.length === 0)) || !clientRef.current) return
    setSending(true)

    const userMsg: ChatMessage = {
      id: genId(), role: 'user',       text: text.trim() || (images && images.length > 0 ? t('agent:chat.analyzeImages') : ''),
      timestamp: Date.now(), status: 'done',
    }
    const assistantMsg: ChatMessage = {
      id: genId(), role: 'assistant', text: '',
      timestamp: Date.now(), status: 'thinking',
      startedAt: Date.now(),
    }
    assistantMsgRef.current = assistantMsg

    setMessages((prev) => [...prev, userMsg, assistantMsg])

    try {
      const params: Record<string, unknown> = { text: userMsg.text }
      if (images && images.length > 0) params.image = images.join('\n')
      clientRef.current.sendNoWait('chat.send', params)
    } catch (e) {
      updateAssistant({ status: 'error', error: String(e) })
      setSending(false)
    }
  }, [t])

  // 更新当前助手消息
  const updateAssistant = useCallback((patch: Partial<ChatMessage>) => {
    const ref = assistantMsgRef.current
    if (!ref) return
    Object.assign(ref, patch)
    setMessages((prev) => prev.map((m) => m.id === ref.id ? { ...ref } : m))
  }, [])

  // 处理事件流
  const handleEvent = useCallback((event: { params: { type: string; payload: Record<string, unknown> } }) => {
    const { type, payload } = event.params
    const ref = assistantMsgRef.current

    // 先交给新事件处理器（审批、表单、子Agent、通知等），返回 true 表示已消费
    if (agentEvents.handleEvent(type, payload, assistantMsgRef, updateAssistant, clientRef.current)) return

    if (!ref) return

    switch (type) {
      case 'thinking_delta': {
        const delta = payload.text as string || ''
        updateAssistant({ status: 'thinking', thinking: (ref.thinking || '') + delta })
        break
      }
      case 'tool_calling': {
        const round = payload.round as number || 0
        const tool: ToolCall = {
          name: payload.tool_name as string || '',
          args: payload.tool_args as string || '',
          round,
          startedAt: Date.now(),
        }
        const calls = [...(ref.toolCalls || []), tool]
        updateAssistant({ toolCalls: calls, status: 'thinking' })
        break
      }
      case 'tool_result': {
        const calls = [...(ref.toolCalls || [])]
        const last = calls[calls.length - 1]
        if (last) {
          last.result = payload.tool_result as string || ''
          last.success = payload.success as boolean
          last.endedAt = Date.now()
        }
        updateAssistant({ toolCalls: calls })
        break
      }
      case 'reply_delta': {
        const delta = payload.text as string || ''
        updateAssistant({ text: (ref.text || '') + delta, status: 'replying' })
        break
      }
      case 'reply_end': {
        updateAssistant({ status: 'done', text: payload.text as string || ref.text, endedAt: Date.now() })
        break
      }
      case 'done': {
        updateAssistant({ status: 'done', endedAt: Date.now() })
        setSending(false)
        break
      }
      case 'error': {
        updateAssistant({ status: 'error', error: payload.text as string || t('agent:chat.unknownError'), endedAt: Date.now() })
        setSending(false)
        break
      }
      case 'screencast': {
        handleScreencast(payload)
        break
      }
    }
  }, [updateAssistant, t])

  // 取消生成
  const cancel = useCallback(() => {
    clientRef.current?.sendNoWait('chat.cancel')
    setSending(false)
    updateAssistant({ status: 'done' })
  }, [updateAssistant])

  // 刷新上下文信息
  const refreshContext = useCallback(async () => {
    if (!clientRef.current) return
    try {
      const res = await clientRef.current.send('session.status') as ContextInfo | null
      if (res) setContextInfo(res)
    } catch { /* ignore */ }
  }, [])

  // 历史操作（loadHistory/loadMoreHistory/recall/clearHistory/searchHistory）
  // 抽至 history/useAgentHistory.ts；refs 由本 hook 持有传入（单一事实源）
  const history = useAgentHistory({
    clientRef, connInfoRef, messagesRef,
    isSending: () => sendingRef.current,
    refreshContext,
    setMessages,
  })
  const { hasMoreHistory, loadHistory, loadMoreHistory, recall, clearHistory, searchHistory } = history

  // 处理投屏事件（已拆分到 useScreencastSessions.ts）
  const handleScreencast = useHandleScreencast(setScreencastItems, connInfoRef)
  const syncScreencastSessions = useSyncScreencastSessions(setScreencastItems)

  // 新事件处理（审批、表单、子Agent、通知等）
  const clearMessagesLocal = useCallback(() => {
    setMessages([])
    history.setHasMoreHistory(false)
    history.oldestIdRef.current = 0
  }, [])
  const agentEvents = useAgentEvents(setMessages, setSending, clearMessagesLocal, loadHistory)

  // 重置会话上下文（保留聊天记录）
  const resetSession = useCallback(() => {
    clientRef.current?.sendNoWait('session.reset')
    refreshContext()
  }, [refreshContext])

  // 手动重连：客户端重连前会自己取新 token（修复拿 URL 里过期 JWT 无限重连的问题）
  // 重连成功后处理（历史/上下文/投屏同步）由 onStatus 回调统一负责
  const reconnect = useCallback(async () => {
    const client = clientRef.current
    if (client) {
      try {
        await client.reconnect()
      } catch (e) {
        // 客户端已内部分级通知（login-required → 弹窗 / 网络失败 → 继续退避），这里兜底
        if (isLoginRequiredError(e)) {
          setConnState('error')
          auth.openLoginPrompt()
        }
      }
    } else {
      await connect()
    }
  }, [])

  return { messages, connState, sending, contextInfo, hasMoreHistory, connInfo, screencastItems, setScreencastItems, connect, reconnect, sendMessage, cancel, resetSession, recall, loadMoreHistory, refreshContext, clearHistory, searchHistory, client: clientRef.current,
    approvals: agentEvents.approvals, formRequest: agentEvents.formRequest, subAgents: agentEvents.subAgents, notifications: agentEvents.notifications, loadedSkills: agentEvents.loadedSkills,
    respondApproval: agentEvents.respondApproval, respondForm: agentEvents.respondForm, dismissNotification: agentEvents.dismissNotification,
  }
}
