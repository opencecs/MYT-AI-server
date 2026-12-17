// 认证 Context：登录态/用户名/登录弹窗 + 会话过期处理。

import { createContext, useContext, useState, useEffect, useCallback, useMemo } from 'react'
import * as PaymentService from '../../bindings/github.com/moyunteng/myt/services/paymentauth/paymentservicewrapper'
import { Events } from '@wailsio/runtime'

interface AuthState {
  loggedIn: boolean
  username: string
  login: (user: string, pwd: string, remember: boolean) => Promise<void>
  logout: () => Promise<void>
  loginPromptOpen: boolean
  openLoginPrompt: () => void
  closeLoginPrompt: () => void
}

const AuthContext = createContext<AuthState>({
  loggedIn: false,
  username: '',
  login: async () => {},
  logout: async () => {},
  loginPromptOpen: false,
  openLoginPrompt: () => {},
  closeLoginPrompt: () => {},
})

export const AuthProvider = AuthContext.Provider

/** 读取认证上下文（登录态/用户名/登录弹窗控制；必须在 AuthProvider 内使用）。 */
export function useAuth() {
  return useContext(AuthContext)
}

/**
 * 判断错误是否表示"需要登录"。稳定匹配约定：后端登录态相关错误消息以
 * `[NOT_LOGGED_IN]` 码前缀开头（码 token 任何语言下不变，中文描述跟在后面）。
 * 兼容期保留中文子串 fallback（后端旧版未发码前缀期间）——后端全量发版后移除。
 */
export function isLoginRequiredError(err: unknown): boolean {
  const msg = typeof err === 'string' ? err : err instanceof Error ? err.message : String(err ?? '')
  return msg.includes('[NOT_LOGGED_IN]') || msg.includes('请先登录') || msg.includes('未登录') || msg.includes('登录已过期')
}

/** 认证状态根 hook：登录/登出 + 未登录自动弹窗 + 会话过期事件订阅。 */
export function useAuthState(): AuthState {
  const [loggedIn, setLoggedIn] = useState(false)
  const [username, setUsername] = useState('')
  const [loginPromptOpen, setLoginPromptOpen] = useState(false)

  useEffect(() => {
    ;(async () => {
      const isLogged = await PaymentService.IsLoggedIn() as boolean
      setLoggedIn(isLogged)
      if (isLogged) {
        const name = await PaymentService.GetUsername() as string
        setUsername(name)
      }
    })()

    const off = Events.On('auth:status', (ev) => {
      const isLogged = !!ev.data
      setLoggedIn(isLogged)
      if (isLogged) {
        PaymentService.GetUsername().then(name => setUsername(name as string || '')).catch(() => {})
      } else {
        setUsername('')
      }
    })
    return () => { off() }
  }, [])

  const login = useCallback(async (user: string, pwd: string, remember: boolean) => {
    await PaymentService.Login(user, pwd)
    if (remember) {
      await PaymentService.SetRememberedCredentials(user, pwd)
    } else {
      await PaymentService.ClearRememberedCredentials()
    }
    setLoggedIn(true)
    setUsername(user)
  }, [])

  const logout = useCallback(async () => {
    await PaymentService.Logout()
    setLoggedIn(false)
    setUsername('')
  }, [])

  const openLoginPrompt = useCallback(() => setLoginPromptOpen(true), [])
  const closeLoginPrompt = useCallback(() => setLoginPromptOpen(false), [])

  return useMemo(
    () => ({ loggedIn, username, login, logout, loginPromptOpen, openLoginPrompt, closeLoginPrompt }),
    [loggedIn, username, login, logout, loginPromptOpen, openLoginPrompt, closeLoginPrompt],
  )
}
