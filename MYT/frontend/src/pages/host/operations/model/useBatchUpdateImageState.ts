// 批量更新镜像状态 hook。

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
import type { PrivateNic } from '../../create/lib/networkTypes'
import { getErrorMessage } from '../../../../utils/ui/error'
import { cast } from '../../../../utils/screencast/cast'
import { deviceFetch, pullImageToDevice, cidrToRange, incrementIp } from '../../create/lib/deviceApi'
import { pushLocalMirrorAndWait } from '../../create/lib/createSteps'
import { androidFormOf } from '../../../../utils/device/androidForm'
import {
  mergeMirrors,
  filterMirrorsByDevice, filterContainerMirrorsByDevice, filterMirrorsByVersion, filterLocalMirrorsByType, filterModelsByVersion,
  parseAndroidVersionFromImage,
  DNS_OPTIONS, RESOLUTION_OPTIONS,
  type DisplayMirror,
} from '../../create/lib/CreateInstanceConstants'
import { useTaskQueue, registerTaskAbort, unregisterTaskAbort } from '../../../../hooks/taskQueue/useTaskQueue'

interface Params {
  device: DeviceState
  selectedAndroids: AndroidInfo[]
  onUpdated: () => void
  onClose: () => void
}

/**
 * 设备端 GET /android 原始条目的回显相关字段。
 * 字段可用性分两层（查证 2026-12，同单实例 useUpdateImageState 注释）：Go 缓存层
 * config.AndroidInfo 保留 modelPath/networkName 等，丢掉配置类字段——批量机型回显
 * 直接用选中云机的 android.modelPath（缓存层有），配置字段必须 deviceFetch 现拉。
 */
interface AndroidEchoFields {
  name?: string
  dns?: string
  doboxWidth?: string
  doboxHeight?: string
  doboxDpi?: string
  mgenable?: string
  gmsenable?: string
  enforce?: boolean
  networkName?: string
}

/**
 * 批量回显取公共值：所有选中云机该字段一致才回显，不一致返回 undefined（保持默认）。
 * 弹窗 UI 是单值控件，不做「多值」展示（成本高且与任务要求的中性回退一致）。
 */
function commonEcho<T>(values: (T | undefined)[]): T | undefined {
  if (values.length === 0) return undefined
  const first = values[0]
  if (first === undefined) return undefined
  return values.every(v => v === first) ? first : undefined
}

/** DNS 预设匹配（与单实例同规则）：预设 → (预设, '')；否则 ('custom', 原值）。 */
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

/** 从设备 GET /android 原始列表按云机名取回显字段（找不到/失败返回 null）。 */
async function fetchAndroidEcho(deviceId: string, name: string): Promise<AndroidEchoFields | null> {
  try {
    const raw = await deviceFetch(deviceId, '/android')
    const list: AndroidEchoFields[] = Array.isArray(raw) ? raw : (raw?.list ?? [])
    return list.find(a => a.name === name) ?? null
  } catch {
    return null
  }
}

/** 批量更新镜像状态 hook：镜像加载/版本过滤/选中镜像/提交编排。 */
export function useBatchUpdateImageState({ device, selectedAndroids, onUpdated, onClose }: Params) {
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

  // 从选中实例镜像推导安卓版本（取第一个有版本的；tag 无 andN 字样，用 P/Q 前缀规律提取）
  useEffect(() => {
    for (const a of selectedAndroids) {
      const v = a.image ? parseAndroidVersionFromImage(a.image) : ''
      if (v) { setAndroidVersion(v); return }
    }
  }, [selectedAndroids])

  // 初始化选中第一个云机的镜像（若在列表中）
  useEffect(() => {
    if (selectedAndroids.length > 0 && selectedAndroids[0].image) {
      setSelectedImage(selectedAndroids[0].image)
    }
  }, [selectedAndroids])

  // 批量配置回显：逐台拉设备原始配置，逐字段取公共值（全员一致才回显，不一致保持默认）。
  // 失败的云机按「无数据」参与公共值判定，避免个别失败污染全员一致的结果。
  useEffect(() => {
    if (selectedAndroids.length === 0) return
    let cancelled = false
    Promise.all(selectedAndroids.map(a => fetchAndroidEcho(deviceId, a.name))).then(echoes => {
      if (cancelled) return
      const valid = echoes.filter((e): e is AndroidEchoFields => e !== null)
      if (valid.length === 0) return
      const dns = commonEcho(valid.map(e => e.dns))
      if (dns) {
        const d = splitDnsEcho(dns)
        setDnsType(d.dnsType)
        setCustomDns(d.customDns)
      }
      const res = commonEcho(valid.map(e => e.doboxWidth ? `${e.doboxWidth}x${e.doboxHeight}x${e.doboxDpi}` : undefined))
      if (res) {
        const first = valid.find(e => e.doboxWidth)!
        const r = splitResolutionEcho(first)
        if (r) {
          setResolution(r.resolution)
          setCustomResolution(r.customResolution)
        }
      }
      const mg = commonEcho(valid.map(e => (e.mgenable === '0' || e.mgenable === '1') ? e.mgenable : undefined))
      if (mg) setEnableMagisk(mg === '1')
      const gms = commonEcho(valid.map(e => (e.gmsenable === '0' || e.gmsenable === '1') ? e.gmsenable : undefined))
      if (gms) setEnableGMS(gms === '1')
      const enf = commonEcho(valid.map(e => (typeof e.enforce === 'boolean') ? String(e.enforce) : undefined))
      if (enf) setEnforce(enf === 'true')
      // 网卡公共值：全员私有且同一网卡名 → 私有+选中；含公有（bridge/空）或混型 → 保持公有
      const nics = commonEcho(valid.map(e => (!e.networkName || e.networkName === 'bridge') ? '' : e.networkName))
      if (nics !== undefined) {
        if (nics) { setNetworkCardType('private'); setMytBridgeName(nics) }
      }
    }).catch(() => {})
    return () => { cancelled = true }
  }, [deviceId, selectedAndroids])

  // 批量机型回显（依赖 phoneModels 加载完成）：全员 modelPath 一致且能反查到机型 → 选中；
  // 不一致或匹配不到保持「随机」（与 dns 等字段的公共值规则一致）。
  useEffect(() => {
    if (phoneModels.length === 0 || selectedAndroids.length === 0) return
    const paths = selectedAndroids.map(a => a.modelPath)
    const common = commonEcho(paths)
    if (!common) return
    if (selectedModelId === 'random') {
      const matched = phoneModels.find(m => m.name === common)
      if (matched) setSelectedModelId(matched.id)
    }
  }, [phoneModels, selectedAndroids])

  const deviceTypeLower = device.device_type.toLowerCase()
  const bridgeRange = useMemo(() => macVlanSubnet ? cidrToRange(macVlanSubnet) : null, [macVlanSubnet])
  // 批量场景取第一个云机的 image 判定类型（混选已被 ActionBar hasMixedBatch 拦截，
  // 能进到这里的选中云机镜像类型一致）。unknown 不兜底猜模拟器（坑位视图同款语义）：
  // 显示全部类型镜像 + 弹窗警示，由用户自行选择。
  const mirrorType = useMemo(
    () => selectedAndroids.length > 0
      ? androidFormOf(selectedAndroids[0], mirrors, savedMirrors)
      : 'unknown',
    [selectedAndroids, mirrors, savedMirrors]
  )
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

  // 版本下拉已移除：更新只能选同版本镜像（androidVersion 由选中云机 image 推导后锁定，
  // 混选不同版本已被 ActionBar 拦截）。版本解析失败时保持默认，可用「自定义镜像」填地址。

  const filteredModels = useMemo(() => filterModelsByVersion(phoneModels, androidVersion), [phoneModels, androidVersion])

  // 版本切换：当前选中镜像不在新版本列表里则清空（由 displayMirrors effect 兜底选第一个）。
  // 自定义哨兵与「原镜像待回显」场景豁免——清空会丢掉回显所需的原镜像地址。
  useEffect(() => {
    if (selectedImage === '__custom__' || selectedImage === selectedAndroids[0]?.image) return
    if (!displayMirrors.find(m => m.url === selectedImage)) setSelectedImage('')
  }, [androidVersion])
  // 当前选中镜像不在列表时：默认选第一个；初始回显场景（原镜像不在列表）切自定义模式
  // 填入原镜像地址——不改直接确认，重建镜像与原来一致。仅在 customImageUrl 未初始化时做一次。
  useEffect(() => {
    if (selectedImage === '__custom__') return
    if (displayMirrors.length > 0 && !displayMirrors.find(m => m.url === selectedImage)) {
      const firstImage = selectedAndroids[0]?.image
      if (selectedImage && !customImageUrl && firstImage && selectedImage === firstImage) {
        setSelectedImage('__custom__')
        setCustomImageUrl(firstImage)
        return
      }
      setSelectedImage(displayMirrors[0].url)
    }
  }, [displayMirrors])
  useEffect(() => {
    if (filteredModels.length > 0 && selectedModelId !== 'random' && !filteredModels.find(m => m.id === selectedModelId)) {
      setSelectedModelId('random')
    }
  }, [filteredModels])

  const resolvedDns = dnsType === 'custom' ? customDns : dnsType
  // 分辨率三分支（对齐创建流程 useCreateInstanceDerived）：
  // 'model'：宽高/DPI 传空串，Go 侧 SwitchImageRequest 的 omitempty 会把它们从请求体省略，
  // 设备端按机型默认分辨率走（不传 ≠ 传 0，后者会被当成非法值）；
  // 'custom'：取自定义分辨率输入框（批量统一值，逐台下发同一组）；其余：预设值 'WxHxDpi' 直接拆
  const [resW, resH, resDpi] = useMemo(() => {
    if (resolution === 'model') return ['', '', '']
    if (resolution === 'custom') return [customResolution.width, customResolution.height, customResolution.dpi]
    return resolution.split('x')
  }, [resolution, customResolution])
  const customResValid = !!customResolution.width && !!customResolution.height && !!customResolution.dpi
  // 实际生效的镜像地址：自定义哨兵时取输入框（与创建流程 useCreateInstance 同语义）
  const resolvedImage = selectedImage === '__custom__' ? customImageUrl.trim() : selectedImage
  // 'model'（跟随机型分辨率）放行：宽高/DPI 传空，Go 侧 omitempty 省略，设备端按机型默认走；
  // 'custom' 时要求宽/高/DPI 都填了（对齐创建流程 canCreate）
  const canUpdate = !!resolvedImage && !!resolvedDns
    && (networkCardType === 'public' || !!mytBridgeName)
    && (resolution !== 'custom' || customResValid)

  const handleBatchUpdate = async () => {
    if (!resolvedImage || !resolvedDns) return
    if (selectedAndroids.length === 0) return
    const targets = selectedAndroids.map(a => ({ deviceIp: getDeviceId(a, mode), name: a.name }))
    const taskId = await addTask({ type: 'updateImage', targets, deviceIps: [deviceId], total: selectedAndroids.length })
    const ac = new AbortController()
    registerTaskAbort(taskId, ac)
    updateTask(taskId, { status: 'running', startTime: Date.now() })
    onClose()

    setTimeout(async () => {
    try {
      // 镜像是否已在设备上
      const images = await deviceFetch(deviceId, '/android/image', undefined, taskId)
      if (ac.signal.aborted) return
      const list: { imageUrl: string }[] = Array.isArray(images) ? images : ((images as { list?: { imageUrl: string }[] })?.list ?? [])
      if (!list.some(img => img.imageUrl === resolvedImage)) {
        const local = savedMirrors.find(m => m.url === resolvedImage)
        if (local) {
          updateTask(taskId, { stageMessage: t('host:create.stepPushingLocalImage') })
          const pushRes = await pushLocalMirrorAndWait(local.id, deviceId, ac.signal)
          if (pushRes.outcome === 'aborted' || ac.signal.aborted) return
          if (pushRes.outcome === 'failed') throw new Error(pushRes.error || t('host:create.pushImageFailed'))
          if (pushRes.outcome === 'timeout') throw new Error(t('host:create.pushImageTimeout'))
        } else {
          await pullImageToDevice(deviceId, resolvedImage, (pct, text) => {
            updateTask(taskId, { progress: Math.round(pct * 0.25), stageMessage: text || t('host:create.stepPullingOnlineImage') })
          }, ac.signal, taskId)
          if (ac.signal.aborted) return
        }
      }
      // 机型逐台解析：随机 = 每台云机独立挑选（与创建流程同语义），不再全员统一。
      // 本地机型随机懒推送：按机型去重缓存注册名，同一 zip 不重复上传（文件导入 5 分钟级）。
      const localModelRandom = selectedLocalModel === '__random__'
      const fixedLocalModel = selectedLocalModel && !localModelRandom ? selectedLocalModel : ''
      let resolvedLocalModel = fixedLocalModel
      if (fixedLocalModel) {
        const deviceName = await PhoneModelService.PushPhoneModel(deviceId, fixedLocalModel) as string
        if (deviceName) resolvedLocalModel = deviceName
      }
      const localRegistered = new Map<string, string>()
      const resolveRandomLocalModel = async (modelName: string): Promise<string> => {
        if (!localRegistered.has(modelName)) {
          const deviceName = await PhoneModelService.PushPhoneModel(deviceId, modelName) as string
          localRegistered.set(modelName, deviceName || modelName)
        }
        return localRegistered.get(modelName)!
      }
      // 随机本地机型列表为空时等价不使用（走线上机型）
      const resolveLocalModel = localModelRandom
        ? async () => {
          const picked = localModelNames.length > 0 ? localModelNames[Math.floor(Math.random() * localModelNames.length)] : ''
          return picked ? await resolveRandomLocalModel(picked) : ''
        }
        : async () => resolvedLocalModel
      // 逐个更新（启用桥接时 macVlanIp 逐台递增，避免多台 IP 冲突）
      let completed = 0, failed = 0
      const failedTargets: Array<{ deviceIp: string; machineName: string; slot?: number; error: string }> = []
      const targetProgress: Record<string, { status: 'pending' | 'running' | 'done' | 'failed'; progress: number; stage?: string; error?: string }> = {}
      for (const [idx, a] of selectedAndroids.entries()) {
        if (ac.signal.aborted) break
        targetProgress[String(idx)] = { status: 'running', progress: 10, stage: 'updating' }
        updateTask(taskId, { targetProgress: { ...targetProgress }, stageMessage: a.name })
        try {
          let resolvedModelId = selectedModelId
          if (selectedModelId === 'random') {
            if (filteredModels.length > 0) {
              resolvedModelId = filteredModels[Math.floor(Math.random() * filteredModels.length)].id
            } else {
              try {
                const m = await deviceFetch(deviceId, '/android/phoneModel?page=0', undefined, taskId)
                const mList: PhoneModel[] = cast<PhoneModel[]>(Array.isArray(m) ? m : (m?.list ?? []))
                if (mList.length > 0) resolvedModelId = mList[0].id
              } catch {}
            }
          }
          if (ac.signal.aborted) break
          const slotLocalModel = await resolveLocalModel()
          const modelName = slotLocalModel || filteredModels.find(m => m.id === resolvedModelId)?.name || ''
          await SdkApiService.SwitchImage(
            deviceId, a.name, resolvedImage,
            resolvedModelId, modelName, slotLocalModel,
            resolvedDns, sandboxSize, resW, resH, resDpi,
            enforce,
            enableMagisk ? '1' : '0',
            enableGMS ? '1' : '0',
            '', networkCardType === 'private' ? mytBridgeName : '', networkCardType === 'public' && enableBridge ? incrementIp(macVlanIp, idx) : '',
          )
          ScreenshotService.InvalidateSlot(deviceId, a.indexNum).catch(() => {})
          emitSlotStatus(`${deviceId}_${a.indexNum}`, 'starting')
          completed++
          targetProgress[String(idx)] = { status: 'done', progress: 100, stage: 'done' }
        } catch (err) {
          if (ac.signal.aborted) break
          failed++
          const msg = getErrorMessage(err)
          failedTargets.push({ deviceIp: getDeviceId(a, mode), machineName: a.name, slot: a.indexNum, error: msg })
          targetProgress[String(idx)] = { status: 'failed', progress: 0, stage: 'failed', error: msg }
        }
        if (completed + failed < selectedAndroids.length) {
          const pct = Math.min(99, Math.round((completed + failed) / selectedAndroids.length * 100))
          updateTask(taskId, {
            progress: pct,
            completed,
            failed,
            status: 'running',
            failedTargets: [...failedTargets],
            targetProgress: { ...targetProgress },
            deviceProgress: { [deviceId]: { total: selectedAndroids.length, completed, failed, currentProgress: pct, stage: 'running' } },
          })
        }
      }
      if (ac.signal.aborted) return
      onUpdated()
      updateTask(taskId, {
        status: failed === 0 ? 'completed' : 'failed',
        progress: 100,
        completed,
        failed,
        failedTargets: [...failedTargets],
        targetProgress: { ...targetProgress },
        deviceProgress: { [deviceId]: { total: selectedAndroids.length, completed, failed, currentProgress: 100, stage: failed > 0 ? 'failed' : 'done' } },
        ...(failed > 0 ? { error: failedTargets[0]?.error || '' } : {}),
        endTime: Date.now(),
      })
      if (failed > 0) setError(t('host:toast.batchUpdateFailed', { count: failed }))
    } catch (err) {
      if (ac.signal.aborted) return
      updateTask(taskId, { status: 'failed', error: getErrorMessage(err), endTime: Date.now() })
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
    handleBatchUpdate,
  }
}
