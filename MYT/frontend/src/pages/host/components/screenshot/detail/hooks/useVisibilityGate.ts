/**
 * 截图轮询「窗口最小化门控」（内存泄漏修复 S3）。
 *
 * 背景：窗口最小化（document.hidden）后 Go 侧截图轮询仍在抓图、screenshot:updated
 * 事件仍在推、前端 poll 仍在拉版本/图——WebView2 隐藏时渲染合成为零而内存持续增长，
 * 是「最小化白屏」事故的直接推手。门控三件事：
 *  1) hidden → 清空本 owner 选中集，Go 侧轮询无事可做即停抓图，缓存保留；
 *  2) hidden → 暂停前端 poll：screenshotPollPausedRef 是模块级共享标志，
 *     ScreenshotView 的 poll 首行检查（事件驱动与 10s 兜底定时器统一覆盖）；
 *  3) visible → RefreshSelected 恢复容器与截图查询并立即重抓一轮，
 *     截图区秒级回图而不是等下一轮事件。
 *
 * 恢复的门控：多个宿主都挂载着本 hook（keep-alive 架构）时，visible 恢复只允许
 * 「当前活跃 tab 的宿主」执行，避免失活页面做无谓刷新。由调用方传 isRecoveryOwner 判定
 * （维护页传 activeTab==='maintenance'）。hidden 暂停无此约束。
 */

import { useEffect, useRef, useState } from 'react'
import { useActiveTab, type TabId } from '../../../../../../hooks/ui/useNavigation'
import { ownerData, type Owner } from '../../../../../../utils/ui/ownerData'

/** 截图 poll 暂停标志（模块级共享，见模块注释）。ScreenshotView 的 poll 首行检查。 */
export const screenshotPollPausedRef: { current: boolean } = { current: false }

export interface ScreenshotVisibilityGateOptions {
  /** 本宿主独占的容器与截图缓存。 */
  owner: Owner
  /** 返回「当前应恢复的截图设备 ID 集合」（每次可见恢复时新鲜求值，调用方闭包最新状态）。 */
  getIds: () => string[]
  /** visible 恢复是否由本宿主执行（activeTab 门控，见模块注释）。 */
  isRecoveryOwner: () => boolean
}

/**
 * 订阅 document.visibilitychange 做「最小化停抓图 / 恢复重抓」。
 * getIds/isRecoveryOwner 是每渲染新建的闭包：用 ref 中转，订阅只建立一次。
 */
export function useScreenshotVisibilityGate({ owner, getIds, isRecoveryOwner }: ScreenshotVisibilityGateOptions): void {
  const getIdsRef = useRef(getIds)
  getIdsRef.current = getIds
  const ownerRef = useRef(isRecoveryOwner)
  ownerRef.current = isRecoveryOwner

  useEffect(() => {
    const onVisibility = () => {
      if (document.hidden) {
        screenshotPollPausedRef.current = true
        ownerData.SetSelectedDevices(owner, []).catch(() => {})
        return
      }
      screenshotPollPausedRef.current = false
      // 恢复只由活跃 tab 的宿主执行，避免失活页面做无谓刷新；
      // 走 SetSelectedDevices（Go 端按 WS 健康门控跳过 WS 在线设备的冗余 HTTP 列表查，并直接补抓截图）
      if (!ownerRef.current()) return
      ownerData.SetSelectedDevices(owner, getIdsRef.current()).catch(() => {})
    }
    document.addEventListener('visibilitychange', onVisibility)
    return () => document.removeEventListener('visibilitychange', onVisibility)
  }, [])
}

/** 给 ScreenshotView 的 poll 用的暂停检查（集中一处，便于注释指向门控文档）。 */
export function isScreenshotPollPaused(): boolean {
  return screenshotPollPausedRef.current
}

/**
 * keep-alive 失活门控（内存泄漏修复 M3）。
 *
 * 背景：keep-alive 架构下失活页面的组件仍然活着，其 poll 循环与事件订阅继续工作
 * ——失活期间照样拉数据/消费事件，内存与 IPC 持续增长。失活期间暂停一切主动工作：
 * poll 首行短路（与 S3 最小化门控取或，见 ScreenshotView）、事件回调直接丢弃。
 *
 * selfTab：本组件实例所属的 Tab id（由挂载点传入）。不传则恒为激活（兼容不
 * 感知 Tab 归属的调用方，行为与现状一致）。
 *
 * 返回 [是否激活, 变更计数]：计数在激活状态翻转时 +1，调用方的恢复 effect 依赖它，
 * 在失活→激活的翻转时触发一次「唤醒重试」（详见 ScreenshotView 的恢复 effect）。
 */
export function useTabActiveGate(selfTab?: TabId): [boolean, number] {
  const activeTab = useActiveTab()
  const active = selfTab === undefined ? true : activeTab === selfTab
  // 变更计数：激活状态翻转时 +1，供依赖它的 effect 感知翻转
  const [changeCount, setChangeCount] = useState(0)
  const lastActiveRef = useRef<boolean | null>(null)
  useEffect(() => {
    if (lastActiveRef.current === null) {
      lastActiveRef.current = active
    } else if (lastActiveRef.current !== active) {
      lastActiveRef.current = active
      setChangeCount(c => c + 1)
    }
  }, [active])
  return [active, changeCount] as const
}

