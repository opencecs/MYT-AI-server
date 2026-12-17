import { Check } from 'lucide-react'
import { useTranslation } from 'react-i18next'
import { SlotExpireInfo } from '../types'
import { slotStyle } from './slotState'

/**
 * 单个实例格子：序号 + 到期日，状态色底。
 * 横向流式排列的一格（flex wrap，参照 pc-android-client 授权页）。
 */
interface Props {
  slotNum: number
  slots: SlotExpireInfo[] | undefined
  selected: boolean
  disabled: boolean
  onClick: () => void
}

/** 解析 expire_ts（秒级时间戳字符串）；无效值返回 null → 不渲染日期行。 */
function parseExpire(expireTs: string | undefined): Date | null {
  if (!expireTs) return null
  const sec = Number(expireTs)
  if (!Number.isFinite(sec) || sec <= 0) return null
  const d = new Date(sec * 1000)
  return isNaN(d.getTime()) ? null : d
}

/** 本地时区 YYYY-MM-DD 日期（tooltip 与格子小字同格式，统一观感）。 */
function fullDate(d: Date): string {
  const mm = String(d.getMonth() + 1).padStart(2, '0')
  const dd = String(d.getDate()).padStart(2, '0')
  return `${d.getFullYear()}-${mm}-${dd}`
}

/** 坑位单元格（授权网格）：按授权状态着色，可点选批量购买。 */
export function SlotCell({ slotNum, slots, selected, disabled, onClick }: Props) {
  const { t } = useTranslation()
  const slot = slots?.find(s => s.slot_index === slotNum)
  const style = slotStyle(slot ? slot.state : -1)
  const expire = parseExpire(slot?.expire_ts)

  // 状态文案：state 映射 payment:slot.{...}，默认未开通
  const statusKey = slot ? ['normal', 'expiring', 'expired'][slot.state] ?? 'unactivated' : 'unactivated'
  const title = expire
    ? t('payment:slot.expireOn', { date: fullDate(expire), status: t(`payment:slot.${statusKey}`) })
    : t(`payment:slot.${statusKey}`)

  return (
    <button onClick={onClick} disabled={disabled} title={title}
      className={`relative w-[88px] h-11 rounded-lg border text-xs font-medium transition-all duration-150
        ${selected ? 'border-blue-500 bg-blue-500 text-white shadow-md shadow-blue-200/60' : style.cell}
        ${disabled ? 'cursor-not-allowed opacity-50' : 'cursor-pointer active:scale-95'}`}>
      <span className="relative z-10 flex h-full flex-col items-center justify-center leading-tight">
        <span>{t('payment:slot.instance', { slotNum })}</span>
        {expire && <span className="text-[9px]">{t('payment:slot.expireShort', { date: fullDate(expire) })}</span>}
      </span>
      {selected && (
        <span className="absolute -top-1.5 -right-1.5 z-20 w-4 h-4 bg-white rounded-full flex items-center justify-center shadow-sm">
          <Check size={10} className="text-blue-500" strokeWidth={3} />
        </span>
      )}
    </button>
  )
}
