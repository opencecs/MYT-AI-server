import { useEffect, useRef } from 'react'
import { getFormMemory, type CreateFormMemory } from '../../../../hooks/slots/useSlotMemory'
import { normalizeResolution } from './CreateInstanceConstants'
import { isValidBridgeIp } from './bridgeIp'
import type { FormState } from '../useCreateInstanceForm'
import type { DisplayMirror } from './CreateInstanceConstants'
import type { PhoneModel } from '../../../../types/index'

/**
 * 表单记忆回填（非坑位字段）。坑位回填在 useCreateInstanceDerived 的坑位 effect
 * 中处理（defaultSlot 优先于记忆坑位）；本 hook 负责其余字段的统一回填。
 *
 * 两拍设计：
 * - 第一拍（弹窗打开/设备切换后同步执行）：回填不依赖异步数据源的字段。
 *   restoreKeyRef 保证每个设备只执行一次——后续数据异步加载引起的重渲染
 *   不会重触发，用户手动改动不会被覆盖。
 * - 第二拍（数据源就绪后）：selectedImage 等 displayMirrors 加载完成且包含
 *   记忆值才回填（androidVersion 变化会触发清空 selectedImage 的 effect，
 *   回填必须在其后）；selectedModelId 等 filteredModels 加载且含记忆值；
 *   selectedLocalModel 等 localModelNames 加载。各拍命中或列表加载完成后
 *   即解除 pending，之后的用户改动不再受影响。macVlanIp 同为第二拍：
 *   等设备网段（bridgeRange）就绪后校验记忆值在新网段内才回填；
 *   /macvlan 拉取结束（macvlanLoaded）但网段仍空时放弃回填（IP 留空手动填）。
 *
 * 跨设备有效性：记忆值来自「上一次成功创建的设备」，换设备打开弹窗时
 * 网络类字段（vpc/私有网卡）的候选列表是设备派生的，记忆值不在当前设备
 * 列表内一律不回填（第二拍等待列表加载后校验）。resolution 按当前 Tab
 * 可选项校正（v2 下 'model' 不可选，会被重置为默认 720P）——处理跨 Tab/
 * 跨部署模式（v2 记了 container + 'model'，v3 打开需校正）的双向污染。
 */
export function useFormMemoryRestore(
  form: FormState,
  deviceIP: string,
  isV2: boolean,
  slotMemoryEnabled: boolean,
  displayMirrors: DisplayMirror[],
  filteredModels: PhoneModel[],
) {
  const restoreKeyRef = useRef<string | null>(null)
  const memoryRef = useRef<CreateFormMemory | null>(null)
  const imagePendingRef = useRef(false)
  const modelPendingRef = useRef(false)
  const localModelPendingRef = useRef(false)
  const networkPendingRef = useRef(false)
  const bridgeIpPendingRef = useRef(false)

  // 第一拍：同步回填
  useEffect(() => {
    if (!slotMemoryEnabled || restoreKeyRef.current === deviceIP) return
    restoreKeyRef.current = deviceIP
    const memory = getFormMemory()
    if (!memory) return
    memoryRef.current = memory
    // v2 弹窗强制 container（CreateInstanceModal 的 effect），跳过 createType 回填
    if (!isV2 && memory.createType !== form.createType) form.setCreateType(memory.createType)
    // 回填创建类型后按「记忆的 Tab」校正 resolution（memory.createType 与
    // resolution 来自同一次成功创建，状态自洽）；v2 跳过 createType 时以
    // container 为准校正（'model' 在容器不可选，跨模式记忆会被重置为 720P）。
    form.setResolution(memory.resolution === 'model' && memory.createType === 'simulator' && !isV2
      ? memory.resolution
      : normalizeResolution(isV2 ? 'container' : memory.createType, memory.resolution))
    // count 按当前设备坑位数钳制（记忆来自其它设备时可能超出 max 输入上限）
    if (memory.count > 0) {
      form.setCount(Math.min(Math.max(1, memory.count), Math.max(form.slotCountFallback, 1)))
    }
    // 类型专属字段按记忆的 createType 门控回填：机型选择区（modelKind/
    // selectedModelId/selectedLocalModel）仅模拟器有意义；网络体系（vpc/
    // 网卡）容器专属 UI 但模拟器同样消费（见 createSteps 两个 body）。
    // 与 createType/resolution 的校正模式对齐：记忆的 Tab 与字段状态自洽，
    // 跨 Tab 记忆不回填专属字段。
    form.setCustomResolution(memory.customResolution)
    form.setAndroidVersion(memory.androidVersion)
    form.setCustomImageUrl(memory.customImageUrl)
    if (memory.createType === 'simulator' && !isV2) {
      form.setModelKind(memory.modelKind)
    }
    form.setSelectedCountry(memory.selectedCountry)
    form.setDnsType(memory.dnsType)
    form.setCustomDns(memory.customDns)
    form.setSandboxSize(memory.sandboxSize)
    form.setSandboxMode(memory.sandboxMode)
    form.setEnableMagisk(memory.enableMagisk)
    form.setEnableGMS(memory.enableGMS)
    form.setEnforce(memory.enforce)
    form.setRandomFile(memory.randomFile)
    form.setKeepIdentity(memory.keepIdentity)
    form.setKeepMac(memory.keepMac)
    form.setCompatMode(memory.compatMode)
    // v2 弹窗无网络字段 UI（enableBridge/networkCardType 不可见不可改），
    // 跳过回填以保持 v2 初始默认值——否则旧记忆 enableBridge=true 会触发
    // 提交时的桥接 IP 校验，而用户在 v2 下无 UI 可填写，必然卡死
    if (!isV2) {
      form.setEnableBridge(memory.enableBridge)
      // 桥接 IP 不能直接回填：设备端网段（bridgeRange）异步加载，且可能已被
      // VPC 页改网卡等操作变更——记忆值属于旧网段时回填会与 placeholder/
      // 网关提示矛盾（值旧提示新）。转第二拍等 bridgeRange 就绪后校验。
      if (memory.enableBridge && memory.macVlanIp) bridgeIpPendingRef.current = true
      form.setNetworkCardType(memory.networkCardType)
    }
    imagePendingRef.current = !!memory.selectedImage
    // selectedModelId/selectedLocalModel 仅模拟器消费（容器 POST /androidV2 无
    // 此字段）——容器记忆不回填，防 selectedLocalModel='__random__' 幽灵值
    // 残留到容器分支触发「未找到本地机型文件: __random__」
    modelPendingRef.current = !!(memory.createType === 'simulator' && !isV2
      && memory.selectedModelId && memory.selectedModelId !== 'random')
    localModelPendingRef.current = !!(memory.createType === 'simulator' && !isV2
      && memory.selectedLocalModel)
    networkPendingRef.current = !!(memory.vpcGroupId || memory.mytBridgeName)
    // 依赖仅 deviceIP/开关/v2：form 字段变化不重触发（restoredRef 语义）
  }, [deviceIP, slotMemoryEnabled, isV2])

  // 第二拍：selectedImage（含 '__custom__' 配套 customImageUrl，第一拍已写入地址）
  useEffect(() => {
    if (!imagePendingRef.current) return
    const memory = memoryRef.current
    if (!memory?.selectedImage) { imagePendingRef.current = false; return }
    // 用户已手动选过镜像（默认 '' 被默认选中 effect 或用户改动覆盖）：放弃回填
    if (form.selectedImage !== '' && form.selectedImage !== memory.selectedImage) {
      imagePendingRef.current = false
      return
    }
    if (memory.selectedImage === '__custom__') {
      form.setSelectedImage('__custom__')
      form.setCustomImageUrl(memory.customImageUrl)
      imagePendingRef.current = false
      return
    }
    if (displayMirrors.length > 0) {
      // 列表已加载但不含记忆镜像：放弃回填，走默认选中逻辑
      if (displayMirrors.some(m => m.url === memory.selectedImage)) {
        form.setSelectedImage(memory.selectedImage)
      }
      imagePendingRef.current = false
    }
  }, [displayMirrors, form.selectedImage])

  // 第二拍：selectedModelId（等机型列表加载且包含记忆值）
  useEffect(() => {
    if (!modelPendingRef.current) return
    const memory = memoryRef.current
    if (!memory?.selectedModelId || memory.selectedModelId === 'random') {
      modelPendingRef.current = false
      return
    }
    if (form.selectedModelId !== 'random' && form.selectedModelId !== memory.selectedModelId) {
      modelPendingRef.current = false
      return
    }
    if (filteredModels.length > 0) {
      if (filteredModels.some(m => m.id === memory.selectedModelId)) {
        form.setSelectedModelId(memory.selectedModelId)
      }
      modelPendingRef.current = false
    }
  }, [filteredModels, form.selectedModelId])

  // 第二拍：selectedLocalModel（等本地机型列表加载；'__random__' 是固定哨兵，
  // 不属于真实列表项，直接回填）
  useEffect(() => {
    if (!localModelPendingRef.current) return
    const memory = memoryRef.current
    if (!memory?.selectedLocalModel) { localModelPendingRef.current = false; return }
    if (form.selectedLocalModel && form.selectedLocalModel !== memory.selectedLocalModel) {
      localModelPendingRef.current = false
      return
    }
    if (memory.selectedLocalModel === '__random__') {
      form.setSelectedLocalModel('__random__')
      localModelPendingRef.current = false
      return
    }
    if (form.localModelNames.length > 0) {
      if (form.localModelNames.includes(memory.selectedLocalModel)) {
        form.setSelectedLocalModel(memory.selectedLocalModel)
      }
      localModelPendingRef.current = false
    }
  }, [form.localModelNames, form.selectedLocalModel])

  // 第二拍：vpc 分组 / 私有网卡（设备派生列表，等数据加载且含记忆值才回填；
  // 列表已加载但不含记忆值：放弃回填——换设备打开时记忆的组/网卡属于旧设备）
  useEffect(() => {
    if (!networkPendingRef.current) return
    const memory = memoryRef.current
    if (!memory) { networkPendingRef.current = false; return }
    if (memory.vpcGroupId && form.vpcGroups.length > 0) {
      if (form.vpcGroups.some(g => String(g.id) === memory.vpcGroupId)) {
        form.setVpcGroupId(memory.vpcGroupId)
        // 节点在选定分组内校验：'random' 模式或节点属于该分组才回填
        if (memory.vpcSelectMode === 'random') {
          form.setVpcSelectMode('random')
        } else if (memory.vpcNodeId) {
          const group = form.vpcGroups.find(g => String(g.id) === memory.vpcGroupId)
          if (group?.vpcs?.list?.some(n => String(n.id) === memory.vpcNodeId)) {
            form.setVpcNodeId(memory.vpcNodeId)
            form.setVpcSelectMode('specified')
          }
        }
      }
    }
    if (memory.mytBridgeName && form.privateNics.length > 0) {
      // 用户已手动选过网卡（默认 '' 被改动）：放弃回填，对齐镜像/机型守卫模式
      if (form.mytBridgeName && form.mytBridgeName !== memory.mytBridgeName) return
      if (form.privateNics.some(n => n.name === memory.mytBridgeName)) {
        form.setMytBridgeName(memory.mytBridgeName)
      }
    }
    // vpc 与 bridge 各自列表就绪即解除对应校验；两者都处理完（或列表为空
    // 已放弃）后整体解除 pending——任一列表加载失败（loadErrors）时保持
    // 不回填，与镜像/机型同语义
    if (form.vpcGroups.length > 0 && form.privateNics.length > 0) {
      networkPendingRef.current = false
    }
  }, [form.vpcGroups, form.privateNics])

  // 第二拍：桥接 IP（等 bridgeRange 就绪后校验记忆值是否在新网段内；
  // 不在则不回填——VPC 页改网卡后设备网段已变，旧 IP 与新网段提示矛盾）。
  // 放弃条件：/macvlan 拉取已结束（macvlanLoaded，成功或失败都置位）但
  // bridgeRange 仍为空——设备端无 macvlan 数据或拉取失败，网段不会再来了，
  // 死等会永久 pending；此时放弃回填，IP 留空由用户手动填写。
  useEffect(() => {
    if (!bridgeIpPendingRef.current) return
    const memory = memoryRef.current
    if (!memory?.macVlanIp) { bridgeIpPendingRef.current = false; return }
    // 用户已手动输入过（默认 '' 被改动且非记忆值）：放弃回填
    if (form.macVlanIp && form.macVlanIp !== memory.macVlanIp) {
      bridgeIpPendingRef.current = false
      return
    }
    if (form.bridgeRange) {
      // 网段就绪：记忆值在范围内才回填，否则清空（放弃）
      if (isValidBridgeIp(memory.macVlanIp, form.bridgeRange)) {
        form.setMacVlanIp(memory.macVlanIp)
      }
      bridgeIpPendingRef.current = false
    } else if (form.macvlanLoaded) {
      // 网段确认不可得：放弃回填（保持 IP 空，placeholder 提示可手动填写）
      bridgeIpPendingRef.current = false
    }
  }, [form.bridgeRange, form.macVlanIp, form.macvlanLoaded])
}
