// 维护页设备信息条（工具条第一行左侧信息簇）。

import { useState, useEffect, useRef } from 'react'
import { useTranslation } from 'react-i18next'
import { KeyRound, ArrowUpCircle, PackagePlus } from 'lucide-react'
import * as SdkApiService from '../../../bindings/github.com/moyunteng/myt/services/sdkapi/sdkapiservicewrapper'
import * as V2Service from '../../../bindings/github.com/moyunteng/myt/services/v2hostsvc/v2servicewrapper'
import { DeviceState } from '../../types/index'
import { showToast } from '../../components/ui/Toast'
import { getErrorMessage } from '../../utils/ui/error'
import { useDeployMode } from '../../hooks/ui/useDeployMode'
import { getDeviceId } from '../../utils/device/deviceId'
import { useSdkUpgradeConfirm, compareVersion } from '../../hooks/sdk/useSdkUpgradeConfirm'
import { useSuperSdkInstall } from '../../hooks/sdk/useSuperSdkInstall'
import { useModalEnter } from '../../hooks/ui/anim/useModalAnimation'
import { MIN_SDK_VERSION, BAD_SDK_VERSIONS } from '../../hooks/sdk/useSdkVersions'
import { parseFirmwareVersionGen } from '../../utils/ui/firmwareGen'

interface Props {
  device: DeviceState
}

/**
 * 主机 tab 设备信息簇（内联）：API 版本 · 固件版本 · SDK 升级 · 设备密码操作。
 * 由原底部「设备密码」卡片去卡片化而来，现渲染在 ActionBar 第一行左侧（infoSlot）。
 * 查询/升级/密码逻辑保持不变。
 */
export function DeviceInfoBar({ device }: Props) {
  const { t } = useTranslation()
  const { mode } = useDeployMode()
  const { requestUpgrade, upgradeDialog } = useSdkUpgradeConfirm()
  const [apiVersion, setApiVersion] = useState('-')
  const [superSdkVersion, setSuperSdkVersion] = useState('')
  const [firmwareVersion, setFirmwareVersion] = useState('-')
  const [hasPassword, setHasPassword] = useState(false)
  // SDK 升级状态三态：unknown=云端版本不可知（查询失败，不冒充"已最新"）
  // upgrade=可升级 latest=已最新
  const [sdkStatus, setSdkStatus] = useState<'unknown' | 'upgrade' | 'latest'>('unknown')
  const [upgrading] = useState(false)
  const [editTarget, setEditTarget] = useState<{ mode: 'set' | 'change' | 'clear' } | null>(null)
  const [newPwd, setNewPwd] = useState('')
  const [confirmPwd, setConfirmPwd] = useState('')
  const [currentPwd, setCurrentPwd] = useState('')
  const [submitting, setSubmitting] = useState(false)

  const did = getDeviceId(device, mode)
  const online = device.state === 0
  const tp = (k: string) => t(`maintenance:devicePwd.${k}`)

  // v2 准入放宽：81 缺失（super_sdk_ready === false）时提示需安装超级 SDK（81）
  const needSuperSdk = mode === 'v2' && online && device.super_sdk_ready === false
  const superSdkReady = mode === 'v2' && online && device.super_sdk_ready === true
  const { install: installSuperSdk } = useSuperSdkInstall()
  const editRef = useRef<HTMLDivElement>(null)
  useModalEnter(editRef)

  useEffect(() => {
    let cancelled = false
    setApiVersion('-'); setFirmwareVersion('-'); setHasPassword(false); setSdkStatus('unknown')
    if (!did) return
    // 版本/升级查询不再以列表在线态为前置：旧 SDK 设备可能被 WS 断连标成离线，
    // 但 HTTP API 仍可达——SDK 页面要能看到这些设备的版本才知道要升级。
    SdkApiService.GetAllDevicePasswords().then(pw => { if (!cancelled && pw?.[device.device_id]) setHasPassword(true) }).catch(() => {})
    SdkApiService.GetDeviceInfo(did).then(info => {
      if (!cancelled && info?.version) setFirmwareVersion(info.version)
    }).catch(() => {})

    // v2 与 v4 模式：GetAPIVersionInfo 已包含当前版本与云端最新版（v2 还会触发自动安装状态机），
    // 只发一次 IPC 即可同时填 apiVersion 与 sdkStatus，避免重复打设备和公网 newapi。
    if (mode === 'v2' || mode === 'v4') {
      SdkApiService.GetAPIVersionInfo(device.ip).then(info => {
        if (cancelled) return
        const i = info as {
          currentVersion?: number; latestVersion?: number
          stringCurrentVersion?: string; stringLatestVersion?: string
        } | null
        if (!i) return
        const curStr = (i.stringCurrentVersion ?? '').trim()
        const latestStr = (i.stringLatestVersion ?? '').trim()
        if (mode === 'v2') {
          if (curStr !== '') setApiVersion(curStr.startsWith('v') ? curStr : `v${curStr}`)
          else if (i.currentVersion) setApiVersion(`v${i.currentVersion}`)
          if (!latestStr) return
          if (!curStr) { setSdkStatus('upgrade'); return }
          setSdkStatus(compareVersion(latestStr, curStr) > 0 ? 'upgrade' : 'latest')
          return
        }
        // v4 模式
        if (curStr !== '') {
          setApiVersion(curStr.startsWith('v') || curStr.startsWith('V') ? `基座 ${curStr}` : `基座 v${curStr}`)
        } else {
          setApiVersion('基座 未标记')
        }
        if (!latestStr) return
        if (!curStr) { setSdkStatus('upgrade'); return }
        setSdkStatus(compareVersion(latestStr, curStr) > 0 ? 'upgrade' : 'latest')
      }).catch(async () => {
        if (cancelled || mode !== 'v2' || !online) return
        // v2 在线但 8000 未安装/不可达：标记未安装并开放「安装 (8000)」入口
        setApiVersion('未安装')
        try {
          const latestV2 = (await SdkApiService.GetLatestV2SdkVersion() || '').trim()
          if (!cancelled && latestV2) setSdkStatus('upgrade')
        } catch { /* ignore */ }
      })
      return () => { cancelled = true }
    }

    SdkApiService.GetAPIVersionInfo(did).then(info => {
      if (cancelled) return
      const i = info as { currentVersion?: number; stringCurrentVersion?: string } | null
      if (!i) return
      const curStr = i.stringCurrentVersion ?? ''
      if (curStr !== '') { setApiVersion(curStr.startsWith('v') ? curStr : `v${curStr}`); return }
      if (i.currentVersion) setApiVersion(String(i.currentVersion))
    }).catch(() => {})
    SdkApiService.SdkCheckUpgrade(did).then(info => {
      if (cancelled) return
      const i = info as {
        currentVersion?: number; latestVersion?: number
        stringCurrentVersion?: string; stringLatestVersion?: string
      } | null
      if (!i) return
      const cur = i.currentVersion ?? 0
      const latest = i.latestVersion
      if (cur > 0 && (BAD_SDK_VERSIONS.has(cur) || cur < MIN_SDK_VERSION)) { setSdkStatus('upgrade'); return }
      if (typeof latest !== 'number' || latest < 0) return
      setSdkStatus(latest > cur ? 'upgrade' : 'latest')
    }).catch(() => {})
    return () => { cancelled = true }
  }, [device.device_id, did, device.ip, device.state, online, mode])

  // 老设备回填 + 未就绪设备跟随刷新：v2 在线设备探测一次 CheckSuperSdkReady 回填
  // 落库并广播（devicelist:updated 回流，提示按实测值出现/消失）。
  // guard 只挡「已确认就绪」（super_sdk_ready === true）：undefined（老设备无人写）
  // 与 false（未装/安装失败——任务终态会广播刷新，回补探测跟进确认）都要探，
  // 原先 `!== undefined` 把 false 设备永久冻结（装机成功后提示永不消失，P1-2）。
  // sdkProbeRef 防 in-flight 重入：同设备在途不重复发（81 探测常态 3s+，列表事件
  // 会频繁触发本组件重渲染）。
  const sdkProbeRef = useRef<Set<string>>(new Set())
  useEffect(() => {
    if (mode !== 'v2' || !did || !online) return
    if (device.super_sdk_ready === true) return // 已确认就绪，无需回填
    if (sdkProbeRef.current.has(did)) return
    sdkProbeRef.current.add(did)
    V2Service.CheckSuperSdkReady(did).catch(() => {}).finally(() => { sdkProbeRef.current.delete(did) })
  }, [mode, did, online, device.super_sdk_ready])

  // v2 模式超级 SDK（81）版本号：就绪后按设备拉取（2375 读 label 或镜像 tag）
  useEffect(() => {
    let cancelled = false
    setSuperSdkVersion('')
    if (mode !== 'v2' || !did || !online || device.super_sdk_ready !== true) return
    V2Service.GetSuperSdkVersion(did).then(v => {
      if (!cancelled && v) setSuperSdkVersion(v)
    }).catch(() => {})
    return () => { cancelled = true }
  }, [mode, did, online, device.super_sdk_ready])

  const closeEdit = () => { setEditTarget(null); setNewPwd(''); setConfirmPwd(''); setCurrentPwd(''); setSubmitting(false) }

  const submitPassword = async () => {
    if (!editTarget || submitting) return
    if ((editTarget.mode === 'change' || editTarget.mode === 'clear') && !currentPwd) { showToast(tp('enterCurrentPassword'), 'error'); return }
    if (editTarget.mode !== 'clear') {
      if (!newPwd || !confirmPwd) return
      // 设备 SDK（GoFrame password 规则）要求 6-18 位非空白字符，前端先拦并给出明确提示
      if (!/^\S{6,18}$/.test(newPwd)) { showToast(tp('passwordFormatHint'), 'error'); return }
      if (newPwd !== confirmPwd) { showToast(tp('passwordMismatch'), 'error'); return }
    }
    setSubmitting(true)
    try {
      if (editTarget.mode === 'set' || editTarget.mode === 'change') {
        await SdkApiService.SetDevicePassword(device.device_id, did, currentPwd, newPwd)
        showToast(tp('setSuccess'))
      } else {
        await SdkApiService.CloseDevicePassword(device.device_id, did, currentPwd)
        showToast(tp('cleared'))
      }
      setHasPassword(editTarget.mode === 'set' || editTarget.mode === 'change')
      closeEdit()
    } catch (err) {
      console.error('Password operation failed:', err)
      const detail = getErrorMessage(err)
      if (/HTTP 401|code=61|Authentication Failed/i.test(detail)) {
        showToast(tp('wrongCurrentPassword'), 'error')
      } else if (/code=51|not a valid password format/i.test(detail)) {
        showToast(tp('passwordFormatHint'), 'error')
      } else {
        showToast(detail ? `${tp('operationFailed')}：${detail}` : tp('operationFailed'), 'error')
      }
    }
    finally { setSubmitting(false) }
  }

  const handleUpgrade = () => {
    if (upgrading) return
    // 公共 hook 统一处理：SdkCheckUpgrade → 确认弹窗（当前→最新版本 + 版本说明）
    // → 提交（v2 走 sdkInstall 指定版本任务；local/public 走设备自升级任务）。
    // 弹窗确认前的等待不再占「升级中」态——requestUpgrade 自己管理异步与错误提示
    void requestUpgrade(did)
  }

  return (
    // 内联紧凑信息簇：渲染在宿主 ActionBar 第一行左侧（原独立横条已并入工具栏）
    // 「SDK 升级」簇全模式显示：v2 走 sdkInstall 安装任务（文案「更新」），
    // local/public 走设备自升级（文案「升级」）；API 版本/固件版本/密码操作各模式都显示
    <div className="flex items-center gap-x-3.5 min-w-0">
      {mode === 'v2' ? (
        <>
          {/* 1. 超级 SDK：版本号 + 安装 */}
          <div className="flex items-center gap-1.5 text-xs shrink-0">
            <span className="text-[11px] text-gray-400">超级 SDK</span>
            {superSdkReady ? (
              <span className="font-mono text-[11px] px-1.5 py-0.5 rounded bg-emerald-50 text-emerald-700">
                {superSdkVersion || '已安装'}
              </span>
            ) : needSuperSdk ? (
              <>
                <span className="text-[11px] text-amber-600 bg-amber-50 px-1.5 py-0.5 rounded">未安装</span>
                <button onClick={() => void installSuperSdk(device)}
                  className="flex items-center gap-1 px-2 py-0.5 text-[11px] rounded-md bg-blue-50 text-blue-600 hover:bg-blue-100 disabled:opacity-50 cursor-pointer transition-colors">
                  <PackagePlus className="w-3 h-3" />
                  安装
                </button>
              </>
            ) : (
              <span className="font-mono text-gray-400">-</span>
            )}
          </div>
          <div className="w-px h-3.5 bg-gray-200 shrink-0" />
          {/* 2. V2 SDK：版本号 + 安装/更新 */}
          <div className="flex items-center gap-1.5 text-xs shrink-0">
            <span className="text-[11px] text-gray-400">V2 SDK</span>
            {apiVersion === '未安装' ? (
              <span className="text-[11px] text-amber-600 bg-amber-50 px-1.5 py-0.5 rounded">未安装</span>
            ) : (
              <span className="font-mono text-gray-700">{apiVersion}</span>
            )}
            {online && sdkStatus === 'upgrade' ? (
              <button onClick={handleUpgrade} disabled={upgrading}
                className="flex items-center gap-1 px-2 py-0.5 text-[11px] rounded-md bg-blue-50 text-blue-600 hover:bg-blue-100 disabled:opacity-50 cursor-pointer transition-colors">
                <ArrowUpCircle className="w-3 h-3" />
                {upgrading ? tp('upgrading') : apiVersion === '未安装' ? '安装' : '更新'}
              </button>
            ) : sdkStatus === 'latest' ? (
              <span className="text-[10px] px-1.5 py-0.5 rounded bg-green-50 text-green-600 font-medium">{tp('latest')}</span>
            ) : null}
          </div>
        </>
      ) : (
        <>
          <div className="flex items-center gap-1.5 text-xs shrink-0">
            <span className="text-[11px] text-gray-400">{tp('apiVersion')}</span>
            <span className="font-mono text-gray-600">{apiVersion}</span>
          </div>
          <div className="flex items-center gap-1.5 text-xs min-w-0">
            <span className="text-[11px] text-gray-400 shrink-0">{tp('firmwareVersion')}</span>
            {/* 显示文本用截断值（原截断逻辑）；代际徽标基于原始完整串解析（截断会吞掉尾缀 "-vN"） */}
            <span className="font-mono text-gray-600 max-w-[160px] truncate" title={firmwareVersion}>
              {firmwareVersion.match(/v\d+\.\d+\.\d+/)?.[0] ?? firmwareVersion}
            </span>
            {(() => {
              // 固件版本尾缀代际徽标（v2/v3）：无尾缀（旧版本串/未上报）不显示
              const gen = parseFirmwareVersionGen(firmwareVersion)
              if (!gen) return null
              return (
                <span className="text-[10px] px-1.5 py-px rounded-full bg-gray-100 text-gray-500 font-medium shrink-0">
                  {gen.toUpperCase()}
                </span>
              )
            })()}
          </div>
          <div className="flex items-center gap-1.5 text-xs shrink-0">
            <span className="text-[11px] text-gray-400">{tp('sdkUpgrade')}</span>
            {online && sdkStatus === 'upgrade' ? (
              <button onClick={handleUpgrade} disabled={upgrading}
                className="flex items-center gap-1 px-2 py-0.5 text-[11px] rounded-md bg-blue-50 text-blue-600 hover:bg-blue-100 disabled:opacity-50 cursor-pointer transition-colors">
                <ArrowUpCircle className="w-3.5 h-3.5" />{upgrading ? tp('upgrading') : tp('upgrade')}
              </button>
            ) : sdkStatus === 'latest' ? (
              <span className="text-[10px] px-2 py-0.5 rounded bg-green-50 text-green-600 font-medium">{tp('latest')}</span>
            ) : (
              <span className="text-[10px] px-2 py-0.5 rounded bg-gray-50 text-gray-400">{t('maintenance:devicePwd.unknown')}</span>
            )}
          </div>
        </>
      )}
      <div className="w-px h-4 bg-gray-200 shrink-0" />
      <div className="flex items-center gap-1.5 shrink-0">
        <span className="flex items-center gap-1 text-[11px] text-gray-400">
          <KeyRound className="w-3 h-3" />{tp('title')}
        </span>
        {online && !hasPassword && (
          <button onClick={() => setEditTarget({ mode: 'set' })}
            className="px-2.5 py-0.5 text-[11px] rounded-md bg-blue-50 text-blue-600 hover:bg-blue-100 cursor-pointer transition-colors">
            {tp('set')}
          </button>
        )}
        {online && hasPassword && (
          <>
            <button onClick={() => setEditTarget({ mode: 'change' })}
              className="px-2.5 py-0.5 text-[11px] rounded-md bg-blue-50 text-blue-600 hover:bg-blue-100 cursor-pointer transition-colors">
              {tp('modify')}
            </button>
            <button onClick={() => setEditTarget({ mode: 'clear' })}
              className="px-2.5 py-0.5 text-[11px] rounded-md bg-red-50 text-red-500 hover:bg-red-100 cursor-pointer transition-colors">
              {tp('clear')}
            </button>
          </>
        )}
      </div>

      {/* 密码编辑弹窗 */}
      {editTarget && (
        <div className="fixed inset-0 z-50 flex items-center justify-center bg-black/30 modal-overlay" ref={editRef} onClick={closeEdit}>
          <div className="bg-white rounded-xl shadow-2xl p-5 w-80 modal-content" onClick={e => e.stopPropagation()}>
            <div className="flex items-center justify-between mb-4">
              <h4 className="text-sm font-semibold text-gray-800">
                {editTarget.mode === 'set' ? tp('setPassword') : editTarget.mode === 'change' ? tp('changePassword') : tp('clearPassword')}
              </h4>
              <button onClick={closeEdit} className="w-6 h-6 flex items-center justify-center text-gray-400 hover:text-gray-600 hover:bg-gray-100 rounded-md text-lg leading-none">&times;</button>
            </div>
            {(editTarget.mode === 'change' || editTarget.mode === 'clear') && (
              <input type="password" placeholder={tp('currentPassword')} value={currentPwd} onChange={e => setCurrentPwd(e.target.value)}
                onKeyDown={e => { if (e.key === 'Enter' && editTarget.mode === 'clear') void submitPassword() }} autoFocus
                className="w-full text-sm px-3 py-2 border border-gray-200 rounded-lg mb-2.5 outline-none focus:border-blue-400 focus:ring-1 focus:ring-blue-100" />
            )}
            {editTarget.mode !== 'clear' && (
              <>
                <input type="password" placeholder={tp('newPassword')} value={newPwd} onChange={e => setNewPwd(e.target.value)}
                  autoFocus={editTarget.mode === 'set'}
                  className="w-full text-sm px-3 py-2 border border-gray-200 rounded-lg mb-2.5 outline-none focus:border-blue-400 focus:ring-1 focus:ring-blue-100" />
                <input type="password" placeholder={tp('confirmPassword')} value={confirmPwd} onChange={e => setConfirmPwd(e.target.value)}
                  onKeyDown={e => { if (e.key === 'Enter') void submitPassword() }}
                  className="w-full text-sm px-3 py-2 border border-gray-200 rounded-lg mb-1.5 outline-none focus:border-blue-400 focus:ring-1 focus:ring-blue-100" />
                <p className="text-[11px] text-gray-400 mb-1">{tp('passwordFormatHint')}</p>
              </>
            )}
            <div className="flex justify-end gap-2 mt-4">
              <button onClick={closeEdit} className="px-3.5 py-1.5 text-xs text-gray-500 hover:text-gray-700 hover:bg-gray-50 rounded-lg cursor-pointer" disabled={submitting}>
                {t('button.cancel')}
              </button>
              <button onClick={submitPassword} disabled={submitting}
                className="px-3.5 py-1.5 text-xs bg-blue-500 text-white rounded-lg hover:bg-blue-600 disabled:opacity-50 cursor-pointer transition-colors">
                {submitting ? tp('processing') : editTarget.mode === 'clear' ? tp('confirmClear') : t('button.confirm')}
              </button>
            </div>
          </div>
        </div>
      )}
      {/* SDK 升级确认弹窗（useSdkUpgradeConfirm 管理） */}
      {upgradeDialog}
    </div>
  )
}
