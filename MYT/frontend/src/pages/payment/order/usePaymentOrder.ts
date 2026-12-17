// 支付/订单相关状态与逻辑
import { useState, useRef } from 'react'
import { useTranslation } from 'react-i18next'
import * as PaymentService from '../../../../bindings/github.com/moyunteng/myt/services/paymentauth/paymentservicewrapper'
import { PackageItem, OrderInfo, PayMethod } from '../types'
import { getErrorMessage } from '../../../utils/ui/error'

interface UsePaymentOrderParams {
  selectedSlots: Map<string, Set<number>>
  totalSelectedCount: number
  setLoading: (v: boolean) => void
  setError: (v: string) => void
  onPaymentSuccess: () => void
}

/** 下单/支付状态轮询 hook：创建订单→二维码→轮询到账→回调刷新。 */
export function usePaymentOrder({ selectedSlots, totalSelectedCount, setLoading, setError, onPaymentSuccess }: UsePaymentOrderParams) {
  const { t } = useTranslation()
  const [packages, setPackages] = useState<PackageItem[]>([])
  const [showPackageModal, setShowPackageModal] = useState(false)
  const [payMethod, setPayMethod] = useState<PayMethod>('zfb')
  const [orderInfo, setOrderInfo] = useState<OrderInfo | null>(null)
  const [polling, setPolling] = useState(false)
  const pollingRef = useRef<ReturnType<typeof setInterval> | null>(null)
  // ===== 弹窗内支付状态机（2026-11-21 一体化改版：确认弹窗内直接完成支付） =====
  // idle=确认界面；qrcode=支付宝二维码+轮询中；success=支付成功；timeout=二维码过期；
  // scoreFailed=积分扣分失败（modalMsg 带原因）。qrcodeModal 已退役，QrCodeModal 不再渲染。
  const [payState, setPayState] = useState<'idle' | 'qrcode' | 'success' | 'timeout' | 'scoreFailed'>('idle')
  /** 弹窗内错误/提示信息（积分失败原因、下单失败原因；页面级 setError 不再承担弹窗内错误） */
  const [modalError, setModalError] = useState('')

  const pollPaymentStatus = (orderId: string) => {
    setPolling(true)
    let attempts = 0
    pollingRef.current = setInterval(async () => {
      attempts++
      try {
        const status = await PaymentService.QueryOrderStatus(orderId) as { state: number }
        if (status?.state === 2) {
          if (pollingRef.current) clearInterval(pollingRef.current)
          pollingRef.current = null
          setPolling(false)
          setOrderInfo(null)
          // 一体化改版：弹窗内翻 success（onPaymentSuccess 只刷数据，不再关弹窗）
          setPayState('success')
          onPaymentSuccess()
          return
        }
        // state=1 表示支付中，继续轮询；其他值也继续
      } catch (err) {
        console.error(`[payment] poll #${attempts} error:`, err)
        attempts--
      }
      // 超时上限：200 次有效轮询（约 10 分钟）——弹窗内翻 timeout（可重新发起）
      if (attempts >= 200) {
        if (pollingRef.current) clearInterval(pollingRef.current)
        pollingRef.current = null
        setPolling(false)
        setPayState('timeout')
      }
    }, 3000)
  }

  const handleRenew = async () => {
    if (totalSelectedCount === 0) return
    setLoading(true)
    setError('')
    try {
      await loadPackages()
      setShowPackageModal(true)
    } catch (err) {
      setError(getErrorMessage(err))
    } finally {
      setLoading(false)
    }
  }

  /**
   * 拉取套餐列表（落 packages state）。
   * 2026-11-21 修复：底栏 RenewBar 的「续费天数」下拉是**常驻**控件，但此前 packages
   * 只在点「确认续费」（handleRenew）时才拉取 → 进页后下拉无选项（显示为空）。
   * 提取为独立函数：进页（loggedIn）预拉一次供底栏下拉使用，点续费时复用同一次拉取
   * （弹窗展示与下单选项同源）。
   */
  const loadPackages = async () => {
    const pkgs = await PaymentService.GetPackages()
    setPackages(pkgs as PackageItem[])
  }

  const handleBuy = async (pkg: PackageItem) => {
    const rabbetObj: Record<string, string[]> = {}
    selectedSlots.forEach((slots, deviceID) => {
      rabbetObj[deviceID] = Array.from(slots).map(String)
    })
    const totalPrice = (parseFloat(pkg.price) * totalSelectedCount).toFixed(2)
    setLoading(true)
    setError('')
    setModalError('')
    try {
      if (payMethod === 'score') {
        // 积分支付：成功弹窗内翻 success；失败原因留弹窗（scoreFailed 态），不再关弹窗
        await PaymentService.ScoreExchangeTermTime(JSON.stringify(rabbetObj), pkg.id, totalPrice)
        setPayState('success')
        onPaymentSuccess()
      } else {
        // 支付宝/微信支付：不再关弹窗——orderInfo 留给 PackageModal 内渲染二维码
        const result = await PaymentService.CreateOrder(JSON.stringify(rabbetObj), pkg.id, pkg.price, payMethod)
        if (result?.qrcode) {
          const orderId = result.order_id ?? ''
          setOrderInfo({ orderId, qrcode: result.qrcode })
          setPayState('qrcode')
          pollPaymentStatus(orderId)
        } else {
          setModalError(result?.msg || result?.code ? t('payment:order.createFailed', { code: result?.code || '', msg: result?.msg || t('payment:order.noQrcode') }) : t('payment:order.noQrcodeRetry'))
        }
      }
    } catch (err) {
      // 积分失败原因显示在弹窗内（scoreFailed 态）；支付宝下单异常同样留弹窗
      if (payMethod === 'score') {
        setModalError(getErrorMessage(err))
        setPayState('scoreFailed')
      } else {
        setModalError(getErrorMessage(err))
      }
    } finally {
      setLoading(false)
    }
  }

  const resetOrder = () => {
    if (pollingRef.current) { clearInterval(pollingRef.current); pollingRef.current = null }
    // ⚠️ 不清 packages（2026-11-21 回归修复）：packages 是底栏 RenewBar 常驻下拉的数据源
    //（进页预拉，见 PaymentPage 的 loggedIn effect），本函数是 PackageModal 的统一关闭路径
    //（×/取消/取消支付/成功自动关都走 onSettle=resetOrder）——此前 setPackages([]) 会在每次
    // 弹窗关闭时把预拉数据清掉，底栏下拉立刻变空（用户实机复现的「又空了」）。弹窗内的
    // 套餐选择/二维码等状态由 payState/modalError/orderInfo 承担，与 packages 无关。
    setShowPackageModal(false)
    setOrderInfo(null)
    setPolling(false)
    setPayState('idle')
    setModalError('')
  }

  return {
    packages, loadPackages,
    showPackageModal, setShowPackageModal,
    payMethod, setPayMethod,
    orderInfo, setOrderInfo,
    polling,
    payState, modalError, resetPayState: () => { setPayState('idle'); setModalError(''); setOrderInfo(null) },
    handleRenew,
    handleBuy,
    resetOrder,
  }
}
