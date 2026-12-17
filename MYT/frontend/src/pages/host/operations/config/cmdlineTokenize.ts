
// cmdlineTokenize（config）：模块文件。
/**
 * V4 启动覆盖项（cmdline/append）的 token 分割与序列化。
 *
 * 服务端 REST 协议：cmdline/append 是「JSON 字符串包数组」
 * （如 `"[\"a\",\"b\"]"`，见 tobox_player api/instance/v1/instance.go）。
 * 前端输入是自由文本，这里负责 文本 → token 数组 → wire JSON 三步转换。
 */

/** 分割规则：换行 / 空格分割；支持双引号包裹含空格的 token（如 logcat "-v time"）。
 *  引号不配对视为非法输入返回 null，由调用方提示用户。 */
export function tokenizeCmdline(text: string): string[] | null {
  const tokens: string[] = []
  let cur = ''
  let quoted = false
  let hasContent = false
  const flush = () => {
    if (hasContent) tokens.push(cur)
    cur = ''
    hasContent = false
  }
  for (let i = 0; i < text.length; i++) {
    const ch = text[i]
    if (ch === '"') {
      hasContent = true
      if (quoted) { flush(); quoted = false } else quoted = true
      continue
    }
    if (!quoted && /\s/.test(ch)) { flush(); continue }
    cur += ch
    hasContent = true
  }
  if (quoted) return null // 引号未闭合
  flush()
  return tokens
}

/** token 数组 → 服务端 wire 形态（JSON 字符串包数组）。空数组 → "[]"（清空语义）。 */
export function stringListToWire(tokens: string[]): string {
  return JSON.stringify(tokens)
}

/** wire JSON → token 数组（解析失败返回 null）。用于把历史值回填编辑框。 */
export function wireToStringList(wire: string | null): string[] | null {
  if (wire === null) return null
  try {
    const arr = JSON.parse(wire)
    return Array.isArray(arr) && arr.every(x => typeof x === 'string') ? (arr as string[]) : null
  } catch {
    return null
  }
}

/** token 数组回填编辑框：含空格的 token 加双引号，token 间空格分隔（单行展示）。 */
export function stringListToText(tokens: string[]): string {
  return tokens.map(t => (/\s/.test(t) ? `"${t}"` : t)).join(' ')
}
