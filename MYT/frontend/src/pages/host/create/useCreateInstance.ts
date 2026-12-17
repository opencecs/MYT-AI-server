// 创建云机编排 hook（校验→任务→镜像→逐实例创建）。

import { Events } from '@wailsio/runtime'
// phonemodelservice 同时被多处静态 import，此处必须保持静态：混用动态 import 会产生重复模块与无效告警
import * as PhoneModelService from '../../../../bindings/github.com/moyunteng/myt/services/phonemodel/phonemodelservice'
import { useTranslation } from 'react-i18next'
import { emitSlotStatus } from '../../../utils/net/wailsEvent'
import * as ScreenshotService from '../../../../bindings/github.com/moyunteng/myt/services/devicesvc/screenshotservicewrapper'
import * as AndroidListService from '../../../../bindings/github.com/moyunteng/myt/services/devicesvc/androidlistservicewrapper'
import { deviceFetch } from './lib/deviceApi'
import { isValidBridgeIp } from './lib/bridgeIp'
import { getErrorMessage } from '../../../utils/ui/error'
import { showToast } from '../../../components/ui/Toast'
import { cast } from '../../../utils/screencast/cast'
import { slotWarningMessage, needSlotConfirm } from '../../../utils/slots/slotHelpers'
import * as SlotService from '../../../../bindings/github.com/moyunteng/myt/services/paymentauth/slotservicewrapper'
import { useTaskQueueActions, registerTaskAbort, unregisterTaskAbort } from '../../../hooks/taskQueue/useTaskQueue'
import * as AppService from '../../../../bindings/github.com/moyunteng/myt/appservice'
import { useDeployMode } from '../../../hooks/ui/useDeployMode'
import { useSlotMemory, setLastCreateSlots, saveFormMemory } from '../../../hooks/slots/useSlotMemory'
import type { CreateFormMemory } from '../../../hooks/slots/useSlotMemory'
import type { FormState } from './useCreateInstanceForm'
import type { DerivedState } from './lib/useCreateInstanceDerived'
import type { DeviceState, PhoneModel } from '../../../types/index'
import { prepareImage, pushLocalModel, createOneInstance, type CreateOrchestrationCtx } from './lib/createSteps'

interface CreateDeps {
  form: FormState
  derived: DerivedState
  device: DeviceState
  deviceId: string
  onCreated: () => void
  onClose: () => void
}

/**
 * 可取消的分段 sleep：每 500ms 检查一次 aborted（信号触发不了 await 里的
 * sleep，分段轮询保证取消后最多半秒内跳出）。返回 true = 正常睡满。
 */
async function abortableSleep(signal: AbortSignal, ms: number): Promise<boolean> {
  const step = 500
  let waited = 0
  while (waited < ms) {
    if (signal.aborted) return false
    const chunk = Math.min(step, ms - waited)
    await new Promise(resolve => setTimeout(resolve, chunk))
    waited += chunk
  }
  return !signal.aborted
}

/** 创建云机编排 hook：校验 → 任务入队 → 镜像准备 → 逐实例创建（失败累积不中断）。 */
export function useCreateInstance({ form, derived, device, deviceId, onCreated, onClose }: CreateDeps) {
  const { t } = useTranslation()
  const { mode } = useDeployMode()
  const isV2 = mode === 'v2'
  const { addTask, updateTask } = useTaskQueueActions()
  const [slotMemoryEnabled] = useSlotMemory()

  // 表单记忆快照：以「最后一次提交（或可提交时的关闭）」为准写入。快照为当前
  // 表单值，与创建结果无关（成功/失败/取消/循环前失败都记）——用户直觉是
  // 「我上次配的就是这个」。v2 强制 container 的状态记原值即可——回填时
  // restore hook 按 isV2 跳过 createType 并按当前模式校正 resolution。
  const buildFormMemory = (): CreateFormMemory => ({
    createType: form.createType,
    count: form.count,
    resolution: form.resolution,
    customResolution: form.customResolution,
    androidVersion: form.androidVersion,
    selectedImage: form.selectedImage,
    customImageUrl: form.customImageUrl,
    modelKind: form.modelKind,
    selectedModelId: form.selectedModelId,
    selectedLocalModel: form.selectedLocalModel,
    selectedCountry: form.selectedCountry,
    dnsType: form.dnsType,
    customDns: form.customDns,
    sandboxSize: form.sandboxSize,
    sandboxMode: form.sandboxMode,
    enableMagisk: form.enableMagisk,
    enableGMS: form.enableGMS,
    enforce: form.enforce,
    randomFile: form.randomFile,
    keepIdentity: form.keepIdentity,
    keepMac: form.keepMac,
    compatMode: form.compatMode,
    enableBridge: form.enableBridge,
    macVlanIp: form.macVlanIp,
    networkCardType: form.networkCardType,
    mytBridgeName: form.mytBridgeName,
    vpcGroupId: form.vpcGroupId,
    vpcNodeId: form.vpcNodeId,
    vpcSelectMode: form.vpcSelectMode,
  })
  // 表单记忆 + 坑位记忆同点写入（坑位记忆从「整批全部成功」放宽为「提交时」，
  // 语义对齐用户预期：上一次配置 = 表单 + 坑位一起回来）。写前判断开关——
  // 关闭时不动已存的记忆值。
  const saveMemory = () => {
    if (!slotMemoryEnabled) return
    saveFormMemory(buildFormMemory())
    setLastCreateSlots(form.selectedSlots)
  }

  const generateName = (slot: number, index: number) => {
    const prefix = form.name.trim() || Date.now().toString()
    return `${prefix}_${slot}_${index + 1}`
  }

  // 解析实际镜像 URL：自定义镜像时用 customImageUrl
  const imageUrl = form.selectedImage === '__custom__' ? form.customImageUrl.trim() : form.selectedImage
  // v2 付费镜像判定：选中在线镜像 type=1（专业版）时创建前校验配额；自定义地址
  // 无法判定付费属性，不做配额拦截
  const isProImage = (form.mirrors.find(m => m.url === imageUrl)?.type === 1)

  const doCreate = async () => {
    if (!imageUrl || form.selectedSlots.length === 0 || !derived.resolvedDns) return
    // 仅公有网卡-启用桥接时校验桥接IP（模拟器/容器同规则）；v2 无网络字段
    // UI，enableBridge 可能来自旧记忆回填/默认值，用户不可修改，跳过校验
    const needBridgeCheck = form.networkCardType === 'public' && form.enableBridge && !isV2
    if (needBridgeCheck && !form.macVlanIp.trim()) { showToast(t('host:toast.bridgeIpRequired'), 'error'); return }
    if (needBridgeCheck && !form.macVlanGw) { showToast(t('host:toast.bridgeGwMissing'), 'error'); return }
    // 网段就绪时校验 IP 在新网段内（VPC 页改网卡后旧网段 IP 会被此拦下）
    if (needBridgeCheck && form.bridgeRange && !isValidBridgeIp(form.macVlanIp.trim(), form.bridgeRange)) {
      showToast(t('host:update.bridgeIpRange', { start: form.bridgeRange.start, end: form.bridgeRange.end }), 'error'); return
    }
    // 私有网卡-指定了私有网卡时校验（模拟器/容器同规则）；v2 无网络字段 UI
    // 且 privateNics 不加载，记忆回填 networkCardType='private' 会同类卡死
    if (!isV2 && form.networkCardType === 'private' && !form.mytBridgeName) {
      showToast(t('host:toast.privateNicRequired'), 'error'); return
    }

    const ac = new AbortController()
    form.abortRef.current = ac
    form.setCreating(true); form.setError(''); form.setCreateProgress(-1); form.setCreateProgressText('')
    // 加入任务队列
    const totalInstances = form.selectedSlots.reduce((sum, s) => sum + form.count, 0)
    const isLocalImage = derived.isLocalImage(imageUrl)
    const localMirror = isLocalImage ? form.savedMirrors.find(m => m.url === imageUrl) : undefined
    const taskId = await addTask({
      type: 'create',
      targets: form.selectedSlots.map(s => ({ slot: s, deviceIp: deviceId })),
      deviceIps: [deviceId],
      total: totalInstances,
      currentStep: isLocalImage ? 'image' : null,
      imageProgress: isLocalImage ? 0 : null,
      mirrorId: localMirror?.id,
      // 创建参数快照：详情弹窗「创建参数」卡与任务行参数行展示用（任务创建后 form 可能被重置）
      imageName: imageUrl,
      createType: form.createType,
      modelName: form.selectedModelId === 'random'
        ? t('host:create.random')
        : (derived.filteredModels.find(m => m.id === form.selectedModelId)?.name || form.selectedLocalModel || form.selectedModelId),
      count: form.count,
      androidVersion: form.androidVersion,
    })

    // 注册 AbortController：任务面板取消按钮 → cancelTask → ac.abort() 中断编排 await 链
    registerTaskAbort(taskId, ac)
    // 立即标记为运行中
    updateTask(taskId, { status: 'running', startTime: Date.now() })

    // 表单/坑位记忆：提交即写（语义=以最后一次提交为准）。覆盖镜像检查失败/
    // 循环前失败/提交后立即取消——都在提交之后发生，记忆已落，重开弹窗可恢复
    saveMemory()

    // 提交即关闭，进度在任务队列查看
    onClose()

    // 监听本地镜像上传进度，同步到任务队列（同步更新 progress 0-25% 区间）
    const offUploadProgress = Events.On('upload-progress', (evt: unknown) => {
      const { deviceIP, progress } = (evt as { data?: { mirrorId: string; deviceIP: string; progress: number } })?.data || evt as { mirrorId: string; deviceIP: string; progress: number }
      if (deviceIP !== deviceId) return
      const imgPct = Math.round(progress)
      updateTask(taskId, { imageProgress: imgPct, progress: Math.round(imgPct * 0.25) })
    })
    const offUploadComplete = Events.On('upload-complete', (evt: unknown) => {
      const { deviceIP } = (evt as { data?: { mirrorId: string; deviceIP: string } })?.data || evt as { mirrorId: string; deviceIP: string }
      if (deviceIP !== deviceId) return
      updateTask(taskId, { imageProgress: 100, progress: 25 })
    })

    // 注意：onClose 会导致组件卸载，但闭包中的变量仍然有效。
    // 使用 setTimeout 确保异步逻辑在 onClose 状态更新之后执行，避免 React 状态更新竞争。
    setTimeout(async () => {
    try {
      // 镜像准备（检查/本地推送/在线拉取；v2 跳过，语义见 createSteps.prepareImage）
      const ctx: CreateOrchestrationCtx = { form, derived, device, deviceId, isV2, imageUrl, t, updateTask, onCreated, generateName }
      if (!await prepareImage(ctx, ac, taskId)) return

      // 推送本地机型（仅模拟器）。固定机型一次推送拿注册名；
      // 随机（'__random__'）机型每台云机独立挑选，懒推送——按机型去重缓存注册名，
      // 同一 zip 不重复上传（push 是 5 分钟长超时的文件导入）。
      const localModelRandom = form.createType === 'simulator' && form.selectedLocalModel === '__random__'
      const resolvedLocalModel = await pushLocalModel(ctx)
      const localRegistered = new Map<string, string>()
      const resolveRandomLocalModel = async (modelName: string): Promise<string> => {
        if (!localRegistered.has(modelName)) {
          form.setCreateStep(t('host:create.stepPushingLocalModel'))
          const deviceName = await PhoneModelService.PushPhoneModel(deviceId, modelName) as string
          localRegistered.set(modelName, deviceName || modelName)
        }
        return localRegistered.get(modelName)!
      }

      // 创建云机
      form.setCreateStep(isV2 ? t('host:create.stepCreatingV2') : t('host:create.stepCreating')); form.setCreateProgress(-1)
      updateTask(taskId, { currentStep: 'create' })

      const isSimulator = form.createType === 'simulator'
      // 批量开机串行间隔（0=不排队）：创建开始时取一次快照，整批用同一值。
      // 上一实例开了机、下一实例也要开机时，插 N 秒等待——开机会瞬时占满设备
      // 算力，连续开机容易把设备打挂。
      const startIntervalSec = await AppService.GetStartAndroidIntervalSec()
      // v2 主机不支持模拟器创建：整批性配置错误，进循环前直接失败（不按实例累积）
      if (isSimulator && isV2) throw new Error(t('host:create.v2SimulatorUnsupported'))
      // 失败实例明细累积（单实例失败不中断整批，任务级 catch 只覆盖编排错误）；
      // patch 全量替换 failedTargets，取消/中断路径也保留已累积明细
      const failedTargets: Array<{ deviceIp: string; slot: number; machineName: string; error: string }> = []
      let completedCount = 0
      const targetProgress: Record<string, { status: 'pending' | 'running' | 'done' | 'failed'; progress: number; stage?: string; message?: string; error?: string }> = {}
      const syncCreateProgress = () => {
        const doneCount = completedCount + failedTargets.length
        const pct = Math.min(99, Math.round(doneCount / Math.max(totalInstances, 1) * 100))
        updateTask(taskId, {
          completed: completedCount,
          failed: failedTargets.length,
          progress: pct,
          failedTargets: [...failedTargets],
          targetProgress: { ...targetProgress },
          deviceProgress: {
            [deviceId]: {
              total: totalInstances,
              completed: completedCount,
              failed: failedTargets.length,
              currentProgress: pct,
              stage: 'creating',
            },
          },
        })
      }
      const recordFailed = (slotIdx: number, slot: number, name: string, err: unknown) => {
        const msg = getErrorMessage(err)
        failedTargets.push({ deviceIp: deviceId, slot, machineName: name, error: msg })
        targetProgress[String(slotIdx)] = { status: 'failed', progress: 0, stage: 'failed', message: name, error: msg }
        syncCreateProgress()
      }
      // 容器公有网卡批量创建：macVlanIp 按实例索引递增，避免多台 IP 冲突
      let ipOffset = 0
      let models = derived.filteredModels
      if (isSimulator && models.length === 0 && form.selectedModelId === 'random') {
        try {
          const m = await deviceFetch(deviceId, '/android/phoneModel?page=0', undefined, taskId)
          const list: PhoneModel[] = cast<PhoneModel[]>(Array.isArray(m) ? m : (m?.list ?? []))
          if (list.length > 0) {
            form.setPhoneModels(list)
            models = !form.androidVersion ? list : list.filter(pm => !pm.android_version || String(pm.android_version) === form.androidVersion)
          }
        } catch {}
      }

      let prevStarted = false
      for (let i = 0; i < form.selectedSlots.length; i++) {
        if (ac.signal.aborted) break
        const slot = form.selectedSlots[i]
        ScreenshotService.InvalidateSlot(deviceId, slot).catch(() => {})
        emitSlotStatus(`${deviceId}_${slot}`, 'starting')
        const slotAlreadyRunning = (derived.androidsBySlot.get(slot) || []).some(a => a.status === 'running')
        let slotFailed = false

        for (let j = 0; j < form.count; j++) {
          if (ac.signal.aborted) break
          const containerName = generateName(slot, j)
          // 任务面板「当前实例」：每实例创建前更新，供执行中行与详情页显示 坑位+实例名
          targetProgress[String(i)] = { status: 'running', progress: Math.round((j / Math.max(form.count, 1)) * 100), stage: 'creating', message: containerName }
          updateTask(taskId, { currentSlot: slot, currentName: containerName, targetProgress: { ...targetProgress } })
          const slotExpireState = derived.expiryMap.get(slot)?.state
          const slotCanStart = slotExpireState === 0 || slotExpireState === 1
          const shouldStart = j === 0 && slotCanStart ? !slotAlreadyRunning : false
          // 相邻实例开机间隔：上一台已发起开机、本台也要开机时等待 N 秒
          // （任务取消立即中断睡眠并跳出编排）
          if (prevStarted && shouldStart && startIntervalSec > 0) {
            form.setCreateProgressText(t('host:create.startInterval', { sec: startIntervalSec }))
            if (!await abortableSleep(ac.signal, startIntervalSec * 1000)) return
          }
          prevStarted = shouldStart
          form.setCreateStep(t('host:create.stepCreating'))
          // 单实例创建失败不中断整批：累积进 failedTargets（全量替换推送），继续下一实例
          try {
          // 随机本地机型：每台独立挑选（列表空则等价不使用，走线上机型）
          let slotLocalModel = resolvedLocalModel
          if (localModelRandom) {
            const picked = form.localModelNames.length > 0
              ? form.localModelNames[Math.floor(Math.random() * form.localModelNames.length)]
              : ''
            slotLocalModel = picked ? await resolveRandomLocalModel(picked) : ''
          }

          const result = await createOneInstance(ctx, { taskId, slot, containerName, shouldStart, models, ipOffset, slotLocalModel })
          ipOffset += result.ipOffsetBump
          completedCount++
          if (j + 1 >= form.count && !slotFailed) {
            targetProgress[String(i)] = { status: 'done', progress: 100, stage: 'done', message: containerName }
          } else {
            targetProgress[String(i)] = { status: 'running', progress: Math.round(((j + 1) / Math.max(form.count, 1)) * 100), stage: 'creating', message: containerName }
          }
          syncCreateProgress()
          // v2：81 create 返回后 mytsdk 的 list 视图有同步延迟（且容器 state 迁移
          // created→running 有窗口）——立即查可能拿到旧列表且无后续，表现为「一直
          // 开机中」要手动刷新。对齐壳子（创建完成回调里显式拉列表）的语义：
          // 成功路径也补 3s/8s 两次重查，确保新容器必现。
          if (isV2) {
            setTimeout(() => { AndroidListService.NotifyAndroidsChanged([deviceId]).catch(() => {}) }, 3000)
            setTimeout(() => { AndroidListService.NotifyAndroidsChanged([deviceId]).catch(() => {}) }, 8000)
          }
          } catch (instErr) {
            // 取消：交由外层 finally 统一置 canceled（保留已累积明细）
            if (ac.signal.aborted) return
            slotFailed = true
            recordFailed(i, slot, containerName, instErr)
            AndroidListService.NotifyAndroidsChanged([deviceId]).catch(() => {})
          }
        }
      }
      if (ac.signal.aborted) return
      onCreated()
      // 整批完成后立即触发截图轮询，加速新容器截图展示（列表此时已刷新）
      ScreenshotService.TriggerNow().catch(() => {})
      const finalCompleted = Math.max(totalInstances - failedTargets.length, 0)
      const hasFailed = failedTargets.length > 0
      updateTask(taskId, {
        status: hasFailed ? 'failed' : 'completed',
        progress: 100,
        completed: finalCompleted,
        failed: failedTargets.length,
        targetProgress: { ...targetProgress },
        deviceProgress: {
          [deviceId]: {
            total: totalInstances,
            completed: finalCompleted,
            failed: failedTargets.length,
            currentProgress: 100,
            stage: hasFailed ? 'failed' : 'done',
          },
        },
        ...(hasFailed ? { error: failedTargets[0]?.error || '' } : {}),
        endTime: Date.now(),
      })
    } catch (err) {
      if (ac.signal.aborted) return  // 取消：由 finally 统一置 canceled
      form.setError(getErrorMessage(err))
      updateTask(taskId, { status: 'failed', error: getErrorMessage(err), endTime: Date.now() })
      // v2 兜底：81 create 同步等待分钟级（首建拉镜像），请求超时/失败时容器可能
      // 已实际建出——延迟刷新容器列表，避免「创建成功但列表没反应」的观感
      if (isV2) {
        setTimeout(() => { AndroidListService.NotifyAndroidsChanged([deviceId]).catch(() => {}) }, 5000)
        setTimeout(() => { AndroidListService.NotifyAndroidsChanged([deviceId]).catch(() => {}) }, 20000)
      }
    } finally {
      // 取消（静默 return 或抛错进 catch）：统一置 canceled，避免卡在 running 或误显 completed
      if (ac.signal.aborted) updateTask(taskId, { status: 'canceled', endTime: Date.now() })
      unregisterTaskAbort(taskId)
      offUploadProgress(); offUploadComplete()
      form.setCreating(false); form.setCreateStep(''); form.setCreateProgress(-1); form.setCreateProgressText('')
      form.abortRef.current = null
    }
    }, 0)
  }

  const handleCreate = () => {
    if (!imageUrl || form.selectedSlots.length === 0 || !derived.resolvedDns) return
    const warningSlot = form.selectedSlots.find(s => needSlotConfirm(derived.expiryMap.get(s)?.state))
    if (warningSlot !== undefined) {
      const state = derived.expiryMap.get(warningSlot)?.state
      form.setSlotConfirm({ message: slotWarningMessage(state), onConfirm: () => { form.setSlotConfirm(null); doCreate() }, expired: state === 2 })
      return
    }
    // v2 付费镜像配额校验（壳子 v2.html 同语义）：选付费镜像（type=1）时可用
    // 授权坑位须覆盖本次创建数，不足弹确认提示并中止（校验是异步的，走 async 分支）
    if (isV2 && isProImage) {
      void checkProQuotaThenCreate()
      return
    }
    doCreate()
  }

  // v2 付费镜像配额校验：可用坑位 = QuerySlotInfo(state<=1) 减去该主机已被容器
  // 占用的坑位数（androidsBySlot 有条目的 indexNum）。不足弹坑位确认框（复用
  // SlotConfirmDialog 交互，壳子文案），确认不继续（授权页购买后重试）。
  const checkProQuotaThenCreate = async () => {
    try {
      const results = await SlotService.QuerySlotInfo([deviceId]) as { slots?: { state: number }[] }[]
      const available = (results?.[0]?.slots || []).filter(s => s.state <= 1).length
      const occupied = derived.androidsBySlot.size
      if (available - occupied < form.selectedSlots.length * form.count) {
        form.setSlotConfirm({ message: t('host:create.proQuotaInsufficient'), onConfirm: () => form.setSlotConfirm(null) })
        return
      }
    } catch { /* 配额查询失败不拦创建：真机在网关不可达等场景不应被前端卡死 */ }
    doCreate()
  }

  const cancelCreate = () => {
    form.abortRef.current?.abort()
    form.abortRef.current = null
    form.setCreating(false); form.setCreateStep(''); form.setCreateProgress(-1); form.setCreateProgressText('')
  }

  // 关闭弹窗：表单可提交（canCreate，坑位已选且基础校验通过）时也写记忆——
  // 「配置好没点创建就关」的用户预期同样是下次恢复；与提交同语义（以最后一次
  // 动作为准），写记忆本身无副作用。正在创建中关闭（cancelCreate 已中止）不写
  // ——记忆已在提交点写过，快照一致。
  const handleClose = () => {
    cancelCreate()
    if (derived.canCreate) saveMemory()
    onClose()
  }

  return { handleCreate, cancelCreate, handleClose, canCreate: derived.canCreate }
}
