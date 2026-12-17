// owner（页面实例）数据层：容器列表/截图版本的 IPC 封装。
// 后端已收敛为单一事实源与单条事件广播（androidlist:updated / screenshot:updated / screenshot:invalidated），
// 本模块仅保留 owner 维度的选择集与视口范围隔离。

import * as OwnerDataServiceWrapper from '../../../bindings/github.com/moyunteng/myt/services/containerdomain/ownerdataservicewrapper'
import { onEvent } from '../net/wailsEvent'
import type { AndroidInfo } from '../../types/index'

export type Owner = 'host' | 'maintenance'

export const ownerData = {
  GetAndroidList: (owner: Owner) => OwnerDataServiceWrapper.GetAndroidList(owner),
  SetSelectedDevices: (owner: Owner, ids: string[]) => OwnerDataServiceWrapper.SetSelectedDevices(owner, ids),
  RefreshSelected: (owner: Owner, ids: string[]) => OwnerDataServiceWrapper.RefreshSelected(owner, ids),
  GetScreenshotVersions: (owner: Owner) => OwnerDataServiceWrapper.GetScreenshotVersions(owner),
  GetScreenshots: (owner: Owner, keys: string[]) => OwnerDataServiceWrapper.GetScreenshots(owner, keys),
  SetVisibleKeys: (owner: Owner, keys: string[]) => OwnerDataServiceWrapper.SetVisibleKeys(owner, keys),
}

/** 订阅统一的容器列表推送事件（单一事实源，不再重复广播 3 份）；返回退订函数。 */
export function onOwnerAndroidList(_owner: Owner, handler: (list: AndroidInfo[]) => void): () => void {
  return onEvent('androidlist:updated', data => {
    if (Array.isArray(data)) handler(data as AndroidInfo[])
  })
}

/**
 * 订阅统一的截图更新事件：
 * - 新版后端直接推送增量版本映射 Record<string, number>（前端零额外 IPC）；
 * - 向下兼容 string[] 形态（传 null 触发全量版本对账）。
 */
export function onOwnerScreenshotUpdated(_owner: Owner, handler: (versions: Record<string, number> | null) => void): () => void {
  return onEvent('screenshot:updated', data => {
    if (data && typeof data === 'object' && !Array.isArray(data)) {
      handler(data as Record<string, number>)
    } else if (Array.isArray(data)) {
      handler(null)
    }
  })
}

/** 订阅统一的截图失效事件（单 key，后端缓存清除时发）；返回退订函数。 */
export function onOwnerScreenshotInvalidated(_owner: Owner, handler: (key: string) => void): () => void {
  return onEvent('screenshot:invalidated', data => {
    if (typeof data === 'string') handler(data)
  })
}
