// 固件版本串的代际（v2/v3）解析与展示徽标用小工具。
// 解析逻辑与 api/firmwareApi.parseFirmwareGen 同源（尾部 "-vN"），
// 独立成 lib 是因为消费方（维护页/设备详情）不宜依赖固件页 API 层。

/** 从固件版本串解析代际："QL-r1q-...-v3" → "v3"；无尾缀（或尾缀非数字）返回空串 */
export function parseFirmwareVersionGen(version: string): string {
  const m = /-v(\d+)$/.exec((version || '').trim())
  return m ? `v${m[1]}` : ''
}
