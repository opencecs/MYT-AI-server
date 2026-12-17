import { useState } from 'react'
import { useTranslation } from 'react-i18next'
import VpcModal from '../shared/VpcModal'
import * as VpcApi from '../../../api/vpcApi'
import { VpcNode, VpcProfile } from '../../../types/index'
import { showToast } from '../../../components/ui/Toast'

/** 编辑弹窗表单状态（全部为字符串，insecure 用下拉表达） */
interface EditForm {
  remarks: string
  server: string
  serverPort: string
  username: string
  password: string
  security: string
  network: string
  host: string
  path: string
  headerType: string
  flow: string
  method: string
  sni: string
  alpn: string
  fingerprint: string
  insecure: string // 'true' | 'false' | ''
}

const SECURITY_OPTIONS = ['tls', 'reality', 'none'] as const
const NETWORK_OPTIONS = ['tcp', 'ws', 'grpc', 'xhttp', 'httpupgrade', 'h2', 'kcp', 'quic'] as const
const TRIMMED_KEYS: ReadonlySet<keyof EditForm> = new Set(['remarks', 'server', 'serverPort'])
const STRING_PROFILE_KEYS = [
  'username', 'password', 'security', 'network', 'host', 'path',
  'headerType', 'flow', 'method', 'sni', 'alpn', 'fingerprint',
] as const

/** 从节点现有 profile JSON 解析初始表单值 */
function parseForm(node: VpcNode): EditForm {
  let p: Partial<VpcProfile> = {}
  try { p = JSON.parse(node.profile) || {} } catch { /* 无 profile 时保持空表单 */ }
  return {
    remarks: node.remarks || '',
    server: p.server || '',
    serverPort: p.serverPort || '',
    username: p.username || '',
    password: p.password || '',
    security: p.security || '',
    network: p.network || '',
    host: p.host || '',
    path: p.path || '',
    headerType: p.headerType || '',
    flow: p.flow || '',
    method: p.method || '',
    sni: p.sni || '',
    alpn: p.alpn || '',
    fingerprint: p.fingerprint || '',
    insecure: p.insecure === true ? 'true' : p.insecure === false ? 'false' : '',
  }
}

function normVal(form: EditForm, key: keyof EditForm): string {
  return TRIMMED_KEYS.has(key) ? form[key].trim() : form[key]
}

/** 检测表单相对初始状态是否有任意字段修改 */
function hasFormChanged(form: EditForm, initial: EditForm): boolean {
  return (Object.keys(initial) as (keyof EditForm)[]).some(k => normVal(form, k) !== normVal(initial, k))
}

/** 表单 → profile（以原 profile 为底，仅覆写被修改的字段，完整保留 configType、Reality、WireGuard、Hysteria2、中转等全部字段） */
function toProfile(form: EditForm, initial: EditForm, node: VpcNode): VpcProfile {
  let raw: Partial<VpcProfile> = {}
  try { raw = JSON.parse(node.profile) || {} } catch { /* 解析失败时按空对象处理 */ }
  const p: VpcProfile = {
    ...raw,
    server: form.server.trim(),
    serverPort: form.serverPort.trim(),
  }
  const trimmedRemarks = form.remarks.trim()
  if (trimmedRemarks !== initial.remarks.trim()) {
    p.remarks = trimmedRemarks
  }
  for (const key of STRING_PROFILE_KEYS) {
    if (form[key] !== initial[key]) {
      p[key] = form[key]
    }
  }
  if (form.insecure !== initial.insecure) {
    if (form.insecure === 'true') p.insecure = true
    else if (form.insecure === 'false') p.insecure = false
    else delete p.insecure
  }
  return p
}

const inputCls = 'w-full text-xs px-2 py-1.5 border border-gray-200 rounded outline-none focus:border-blue-400'
const labelCls = 'text-[10px] text-gray-400 block mb-1'

interface Props {
  selectedIP: string
  node: VpcNode
  onClose: () => void
  onRefresh: () => void
}

/** 编辑 VPC 节点弹窗（PUT /mytVpc） */
export default function EditNodeModal({ selectedIP, node, onClose, onRefresh }: Props) {
  const { t } = useTranslation()
  const [initialForm] = useState<EditForm>(() => parseForm(node))
  const [form, setForm] = useState<EditForm>(() => initialForm)
  const [showAdvanced, setShowAdvanced] = useState(false)
  const [saving, setSaving] = useState(false)

  const set = (key: keyof EditForm) => (e: React.ChangeEvent<HTMLInputElement | HTMLSelectElement>) =>
    setForm(prev => ({ ...prev, [key]: e.target.value }))

  const serverValid = form.server.trim() !== ''
  const portValid = form.serverPort.trim() !== '' && /^\d+$/.test(form.serverPort.trim())
  const canSave = serverValid && portValid && !saving

  const handleSave = async () => {
    if (!selectedIP) return
    if (!serverValid) { showToast(t('vpc:edit.serverRequired'), 'error'); return }
    if (!portValid) { showToast(t('vpc:edit.portInvalid'), 'error'); return }
    // 未修改任何字段时免提交，直接关闭，不对已绑定云机造成任何干扰
    if (!hasFormChanged(form, initialForm)) {
      showToast(t('vpc:toast.updateSuccess'))
      onClose()
      return
    }
    setSaving(true)
    try {
      await VpcApi.UpdateVpcConfig(selectedIP, node.id, form.remarks.trim(), toProfile(form, initialForm, node))
      showToast(t('vpc:toast.updateSuccess'))
      onClose()
      onRefresh()
    } catch (err) {
      const detail = err instanceof Error ? err.message : ''
      showToast(detail ? `${t('vpc:toast.updateFailed')}: ${detail}` : t('vpc:toast.updateFailed'), 'error')
    } finally { setSaving(false) }
  }

  const securityHasCustom = form.security !== '' && !(SECURITY_OPTIONS as readonly string[]).includes(form.security)
  const networkHasCustom = form.network !== '' && !(NETWORK_OPTIONS as readonly string[]).includes(form.network)

  return (
    <VpcModal title={t('vpc:edit.title')} onClose={onClose}
      footer={<>
        <button onClick={onClose} className="px-3 py-1.5 text-xs text-gray-500 rounded-lg hover:bg-gray-100 transition-colors">{t('button.cancel')}</button>
        <button onClick={handleSave} disabled={!canSave}
          className="px-3 py-1.5 text-xs bg-blue-500 text-white rounded-lg hover:bg-blue-600 disabled:opacity-50 disabled:cursor-not-allowed transition-colors">
          {saving ? t('vpc:edit.saving') : t('button.save')}
        </button>
      </>}>
      <div className="space-y-2.5">
          <div>
            <label className={labelCls}>{t('vpc:edit.remarks')}</label>
            <input value={form.remarks} onChange={set('remarks')} className={inputCls} />
          </div>
          <div className="grid grid-cols-[1fr_90px] gap-2">
            <div>
              <label className={labelCls}>{t('vpc:edit.server')}</label>
              <input value={form.server} onChange={set('server')} className={inputCls} />
            </div>
            <div>
              <label className={labelCls}>{t('vpc:edit.serverPort')}</label>
              <input value={form.serverPort} onChange={set('serverPort')} className={inputCls} />
            </div>
          </div>
          <div className="grid grid-cols-2 gap-2">
            <div>
              <label className={labelCls}>{t('vpc:edit.username')}</label>
              <input value={form.username} onChange={set('username')} className={inputCls} />
            </div>
            <div>
              <label className={labelCls}>{t('vpc:edit.password')}</label>
              <input value={form.password} onChange={set('password')} className={inputCls} />
            </div>
          </div>
          <div className="grid grid-cols-2 gap-2">
            <div>
              <label className={labelCls}>{t('vpc:edit.security')}</label>
              <select value={form.security} onChange={set('security')} className={inputCls}>
                <option value="">{t('vpc:edit.keepOriginal')}</option>
                {SECURITY_OPTIONS.map(opt => <option key={opt} value={opt}>{opt}</option>)}
                {securityHasCustom && <option value={form.security}>{form.security}</option>}
              </select>
            </div>
            <div>
              <label className={labelCls}>{t('vpc:edit.network')}</label>
              <select value={form.network} onChange={set('network')} className={inputCls}>
                <option value="">{t('vpc:edit.keepOriginal')}</option>
                {NETWORK_OPTIONS.map(opt => <option key={opt} value={opt}>{opt}</option>)}
                {networkHasCustom && <option value={form.network}>{form.network}</option>}
              </select>
            </div>
          </div>
          <div className="grid grid-cols-2 gap-2">
            <div>
              <label className={labelCls}>{t('vpc:edit.host')}</label>
              <input value={form.host} onChange={set('host')} className={inputCls} />
            </div>
            <div>
              <label className={labelCls}>{t('vpc:edit.path')}</label>
              <input value={form.path} onChange={set('path')} className={inputCls} />
            </div>
          </div>
          <div>
            <label className={labelCls}>{t('vpc:edit.headerType')}</label>
            <input value={form.headerType} onChange={set('headerType')} className={inputCls} />
          </div>

          <button type="button" onClick={() => setShowAdvanced(v => !v)}
            className="text-[10px] text-blue-500 hover:text-blue-600 flex items-center gap-1">
            <span className={`inline-block transition-transform ${showAdvanced ? 'rotate-90' : ''}`}>▶</span>
            {t('vpc:edit.advanced')}
          </button>
          {showAdvanced && (
            <div className="space-y-2.5 border border-gray-100 rounded p-2">
              <div className="grid grid-cols-2 gap-2">
                <div>
                  <label className={labelCls}>{t('vpc:edit.flow')}</label>
                  <input value={form.flow} onChange={set('flow')} className={inputCls} />
                </div>
                <div>
                  <label className={labelCls}>{t('vpc:edit.method')}</label>
                  <input value={form.method} onChange={set('method')} className={inputCls} />
                </div>
                <div>
                  <label className={labelCls}>{t('vpc:edit.sni')}</label>
                  <input value={form.sni} onChange={set('sni')} className={inputCls} />
                </div>
                <div>
                  <label className={labelCls}>{t('vpc:edit.alpn')}</label>
                  <input value={form.alpn} onChange={set('alpn')} className={inputCls} />
                </div>
                <div>
                  <label className={labelCls}>{t('vpc:edit.fingerprint')}</label>
                  <input value={form.fingerprint} onChange={set('fingerprint')} className={inputCls} />
                </div>
                <div>
                  <label className={labelCls}>{t('vpc:edit.insecure')}</label>
                  <select value={form.insecure} onChange={set('insecure')} className={inputCls}>
                    <option value="">{t('vpc:edit.keepOriginal')}</option>
                    <option value="true">{t('vpc:edit.insecureTrue')}</option>
                    <option value="false">{t('vpc:edit.insecureFalse')}</option>
                  </select>
                </div>
              </div>
            </div>
          )}
      </div>
    </VpcModal>
  )
}
