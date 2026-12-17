/** 过滤记录中的 null/undefined 值（批量操作失败明细展示前清洗）。 */
export function cleanRecord(result: Record<string, string | undefined | null>): Record<string, string> {
  const clean: Record<string, string> = {}
  if (result) { for (const [k, v] of Object.entries(result)) { if (v != null) clean[k] = v } }
  return clean
}
