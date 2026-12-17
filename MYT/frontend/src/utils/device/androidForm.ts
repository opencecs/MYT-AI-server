// 云机形态判定统一入口（模拟器/容器徽标）。
//
// 优先设备端下发的 androidType（myt-sdk-go GET /android 口径：
// 镜像 label v=3 下发 "V3" = 模拟器，其他下发 "V2" = 容器，旧固件缺失为空）——
// 权威且无需镜像反查（自定义/开发镜像同样能准确区分）；为空/缺失时回退
// getMirrorTypeByUrl 镜像 URL 反查，仍不能判定时返回 unknown。
// 放 utils/device 而非 mirror/constants：getMirrorTypeByUrl 在 host 域
// （CreateInstanceConstants.ts，其依赖 mirror/constants），放镜像域会形成循环 import。
import type { MirrorItem, SavedMirror } from '../../types/index'
import { getMirrorTypeByUrl } from '../../pages/host/create/lib/CreateInstanceConstants'

/** 云机实例形态：V3 → emulator；V2 → container；旧固件空串回退镜像 URL 反查；无法判定 → unknown */
export type AndroidForm = 'emulator' | 'container' | 'unknown'

export function androidFormOf(
  a: { androidType?: string; image: string },
  mirrors: MirrorItem[],
  savedMirrors: SavedMirror[],
): AndroidForm {
  const kind = a.androidType?.trim().toUpperCase()
  if (kind === 'V3') return 'emulator'
  if (kind === 'V2') return 'container'
  return getMirrorTypeByUrl(a.image, mirrors, savedMirrors)
}
