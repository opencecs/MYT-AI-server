import { useState, useEffect, memo, useRef } from 'react'
import { useTranslation } from 'react-i18next'
import * as PaymentService from '../../../bindings/github.com/moyunteng/myt/services/paymentauth/paymentservicewrapper'
import * as DiscoverService from '../../../bindings/github.com/moyunteng/myt/services/discover/discoverservicewrapper'
import { DeviceState } from '../../types/index'
import { BindInfo, SlotExpireInfo, DeviceSlotInfo } from './types'
import { PackageModal } from './order/PackageModal'
import { HostLicenseCard } from './license/HostLicenseCard'
import { getErrorMessage } from '../../utils/ui/error'
import { useAuth } from '../../hooks/useAuth'
import { usePaymentOrder } from './order/usePaymentOrder'
import { PaymentHeader } from './order/PaymentHeader'
import { RenewBar } from './order/RenewBar'
import { OrdersModal } from './order/OrdersModal'
import { Lock } from 'lucide-react'

// 切回 tab 时静默补拉的节流窗口：短时间内反复进出视口不重复打点授权 API
const SILENT_REFRESH_MIN_MS = 30_000

// 共用纯函数：设置某设备的选中坑位集合（indices=null/空 表示清空该设备），
// 返回新 Map、不改原 Map。toggleSlot / 套餐弹窗移除 / 设备级与页面级全选共用。
function setDeviceSlots(
  map: Map<string, Set<number>>, deviceID: string, indices: number[] | null,
): Map<string, Set<number>> {
  const next = new Map(map)
  if (!indices || indices.length === 0) {
    next.delete(deviceID)
  } else {
    next.set(deviceID, new Set(indices))
  }
  return next
}

/** 授权（支付）页：登录态 + 主机授权卡 + 套餐/订单入口。 */
function PaymentPage() {
  const { t } = useTranslation()
  const [loading, setLoading] = useState(false)
  const [error, setError] = useState('')

  const { loggedIn } = useAuth()

  const [devices, setDevices] = useState<DeviceState[]>([])
  const [bindStatuses, setBindStatuses] = useState<Map<string, number>>(new Map())
  // bindLoadedRef：是否已完成过一次「读缓存 / 查云端」的尝试。
  // 用 ref 而非 state：只有节流判断要用，且 loadDeviceData 会被
  // IntersectionObserver 的旧闭包持有，state 会读到过期值。
  const bindLoadedRef = useRef(false)
  const apiInFlightRef = useRef(false)
  const lastApiAtRef = useRef(0)
  const [slotExpireData, setSlotExpireData] = useState<Map<string, SlotExpireInfo[]>>(new Map())
  const [selectedSlots, setSelectedSlots] = useState<Map<string, Set<number>>>(new Map())
  const [search, setSearch] = useState('')
  // 订单记录弹窗开关（订单管理入口在 PaymentHeader 右上）
  const [showOrders, setShowOrders] = useState(false)
  // 续费天数选择（底栏 RenewBar 下拉与套餐弹窗共用；空=未选，渲染时回落 packages[0]）
  const [selectedPkgId, setSelectedPkgId] = useState('')
  const pageRef = useRef<HTMLDivElement>(null)

  const filteredDevices = search.trim()
    ? devices.filter(d => d.device_id.toLowerCase().includes(search.toLowerCase()) || d.ip.includes(search.trim()))
    : devices

  const totalSelectedCount = Array.from(selectedSlots.values()).reduce((sum, s) => sum + s.size, 0)

  const {
    packages, loadPackages, showPackageModal, setShowPackageModal,
    payMethod, setPayMethod, orderInfo, polling, payState, modalError, resetPayState,
    handleRenew, handleBuy, resetOrder,
  } = usePaymentOrder({
    selectedSlots, totalSelectedCount, setLoading, setError,
    onPaymentSuccess: () => { setSelectedSlots(new Map()); loadDeviceData() },
  })

  // 底栏合计实算：所选套餐单价 × 选中台数（天数在底栏选，弹窗内不再重复选）。
  // selectedPkgId 未选时回落第一个套餐（RenewBar 下拉初值同口径）。
  const selectedPkg = packages.find(p => p.id === selectedPkgId) ?? packages[0] ?? null
  const total = selectedPkg && Number.isFinite(parseFloat(selectedPkg.price))
    ? (parseFloat(selectedPkg.price) * totalSelectedCount).toFixed(2)
    : '0.00'

  useEffect(() => {
    if (loggedIn) {
      loadDeviceData()
      // 底栏 RenewBar 天数下拉常驻，套餐需进页预拉（此前只在点「确认续费」时拉，
      // 进页后下拉空白）。失败静默但重试一次（1.5s）：进页时 Go 侧 token 可能尚未
      // 就绪（ensureToken 自动登录有网络延迟，ErrNotLoggedIn 竞态），只拉一次失败
      // 就会一直空到手动点续费；仍失败再静默（点续费时会再拉并报错）。
      loadPackages().catch(() => { setTimeout(() => { loadPackages().catch(() => {}) }, 1500) })
    } else {
      resetOrder()
      setDevices([]); setBindStatuses(new Map()); setSlotExpireData(new Map()); setSelectedSlots(new Map()); setError('')
      bindLoadedRef.current = false
    }
  }, [loggedIn])

  useEffect(() => {
    if (!loggedIn) return
    // 不订阅 devicelist:updated（用户决策 2026-09-04：授权页不靠事件驱动）——
    // 数据获取只在：进页时读 Go 缓存 + 手动刷新按钮调 API + 支付成功后重查。
    // 存量数据的新鲜度由 Go 侧 30 分钟定时任务维护（落到 config 缓存）。
    const el = pageRef.current
    if (!el) return
    const io = new IntersectionObserver(entries => {
      if (!entries.some(e => e.isIntersecting)) return
      loadFromCache()
      // 切回 tab：缓存只用于「先显示」，绑定状态再后台静默补拉一次——
      // 缓存里 bind_status 可能因 omitempty 缺字段/过期而显示不准，
      // 只读缓存会让用户永久停在错误状态（必须刷新按钮才恢复）。
      loadDeviceData(true)
    })
    io.observe(el)
    return () => { io.disconnect() }
  }, [loggedIn])

  // 从 Go 缓存读取（零外网请求）：bind_status 在设备列表里，到期在 GetSlotExpiry。
  // 定时任务与添加设备查询都会更新这两处缓存，进 tab 时读即为最新。
  // 关键：缓存里 bind_status 缺失（omitempty 的 0 值不落盘）不代表「未绑定」，
  // 这类条目一律跳过，且绝不覆盖内存里已有的有效值。
  const loadFromCache = async () => {
    try {
      const list = await DiscoverService.GetDeviceList() as DeviceState[]
      const online = list.filter(d => d.state === 0)
      setDevices(online)
      const cached = new Map<string, number>()
      for (const d of online) {
        if (typeof d.bind_status === 'number') cached.set(d.device_id, d.bind_status)
      }
      if (cached.size > 0) {
        setBindStatuses(prev => {
          const next = new Map(prev)
          cached.forEach((v, k) => next.set(k, v))
          return next
        })
        bindLoadedRef.current = true
      }
      const m = await DiscoverService.GetSlotExpiry() as Record<string, { index: number; expire_time: string; state: number }[]>
      if (m) {
        const expireMap = new Map<string, SlotExpireInfo[]>()
        for (const [deviceId, slots] of Object.entries(m)) {
          if (!slots) continue
          expireMap.set(deviceId, slots.map(s => ({
            slot_index: s.index, expire_ts: s.expire_time, state: s.state,
          })))
        }
        setSlotExpireData(expireMap)
      }
    } catch { /* 缓存读取失败保持现有显示 */ }
  }

  // silent=true：切回 tab 的后台补拉——不动 loading、不清空已有数据、不覆盖错误提示；
  // 带 in-flight 守卫 + 30s 时间窗，避免反复进出视口重复打点授权 API。
  const loadDeviceData = async (silent = false) => {
    if (silent) {
      if (apiInFlightRef.current) return
      // 已有数据：30s 时间窗内不重复打点；尚无任何绑定数据（首次失败/冷启动）时放宽到 5s，
      // 让切回 tab 能尽快自愈，但不至于每次进出视口都发请求。
      const minGap = bindLoadedRef.current ? SILENT_REFRESH_MIN_MS : 5_000
      if (Date.now() - lastApiAtRef.current < minGap) return
    }
    apiInFlightRef.current = true
    lastApiAtRef.current = Date.now()
    if (!silent) { setLoading(true); setError('') }
    try {
      const devices = await DiscoverService.GetDeviceList() as DeviceState[]
      const online = devices.filter(d => d.state === 0)
      setDevices(online)
      if (online.length > 0) {
        const deviceIDs = online.map(d => d.device_id)
        const [bindResults, expireResults] = await Promise.all([
          PaymentService.GetDeviceBindStatus(deviceIDs) as Promise<BindInfo[]>,
          PaymentService.GetSlotExpireInfo(deviceIDs) as Promise<DeviceSlotInfo[]>,
        ])
        const bindMap = new Map<string, number>()
        bindResults?.forEach(b => bindMap.set(b.device_id, b.bind_status))
        setBindStatuses(bindMap)
        bindLoadedRef.current = true
        const expireMap = new Map<string, SlotExpireInfo[]>()
        expireResults?.forEach(d => expireMap.set(d.device_id, d.slots || []))
        setSlotExpireData(expireMap)
      }
    } catch (err) {
      if (!silent) setError(getErrorMessage(err))
    } finally {
      apiInFlightRef.current = false
      if (!silent) setLoading(false)
    }
  }

  const getSlotCount = (deviceID: string) => deviceID.charAt(0).toLowerCase() === 'p' ? 24 : 12

  const toggleSlot = (deviceID: string, slotIndex: number) => {
    const bindStatus = bindStatuses.get(deviceID)
    if (bindStatus !== 1) return
    const current = selectedSlots.get(deviceID) || new Set<number>()
    setSelectedSlots(setDeviceSlots(selectedSlots, deviceID,
      current.has(slotIndex) ? Array.from(current).filter(i => i !== slotIndex) : [...current, slotIndex]))
  }

  // 设备级全选/清空：已全选（size>=slotCount）→ 清空；否则全选 1..slotCount。
  // 仅对绑定到当前账号的设备生效（与 toggleSlot 同一门禁）。
  const toggleAllSlots = (deviceID: string, slotCount: number) => {
    if (bindStatuses.get(deviceID) !== 1) return
    const current = selectedSlots.get(deviceID)
    const all = Array.from({ length: slotCount }, (_, i) => i + 1)
    const indices = current && current.size >= slotCount ? null : all
    setSelectedSlots(setDeviceSlots(selectedSlots, deviceID, indices))
  }

  // 页面级全选/清空：对当前过滤结果中的已绑定设备生效。
  const togglePageAll = () => {
    const boundDevices = filteredDevices.filter(d => bindStatuses.get(d.device_id) === 1)
    if (boundDevices.length === 0) return
    const allSelected = boundDevices.every(d => {
      const s = selectedSlots.get(d.device_id)
      return s && s.size >= getSlotCount(d.device_id)
    })
    const next = new Map(selectedSlots)
    for (const d of boundDevices) {
      const deviceID = d.device_id
      const slotCount = getSlotCount(deviceID)
      if (allSelected) {
        next.delete(deviceID)
      } else {
        next.set(deviceID, new Set(Array.from({ length: slotCount }, (_, i) => i + 1)))
      }
    }
    setSelectedSlots(next)
  }

  // 绑定状态语义见 bindStatus.ts：undefined = 尚未拿到（查询中），不能当作未绑定渲染。

  // 未登录：空状态引导（登录入口在导航栏）
  if (!loggedIn) {
    return (
      <div className="h-full flex flex-col items-center justify-center bg-gray-50/50">
        <div className="w-16 h-16 rounded-2xl bg-gradient-to-br from-gray-100 to-gray-200 flex items-center justify-center mb-4 shadow-sm">
          <Lock size={28} className="text-gray-400" />
        </div>
        <p className="text-sm font-medium text-gray-500 mb-1">{t('payment:pleaseLoginTitle')}</p>
        <p className="text-xs text-gray-400 mb-2">{t('payment:pleaseLoginDesc')}</p>
        <p className="text-xs text-blue-400">{t('payment:loginFromNav')}</p>
      </div>
    )
  }

  return (
    <div ref={pageRef} className="h-full flex flex-col bg-gray-50/30">
      {/* 顶部说明区 + 已选统计条（订单管理入口在右上「订单记录」） */}
      <PaymentHeader search={search} onSearchChange={setSearch}
        selectedCount={totalSelectedCount} totalCount={filteredDevices.length}
        boundCount={filteredDevices.filter(d => bindStatuses.get(d.device_id) === 1).length}
        loading={loading} onSelectAll={togglePageAll} onClearAll={() => setSelectedSlots(new Map())}
        onRefresh={() => { loadDeviceData() }} onShowOrders={() => setShowOrders(true)} />

      {/* 设备分组卡片列表 */}
      <div className="flex-1 overflow-y-auto px-5 py-2">
        {loading && <div className="text-xs text-gray-400 mb-2">{t('status.loading')}</div>}
        {error && <div className="text-xs text-red-500 mb-3 bg-red-50 rounded-lg px-3 py-2">{error}</div>}

        <div className="space-y-2.5">
          {filteredDevices.map(device => (
            <HostLicenseCard key={device.device_id}
              device={device}
              slotCount={getSlotCount(device.device_id)}
              slots={slotExpireData.get(device.device_id)}
              bindStatus={bindStatuses.get(device.device_id)}
              selectedSlots={selectedSlots.get(device.device_id) || new Set<number>()}
              selectedCount={(selectedSlots.get(device.device_id)?.size) || 0}
              onToggleSlot={toggleSlot}
              onToggleAllSlots={toggleAllSlots} />
          ))}
        </div>

        {filteredDevices.length === 0 && !loading && (
          <div className="text-center text-gray-300 mt-12 text-sm">{t('empty.noOnlineDevices')}</div>
        )}
      </div>

      {/* 底部固定操作区：所选坑位数 + 天数下拉 + 合计实算 + 确认续费 */}
      <RenewBar count={totalSelectedCount} packages={packages}
        selectedPkgId={selectedPkgId || packages[0]?.id || ''} onPkgChange={setSelectedPkgId}
        total={total} loading={loading} onRenew={handleRenew} />

      {showPackageModal && (() => {
        const slotList: { deviceID: string; slotIndex: number }[] = []
        selectedSlots.forEach((slots, deviceID) => {
          Array.from(slots).sort((a, b) => a - b).forEach(slotIndex => {
            slotList.push({ deviceID, slotIndex })
          })
        })
        return (
          <PackageModal packages={packages} selectedSlots={slotList} payMethod={payMethod} loading={loading}
            onPayMethodChange={setPayMethod}
            // 底栏 RenewBar 已选天数 → 弹窗默认选中（外面选了什么进去就是什么，可改选）；
            // 合计实算（selectedPkg）与下单同一套餐，口径一致。
            initialPkgId={selectedPkgId || packages[0]?.id || ''}
            payState={payState} modalError={modalError}
            qrCode={orderInfo?.qrcode ?? ''} polling={polling}
            onResetPayState={resetPayState}
            // 弹窗关闭/成功落定统一走 resetOrder（清轮询+状态，清理纪律）
            onSettle={resetOrder}
            onBuy={handleBuy}
            onRemoveSlot={(idx: number) => {
              const item = slotList[idx]
              if (!item) return
              const current = selectedSlots.get(item.deviceID) || new Set<number>()
              setSelectedSlots(setDeviceSlots(selectedSlots, item.deviceID,
                Array.from(current).filter(i => i !== item.slotIndex)))
            }}
            onClose={() => setShowPackageModal(false)} />
        )
      })()}
          {showOrders && (<OrdersModal onClose={() => setShowOrders(false)} />)}
    </div>
  )
}

export default memo(PaymentPage)
