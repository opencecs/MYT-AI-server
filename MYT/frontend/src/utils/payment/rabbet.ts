/**
 * 解析订单 rabbet 字段：云端为 JSON 字符串，可能是数组或对象。
 * 与 Go 侧 ParseRabbetJSON（internal/account/payment）行为一致：
 * - 数组直接用
 * - 对象（{"设备ID":["坑位1",...]}）展平为各值的槽位列表
 * - 解析失败返回空数组，不报错
 */
export function ParseRabbetJSON(raw: string | null | undefined): string[] {
  if (!raw) return []
  try {
    const parsed = JSON.parse(raw)
    if (Array.isArray(parsed)) {
      return parsed.filter((v): v is string => typeof v === 'string')
    }
    if (parsed && typeof parsed === 'object') {
      const out: string[] = []
      for (const v of Object.values(parsed)) {
        if (Array.isArray(v)) {
          out.push(...v.filter((s): s is string => typeof s === 'string'))
        }
      }
      return out
    }
    if (typeof parsed === 'string' && parsed) return [parsed]
  } catch {
    // 非 JSON，按原样返回单元素
    return [raw]
  }
  return []
}
