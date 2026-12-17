import { Events } from '@wailsio/runtime'
import * as ImageService from '../../../../../bindings/github.com/moyunteng/myt/services/mirrorimg/imageservicewrapper'
import * as AndroidListService from '../../../../../bindings/github.com/moyunteng/myt/services/devicesvc/androidlistservicewrapper'
import * as DiscoverService from '../../../../../bindings/github.com/moyunteng/myt/services/discover/discoverservicewrapper'
import * as PhoneModelService from '../../../../../bindings/github.com/moyunteng/myt/services/phonemodel/phonemodelservice'
import * as V2Service from '../../../../../bindings/github.com/moyunteng/myt/services/v2hostsvc/v2servicewrapper'
import { deviceFetch, pullImageToDevice, incrementIp } from './deviceApi'
import type { FormState } from '../useCreateInstanceForm'
import type { DerivedState } from './useCreateInstanceDerived'
import type { DeviceState, PhoneModel } from '../../../../types/index'
import type { TFunction } from 'i18next'

/** 创建编排上下文（doCreate 循环内传递，避免长参数表） */
export interface CreateOrchestrationCtx {
  form: FormState
  derived: DerivedState
  device: DeviceState
  deviceId: string
  isV2: boolean
  imageUrl: string
  t: TFunction
  updateTask: (id: string, patch: Record<string, unknown>) => void
  onCreated: () => void
  generateName: (slot: number, index: number) => string
}

/**
 * 推送本地镜像到单台设备并等待 upload-complete 事件（先订阅再触发，杜绝快事件丢失与监听泄漏）。
 * 监听 signal 中断；超时时间与 Go 侧 uploader 一致（10 分钟）。
 */
async function pushLocalMirrorAndWait(
  mirrorId: string,
  deviceId: string,
  signal?: AbortSignal,
  timeoutMs = 600000,
): Promise<{ outcome: 'ok' | 'failed' | 'timeout' | 'aborted'; error?: string }> {
  if (signal?.aborted) return { outcome: 'aborted' }
  let settled = false
  let off: (() => void) | null = null
  let timer: ReturnType<typeof setTimeout> | null = null
  let resolveWait!: (r: { outcome: 'ok' | 'failed' | 'timeout' | 'aborted'; error?: string }) => void
  const cleanup = () => {
    if (timer) { clearTimeout(timer); timer = null }
    if (off) { off(); off = null }
    signal?.removeEventListener('abort', onAbort)
  }
  const done = (r: { outcome: 'ok' | 'failed' | 'timeout' | 'aborted'; error?: string }) => {
    if (settled) return
    settled = true
    cleanup()
    resolveWait(r)
  }
  const onAbort = () => done({ outcome: 'aborted' })
  const waitPromise = new Promise<{ outcome: 'ok' | 'failed' | 'timeout' | 'aborted'; error?: string }>((resolve) => {
    resolveWait = resolve
    timer = setTimeout(() => done({ outcome: 'timeout' }), timeoutMs)
    off = Events.On('upload-complete', (evt: unknown) => {
      const payload = (evt as { data?: { mirrorId?: string; deviceIP?: string; success?: boolean; error?: string } })?.data
        || (evt as { mirrorId?: string; deviceIP?: string; success?: boolean; error?: string })
      if (payload.deviceIP !== deviceId) return
      if (payload.mirrorId && payload.mirrorId !== mirrorId) return
      if (payload.success) done({ outcome: 'ok' })
      else done({ outcome: 'failed', error: payload.error })
    })
    signal?.addEventListener('abort', onAbort, { once: true })
  })
  try {
    await ImageService.PushToDevices(mirrorId, [deviceId])
  } catch (err) {
    cleanup()
    settled = true
    throw err
  }
  return waitPromise
}

/**
 * 创建编排的镜像准备阶段（检查设备侧镜像 → 本地推送 / 在线拉取）。
 * v2：先查主机本地镜像，已存在直接通过（Go ensureCreateImage 幂等空跑）；
 * 不存在经 PullV2Image 拉取，进度由 v2image:pull-progress 事件驱动。
 * 返回 false 表示已终止（取消/失败/超时）。
 */
async function prepareImage(ctx: CreateOrchestrationCtx, ac: AbortController, taskId: string): Promise<boolean> {
  const { form, derived, deviceId, imageUrl, isV2, t, updateTask } = ctx
  if (isV2) {
    updateTask(taskId, { currentStep: 'image', imageProgress: 0 })
    if (await v2ImageExists(deviceId, imageUrl)) return true
    form.setCreateStep(t('host:create.stepPullingOnlineImage')); form.setCreateProgress(0)
    const pulling = pullV2ImageWithProgress(ctx, ac, taskId)
    await pulling
    if (ac.signal.aborted) return false
    updateTask(taskId, { imageProgress: 100 })
    return true
  }
  // 检查镜像是否在设备上
  updateTask(taskId, { currentStep: 'image', imageProgress: 0 })
  const imageExists = await checkImageOnDevice(deviceId, imageUrl, taskId)
  if (ac.signal.aborted) return false
  if (imageExists) return true
  const local = derived.isLocalImage(imageUrl)
  if (local) {
    const mirror = form.savedMirrors.find(m => m.url === imageUrl)
    if (!mirror) return true
    form.setCreateStep(t('host:create.stepPushingLocalImage')); form.setCreateProgress(0)
    // 先订阅 upload-complete 再触发 PushToDevices，避免快事件丢失与监听泄漏
    const res = await pushLocalMirrorAndWait(mirror.id, deviceId, ac.signal)
    if (res.outcome === 'aborted' || ac.signal.aborted) return false
    if (res.outcome === 'failed') {
      updateTask(taskId, { status: 'failed', error: res.error || t('host:create.pushImageFailed'), endTime: Date.now() })
      return false
    }
    // 超时未收到完成事件：回查设备确认镜像是否已到位（事件可能丢失但上传实际已完成）；
    // 确实未到位则终止任务，否则后续逐台创建会全部因镜像缺失失败
    if (res.outcome === 'timeout') {
      const imageArrived = await checkImageOnDevice(deviceId, imageUrl, taskId)
      if (ac.signal.aborted) return false
      if (!imageArrived) {
        updateTask(taskId, { status: 'failed', error: t('host:create.pushImageTimeout'), endTime: Date.now() })
        return false
      }
    }
    return true
  }
  form.setCreateStep(t('host:create.stepPullingOnlineImage')); form.setCreateProgress(0)
  await pullImageToDevice(deviceId, imageUrl, (pct, text) => {
    form.setCreateProgress(pct); form.setCreateProgressText(text)
    updateTask(taskId, { imageProgress: pct, progress: Math.round(pct * 0.25), stageMessage: text })
  }, ac.signal, taskId)
  return !ac.signal.aborted
}

/** 检查镜像是否已存在于设备（GetImage 存在性探测，失败视为不存在） */
async function checkImageOnDevice(deviceId: string, imageUrl: string, taskId: string): Promise<boolean> {
  try {
    const img = await deviceFetch(deviceId, `/android/images?url=${encodeURIComponent(imageUrl)}`, undefined, taskId)
    return Boolean(img)
  } catch {
    return false
  }
}

/** v2：镜像是否已在主机本地（GetV2HostImages RepoTags 匹配；查询失败视为不存在，走拉取） */
async function v2ImageExists(deviceId: string, imageUrl: string): Promise<boolean> {
  try {
    const images = await V2Service.GetV2HostImages(deviceId)
    return (images || []).some(img => (img.repoTags || []).some(tag => tag === imageUrl || tag.endsWith(':' + imageUrl) || tag.split('@')[0] === imageUrl))
  } catch {
    return false
  }
}

/**
 * v2：经 PullV2Image 拉取镜像（Wails 调用，分钟级），v2image:pull-progress
 * 事件驱动进度条（复用 setCreateProgress/setCreateProgressText/updateTask 原语）。
 * 拉取失败抛错（任务级 catch 统一处理）；事件按 hostIP+image 过滤防串台。
 */
async function pullV2ImageWithProgress(ctx: CreateOrchestrationCtx, ac: AbortController, taskId: string): Promise<void> {
  const { form, device, deviceId, imageUrl, t, updateTask } = ctx
  const off = Events.On('v2image:pull-progress', (evt: unknown) => {
    const d = (evt as { data?: Record<string, unknown> })?.data || (evt as Record<string, unknown>) || {}
    if (d.hostIP !== device.ip && d.hostIP !== deviceId) return
    if (d.image !== imageUrl) return
    const { current, total, status } = d as { current?: number; total?: number; status?: string }
    if (status === 'done') { form.setCreateProgress(100); updateTask(taskId, { imageProgress: 100 }); return }
    if (status === 'error') return
    if (typeof current === 'number' && typeof total === 'number' && total > 0) {
      const pct = Math.min(Math.round((current / total) * 100), 99)
      const text = `${(current / 1024 / 1024).toFixed(1)}MB / ${(total / 1024 / 1024).toFixed(1)}MB`
      form.setCreateProgress(pct); form.setCreateProgressText(text)
      updateTask(taskId, { imageProgress: pct, progress: Math.round(pct * 0.25), stageMessage: text })
    }
  })
  try {
    if (ac.signal.aborted) throw new Error(t('host:create.cancelCreate'))
    await V2Service.PullV2Image(deviceId, imageUrl)
  } finally {
    off()
  }
}

/**
 * 推送本地机型（仅模拟器、非随机）。返回注册后的机型名（失败返回原值）。
 */
async function pushLocalModel(ctx: CreateOrchestrationCtx): Promise<string> {
  const { form, deviceId, isV2, t } = ctx
  // 容器分支（POST /androidV2）不消费 localModel，直接跳过推送——防 selectedLocalModel 幽灵残留触发误推送
  if (form.createType !== 'simulator') return ''
  const localModelRandom = form.selectedLocalModel === '__random__'
  if (isV2 || !form.selectedLocalModel || localModelRandom) {
    return form.createType === 'simulator' && !localModelRandom ? (form.selectedLocalModel || '') : ''
  }
  form.setCreateStep(t('host:create.stepPushingLocalModel'))
  const deviceName = await PhoneModelService.PushPhoneModel(deviceId, form.selectedLocalModel) as string
  return deviceName || form.selectedLocalModel
}

/**
 * 单实例创建（模拟器 POST /android / 容器 POST /androidV2），返回是否成功。
 * 失败经 recordFailed 累积明细；ipOffset 由调用方持有跨实例递增。
 */
async function createOneInstance(
  ctx: CreateOrchestrationCtx,
  opts: { taskId: string; slot: number; containerName: string; shouldStart: boolean; models: PhoneModel[]; ipOffset: number; slotLocalModel?: string },
): Promise<{ ok: boolean; ipOffsetBump: number }> {
  const { form, derived, deviceId, imageUrl, isV2, t } = ctx
  const { slot, containerName, shouldStart, models, ipOffset } = opts
  const isSimulator = form.createType === 'simulator'
  let bump = 0
  if (isSimulator) {
    // 模拟器：POST /android
    let resolvedModelId = form.selectedModelId
    let resolvedModelName = models.find(m => m.id === resolvedModelId)?.name || ''
    const slotLocalModel = opts.slotLocalModel ?? ''
    if (slotLocalModel) {
      const fallback = models[0]
      resolvedModelId = fallback?.id || form.selectedModelId
      resolvedModelName = slotLocalModel
    } else if (form.selectedModelId === 'random') {
      if (models.length > 0) { const picked = models[Math.floor(Math.random() * models.length)]; resolvedModelId = picked.id; resolvedModelName = picked.name }
      else throw new Error(t('host:create.noModelForVersion', { version: form.androidVersion }))
    }
    const body: Record<string, unknown> = {
      name: containerName, imageUrl, dns: derived.resolvedDns, indexNum: slot,
      modelId: resolvedModelId, modelName: resolvedModelName,
      localModel: slotLocalModel || undefined,
      sandboxSize: form.sandboxSize,
      // 'model'（跟随机型分辨率）：不传宽高/DPI，让设备端按机型默认走
      ...(form.resolution === 'model' ? {} : { doboxWidth: derived.resW, doboxHeight: derived.resH, doboxDpi: derived.resDpi }),
      start: shouldStart, countryCode: form.selectedCountry,
      mgenable: form.enableMagisk ? '1' : '0', gmsenable: form.enableGMS ? '1' : '0',
      enforce: form.enforce, randomFile: form.randomFile,
      compatMode: form.compatMode ? '1' : '0',
      // 本地机型身份/MAC 保留开关：仅 localModel 路径生效，false 不传 key
      ...(form.modelKind === 'local' && form.keepIdentity ? { keepIdentity: true } : {}),
      ...(form.modelKind === 'local' && form.keepMac ? { keepMac: true } : {}),
    }
    // 网卡体系（与容器路径一致）：私有走 mytBridgeName，公有走独立IP桥接
    if (form.networkCardType === 'private') {
      if (form.mytBridgeName) body.mytBridgeName = form.mytBridgeName
    } else if (form.enableBridge && form.macVlanIp && form.macVlanGw) {
      // 与容器路径一致：批量创建时按实例索引递增，避免多台 IP 冲突
      body.macVlanIp = incrementIp(form.macVlanIp, ipOffset)
      bump = 1
    }
    const created = await deviceFetch(deviceId, '/android', { method: 'POST', body: JSON.stringify(body) }, opts.taskId)
    if (form.remark && created?.id) DiscoverService.SetAndroidNote(created.id, form.remark).catch(() => {})
  } else {
    // 容器：POST /androidV2
    const body: Record<string, unknown> = {
      name: containerName, imageUrl, dns: derived.resolvedDns, indexNum: slot,
      sandboxSize: form.sandboxMode ? form.sandboxSize : '',
      // 'model'（跟随机型分辨率）：不传宽高/DPI，v2 翻译层宽高缺失即不下发 resolution
      ...(form.resolution === 'model' ? {} : { doboxWidth: derived.resW, doboxHeight: derived.resH, doboxDpi: derived.resDpi }),
      start: shouldStart, enforce: form.enforce,
      compatMode: form.compatMode ? '1' : '0',
    }
    // 网卡体系：公有走独立IP，私有走 mytBridgeName
    if (form.networkCardType === 'public') {
      if (form.enableBridge && form.macVlanIp && form.macVlanGw) {
        body.macVlanIp = incrementIp(form.macVlanIp, ipOffset)
        bump = 1
      }
    } else if (form.networkCardType === 'private' && form.mytBridgeName) {
      body.mytBridgeName = form.mytBridgeName
    }
    // VPC 网络：创建时指定节点
    if (form.vpcGroupId) {
      if (form.vpcSelectMode === 'random') {
        const group = form.vpcGroups.find(g => String(g.id) === form.vpcGroupId)
        const nodes = group?.vpcs?.list || []
        if (nodes.length > 0) {
          const picked = nodes[Math.floor(Math.random() * nodes.length)]
          body.vpcID = picked.id
        }
      } else if (form.vpcNodeId) {
        body.vpcID = Number(form.vpcNodeId)
      }
    }
    const created = await deviceFetch(deviceId, '/androidV2', { method: 'POST', body: JSON.stringify(body) }, opts.taskId)
    if (form.remark && created?.id) DiscoverService.SetAndroidNote(created.id, form.remark).catch(() => {})
    // 壳子同款：dc create 无 start 参数（实测被 mytsdk 忽略），创建成功后
    // 显式开机（POST /android/start → 81 dc_api/v1/run）。
    // 失败不阻断创建流程（容器已建出，用户可手动开机）
    if (shouldStart) {
      try {
        await deviceFetch(deviceId, '/android/start', { method: 'POST', body: JSON.stringify({ name: containerName }) }, opts.taskId)
      } catch (startErr) {
        console.warn('[create] 创建后开机失败（容器已创建）:', containerName, startErr)
      }
    }
    void isV2
  }
  // 创建是前端直调设备 API，绕过了 Go 侧通知链路：
  // 显式触发容器列表刷新（NotifyAndroidsChanged → Go refreshAndroids），
  // 新容器逐个出现在 UI，无需手动刷新
  AndroidListService.NotifyAndroidsChanged([deviceId]).catch(() => {})
  return { ok: true, ipOffsetBump: bump }
}

export { prepareImage, checkImageOnDevice, pushLocalModel, createOneInstance, pushLocalMirrorAndWait }
