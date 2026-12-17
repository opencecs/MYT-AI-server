import { useCallback, useEffect, useRef, useState } from 'react'
import type { RefObject } from 'react'

export interface VirtualGridArgs {
  /** 是否启用虚拟化（仅 flat 平铺布局启用） */
  enabled: boolean
  /** 滚动容器 ref */
  scrollRef: RefObject<HTMLElement | null>
  /** 总卡片数 */
  totalCount: number
  /** 网格净内容宽度（px，来自 ResizeObserver contentRect.width） */
  gridWidth: number
  /** 单卡最小列宽（px） */
  cardMinPx: number
  /** 截图区宽高比（宽/高） */
  aspectRatio: number
  /** 卡片缩放系数（cardScale / 100） */
  scale: number
  /** 上下渲染缓冲行数（滚入零白屏） */
  renderOverscan?: number
  /** 上下抓图预加载缓冲行数（精准上报 Go 后端，避免屏外空转） */
  fetchOverscan?: number
}

export interface VirtualGridResult {
  cols: number
  gap: number
  totalHeight: number
  offsetY: number
  renderStartIdx: number
  renderEndIdx: number
  fetchStartIdx: number
  fetchEndIdx: number
  /** 挂在虚拟窗口第一张卡片容器上，用于实测精确行高（消除估算误差） */
  measureFirstCardRef: (el: HTMLElement | null) => void
}

/**
 * 轻量行级虚拟网格（零外部依赖，专供云机平铺模式 flat 布局）：
 *  - 利用 flat 网格「等宽列 + 统一 aspectRatio + 等高 header」的天然等高特性，
 *    仅挂载视口内及上下 overscan 缓冲行的卡片（DOM 恒定 ~40~60 张，无论总云机数是 200 还是 2000）；
 *  - 行内滚动零 React 重渲染（仅跨行才更新起止行号）；
 *  - 同步给出精准的抓图索引区间 [fetchStartIdx, fetchEndIdx)，替代 MutationObserver + IntersectionObserver。
 */
export function useVirtualGrid({
  enabled,
  scrollRef,
  totalCount,
  gridWidth,
  cardMinPx,
  aspectRatio,
  scale,
  renderOverscan = 2,
  fetchOverscan = 1,
}: VirtualGridArgs): VirtualGridResult {
  const gap = Math.max(4, Math.round(10 * scale))
  const cols = gridWidth > 0 ? Math.max(1, Math.floor((gridWidth + gap) / (cardMinPx + gap))) : 1
  const colW = gridWidth > 0 ? Math.max(1, (gridWidth - gap * (cols - 1)) / cols) : cardMinPx

  // 估算单卡行高：CardHeader + 截图区(colW / aspectRatio) + 外框边框 2px
  const font = Math.max(7, Math.round(11 * scale))
  const padY = Math.max(2, Math.round(4 * scale))
  const headerH = padY * 2 + Math.ceil(font * 1.5) + 1
  const estimatedRowH = Math.max(40, Math.ceil(headerH + colW / Math.max(0.1, aspectRatio) + 2))

  // 实测首卡真实高度（随布局几何签名重置，确保零重叠零截断）
  const geomSig = `${cols}_${Math.round(colW)}_${aspectRatio.toFixed(4)}_${scale.toFixed(2)}`
  const [measured, setMeasured] = useState<{ sig: string; h: number }>({ sig: '', h: 0 })
  const firstCardElRef = useRef<HTMLElement | null>(null)
  const cardRoRef = useRef<ResizeObserver | null>(null)

  const measureEl = useCallback((el: HTMLElement | null, sig: string) => {
    if (!el) return
    const h = Math.round(el.getBoundingClientRect().height)
    if (h > 20) {
      setMeasured(prev => (prev.sig === sig && Math.abs(prev.h - h) <= 1 ? prev : { sig, h }))
    }
  }, [])

  const geomSigRef = useRef(geomSig)
  geomSigRef.current = geomSig

  const measureFirstCardRef = useCallback((el: HTMLElement | null) => {
    if (firstCardElRef.current === el) return
    cardRoRef.current?.disconnect()
    cardRoRef.current = null
    firstCardElRef.current = el
    if (!el) return
    measureEl(el, geomSigRef.current)
    if (typeof ResizeObserver !== 'undefined') {
      const ro = new ResizeObserver(() => measureEl(el, geomSigRef.current))
      ro.observe(el)
      cardRoRef.current = ro
    }
  }, [measureEl])

  useEffect(() => {
    measureEl(firstCardElRef.current, geomSig)
  }, [geomSig, measureEl])

  useEffect(() => () => { cardRoRef.current?.disconnect() }, [])

  const rowHeight = measured.sig === geomSig && measured.h > 0 ? measured.h : estimatedRowH
  const rowStep = rowHeight + gap
  const totalRows = Math.ceil(totalCount / cols)
  const totalHeight = totalRows > 0 ? totalRows * rowStep - gap : 0

  // 视口可见行范围（仅跨行或视口高度变化时更新，行内平滑滚动 0 次 React render）
  const [visRows, setVisRows] = useState<[number, number]>([0, 4])

  useEffect(() => {
    if (!enabled) return
    const el = scrollRef.current
    if (!el) return

    let rafId = 0
    const compute = () => {
      rafId = 0
      const maxRow = Math.max(0, totalRows - 1)
      const viewH = el.clientHeight || 800
      const top = Math.max(0, el.scrollTop)
      const startRow = Math.min(maxRow, Math.max(0, Math.floor(top / rowStep)))
      const endRow = Math.min(maxRow, Math.max(startRow, Math.ceil((top + viewH) / rowStep)))
      setVisRows(prev => (prev[0] === startRow && prev[1] === endRow ? prev : [startRow, endRow]))
    }

    const onScroll = () => {
      if (!rafId) rafId = window.requestAnimationFrame(compute)
    }

    compute()
    el.addEventListener('scroll', onScroll, { passive: true })
    let ro: ResizeObserver | null = null
    if (typeof ResizeObserver !== 'undefined') {
      ro = new ResizeObserver(onScroll)
      ro.observe(el)
    }
    return () => {
      el.removeEventListener('scroll', onScroll)
      ro?.disconnect()
      if (rafId) window.cancelAnimationFrame(rafId)
    }
  }, [enabled, scrollRef, totalRows, rowStep])

  if (!enabled || totalCount === 0) {
    return {
      cols, gap, totalHeight, offsetY: 0,
      renderStartIdx: 0, renderEndIdx: totalCount,
      fetchStartIdx: 0, fetchEndIdx: totalCount,
      measureFirstCardRef,
    }
  }

  const maxRow = Math.max(0, totalRows - 1)
  const clampedStart = Math.min(maxRow, Math.max(0, visRows[0]))
  const clampedEnd = Math.min(maxRow, Math.max(clampedStart, visRows[1]))

  const renderStartRow = Math.max(0, clampedStart - renderOverscan)
  const renderEndRow = Math.min(maxRow, clampedEnd + renderOverscan)
  const fetchStartRow = Math.max(0, clampedStart - fetchOverscan)
  const fetchEndRow = Math.min(maxRow, clampedEnd + fetchOverscan)

  return {
    cols,
    gap,
    totalHeight,
    offsetY: renderStartRow * rowStep,
    renderStartIdx: renderStartRow * cols,
    renderEndIdx: Math.min(totalCount, (renderEndRow + 1) * cols),
    fetchStartIdx: fetchStartRow * cols,
    fetchEndIdx: Math.min(totalCount, (fetchEndRow + 1) * cols),
    measureFirstCardRef,
  }
}
