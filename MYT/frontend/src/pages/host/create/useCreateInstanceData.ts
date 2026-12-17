import { useEffect } from 'react'
import { useTranslation } from 'react-i18next'
import * as MirrorService from '../../../../bindings/github.com/moyunteng/myt/services/mirrorimg/mirrorservicewrapper'
import * as ImageService from '../../../../bindings/github.com/moyunteng/myt/services/mirrorimg/imageservicewrapper'
import * as SlotService from '../../../../bindings/github.com/moyunteng/myt/services/paymentauth/slotservicewrapper'
import * as PhoneModelService from '../../../../bindings/github.com/moyunteng/myt/services/phonemodel/phonemodelservice'
import * as V2Service from '../../../../bindings/github.com/moyunteng/myt/services/v2hostsvc/v2servicewrapper'
import { deviceFetch } from './lib/deviceApi'
import { cast } from '../../../utils/screencast/cast'
import { useDeployMode } from '../../../hooks/ui/useDeployMode'
import type { FormState } from './useCreateInstanceForm'
import type { AndroidInfo, SlotInfo, PhoneModel, CountryCode, SavedMirror, MirrorItem } from '../../../types/index'
import type { PrivateNic, VpcGroup } from './lib/networkTypes'

/** 创建弹窗数据加载 hook：镜像/机型/本地机型/桥接网段/VPC 分组并行拉取，失败进 loadErrors。 */
export function useCreateInstanceData(form: FormState, deviceIP: string, deviceID: string, realIP?: string) {
  const { t } = useTranslation()
  const { mode } = useDeployMode()
  const isV2 = mode === 'v2'
  // 根据创建类型加载对应镜像（模拟器/容器严格区分）
  useEffect(() => {
    if (isV2) {
      // v2 回显：容器列表（已创建云机占用坑位）走 81 通道；坑位总数与壳子同款
      // 固定规则（P1=24 / 其它=12，GetSlotCount 纯本地前缀判断），不做推算——
      // 早期按容器推导（max(8, maxIdx+1)）会让已有容器的设备看起来只有 8 个坑位。
      // 镜像列表与壳子同源同口径：云端 get_mirror_list 全量（GetCachedMirrors），
      // 不做 _v3 容器预过滤/模拟器拆分——过滤只在前端派生层做 type+机型两层
      // （对齐壳子 initMirrorListOption，v2.html:666-684）
      let cancelled = false
      ;(async () => {
        try {
          const list = await V2Service.ListAndroidsForDevice(deviceID, realIP || deviceIP)
          const androids = (list ?? []) as unknown as AndroidInfo[]
          if (cancelled) return
          form.setAndroids(androids)
        } catch { if (cancelled) return; form.setAndroids([]) }
        try {
          const c = await SlotService.GetSlotCount(deviceID) as number
          if (!cancelled) form.setSlotCountFallback(c || 12)
        } catch { if (!cancelled) form.setSlotCountFallback(12) }
      })()
      ;(async () => {
        try {
          const m = await MirrorService.GetCachedMirrors()
          if (!cancelled) form.setMirrors(m as MirrorItem[])
        } catch { if (!cancelled) form.setMirrors([]) }
      })()
      return () => { cancelled = true }
    }
    let cancelled = false
    const loadMirrors = async () => {
      try {
        if (form.createType === 'container') {
          const m = await MirrorService.GetCachedContainerMirrors()
          if (!cancelled) form.setMirrors(m as MirrorItem[])
        } else {
          const m = await MirrorService.GetCachedEmulatorMirrors()
          if (!cancelled) form.setMirrors(m as MirrorItem[])
        }
      } catch { if (!cancelled) form.setMirrors([]) }
    }
    loadMirrors()
    return () => { cancelled = true }
  }, [form.createType, isV2, deviceIP])

  useEffect(() => {
    // v2：坑位数据走 SlotService（本地缓存），8000 专属数据（容器列表/机型/
    // 国家/网卡/VPC）全部不适用——deviceFetch 经翻译层会报不支持，直接跳过
    if (isV2) return
    let cancelled = false
    const loadData = async () => {
      const errs: string[] = []
      try {
        const c = await SlotService.GetSlotCount(deviceID) as number
        if (!cancelled && c) form.setSlotCountFallback(c)
      } catch { errs.push(t('host:create.errSlotInfo')) }

      try {
        const s = await ImageService.GetSavedMirrors()
        if (!cancelled) form.setSavedMirrors(cast<SavedMirror[]>(s))
      } catch { errs.push(t('host:create.errLocalImage')) }

      try {
        const a = await deviceFetch(deviceIP, '/android')
        if (!cancelled) form.setAndroids(cast<AndroidInfo[]>(Array.isArray(a) ? a : (a?.list ?? [])))
      } catch { errs.push(t('host:create.errAndroidList')) }

      try {
        const result = await SlotService.QuerySlotInfo([deviceID]) as { slots: SlotInfo[] }[]
        if (!cancelled && result?.[0]?.slots) form.setSlotInfos(result[0].slots || [])
      } catch { /* slotExpiry 非关键 */ }

      try {
        const nic = await deviceFetch(deviceIP, '/macvlan')
        if (!cancelled) {
          const parseNic = (raw: Record<string, unknown>) => {
            if (!raw || typeof raw !== 'object') return { gw: '', subnet: '' }
            const config = (raw.IPAM as Record<string, unknown>)?.Config as Record<string, string>[] | undefined
            if (config?.[0]) return { gw: config[0].Gateway || '', subnet: config[0].Subnet || '' }
            return { gw: (raw.gw || raw.gateway) as string || '', subnet: raw.subnet as string || '' }
          }
          const info = nic as Record<string, unknown>
          if (info.macVlan) {
            const p = parseNic(info.macVlan as Record<string, unknown>)
            if (p.gw) form.setMacVlanGw(p.gw)
            if (p.subnet) form.setMacVlanSubnet(p.subnet)
          } else if (info.netWork_eth0) {
            const p = parseNic(info.netWork_eth0 as Record<string, unknown>)
            if (p.gw) form.setMacVlanGw(p.gw)
            if (p.subnet) form.setMacVlanSubnet(p.subnet)
          }
        }
      } catch (e) { console.warn('[CreateInstance] 加载设备 macvlan 信息失败，表单将留空待手动填写', e) } finally { if (!cancelled) form.setMacvlanLoaded(true) }
      if (!cancelled && errs.length > 0) form.setLoadErrors(prev => Array.from(new Set([...prev, ...errs])))
    }
    loadData()
    return () => { cancelled = true }
  }, [deviceIP, deviceID, isV2])

  // 模拟器专属数据（机型/国家/本地机型）：用户切换 createType='simulator' 时独立按需加载
  useEffect(() => {
    if (isV2 || form.createType !== 'simulator') return
    let cancelled = false
    const loadSimulatorData = async () => {
      const errs: string[] = []
      try {
        const m = await deviceFetch(deviceIP, '/android/phoneModel?page=0')
        const list = Array.isArray(m) ? m : (m?.list ?? [])
        if (!cancelled) form.setPhoneModels(cast<PhoneModel[]>(list))
      } catch { errs.push(t('host:create.errModelList')) }

      try {
        const c = await deviceFetch(deviceIP, '/android/countryCode?page=0')
        const list = Array.isArray(c) ? c : (c?.list ?? [])
        if (!cancelled) form.setCountryCodes(cast<CountryCode[]>(list))
      } catch { errs.push(t('host:create.errCountryCode')) }

      try {
        const names = await PhoneModelService.GetLocalModelNames() as string[]
        if (!cancelled && Array.isArray(names)) form.setLocalModelNames(names)
      } catch { errs.push(t('host:create.errLocalModel')) }

      if (!cancelled && errs.length > 0) form.setLoadErrors(prev => Array.from(new Set([...prev, ...errs])))
    }
    loadSimulatorData()
    return () => { cancelled = true }
  }, [deviceIP, isV2, form.createType])

  // 私有网卡列表：模拟器/容器都加载（设备端 V1 /android 也支持 mytBridgeName）；
  // VPC 分组仍容器专属（V2 接口体系）
  useEffect(() => {
    if (isV2) return // v2：网卡/VPC 数据源不存在（8000 特有），创建表单也不展示
    if (form.createType !== 'container' && form.createType !== 'simulator') return
    let cancelled = false
    const loadContainerNetwork = async () => {
      const errs: string[] = []
      try {
        const raw = await deviceFetch(deviceIP, '/mytBridge')
        const list = Array.isArray(raw) ? raw : (raw?.list ?? [])
        if (!cancelled) form.setPrivateNics(cast<PrivateNic[]>(list))
      } catch { errs.push(t('host:create.errPrivateNic')) }

      if (form.createType === 'container') {
        try {
          const raw = await deviceFetch(deviceIP, '/mytVpc/group')
          const list = Array.isArray(raw) ? raw : (raw?.list ?? [])
          if (!cancelled) form.setVpcGroups(cast<VpcGroup[]>(list))
        } catch { errs.push(t('host:create.errVpcNetwork')) }
      }

      if (!cancelled && errs.length > 0) {
        form.setLoadErrors(prev => Array.from(new Set([...prev, ...errs])))
      }
    }
    loadContainerNetwork()
    return () => { cancelled = true }
  }, [deviceIP, form.createType, isV2])
}
