import * as SdkApiService from '../../../../../bindings/github.com/moyunteng/myt/services/sdkapi/sdkapiservicewrapper'
import * as PhoneModelService from '../../../../../bindings/github.com/moyunteng/myt/services/phonemodel/phonemodelservice'
import type { MirrorItem, PhoneModel } from '../../../../types/index'
import { cast } from '../../../../utils/screencast/cast'
import { isEmulatorMirrorType } from '../../../mirror/constants'

/** 设备 API 请求封装 */
export async function deviceFetch(deviceId: string, path: string) {
  const resp = await SdkApiService.DeviceFetch(deviceId, 'GET', path, '')
  const json = JSON.parse(resp || '{}')
  if (json.code !== undefined && json.code !== 0 && json.code !== 9001) throw new Error(json.message || `Device API error: code=${json.code}`)
  return json.data ?? json
}

export const inputCls = 'h-9 px-3 text-sm rounded-md border border-gray-200 bg-white text-gray-700 hover:border-gray-300 transition-colors focus:border-blue-400 focus:ring-1 focus:ring-blue-100 min-w-0'

/** 从 image 推导安卓版本号（数字字符串，如 "12"） */
export function getAndroidVerFromImage(image: string, mirrors: MirrorItem[]): string {
  const m = mirrors.find(m => m.url === image)
  if (m?.os_ver) {
    const v = m.os_ver.replace('and', '')
    if (v) return v
  }
  const idx = image.lastIndexOf(':')
  if (idx !== -1) {
    const tag = image.slice(idx + 1)
    const match = tag.match(/(\d+)/)
    if (match) return match[1]
  }
  return ''
}

/** 判断镜像是否为容器（非模拟器类型：含 _v3 且非特质版、sys_ver!=5） */
export function isContainerImage(imageUrl: string, mirrors: MirrorItem[]): boolean {
  if (!imageUrl) return false
  const m = mirrors.find(it => it.url === imageUrl)
  if (!m) return false
  return !isEmulatorMirrorType(m)
}

/** 单台/批量共用的模拟器机型三源数据（线上=设备 API / 本地=PhoneModelService / 备份=设备端备份列表） */
export interface ModelSourceData {
  onlineModels: PhoneModel[]
  localModelNames: string[]
  backupModelNames: string[]
}

/** 加载模拟器方向切换机型的三源机型数据；单台场景用 deviceId 定位设备，静默失败保持空数组 */
export async function loadModelSourceData(deviceId: string): Promise<ModelSourceData> {
  let onlineModels: PhoneModel[] = []
  let localModelNames: string[] = []
  let backupModelNames: string[] = []
  try {
    const m = await deviceFetch(deviceId, '/android/phoneModel?page=0')
    const list = Array.isArray(m) ? m : (m?.list ?? [])
    onlineModels = cast<PhoneModel[]>(list)
  } catch {}
  try {
    const names = await PhoneModelService.GetLocalModelNames() as string[]
    if (Array.isArray(names)) localModelNames = names
  } catch {}
  try {
    const backups = cast<{ name: string }[]>(await SdkApiService.ListPhoneModelBackups(deviceId))
    backupModelNames = backups.map(b => b.name)
  } catch {}
  return { onlineModels, localModelNames, backupModelNames }
}

/** 按实例镜像解析出的 Android 版本过滤线上机型（版本未知时不过滤） */
export function filterOnlineModelsByVersions(models: PhoneModel[], versions: string[]): PhoneModel[] {
  return versions.length > 0 ? models.filter(m => versions.includes(m.android_version)) : models
}
