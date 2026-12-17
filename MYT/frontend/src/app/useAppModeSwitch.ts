// 部署模式切换与 WS 生命周期日志转发（App 层专用 hooks）。

import { useState, useEffect, useRef } from 'react'
import { Events } from '@wailsio/runtime'
import * as AppService from '../../bindings/github.com/moyunteng/myt/appservice'
import type { DeployMode } from '../hooks/ui/useDeployMode'

interface Params {
  deployMode: DeployMode
  refreshDeployMode: () => void
  setModeLoading: (v: boolean) => void
  authLoggedIn: boolean
  openLoginPrompt: () => void
  /** 模式切换失败的 toast 文案（i18n 由调用方解析后传入） */
  switchFailedMsg: string
}

/**
 * 部署模式切换 hook（从 App.tsx 拆出）：
 * switchDeployMode（登录拦截 + devicelist:updated 加载遮罩 + 15s 兜底）与 WS
 * 生命周期日志转发（eventws:log / v4ws:log → console，只留 ✅❌⏰🚫 四类）。
 * 行为与原内联实现逐行等价。
 */
export function useAppModeSwitch(p: Params) {
  const [switching, setSwitching] = useState<DeployMode | null>(null)
  const seqRef = useRef(0)

  const switchDeployMode = async (mode: DeployMode) => {
    if (mode === p.deployMode || switching) return
    // 公网模式必须登录：未登录时弹登录弹窗并拦截切换
    if (mode === 'public' && !p.authLoggedIn) {
      p.openLoginPrompt()
      return
    }
    const seq = ++seqRef.current
    setSwitching(mode)
    const finish = () => {
      if (seqRef.current !== seq) return
      setSwitching(null)
      // 刷新部署模式 state（不再 reload 页面，需手动同步 context）
      p.refreshDeployMode()
    }
    // 切模式期间设备列表区域显示加载中（替代上一个模式的残留列表）：
    // 收到新模式首个**非空** devicelist:updated 即解除；15 秒兜底自动解除。
    // 不接受空列表解除：切换瞬间的残余状态上报可能 emit 空/旧列表（把已渲染
    // 数据清空并提前取消加载态，用户看到「加载很久还是空的」）——空列表语义
    // 交给 15s 兜底（缓存确实为空时多等几秒显示空态，可接受）。
    // v4 的发现已接入（UDP 7678 广播 + 8088 /health 验证）：空列表 = 本轮扫描
    // 没发现设备，对 v4 来说同样是「确定的结果」——v4 接受空列表解除遮罩。
    p.setModeLoading(true)
    // v4 / public：网关或扫描返回确认空列表时同样应立即解除加载遮罩，不必傻等 15s；
    // 同时订阅 devicelist:error，网关鉴权/拉取报错时立即解除遮罩并由 toast 提示错误。
    const emptyListOk = mode === 'v4' || mode === 'public'
    let loadingDone = false
    let offLoading = () => {}
    let offErr = () => {}
    let loadingTimer: ReturnType<typeof setTimeout> | undefined
    const finishLoading = () => {
      if (loadingDone) return
      loadingDone = true
      offLoading()
      offErr()
      if (loadingTimer !== undefined) clearTimeout(loadingTimer)
      if (seqRef.current === seq) p.setModeLoading(false)
    }
    offLoading = Events.On('devicelist:updated', (ev: { data?: unknown }) => {
      if (seqRef.current !== seq) { finishLoading(); return }
      const list = ev?.data ?? ev
      if (!Array.isArray(list)) return
      if (list.length === 0 && !emptyListOk) return
      finishLoading()
    })
    offErr = Events.On('devicelist:error', () => {
      if (seqRef.current !== seq) { finishLoading(); return }
      finishLoading()
    })
    loadingTimer = setTimeout(() => {
      finishLoading()
      // 兜底同时解除全屏切换遮罩：SetDeployMode 同步段被后端拖住（如批量 WS 对账）
      // 时 await 可能数十秒~数分钟不返回，遮罩不能一直等它（setSwitching(null) 幂等，
      // SetDeployMode 正常返回后的 finish() 二次调用无害）。
      if (seqRef.current === seq) setSwitching(null)
    }, 15000)
    try {
      // 后端已非阻塞化：SetDeployMode 只做内存切换 + 清缓存 + 事件通知，
      // 登录/首轮发现全在后台 goroutine——这里快速返回，不阻塞整体操作。
      await AppService.SetDeployMode(mode)
      finish()
    } catch (e) {
      console.error(p.switchFailedMsg, e)
      finishLoading()
      finish()
    }
  }

  return { switching, switchDeployMode }
}

// WS 事件推送日志 → 浏览器 console。口径（用户要求）：只留生命周期日志
// ——「连接上」(✅) 和「断开/连接失败」(❌)，外加判死 (⏰) 与永久停止/403 (🚫)；
// 快照/数据帧/重试过程等高频行一律静默。
// 节流仍保留作为兜底：过滤后生命周期日志量已很低，每秒最多 3 条不会截断关键状态。
// V3（eventws:log）与 V4（v4ws:log）两条通道共用同一过滤器与节流器。
const WS_LIFECYCLE_PREFIXES = new Set(['✅', '❌', '⏰', '🚫'])
const isWsLifecycleLog = (line: string) => WS_LIFECYCLE_PREFIXES.has(Array.from(line.trimStart())[0] ?? '')

/** 订阅 WS 生命周期日志事件（V3/V4 两通道）并节流转发到 console；挂载即订阅。 */
export function useWsLifecycleLog() {
  useEffect(() => {
    let lastLogAt = 0
    let dropped = 0
    const log = (ev: { data?: { line?: string; deviceId?: string } }) => {
      const payload = ev?.data ?? (ev as unknown as { line?: string; deviceId?: string })
      const line = payload?.line ?? ''
      if (!isWsLifecycleLog(line)) return
      const now = performance.now()
      if (now - lastLogAt < 333) {
        dropped++
        return
      }
      lastLogAt = now
      console.log(`[ws] ${payload?.deviceId ?? ''} ${line}${dropped > 0 ? ` (已略过${dropped}条)` : ''}`)
      dropped = 0
    }
    const off = Events.On('eventws:log', log as never)
    const offV4 = Events.On('v4ws:log', log as never)
    return () => { off(); offV4() }
  }, [])
}
