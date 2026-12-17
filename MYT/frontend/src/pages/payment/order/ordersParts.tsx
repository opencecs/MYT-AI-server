// 订单弹窗纯展示拆分件（2026-11-21 A+B 改版从 OrdersModal 抽出）：五态配色/pill、时间格式化、
// 订单号截断、详情字段、轻量 spinner。不依赖组件状态，供 OrdersModal 复用。
import { RefreshCw, Coins } from 'lucide-react'
import type { ReactNode } from 'react'
import { AlipayGlyph } from './payGlyphs'

/** 订单五态样式（pill 类名 + 圆点色 + 色条色）。 */
export interface OrderStateStyle { pill: string; dot: string; rail: string }

/**
 * 订单五态配色（pill + 状态色条共用，payment 域内定义不引 taskQueue 主题）：
 * 2=绿(成功) 0=琥珀(待支付) 4=弱琥珀(超时) 1=红(失败) 3/其他=灰(已取消/未知)。
 */
export const ORDER_STATE_STYLE: Record<string, OrderStateStyle> = {
  '2': { pill: 'text-[#1e8e52] bg-[#e9f5ee]', dot: '#1e8e52', rail: '#1e8e52' },
  '0': { pill: 'text-[#b3801f] bg-[#faf3e0]', dot: '#b3801f', rail: '#b3801f' },
  '4': { pill: 'text-[#c99a3f] bg-[#faf6ea]', dot: '#c99a3f', rail: '#c99a3f' },
  '1': { pill: 'text-[#d4483f] bg-[#fdeeef]', dot: '#d4483f', rail: '#d4483f' },
  '3': { pill: 'text-[#8f99a9] bg-[#f0f2f6]', dot: '#8f99a9', rail: '#ccd2dc' },
}
export const ORDER_STATE_FALLBACK = ORDER_STATE_STYLE['3']

/** ctime 为云端日期字符串 "YYYY-MM-DD HH:mm:ss"，直接去秒显示 */
export function formatTime(ctime: string): string {
  if (!ctime) return '--'
  return ctime.length >= 16 ? ctime.slice(0, 16) : ctime
}

/** 订单号显示截断：前 16 位 + …（title 全文）。 */
export function shortOrderId(id: string): string {
  return id.length > 16 ? `${id.slice(0, 16)}…` : id
}

/** 详情字段：label 灰色小字 + value 常规字色（主流后台风格） */
export function Field({ label, value, inline, icon }: { label: string; value: string; inline?: boolean; icon?: ReactNode }) {
  const valueEl = (
    <>
      {icon && <span className="shrink-0 inline-flex items-center mr-0.5 -mb-px">{icon}</span>}
      {value}
    </>
  )
  if (inline) {
    return (
      <div className="flex gap-1.5 text-xs">
        <span className="text-gray-400 shrink-0">{label}</span>
        <span className="text-gray-800 min-w-0 break-all flex items-center flex-wrap">{valueEl}</span>
      </div>
    )
  }
  return (
    <div className="flex gap-1.5 text-xs">
      <span className="text-gray-400 shrink-0">{label}</span>
      <span className="text-gray-800 min-w-0 truncate flex items-center">{valueEl}</span>
    </div>
  )
}

/** 详情加载中的轻量 spinner（lucide RefreshCw 自转，项目无独立 Spinner 组件）。 */
export function DetailSpinner({ text }: { text: string }) {
  return (
    <div className="flex items-center justify-center gap-2 py-2 text-xs text-gray-400">
      <RefreshCw size={13} className="animate-spin" /> {text}
    </div>
  )
}



/** 支付方式图标（详情面板）：支付宝 SVG / 积分 Coins；未知渠道无图标。 */
export function payTypeIcon(paytype: string): ReactNode {
  if (paytype === '105' || paytype === 'zfb') return <AlipayGlyph size={13} />
  if (paytype === 'score') return <Coins size={13} className="text-amber-500" />
  return undefined
}

// 订单渠道码 → 显示文案映射。
// TODO: 实测样本仅有 105（推断为支付宝），待云端确认完整映射表后补充。
const PAY_TYPE_TEXT: Record<string, string> = {
  '105': 'payment:orders.payTypeZfb',
}

/** t 由组件（useTranslation）传入：模块级函数拿不到 hook 的翻译函数 */
export function payTypeText(t: (key: string) => string, paytype: string): string {
  const key = PAY_TYPE_TEXT[String(paytype ?? '')]
  if (key) return t(key)
  if (paytype === 'zfb') return t('payment:orders.payTypeZfb')
  if (paytype === 'weixin') return t('payment:orders.payTypeWeixin')
  if (paytype === 'score') return t('payment:orders.payTypeScore')
  // 未知数字码：显示「在线支付」；空值显示「未知」
  if (paytype) return t('payment:orders.payTypeOnline')
  return t('payment:orders.payTypeUnknown')
}

