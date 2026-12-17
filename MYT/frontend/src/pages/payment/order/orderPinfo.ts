// 订单 pinfo 容错解析：套餐快照 → 语义化摘要；支付宝流水/未知结构 → 标签行兜底
/** 支付宝流水字段 → 中文标签映射；未知键保留原键名展示 */
export const PINFO_FIELD_LABELS: Record<string, string> = {
  trade_no: 'tradeNo',
  out_trade_no: 'outTradeNo',
  buyer_logon_id: 'buyerAccount',
  gmt_payment: 'payTime',
  total_amount: 'totalAmount',
  receipt_amount: 'paidAmount',
  invoice_amount: 'invoiceAmount',
  point_amount: 'pointAmount',
  fund_bill_list: 'fundBill',
}

/** 套餐快照的内部字段（服务端排序/状态标记），对用户无意义，不展示 */
const PKG_INTERNAL_KEYS = new Set(['id', 'state', 'sort'])
/** 套餐快照的语义字段，由摘要卡统一渲染，不走逐键兜底 */
const PKG_SUMMARY_KEYS = new Set(['name', 'day', 'price', 'des'])

export interface PinfoPackage { name: string; day: string; price: string; des: string }
export interface PinfoRow { label: string; value: string }
export interface PinfoView { pkg: PinfoPackage | null; rows: PinfoRow[]; raw: string | null }

/**
 * pinfo 容错解析：
 * - 套餐快照对象（name/day/price 齐全）→ 摘要卡数据；id/state/sort 等内部字段丢弃，
 *   des 附加展示；若还有其他未知字段 → 逐键「标签: 值」兜底行
 * - 其他对象（如支付宝流水）→ 逐键「标签: 值」行；值是对象/数组则 JSON.stringify
 * - parse 失败 / 是数组 / 是原始值 → 显示原文字符串（raw）
 */
export function parsePinfo(raw: string): PinfoView {
  let parsed: unknown
  try { parsed = JSON.parse(raw) } catch { return { pkg: null, rows: [], raw } }
  if (!parsed || typeof parsed !== 'object' || Array.isArray(parsed)) {
    return { pkg: null, rows: [], raw: typeof parsed === 'string' ? parsed : raw }
  }
  const entries: [string, string][] = Object.entries(parsed as Record<string, unknown>).map(([key, value]) => [
    key,
    value !== null && typeof value === 'object' ? JSON.stringify(value) : String(value ?? ''),
  ])
  const get = (k: string) => entries.find(([key]) => key === k)?.[1] ?? ''
  const keys = new Set(entries.map(([k]) => k))
  if (keys.has('name') && keys.has('day') && keys.has('price')) {
    const rows = entries
      .filter(([k]) => !PKG_INTERNAL_KEYS.has(k) && !PKG_SUMMARY_KEYS.has(k))
      .map(([label, value]) => ({ label, value }))
    return { pkg: { name: get('name'), day: get('day'), price: get('price'), des: get('des') }, rows, raw: null }
  }
  return { pkg: null, rows: entries.map(([label, value]) => ({ label, value })), raw: null }
}
