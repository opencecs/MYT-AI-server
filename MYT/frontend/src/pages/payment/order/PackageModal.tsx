// 套餐购买弹窗。

import { useState, useEffect, useRef } from 'react'
import { Coins, RefreshCw, Check, Clock, XCircle } from 'lucide-react'
import * as PaymentService from '../../../../bindings/github.com/moyunteng/myt/services/paymentauth/paymentservicewrapper'
import { PackageItem, PayMethod } from '../types'
import { useModalEnter } from '../../../hooks/ui/anim/useModalAnimation'
import { useTranslation } from 'react-i18next'
import { AlipayGlyph } from './payGlyphs'

interface SelectedSlot {
  deviceID: string
  slotIndex: number
}

/** 已选实例标签折叠阈值（用户拍板 2026-11-23）：超过则显示前 N 个 + 「+M」汇总标签。 */
const SLOTS_COLLAPSE_COUNT = 4

interface Props {
  packages: PackageItem[]
  selectedSlots: SelectedSlot[]
  payMethod: PayMethod
  loading: boolean
  /** 底栏 RenewBar 已选套餐 id：弹窗打开时默认选中它（外面选了什么进去就是什么，可改选） */
  initialPkgId?: string
  /** 弹窗内支付状态机（usePaymentOrder）：qrcode=二维码+轮询中 / success / timeout / scoreFailed */
  payState: 'idle' | 'qrcode' | 'success' | 'timeout' | 'scoreFailed'
  /** 弹窗内错误信息（下单失败/积分扣分失败原因） */
  modalError: string
  /** 二维码 dataURL/URL（qrcode 态渲染） */
  qrCode: string
  /** 是否轮询中（qrcode 态的「等待支付中…」依据） */
  polling: boolean
  /** 重新发起/取消支付：回 idle 清二维码（不清轮询外的其他单据状态） */
  onResetPayState: () => void
  /** 取消支付/成功后关弹窗：走 resetOrder 清轮询（清理纪律） */
  onSettle: () => void
  onPayMethodChange: (m: PayMethod) => void
  onBuy: (pkg: PackageItem) => void
  onRemoveSlot: (idx: number) => void
  onClose: () => void
}

/** 套餐购买弹窗：坑位套餐列表 + 下单（二维码支付流程）。 */
function PackageModal({ packages, selectedSlots, payMethod, initialPkgId, loading, payState, modalError, qrCode, polling, onResetPayState, onSettle, onPayMethodChange, onBuy, onRemoveSlot, onClose }: Props) {
  const { t } = useTranslation()
  const rootRef = useRef<HTMLDivElement>(null)
  useModalEnter(rootRef)
  const [userScore, setUserScore] = useState(0)
  const [scoreLoading, setScoreLoading] = useState(false)
  // 弹窗内选中套餐：初始 = 底栏已选（无则第一个），点列表行改选；「确认」按此下单。
  // 2026-11-21 修「外面选了天数点进去还要再选一次」：此前弹窗无选中态、行点击即下单
  // （且 onBuy 被底栏 selectedPkgId 劫持——点 A 行可能买底栏选的 B），语义混乱。
  const [selId, setSelId] = useState(() => initialPkgId || packages[0]?.id || '')
  const selectedPkg = packages.find(p => p.id === selId) ?? null
  // 确认模式：外层（底栏）已选天数且能匹配到套餐 → 不再重复展示套餐列表，
  // 直接显示该套餐的确认摘要；用户换天数关弹窗回底栏调（2026-11-21 实机反馈）。
  // initialPkgId 空或匹配不到（防御）→ 保留选择列表模式。
  const confirmMode = !!initialPkgId && !!selectedPkg && selectedPkg.id === initialPkgId

  useEffect(() => {
    const fetchScore = async () => {
      setScoreLoading(true)
      try {
        const score = await PaymentService.GetUserAtt() as number
        setUserScore(score || 0)
      } catch {}
      setScoreLoading(false)
    }
    fetchScore()
  }, [])

  // 支付成功自动关弹窗（1.5s，让用户看到成功态）；resetOrder 清轮询与全部状态
  useEffect(() => {
    if (payState !== 'success') return
    const timer = setTimeout(onSettle, 1500)
    return () => clearTimeout(timer)
  }, [payState, onSettle])

  // 合计金额（与 PaymentPage/usePaymentOrder 同款公式：单价 × 实例数）
  const totalAmount = selectedPkg && Number.isFinite(parseFloat(selectedPkg.price))
    ? (parseFloat(selectedPkg.price) * selectedSlots.length).toFixed(2)
    : null

  // qrcode 归一化（原 QrCodeModal 逻辑搬入）：data URL / 裸 base64 / http URL / 支付链接
  let imgSrc = qrCode
  if (imgSrc && !imgSrc.startsWith('data:') && !imgSrc.startsWith('http')) {
    imgSrc = `data:image/png;base64,${imgSrc}`
  }

  // ===== 支付状态机渲染：非 idle 态占满内容区（idle 态为现有确认界面） =====
  const payStateView = payState !== 'idle' && (
    payState === 'qrcode' ? (
      /* 支付宝二维码 + 轮询等待（原 QrCodeModal 内容收编） */
      <div className="text-center space-y-3 py-2">
        {imgSrc ? (
          <img src={imgSrc} alt={t('payment:qr.qrCode')} className="w-48 h-48 mx-auto" />
        ) : (
          <div className="w-48 h-48 mx-auto flex items-center justify-center text-xs text-gray-400">{t('status.loading')}</div>
        )}
        <div className="text-xs text-gray-400 flex items-center justify-center gap-2">
          {polling && <RefreshCw size={12} className="animate-spin" />}
          {polling ? t('payment:pkg.waitingPay') : t('payment:qr.incomplete')}
        </div>
        <button onClick={onSettle}
          className="px-4 py-1.5 text-sm bg-gray-100 text-gray-700 rounded-lg hover:bg-gray-200">
          {t('payment:pkg.cancelPay')}
        </button>
      </div>
    ) : payState === 'success' ? (
      /* 支付成功：对勾 + 文案，1.5s 后自动关弹窗（onSettle=resetOrder 清轮询/状态） */
      <div className="text-center space-y-3 py-10">
        <span className="w-14 h-14 rounded-full bg-green-50 flex items-center justify-center mx-auto">
          <Check size={28} className="text-green-600" strokeWidth={2.5} />
        </span>
        <div className="text-sm font-medium text-gray-800">{t('payment:pkg.paySuccess')}</div>
      </div>
    ) : payState === 'timeout' ? (
      /* 二维码过期（轮询 200 次≈10 分钟）：提示 + 重新发起 */
      <div className="text-center space-y-3 py-10">
        <span className="w-14 h-14 rounded-full bg-amber-50 flex items-center justify-center mx-auto">
          <Clock size={28} className="text-amber-600" />
        </span>
        <div className="text-sm text-gray-700">{t('payment:pkg.payTimeout')}</div>
        <button onClick={onResetPayState}
          className="px-4 py-1.5 text-sm font-medium text-white bg-blue-600 rounded-lg hover:bg-blue-700">
          {t('payment:pkg.rePay')}
        </button>
      </div>
    ) : (
      /* 积分扣分失败：错误原因 + 重试（回 idle 重新确认下单） */
      <div className="text-center space-y-3 py-10">
        <span className="w-14 h-14 rounded-full bg-red-50 flex items-center justify-center mx-auto">
          <XCircle size={28} className="text-red-500" />
        </span>
        <div className="text-xs text-red-500 px-6 break-all">{modalError}</div>
        <button onClick={onResetPayState}
          className="px-4 py-1.5 text-sm font-medium text-white bg-blue-600 rounded-lg hover:bg-blue-700">
          {t('payment:pkg.rePay')}
        </button>
      </div>
    )
  )

  return (
    <div className="fixed inset-0 bg-black/30 flex items-center justify-center z-50 modal-overlay" ref={rootRef}>
      <div className="bg-white rounded-lg shadow-xl w-[560px] max-h-[80vh] flex flex-col modal-content" onClick={e => e.stopPropagation()}>
        <div className="px-5 py-3 border-b border-gray-100 flex items-center justify-between">
          <h3 className="text-sm font-semibold text-gray-800">{confirmMode ? t('payment:confirmRenew') : t('payment:pkg.title')}</h3>
          <button onClick={() => { onSettle() }} className="text-gray-400 hover:text-gray-600 text-lg leading-none">&times;</button>
        </div>

        {/* 非 idle：支付状态机视图占满内容区（二维码/成功/超时/积分失败） */}
        {payStateView ? (
          <div className="flex-1 p-5 overflow-y-auto">{payStateView}</div>
        ) : (
          <>
        <div className="flex-1 p-5 space-y-4 overflow-y-auto">
            {modalError && <div className="text-xs text-red-500 bg-red-50 rounded-lg px-3 py-2">{modalError}</div>}
          {/* 已选实例：>4 个折叠为「前 4 + 静态 +N」（用户拍板 2026-11-23：折叠纯展示，
              展开无意义——完整清单在已选实例数与提交数据里，逐个 × 移除即可收敛） */}
          {selectedSlots.length > 0 && (
            <div>
              <div className="text-xs text-gray-500 mb-2">{t('payment:pkg.selectedInstances', { count: selectedSlots.length })}</div>
              <div className="flex flex-wrap gap-1.5">
                {(selectedSlots.length <= SLOTS_COLLAPSE_COUNT
                  ? selectedSlots
                  : selectedSlots.slice(0, SLOTS_COLLAPSE_COUNT)
                ).map((s, i) => (
                  <span key={`${s.deviceID}-${s.slotIndex}`}
                    className="inline-flex items-center gap-1 px-2 py-0.5 text-xs bg-blue-50 text-blue-600 rounded-full">
                    {t('payment:pkg.slotLabel', { index: s.slotIndex })}
                    <button onClick={() => onRemoveSlot(i)} className="text-blue-400 hover:text-red-500">&times;</button>
                  </span>
                ))}
                {selectedSlots.length > SLOTS_COLLAPSE_COUNT && (
                  <span className="inline-flex items-center px-2 py-0.5 text-xs bg-blue-50 text-blue-600 rounded-full">
                    +{selectedSlots.length - SLOTS_COLLAPSE_COUNT}
                  </span>
                )}
              </div>
            </div>
          )}

          {/* 套餐：确认模式=选中套餐摘要块（不重复展示列表）；防御=无有效外层选择时保留列表 */}
          {packages.length === 0 ? (
            <div className="text-center text-xs text-gray-300 py-6">{t('payment:pkg.noPackages')}</div>
          ) : confirmMode ? (
            <div>
              {/* 摘要块：复用套餐行展示结构（名称/天数/单价），加合计行 */}
              <div className="w-full flex items-center justify-between px-4 py-3 border border-blue-200 bg-blue-50/60 rounded-lg">
                <div className="text-left">
                  <div className="text-sm font-medium text-blue-600">{selectedPkg.name}</div>
                  {selectedPkg.day && <div className="text-xs text-gray-400">{t('payment:pkg.days', { days: selectedPkg.day })}</div>}
                </div>
                <div className="text-sm font-bold text-blue-600">&yen;{selectedPkg.price}</div>
              </div>
              <div className="mt-1.5 text-[11px] text-gray-400">{t('payment:pkg.confirmHint')}</div>
            </div>
          ) : (
            <div className="space-y-2">
              <div className="text-xs text-gray-500 mb-1">{t('payment:pkg.selectPackage')}</div>
              {packages.map(pkg => {
                const active = pkg.id === selId
                return (
                  <button key={pkg.id} onClick={() => setSelId(pkg.id)} disabled={loading}
                    className={`w-full flex items-center justify-between px-4 py-3 border rounded-lg transition-colors ${active
                      ? 'border-blue-500 bg-blue-50 ring-1 ring-blue-300'
                      : 'border-gray-200 hover:border-blue-300 hover:bg-blue-50/50'} disabled:opacity-50`}>
                    <div className="text-left">
                      <div className={`text-sm font-medium ${active ? 'text-blue-600' : 'text-gray-700'}`}>{pkg.name}</div>
                      {pkg.day && <div className="text-xs text-gray-400">{t('payment:pkg.days', { days: pkg.day })}</div>}
                    </div>
                    <div className={`text-sm font-bold ${active ? 'text-blue-600' : 'text-gray-500'}`}>&yen;{pkg.price}</div>
                  </button>
                )
              })}
            </div>
          )}

          {/* 小计 + 合计 + 支付方式 */}
          {selectedSlots.length > 0 && (
            <div className="bg-gray-50 rounded-lg p-3 space-y-2">
              <div className="flex items-center justify-between text-xs">
                <span className="text-gray-500">{t('payment:pkg.subtotal')}</span>
                <span className="text-gray-700 font-medium">{t('payment:pkg.instanceCount', { count: selectedSlots.length })}</span>
              </div>
              {totalAmount && (
                <div className="flex items-baseline justify-between">
                  <span className="text-sm text-gray-600">{t('payment:total')}</span>
                  <span className="text-2xl font-bold text-red-500">&yen;{totalAmount}</span>
                </div>
              )}
              <div className="flex items-center gap-3">
                <span className="text-xs text-gray-500">{t('payment:pkg.payMethod')}</span>
                <div className="flex gap-3">
                  <label className={`flex items-center gap-1 text-xs cursor-pointer ${payMethod === 'zfb' ? 'text-blue-500 font-medium' : 'text-gray-500'}`}>
                    <input type="radio" name="payMethod" checked={payMethod === 'zfb'} onChange={() => onPayMethodChange('zfb')} className="w-3.5 h-3.5 text-blue-500" />
                    <AlipayGlyph size={14} />
                    {t('payment:pkg.alipay')}
                  </label>
                  <label className={`flex items-center gap-1 text-xs cursor-pointer ${payMethod === 'score' ? 'text-blue-500 font-medium' : 'text-gray-500'}`}>
                    <input type="radio" name="payMethod" checked={payMethod === 'score'} onChange={() => onPayMethodChange('score')} className="w-3.5 h-3.5 text-blue-500" />
                    <Coins size={14} className="text-amber-500" />
                    {t('payment:pkg.score')}
                    {scoreLoading ? (
                      <span className="text-gray-300">{t('status.loading')}</span>
                    ) : (
                      <span className="text-gray-400">{t('payment:pkg.availableScore', { score: userScore })}</span>
                    )}
                  </label>
                </div>
              </div>
            </div>
          )}
        </div>
          </>
        )}

        {/* idle=取消/确认下单；qrcode/success/timeout/scoreFailed=状态机自己的动作按钮，footer 只留关闭（成功自动关） */}
        {payState === 'idle' ? (
          <div className="px-5 py-3 border-t border-gray-100 flex gap-2">
            <button onClick={onSettle} className="px-4 py-2 text-sm bg-gray-100 text-gray-600 rounded-lg hover:bg-gray-200">{t('button.cancel')}</button>
            {/* 确认下单：按当前选中套餐（默认 = 底栏已选），无需重复选择 */}
            <button onClick={() => selectedPkg && onBuy(selectedPkg)} disabled={loading || !selectedPkg}
              className="flex-1 px-4 py-2 text-sm font-medium text-white bg-gradient-to-r from-blue-500 to-blue-600 rounded-lg
                hover:from-blue-600 hover:to-blue-700 disabled:opacity-40 disabled:cursor-not-allowed transition-all">
              {t('payment:confirmRenew')}
            </button>
          </div>
        ) : (
          <div className="px-5 py-3 border-t border-gray-100 flex justify-end">
            <button onClick={onSettle} className="px-4 py-2 text-sm bg-gray-100 text-gray-600 rounded-lg hover:bg-gray-200">
              {t('button.close')}
            </button>
          </div>
        )}
      </div>
    </div>
  )
}

export { PackageModal }
