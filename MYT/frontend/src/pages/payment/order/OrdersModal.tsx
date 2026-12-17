// 订单记录弹窗：分页列表 + 行内详情展开（get_order_detail）。
// 2026-11-21 A+B 混合改版：统一 Modal 壳（Escape/portal）+ 任务行视觉（状态色条/
// 发丝线/hover/pill 徽标）+ 展开动画（gsap 高度透明度）+ 翻页重置 expandedId。
import { useState, useEffect, useRef, useCallback } from 'react'
import { useTranslation } from 'react-i18next'
import { RefreshCw, ChevronDown, ChevronRight } from 'lucide-react'
import { gsap } from 'gsap'
import * as PaymentService from '../../../../bindings/github.com/moyunteng/myt/services/paymentauth/paymentservicewrapper'
import Modal from '../../../components/ui/Modal'
import { getErrorMessage } from '../../../utils/ui/error'
import { ParseRabbetJSON } from '../../../utils/payment/rabbet'
import { parsePinfo, PINFO_FIELD_LABELS } from './orderPinfo'
import { ORDER_STATE_STYLE, ORDER_STATE_FALLBACK, formatTime, shortOrderId, Field, DetailSpinner } from './ordersParts'
import { payTypeText, payTypeIcon } from './ordersParts'

const PAGE_SIZE = 10

interface OrderItem {
  id: string
  oid: string
  state: string
  ctime: string
  price: string
  rabbet: string
  paytype: string
}

interface OrderPage {
  items: OrderItem[]
  all_nums: number
}

interface OrderDetail {
  id: string
  oid: string
  pinfo: string
  paytype: string
  rabbet: string
  price: string
  state: string
  ctime: string
}

export function OrdersModal({ onClose }: { onClose: () => void }) {
  const { t } = useTranslation()
  const [page, setPage] = useState(1)
  const [orders, setOrders] = useState<OrderItem[]>([])
  const [allNums, setAllNums] = useState(0)
  const [loading, setLoading] = useState(true)
  const [error, setError] = useState('')
  // 行内展开的详情（按订单号缓存）
  const [expandedId, setExpandedId] = useState<string | null>(null)
  const [detail, setDetail] = useState<OrderDetail | null>(null)
  const [detailLoading, setDetailLoading] = useState(false)
  const [detailError, setDetailError] = useState('')
  // 展开面板动画：ref 挂面板容器，expandedId 变化时 gsap 高度/透明度入场
  const panelRef = useRef<HTMLDivElement>(null)
  // 「同时只展开一条」锁定：动画播放期间忽略新的展开（快速连点不叠面板）
  const animatingRef = useRef(false)

  const totalPages = Math.max(1, Math.ceil(allNums / PAGE_SIZE))

  const loadOrders = useCallback(async (p: number) => {
    setLoading(true)
    setError('')
    // 翻页/刷新重置展开态（改版修复：旧实现翻页后 expandedId 残留指向他页订单）
    setExpandedId(null)
    setDetail(null)
    try {
      const result = await PaymentService.ListOrders(p, PAGE_SIZE) as OrderPage | null
      setOrders(result?.items ?? [])
      setAllNums(result?.all_nums ?? 0)
    } catch (err) {
      setError(getErrorMessage(err))
    } finally {
      setLoading(false)
    }
  }, [])

  useEffect(() => { loadOrders(page) }, [page, loadOrders])

  // 展开面板入场：高度 0→auto + 透明度（gsap，与项目 useModalEnter 同风格）
  useEffect(() => {
    if (!expandedId || !panelRef.current) return
    if (animatingRef.current) return
    const el = panelRef.current
    animatingRef.current = true
    gsap.fromTo(el,
      { height: 0, opacity: 0 },
      {
        height: 'auto', opacity: 1, duration: 0.22, ease: 'power2.out',
        onComplete: () => { animatingRef.current = false; el.style.height = '' },
      })
    return () => { animatingRef.current = false }
  }, [expandedId, detail, detailError])

  const toggleDetail = async (oid: string) => {
    if (expandedId === oid) { setExpandedId(null); setDetail(null); return }
    setExpandedId(oid)
    setDetail(null)
    setDetailError('')
    setDetailLoading(true)
    try {
      const d = await PaymentService.GetOrderDetail(oid) as OrderDetail | null
      setDetail(d)
    } catch (err) {
      setDetailError(getErrorMessage(err))
    } finally {
      setDetailLoading(false)
    }
  }

  const statusText = (state: string) => {
    switch (state) {
      case '0': return t('payment:orders.statusPending')
      case '1': return t('payment:orders.statusFailed')
      case '2': return t('payment:orders.statusSuccess')
      case '3': return t('payment:orders.statusCanceled')
      case '4': return t('payment:orders.statusTimeout')
      default: return String(state)
    }
  }

  const body = (
    <>
      {error && <div className="text-xs text-red-500 mb-3 bg-red-50 rounded-lg px-3 py-2">{error}</div>}
      {loading ? (
        <div className="text-center text-xs text-gray-400 py-10">{t('status.loading')}</div>
      ) : orders.length === 0 && !error ? (
        <div className="text-center text-xs text-gray-300 py-10">{t('payment:orders.empty')}</div>
      ) : (
        <div>
          {orders.map((o, i) => {
            const style = ORDER_STATE_STYLE[o.state] ?? ORDER_STATE_FALLBACK
            const expanded = expandedId === o.id
            return (
              <div key={o.id} className="relative">
                {/* 行首 3px 通高状态色条（贴行左缘，色随五态） */}
                <span className="absolute left-0 top-2 bottom-2 w-[3px] rounded-full" style={{ background: style.rail }} />
                <button onClick={() => toggleDetail(o.id)}
                  className={`w-full flex items-center gap-3 pl-[14px] pr-3 py-2.5 text-left transition-colors ${i < orders.length - 1 ? 'border-b border-[#e6eaf1]' : ''} ${expanded ? 'bg-[#e9f1fc]/60' : 'hover:bg-[#f7f9fc]'}`}>
                  {expanded ? <ChevronDown size={14} className="text-gray-400 shrink-0" />
                    : <ChevronRight size={14} className="text-gray-400 shrink-0" />}
                  {/* 订单号：前 16 位截断 + title 全文 */}
                  <span className="text-xs font-mono text-gray-700 truncate flex-1" title={o.id}>{shortOrderId(o.id)}</span>
                  <span className="text-xs text-gray-400 shrink-0">{formatTime(o.ctime)}</span>
                  {/* 金额：墨色粗体右对齐（原蓝色降级为普通信息色） */}
                  <span className="text-sm font-bold shrink-0 tabular-nums" style={{ color: '#161a21' }}>&yen;{o.price}</span>
                  {/* 状态 pill：圆点 + 文字、浅底无描边 */}
                  <span className={`shrink-0 inline-flex items-center gap-1.5 px-2 py-0.5 text-[10.5px] font-semibold rounded-full ${style.pill}`}>
                    <i className="w-[5px] h-[5px] rounded-full shrink-0" style={{ background: style.dot }} />
                    {statusText(o.state)}
                  </span>
                </button>
                {/* 展开面板：浅 accent 表面 + 发丝线顶界；动画经 gsap（见上方 effect） */}
                {expanded && (
                  <div ref={panelRef} className="overflow-hidden pl-[14px]">
                    <div className="px-4 py-3 bg-[#f7f9fc] border-t border-[#e6eaf1] space-y-2.5">
                      {detailLoading && <DetailSpinner text={t('status.loading')} />}
                      {detailError && <div className="text-red-500 py-2 text-xs">{t('payment:orders.detailFailed')}: {detailError}</div>}
                      {detail && !detailLoading && !detailError && (() => {
                        const pinfo = parsePinfo(detail.pinfo ?? '')
                        return (
                        <div className="space-y-2.5">
                          {/* 订单号：等宽 muted，独占一行 */}
                          <div className="flex gap-2 items-baseline">
                            <span className="text-xs text-gray-400 shrink-0">{t('payment:orders.orderId')}</span>
                            <span className="text-xs font-mono text-gray-500 break-all">{detail.id}</span>
                          </div>
                          {/* 两列字段网格 */}
                          <div className="grid grid-cols-2 gap-x-4 gap-y-1.5">
                            <Field label={t('payment:orders.time')} value={formatTime(detail.ctime)} />
                            <Field label={t('payment:orders.payType')} value={payTypeText(t, detail.paytype)}
                              icon={payTypeIcon(detail.paytype)} />
                            <Field label={t('payment:orders.status')} value={statusText(detail.state)} />
                            <Field label={t('payment:orders.amount')} value={`\u00a5${detail.price}`} />
                          </div>
                          {/* 套餐摘要高亮卡 / 其他 pinfo 字段行 / 原文兜底 */}
                          {pinfo.pkg && (
                            <div className="bg-white rounded-lg px-3 py-2 border border-[#e6eaf1]">
                              <div className="text-xs text-gray-400 mb-1">{t('payment:orders.packageInfo')}</div>
                              <div className="text-sm text-gray-800">
                                <span className="font-semibold">{pinfo.pkg.name}</span>
                                <span className="mx-1.5 text-gray-300">·</span>
                                <span>{t('payment:orders.pkgDays', { days: pinfo.pkg.day || '—' })}</span>
                                <span className="mx-1.5 text-gray-300">·</span>
                                <span>{t('payment:orders.pkgUnitPrice', { price: pinfo.pkg.price || '—' })}</span>
                              </div>
                              {pinfo.pkg.des && (
                                <div className="text-xs text-gray-500 mt-0.5">{pinfo.pkg.des}</div>
                              )}
                              {pinfo.rows.length > 0 && (
                                <div className="mt-1.5 pt-1.5 border-t border-[#e6eaf1] space-y-0.5">
                                  {pinfo.rows.map((row, i) => (
                                    <Field key={i}
                                      label={t(`payment:orders.pinfo.${PINFO_FIELD_LABELS[row.label] ?? row.label}`, { defaultValue: row.label })}
                                      value={row.value} inline />
                                  ))}
                                </div>
                              )}
                            </div>
                          )}
                          {!pinfo.pkg && pinfo.rows.length > 0 && (
                            <div className="space-y-0.5">
                              {pinfo.rows.map((row, i) => (
                                <Field key={i}
                                  label={t(`payment:orders.pinfo.${PINFO_FIELD_LABELS[row.label] ?? row.label}`, { defaultValue: row.label })}
                                  value={row.value} />
                              ))}
                            </div>
                          )}
                          {!pinfo.pkg && pinfo.raw && (
                            <div>
                              <div className="text-xs text-gray-400 mb-0.5">{t('payment:orders.payInfo')}</div>
                              <div className="text-xs text-gray-700 break-all">{pinfo.raw}</div>
                            </div>
                          )}
                          {/* 实例徽章 */}
                          {(() => {
                            const slots = ParseRabbetJSON(detail.rabbet)
                            return slots.length > 0 && (
                            <div className="flex gap-2">
                              <span className="text-xs text-gray-400 shrink-0 pt-0.5">{t('payment:orders.slots')}</span>
                              <div className="flex flex-wrap gap-1">
                                {slots.map((r, i) => (
                                  <span key={i} className="px-1.5 py-0.5 bg-blue-50 text-blue-600 rounded-full text-xs">{r}</span>
                                ))}
                              </div>
                            </div>
                            )
                          })()}
                        </div>
                        )
                      })()}
                    </div>
                  </div>
                )}
              </div>
            )
          })}
        </div>
      )}
    </>
  )

  // footer 分页条：样式对齐 Modal footer 约定（border-t 发丝线、左右布局）
  const footer = !loading && allNums > PAGE_SIZE ? (
    <div className="w-full flex items-center justify-between text-xs text-gray-500">
      <span>{t('payment:orders.pageInfo', { page, total: totalPages, count: allNums })}</span>
      <div className="flex items-center gap-2">
        <button onClick={() => setPage(p => Math.max(1, p - 1))} disabled={page <= 1 || loading}
          className="px-3 py-1.5 border border-gray-200 rounded-lg hover:border-blue-300 disabled:opacity-40">
          {t('payment:orders.prev')}
        </button>
        <button onClick={() => setPage(p => Math.min(totalPages, p + 1))} disabled={page >= totalPages || loading}
          className="px-3 py-1.5 border border-gray-200 rounded-lg hover:border-blue-300 disabled:opacity-40">
          {t('payment:orders.next')}
        </button>
      </div>
    </div>
  ) : undefined

  return (
    <Modal onClose={onClose} title={t('payment:orders.title')} width="w-[680px]" maxHeight="max-h-[80vh]"
      portal bodyClass="px-4 py-4"
      footer={footer}
      footerClass="px-5 py-3 border-t border-[#e6eaf1]"
      // 刷新按钮走 Modal 头部插槽（× 左侧 flex 排列，与头部等高不再叠 ×）
      headerExtra={
        <button onClick={() => loadOrders(page)} disabled={loading}
          className="h-7 w-7 flex items-center justify-center rounded-lg text-gray-400 hover:text-blue-500 hover:bg-gray-100 disabled:opacity-40 transition-colors"
          title={t('payment:orders.refresh')}>
          <RefreshCw size={14} className={loading ? 'animate-spin' : ''} />
        </button>
      }>
      {body}
    </Modal>
  )
}
