// 更新镜像状态 hook。

import { useState, useEffect, useMemo } from 'react'
import { useTranslation } from 'react-i18next'
import { emitSlotStatus } from '../../../../utils/net/wailsEvent'
import { useDeployMode } from '../../../../hooks/ui/useDeployMode'
import { getDeviceId } from '../../../../utils/device/deviceId'
import * as SdkApiService from '../../../../../bindings/github.com/moyunteng/myt/services/sdkapi/sdkapiservicewrapper'
import * as MirrorService from '../../../../../bindings/github.com/moyunteng/myt/services/mirrorimg/mirrorservicewrapper'
import * as ImageService from '../../../../../bindings/github.com/moyunteng/myt/services/mirrorimg/imageservicewrapper'
import * as ScreenshotService from '../../../../../bindings/github.com/moyunteng/myt/services/devicesvc/screenshotservicewrapper'
import * as PhoneModelService from '../../../../../bindings/github.com/moyunteng/myt/services/phonemodel/phonemodelservice'
import { DeviceState, MirrorItem, AndroidInfo, SavedMirror, PhoneModel } from '../../../../types/index'
import type { PrivateNic } from '../lib/networkTypes'
import { getErrorMessage } from '../../../../utils/ui/error'
import { cast } from '../../../../utils/screencast/cast'
import { deviceFetch, pullImageToDevice, cidrToRange } from '../lib/deviceApi'
import { pushLocalMirrorAndWait } from '../lib/createSteps'
import { isValidBridgeIp } from '../lib/bridgeIp'
import { androidFormOf } from '../../../../utils/device/androidForm'
import {
  mergeMirrors,
  filterMirrorsByDevice, filterContainerMirrorsByDevice, filterMirrorsByVersion, filterLocalMirrorsByType, filterModelsByVersion,
  parseAndroidVersionFromImage,
  isSpecialMirror,
  DNS_OPTIONS, RESOLUTION_OPTIONS,
  type DisplayMirror,
} from '../lib/CreateInstanceConstants'
import { useTaskQueue, registerTaskAbort, unregisterTaskAbort } from '../../../../hooks/taskQueue/useTaskQueue'

export interface UseUpdateImageStateParams {
  device: DeviceState
  android: AndroidInfo
  onUpdated: () => void
  onClose: () => void
}

/**
 * 设备端 GET /android 原始条目的回显相关字段。
 * 注意字段可用性分两层（查证 2026-12）：Go 缓存层 config.AndroidInfo（internal/config/config.go:142）
 * 保留 id/name/status/image/indexNum/networkName/portBindings/containerIP/modelPath/tags，
 * 丢掉 dns/doboxWidth 等配置字段——所以
 * modelPath/networkName 其实用弹窗传入的 android（缓存层对象）就能拿到（android.modelPath
 * 已用于机型回显），但配置类字段必须 deviceFetch 现拉原始列表。字段清单与设备端
 * swagger（/api.json AndroidItem）对齐，真机 v3 SDK 实测确认。
 */
interface AndroidEchoFields {
  dns?: string
  doboxWidth?: string
  doboxHeight?: string
  doboxDpi?: string
  doboxFps?: string
  mgenable?: string
  gmsenable?: string
  enforce?: boolean
  randomFile?: boolean
  adbPort?: number
  networkName?: string
  modelPath?: string
}

/** 从设备 GET /android 原始列表按云机名取回显字段（找不到返回 null）。 */
async function fetchAndroidEcho(deviceId: string, name: string): Promise<AndroidEchoFields | null> {
  try {
    const raw = await deviceFetch(deviceId, '/android')
    const list: AndroidEchoFields[] = Array.isArray(raw) ? raw : (raw?.list ?? [])
    return list.find(a => (a as unknown as { name: string }).name === name) ?? null
  } catch {
    return null
  }
}

/** DNS 预设值匹配：当前值在预设列表（除 custom 哨兵）里 → (预设值, '')；否则 ('custom', 原值)。 */
function splitDnsEcho(current: string): { dnsType: string; customDns: string } {
  const preset = DNS_OPTIONS.map(o => o.value as string).filter(v => v !== 'custom')
  return preset.includes(current) ? { dnsType: current, customDns: '' } : { dnsType: 'custom', customDns: current }
}

/** 分辨率预设匹配：'WxHxDpi' 与预设一致 → (预设, 空)；否则 ('custom', {w,h,dpi})。字段缺失回 null。 */
function splitResolutionEcho(current: AndroidEchoFields): { resolution: string; customResolution: { width: string; height: string; dpi: string } } | null {
  const w = current.doboxWidth ?? '', h = current.doboxHeight ?? '', dpi = current.doboxDpi ?? ''
  if (!w || !h || !dpi) return null
  const preset = `${w}x${h}x${dpi}`
  if (RESOLUTION_OPTIONS.some(o => o.value === preset)) return { resolution: preset, customResolution: { width: '', height: '', dpi: '' } }
  return { resolution: 'custom', customResolution: { width: w, height: h, dpi } }
}

/** 更新镜像状态 hook：镜像列表加载 + 版本过滤 + 提交编排（任务队列）。 */
export function useUpdateImageState({ device, android, onUpdated, onClose }: UseUpdateImageStateParams) {
  const { t } = useTranslation()
  const { mode } = useDeployMode()
  const deviceId = getDeviceId(device, mode)
  const { addTask, updateTask } = useTaskQueue()
  const [mirrors, setMirrors] = useState<MirrorItem[]>([])
  const [savedMirrors, setSavedMirrors] = useState<SavedMirror[]>([])
  const [phoneModels, setPhoneModels] = useState<PhoneModel[]>([])
  const [localModelNames, setLocalModelNames] = useState<string[]>([])
  const [selectedImage, setSelectedImage] = useState('')
  // 自定义镜像路径（selectedImage === '__custom__' 时生效，与创建流程同哨兵语义）
  const [customImageUrl, setCustomImageUrl] = useState('')
  // 机型来源类型（在线/本地）：与创建表单同款双框交互
  const [modelKind, setModelKind] = useState<'online' | 'local'>('online')
  const [selectedModelId, setSelectedModelId] = useState('random')
  const [selectedLocalModel, setSelectedLocalModel] = useState('')
  const [dnsType, setDnsType] = useState('223.5.5.5')
  const [customDns, setCustomDns] = useState('')
  const [sandboxSize, setSandboxSize] = useState('16GB')
  const [resolution, setResolution] = useState('720x1280x320')
  // 自定义分辨率输入（resolution === 'custom' 时生效，与创建流程同语义）
  const [customResolution, setCustomResolution] = useState({ width: '', height: '', dpi: '' })
  const [androidVersion, setAndroidVersion] = useState('14')
  const [enforce, setEnforce] = useState(true)
  const [enableMagisk, setEnableMagisk] = useState(false)
  const [enableGMS, setEnableGMS] = useState(false)
  const [enableBridge, setEnableBridge] = useState(false)
  const [macVlanIp, setMacVlanIp] = useState('')
  const [macVlanGw, setMacVlanGw] = useState('')
  const [macVlanSubnet, setMacVlanSubnet] = useState('')
  // 网卡类型（设备端 V1 支持 mytBridgeName，模拟器/容器都可切私有网卡）
  const [networkCardType, setNetworkCardType] = useState<'private' | 'public'>('public')
  const [mytBridgeName, setMytBridgeName] = useState('')
  const [privateNics, setPrivateNics] = useState<PrivateNic[]>([])
  const [error, setError] = useState('')

  useEffect(() => {
    const loadData = async () => {
      try { const m = await MirrorService.FetchMirrors(); setMirrors(m as MirrorItem[]) } catch {}
      try { const s = await ImageService.GetSavedMirrors(); setSavedMirrors(cast<SavedMirror[]>(s)) } catch {}
      try {
        const m = await deviceFetch(deviceId, '/android/phoneModel?page=0')
        const list = Array.isArray(m) ? m : (m?.list ?? [])
        setPhoneModels(cast<PhoneModel[]>(list))
      } catch {}
      try {
        const names = await PhoneModelService.GetLocalModelNames() as string[]
        if (Array.isArray(names)) setLocalModelNames(names)
      } catch {}
      try {
        const nic = await deviceFetch(deviceId, '/macvlan')
        const parseNic = (raw: Record<string, unknown>) => {
          if (!raw || typeof raw !== 'object') return { gw: '', subnet: '' }
          const config = (raw.IPAM as Record<string, unknown>)?.Config as Record<string, string>[] | undefined
          if (config?.[0]) return { gw: config[0].Gateway || '', subnet: config[0].Subnet || '' }
          return { gw: (raw.gw || raw.gateway) as string || '', subnet: raw.subnet as string || '' }
        }
        const info = nic as Record<string, unknown>
        if (info.macVlan) {
          const p = parseNic(info.macVlan as Record<string, unknown>)
          if (p.gw) setMacVlanGw(p.gw)
          if (p.subnet) setMacVlanSubnet(p.subnet)
        } else if (info.netWork_eth0) {
          const p = parseNic(info.netWork_eth0 as Record<string, unknown>)
          if (p.gw) setMacVlanGw(p.gw)
          if (p.subnet) setMacVlanSubnet(p.subnet)
        }
      } catch {}
      // 私有网卡列表（网卡类型切换用）
      try {
        const raw = await deviceFetch(deviceId, '/mytBridge')
        const list = Array.isArray(raw) ? raw : (raw?.list ?? [])
        setPrivateNics(cast<PrivateNic[]>(list))
      } catch {}
    }
    loadData()
  }, [deviceId])

  useEffect(() => {
    if (!android.image) return
    // 从 tag 提取安卓版本（P16_16_Xiaomi → 16；tag 无 andN 字样，旧正则恒落空默认 14）
    const v = parseAndroidVersionFromImage(android.image)
    if (v) setAndroidVersion(v)
    // 初始化选中当前云机的镜像（若在列表中）
    setSelectedImage(android.image)
  }, [android.image])

  // 配置回显：设备 GET /android 原始条目（Go 缓存层丢掉 dns/dobox*/开关等字段，需重拉）。
  // 每个字段「匹配预设/列表 → 回显原值，否则保持/落到自定义输入」，不改则提交与现状一致。
  useEffect(() => {
    if (!android.name) return
    let cancelled = false
    fetchAndroidEcho(deviceId, android.name).then(echo => {
      if (cancelled || !echo) return
      if (echo.dns) {
        const dns = splitDnsEcho(echo.dns)
        setDnsType(dns.dnsType)
        setCustomDns(dns.customDns)
      }
      const res = splitResolutionEcho(echo)
      if (res) {
        setResolution(res.resolution)
        setCustomResolution(res.customResolution)
      }
      if (echo.mgenable === '0' || echo.mgenable === '1') setEnableMagisk(echo.mgenable === '1')
      if (echo.gmsenable === '0' || echo.gmsenable === '1') setEnableGMS(echo.gmsenable === '1')
      if (typeof echo.enforce === 'boolean') setEnforce(echo.enforce)
      // 网卡：networkName=bridge/空 → 公有；等于 mytBridge 列表里的网卡名 → 私有 + 选中
      if (echo.networkName && echo.networkName !== 'bridge') setNetworkCardType('private')
      if (echo.networkName) setMytBridgeName(echo.networkName)
      // 机型回显：modelPath（设备端机型文件名）在机型列表里按 name 匹配 → 选中；匹配不到保持「随机」
    }).catch(() => {})
    return () => { cancelled = true }
  }, [deviceId, android.name])

  // 机型回显（依赖 phoneModels 加载完成）：云机 modelPath 与机型列表 name 一致 → 选中该机型
  useEffect(() => {
    if (!android.modelPath || phoneModels.length === 0) return
    if (selectedModelId === 'random') {
      const matched = phoneModels.find(m => m.name === android.modelPath)
      if (matched) setSelectedModelId(matched.id)
    }
  }, [phoneModels, android.modelPath])

  const deviceTypeLower = device.device_type.toLowerCase()
  const bridgeRange = useMemo(() => macVlanSubnet ? cidrToRange(macVlanSubnet) : null, [macVlanSubnet])
  // 根据当前云机的 androidType / image 判定模拟器/容器（与坑位列表 androidFormOf 口径一致）
  const mirrorType = useMemo(
    () => androidFormOf(android, mirrors, savedMirrors),
    [android, mirrors, savedMirrors]
  )
  // unknown（镜像源下架/断网/自定义镜像）不再兜底猜模拟器——坑位视图对未知镜像也
  // 显示"未知"标签。此时不按类型过滤（只按设备机型+版本），弹窗顶部警示由调用方展示。
  const filteredMirrors = useMemo(
    () => mirrorType === 'container'
      ? filterContainerMirrorsByDevice(mirrors, device.device_type)
      : mirrorType === 'emulator'
        ? filterMirrorsByDevice(mirrors, device.device_type)
        : mirrors.filter(m => m.ttype2.some(t => t.trim().toLowerCase().startsWith(deviceTypeLower + '_'))),
    [mirrors, deviceTypeLower, mirrorType]
  )

  const displayMirrors: DisplayMirror[] = useMemo(() => {
    const osVer = `and${androidVersion}`
    const online = filterMirrorsByVersion(filteredMirrors, osVer)
    const local = filterLocalMirrorsByType(savedMirrors, device.device_type, osVer, mirrorType === 'container' ? 'container' : 'emulator')
    return mergeMirrors(online, local)
  }, [filteredMirrors, savedMirrors, androidVersion, deviceTypeLower, mirrorType])

  // 版本下拉已移除：更新只能选当前云机同版本的镜像（androidVersion 由 android.image 解析后锁定）。
  // 版本解析失败（自定义/未知镜像）时保持默认，用户可用「自定义镜像」直接填地址。

  const filteredModels = useMemo(() => {
    const byVer = filterModelsByVersion(phoneModels, androidVersion)
    // 特质版镜像：只允许选 Samsung_S24 机型
    const selectedMirror = filteredMirrors.find(m => m.url === selectedImage)
    if (selectedMirror && isSpecialMirror(selectedMirror)) {
      return byVer.filter(m => m.name === 'Samsung_S24')
    }
    return byVer
  }, [phoneModels, androidVersion, filteredMirrors, selectedImage])

  // 版本切换：若当前云机 image 在新版本列表里则保留，否则清空（由 displayMirrors effect 兜底选第一个）。
  // 自定义哨兵与「原镜像待回显」场景豁免——清空会丢掉回显所需的原镜像地址。
  useEffect(() => {
    if (selectedImage === '__custom__' || selectedImage === android.image) return
    if (!displayMirrors.find(m => m.url === selectedImage)) setSelectedImage('')
  }, [androidVersion])
  // 当前选中镜像不在列表时：默认选第一个；但初始回显场景（云机原镜像不在列表/
  // 版本解析落默认导致列表变化）切到自定义模式并填入原镜像地址——什么都不改直接
  // 确认，重建出的镜像与原来一致。仅在 customImageUrl 尚未初始化时做一次。
  useEffect(() => {
    if (selectedImage === '__custom__') return
    if (displayMirrors.length > 0 && !displayMirrors.find(m => m.url === selectedImage)) {
      if (selectedImage && !customImageUrl && android.image && selectedImage === android.image) {
        setSelectedImage('__custom__')
        setCustomImageUrl(android.image)
        return
      }
      setSelectedImage(displayMirrors[0].url)
    }
  }, [displayMirrors])
  useEffect(() => {
    if (filteredModels.length === 0) return
    // 特质版镜像：强制选中 Samsung_S24
    const selectedMirror = filteredMirrors.find(m => m.url === selectedImage)
    if (selectedMirror && isSpecialMirror(selectedMirror)) {
      const s24 = filteredModels.find(m => m.name === 'Samsung_S24')
      if (s24 && selectedModelId !== s24.id) {
        setSelectedModelId(s24.id)
      }
      return
    }
    // 已回显的机型（在 filteredModels 里）不被「不在列表回退随机」清掉
    if (selectedModelId !== 'random' && !filteredModels.find(m => m.id === selectedModelId)) {
      setSelectedModelId('random')
    }
  }, [filteredModels, filteredMirrors, selectedImage])

  const resolvedDns = dnsType === 'custom' ? customDns : dnsType
  // 分辨率三分支（对齐创建流程 useCreateInstanceDerived）：
  // 'model'：宽高/DPI 传空串，Go 侧 SwitchImageRequest 的 omitempty 会把它们从请求体省略，
  // 设备端按机型默认分辨率走（不传 ≠ 传 0，后者会被当成非法值）；
  // 'custom'：取自定义分辨率输入框；其余：预设值 'WxHxDpi' 直接拆
  const [resW, resH, resDpi] = useMemo(() => {
    if (resolution === 'model') return ['', '', '']
    if (resolution === 'custom') return [customResolution.width, customResolution.height, customResolution.dpi]
    return resolution.split('x')
  }, [resolution, customResolution])
  const customResValid = !!customResolution.width && !!customResolution.height && !!customResolution.dpi

  const bridgeIpValid = useMemo(
    () => (!enableBridge || !macVlanIp) ? true : isValidBridgeIp(macVlanIp, bridgeRange),
    [enableBridge, macVlanIp, bridgeRange]
  )

  // 实际生效的镜像地址：自定义哨兵时取输入框（与创建流程 useCreateInstance 同语义）
  const resolvedImage = selectedImage === '__custom__' ? customImageUrl.trim() : selectedImage

  // 'model'（跟随机型分辨率）放行：宽高/DPI 传空，Go 侧 omitempty 省略，设备端按机型默认走；
  // 'custom' 时要求宽/高/DPI 都填了（对齐创建流程 canCreate）
  const canUpdate = !!resolvedImage && !!resolvedDns && bridgeIpValid
    && (networkCardType === 'public' || !!mytBridgeName)
    && (resolution !== 'custom' || customResValid)

  const handleUpdate = async () => {
    if (!resolvedImage || !resolvedDns) return
    if (networkCardType === 'private' && !mytBridgeName) return
    if (enableBridge && macVlanIp && !bridgeIpValid) { setError(t('host:update.bridgeIpRange', { start: bridgeRange!.start, end: bridgeRange!.end })); return }
    const taskId = await addTask({ type: 'updateImage', targets: [{ deviceIp: deviceId, name: android.name }], deviceIps: [deviceId], total: 1 })
    const ac = new AbortController()
    registerTaskAbort(taskId, ac)
    updateTask(taskId, { status: 'running', startTime: Date.now() })
    // 提交即关闭，进度在任务队列查看
    onClose()

    setTimeout(async () => {
    try {
      const images = await deviceFetch(deviceId, '/android/image', undefined, taskId)
      if (ac.signal.aborted) return
      const list: { imageUrl: string }[] = Array.isArray(images) ? images : ((images as { list?: { imageUrl: string }[] })?.list ?? [])
      const imageExists = list.some(img => img.imageUrl === resolvedImage)
      if (!imageExists) {
        const local = savedMirrors.find(m => m.url === resolvedImage)
        if (local) {
          updateTask(taskId, { progress: 15, stageMessage: t('host:create.stepPushingLocalImage'), targetProgress: { '0': { status: 'running', progress: 15, stage: 'uploading' } } })
          const pushRes = await pushLocalMirrorAndWait(local.id, deviceId, ac.signal)
          if (pushRes.outcome === 'aborted' || ac.signal.aborted) return
          if (pushRes.outcome === 'failed') throw new Error(pushRes.error || t('host:create.pushImageFailed'))
          if (pushRes.outcome === 'timeout') throw new Error(t('host:create.pushImageTimeout'))
        } else {
          await pullImageToDevice(deviceId, resolvedImage, (pct, text) => {
            const p = Math.round(pct * 0.5)
            updateTask(taskId, { progress: p, stageMessage: text || t('host:create.stepPullingOnlineImage'), targetProgress: { '0': { status: 'running', progress: p, stage: 'pulling', message: text } } })
          }, ac.signal, taskId)
          if (ac.signal.aborted) return
        }
      }
      if (ac.signal.aborted) return
      updateTask(taskId, { progress: 60, targetProgress: { '0': { status: 'running', progress: 60, stage: 'updating' } } })
      let resolvedModelId = selectedModelId
      if (selectedModelId === 'random') {
        if (filteredModels.length > 0) {
          const picked = filteredModels[Math.floor(Math.random() * filteredModels.length)]
          resolvedModelId = picked.id
        } else {
          try {
            const m = await deviceFetch(deviceId, '/android/phoneModel?page=0', undefined, taskId)
            const mList: PhoneModel[] = cast<PhoneModel[]>(Array.isArray(m) ? m : (m?.list ?? []))
            if (mList.length > 0) resolvedModelId = mList[0].id
          } catch {}
        }
      }
      if (ac.signal.aborted) return
      // 本地机型：'__random__' 从列表随机挑一个（列表空等价不使用），推送后用设备注册名
      let resolvedLocalModel = selectedLocalModel
      if (selectedLocalModel === '__random__') {
        resolvedLocalModel = localModelNames.length > 0 ? localModelNames[Math.floor(Math.random() * localModelNames.length)] : ''
      }
      if (resolvedLocalModel) {
        const deviceName = await PhoneModelService.PushPhoneModel(deviceId, resolvedLocalModel) as string
        if (deviceName) resolvedLocalModel = deviceName
      }
      if (ac.signal.aborted) return
      await SdkApiService.SwitchImage(
        deviceId, android.name, resolvedImage,
        resolvedModelId,
        filteredModels.find(m => m.id === resolvedModelId)?.name || '',
        resolvedLocalModel,
        resolvedDns, sandboxSize, resW, resH, resDpi,
        enforce,
        enableMagisk ? '1' : '0',
        enableGMS ? '1' : '0',
        '', networkCardType === 'private' ? mytBridgeName : '', networkCardType === 'public' && enableBridge ? macVlanIp : '',
      )
      if (ac.signal.aborted) return
      ScreenshotService.InvalidateSlot(deviceId, android.indexNum).catch(() => {})
      emitSlotStatus(`${deviceId}_${android.indexNum}`, 'starting')
      onUpdated()
      updateTask(taskId, {
        status: 'completed',
        progress: 100,
        completed: 1,
        targetProgress: { '0': { status: 'done', progress: 100, stage: 'done' } },
        endTime: Date.now(),
      })
    } catch (err) {
      if (ac.signal.aborted) return
      const msg = getErrorMessage(err)
      updateTask(taskId, {
        status: 'failed',
        failed: 1,
        error: msg,
        failedTargets: [{ deviceIp: deviceId, machineName: android.name, slot: android.indexNum, error: msg }],
        targetProgress: { '0': { status: 'failed', progress: 0, stage: 'failed', error: msg } },
        endTime: Date.now(),
      })
    } finally {
      if (ac.signal.aborted) updateTask(taskId, { status: 'canceled', endTime: Date.now() })
      unregisterTaskAbort(taskId)
    }
    }, 0)
  }

  return {
    mirrorType,
    networkCardType, setNetworkCardType, mytBridgeName, setMytBridgeName, privateNics,
    selectedImage, setSelectedImage,
    customImageUrl, setCustomImageUrl,
    modelKind, setModelKind,
    selectedModelId, setSelectedModelId,
    selectedLocalModel, setSelectedLocalModel,
    dnsType, setDnsType, customDns, setCustomDns,
    sandboxSize, setSandboxSize, resolution, setResolution,
    customResolution, setCustomResolution,
    androidVersion,
    enforce, setEnforce,
    enableMagisk, setEnableMagisk,
    enableGMS, setEnableGMS,
    enableBridge, setEnableBridge,
    macVlanIp, setMacVlanIp,
    macVlanGw, bridgeRange,
    displayMirrors, filteredModels, localModelNames,
    error, canUpdate,
    handleUpdate,
  }
}
