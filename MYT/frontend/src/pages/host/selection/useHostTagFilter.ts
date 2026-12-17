// 标签筛选 hook（数据源聚合 + tagControl 组装）。

import { useCallback, useMemo, useRef, useState } from 'react'
import { AndroidInfo } from '../../../types/index'
import type { DeployMode } from '../../../hooks/ui/useDeployMode'
import { getDeviceId } from '../../../utils/device/deviceId'
import { useSlotTags, useSlotTagFilter, collectAndroidTags, fetchAndroidTagDict, type SlotTagControl } from '../../../hooks/slots/useSlotTags'

interface Params {
  /** 视图范围容器（未做标签筛选）：标签数据源与聚合输入 */
  viewScopeAndroids: AndroidInfo[]
  deployMode: DeployMode
}

/**
 * 标签筛选 hook（从 useHostManagement.ts 拆出）：
 * 标签筛选状态提升到 host 页一层（截图/列表两视图共用一份），tagControl 组装下发。
 * 标签筛选数据源（containerTags）必须聚合自「未做标签筛选」的范围——若从标签筛选后的
 * 集合聚合，会形成 tagFilter → effectiveAndroids → containerTags → tagFilter 的循环
 * 依赖，且筛选激活时下拉列表会缩到只剩命中标签（选中其他标签随即被失效收敛误删）。
 */
export function useHostTagFilter(p: Params) {
  const { tags: slotTags, setTagsLocal: setSlotTagsLocal } = useSlotTags()
  // 设备端标签字典（GET /android/tags）：标签筛选下拉打开时拉一次的兜底源——
  // 视图容器集合未覆盖的标签（如其他客户端打的、或事件/轮询尚未带回的新标签）
  // 也进下拉选项。失败忽略（建议源，不阻塞筛选）。
  const [tagDict, setTagDict] = useState<string[]>([])
  const tagDictInFlight = useRef(false)
  const refreshTagDict = useCallback(() => {
    if (tagDictInFlight.current) return
    const idents = new Set<string>()
    for (const a of p.viewScopeAndroids) {
      const ident = getDeviceId({ ip: a.ip, device_id: a.deviceId }, p.deployMode)
      if (ident) idents.add(ident)
    }
    if (idents.size === 0) return
    tagDictInFlight.current = true
    fetchAndroidTagDict([...idents])
      .then(setTagDict)
      .catch(() => {})
      .finally(() => { tagDictInFlight.current = false })
  }, [p.viewScopeAndroids, p.deployMode])
  const containerTags = useMemo(() => {
    const set = new Set(collectAndroidTags(p.viewScopeAndroids))
    for (const tag of tagDict) set.add(tag)
    return [...set].sort((a, b) => a.localeCompare(b, 'zh-Hans-CN'))
  }, [p.viewScopeAndroids, tagDict])
  const tagFilter = useSlotTagFilter(slotTags, containerTags)
  const tagControl: SlotTagControl = useMemo(
    () => ({ slotTags, setSlotTagsLocal, filter: tagFilter, refreshTagDict }),
    [slotTags, setSlotTagsLocal, tagFilter, refreshTagDict],
  )
  return { tagControl, selectedTags: tagFilter.selectedTags }
}
