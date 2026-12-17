
// bridgeIp（lib）：模块文件。
/**
 * 桥接 IP 校验共用工具：判断给定 IPv4 是否落在设备 macvlan 子网
 * （cidrToRange 解析出的 {start, end}）范围内。
 *
 * 消费方：创建表单（useCreateInstance 提交校验 / useFormMemoryRestore
 * 回填校验）、更新镜像（useUpdateImageState）——同一规则只保留一份实现。
 */

// IPv4 字符串转 32 位无符号整数（非法输入返回 NaN，由调用方处理）
export function ipToNum(ip: string): number {
  const p = ip.split('.')
  if (p.length !== 4) return NaN
  return ((parseInt(p[0]) << 24) | (parseInt(p[1]) << 16) | (parseInt(p[2]) << 8) | parseInt(p[3])) >>> 0
}

/** 桥接 IP 是否在桥接网段范围内（bridgeRange 为 null 时不校验，视为合法） */
export function isValidBridgeIp(ip: string, bridgeRange: { start: string; end: string } | null): boolean {
  if (!bridgeRange) return true
  try {
    const n = ipToNum(ip)
    if (Number.isNaN(n)) return false
    return n >= ipToNum(bridgeRange.start) && n <= ipToNum(bridgeRange.end)
  } catch { return false }
}

/**
 * 桥接 IP 输入框的 placeholder 紧凑格式："192.0.2.1~192.0.2.254"（去两端空格——
 * 完整表达式在 ~100px 宽的输入框里被截断出 "192.0.2.1 ~ 192.0.2.2" 视觉假象，
 * cidrToRange 算法本身正确）。悬浮 title 见 bridgeRangeTitle（完整范围 + 网关）。
 */
export function bridgeRangePlaceholder(bridgeRange: { start: string; end: string }): string {
  return `${bridgeRange.start}~${bridgeRange.end}`
}

/**
 * 桥接 IP 输入框三分支 placeholder：区分「未启用」（开关关）与「开关开着但
 * 网段数据没到位」（/macvlan 加载中或失败）。后者不能继续显示「未启用」——
 * 会误导用户以为桥接没开。消费方：ContainerFormFields / CountryAndBridge /
 * UpdateImageModal / BatchUpdateImageModal（4 处同步）。
 */
export function bridgeRangePlaceholderEx(
  enableBridge: boolean,
  bridgeRange: { start: string; end: string } | null,
  tDisabled: string,
  tUnavailable: string,
): string {
  if (!enableBridge) return tDisabled
  if (bridgeRange) return bridgeRangePlaceholder(bridgeRange)
  return tUnavailable
}

/** 桥接 IP 输入框的悬浮提示：完整可用范围 + 网关（placeholder 截断时 hover 看全） */
export function bridgeRangeTitle(
  bridgeRange: { start: string; end: string } | null,
  gateway: string,
): string | undefined {
  if (!bridgeRange) return undefined
  const gw = gateway ? `（网关 ${gateway}）` : ''
  return `可用范围 ${bridgeRange.start} ~ ${bridgeRange.end}${gw}`
}
