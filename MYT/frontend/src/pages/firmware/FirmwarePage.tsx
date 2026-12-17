// 固件管理页（版本列表 + 下载/刷写，刷写全走任务队列）。

import { useCallback, useEffect, useMemo, useRef, useState } from 'react'
import { useTranslation } from 'react-i18next'
import { Cpu, Loader2 } from 'lucide-react'
import DeviceList from '../host/components/deviceList/DeviceList'
import FirmwareVersionList from './FirmwareVersionList'
import FirmwareFlashPanel from './FirmwareFlashPanel'
import FirmwareFlashConfirm, { type FlashConfirmDevice } from './FirmwareFlashConfirm'
import { useFirmwareData } from './useFirmwareData'
import { useFirmwareDownloads, type FlashTargetDevice } from './useFirmwareDownloads'
import { useFirmwareFlashProgress } from './useFirmwareFlashProgress'
import {
  parseFirmwareVersionIdentity, parseFirmwareName, resolveFinalIdentity, type FirmwareItem, type DeviceIdentity,
} from '../../api/firmwareApi'
import type { DeviceState } from '../../types/index'
import * as DeviceDetailService from '../../../bindings/github.com/moyunteng/myt/services/devicesvc/devicedetailservicewrapper'
import { showToast } from '../../components/ui/Toast'
import { getErrorMessage } from '../../utils/ui/error'
import { useTaskQueue } from '../../hooks/taskQueue/useTaskQueue'
import type { TaskStatus } from '../../hooks/taskQueue/types'
import { isTerminal } from '../../hooks/taskQueue/taskQueueHelpers'

/**
 * 固件管理页：左侧白名单机型设备列表（r1q/q1/q1n/q1l，单选）+ 右侧内容。
 *
 * 匹配机制：不按 device_type 判断——「固件 name 解析机型+代际 ↔ 设备最终身份」
 * 双侧大小写归一比较。设备最终身份三级兜底（resolveFinalIdentity，唯一计算点）：
 * 固件版本串（get_host_ver 成功，真实机型权威来源——UDP 广播名与真实机型可能
 * 不符，实测 q1_v2 广播名实为 r1q 设备）→ device_name 解析 → 空身份。
 *
 * 刷写（任务队列化）：面板选中设备 → 确认弹窗（跨模式红字）→
 * SubmitFlashTask 提交 firmwareFlash 任务（Go worker 池 5 并发）→ 进度经
 * task:updated 回流（useFirmwareFlashProgress 派生，按 Details.fwId+deviceIp
 * 认领）→ 终态 toast（含跨模式「已切换/待确认」提示）。取消走任务面板通用取消。
 */
/**
 * 归一化设备上报的「固件版本」：v2 模式下 version 是设备名解析的代际标记
 * （"v2"，ParseVersion 产物——v2 主机协议 81/2375/8000 各数据源均无固件版本），
 * 纯代际标记返回空串 → 面板显示「未知」（代际信息由 FlashPanel 的 identity 展示）。
 * 真实固件版本串（如 "QL-r1q-...-v3"）原样返回。
 */
function normalizeFirmwareVersion(version: string): string {
  return /^v[0-3]$/.test(version.trim().toLowerCase()) ? '' : version
}

/** 固件管理页：版本列表 + 固件下载/刷写入口（单选设备刷写）。 */
export default function FirmwarePage() {
  const { t } = useTranslation('firmware')
  const { tasks } = useTaskQueue()
  // versionIdentityMap：device_id → 版本串解析出的真实身份（查到才写入），
  // 写入走 ref + bump 版本号——useMemo **浅拷贝出新 Map 引用**（直接返回 ref.current
  // 引用恒同，bump 不会触发 useFirmwareData 的 matches 重算，匹配停留在
  // device_name 身份）。拷贝是 O(n)（设备数级别），bump 频率=选中设备查询，可忽略。
  const versionIdentityRef = useRef(new Map<string, DeviceIdentity | null>())
  const [versionIdentityVersion, setVersionIdentityVersion] = useState(0)
  const versionIdentityMap = useMemo(
    () => new Map(versionIdentityRef.current),
    [versionIdentityVersion],
  )

  const { devices, deviceIdentityOf, matches, fwLoading, fwError, scanning, refreshDevices, reloadFirmwares } =
    useFirmwareData(versionIdentityMap)
  // 目标固件身份解析：useFirmwareData 内部用 fwIdentities 匹配，这里对选定固件
  // 同源解析一次（parseFirmwareName 与匹配共用实现，保证 target_mode 与列表一致）
  const fwIdentitiesOf = (fw: FirmwareItem) => parseFirmwareName(fw.name, fw)
  // 下载管理：Go 侧拉包（hotlink 规避）+ 进度事件 + 已缓存标记
  const allMatchedFirmwares = useMemo(() => matches.flatMap(m => m.firmwares), [matches])
  const firmwareVersionsRef = useRef<Map<number, string>>(new Map())
  firmwareVersionsRef.current = new Map(allMatchedFirmwares.map(fw => [fw.id, fw.version]))
  const dl = useFirmwareDownloads(allMatchedFirmwares)
  // 单选设备（DeviceList singleSelect：点行选中高亮，不进多选链路）
  const [selected, setSelected] = useState<DeviceState | null>(null)
  const [currentVersion, setCurrentVersion] = useState('')
  const [versionLoading, setVersionLoading] = useState(false)
  const [versionError, setVersionError] = useState('')
  const [confirmOpen, setConfirmOpen] = useState(false)
  // 目标固件受控选定：显式点击列表条目才设定；设备切换/掉出列表时清空
  // （强制显式选择——隐式取 firmwares[0] 会让用户误刷非预期版本）
  const [selectedFwId, setSelectedFwId] = useState<number | null>(null)

  // 选中设备掉出列表（被删除/清退）→ 移除焦点选中
  useEffect(() => {
    if (selected && !devices.some(d => d.device_id === selected.device_id)) setSelected(null)
  }, [devices, selected])

  // 焦点设备变化（含清空）→ 清目标固件选定（强制显式选择）
  useEffect(() => {
    setSelectedFwId(null)
  }, [selected?.device_id])

  // 焦点设备变化 → 查当前固件版本（RefreshDeviceInfo；失败置错误态，显示「设备可能离线」）。
  // 查到版本串同时解析真实身份写入 versionIdentityRef——matches/面板/标题随之同源更新。
  useEffect(() => {
    setCurrentVersion('')
    setVersionError('')
    if (!selected) return
    let cancelled = false
    setVersionLoading(true)
    DeviceDetailService.RefreshDeviceInfo(selected.ip).then((info: any) => {
      if (cancelled) return
      const raw = info?.version || ''
      setCurrentVersion(normalizeFirmwareVersion(raw))
      const identity = parseFirmwareVersionIdentity(raw)
      versionIdentityRef.current.set(selected.device_id, identity)
      setVersionIdentityVersion(v => v + 1)
    }).catch((err: unknown) => {
      if (!cancelled) setVersionError(err instanceof Error ? err.message : String(err))
    }).finally(() => {
      if (!cancelled) setVersionLoading(false)
    })
    return () => { cancelled = true }
  }, [selected])

  // 焦点设备的最终身份（三级兜底，与 matches 同源——resolveFinalIdentity）
  const identity: DeviceIdentity | null = selected
    ? resolveFinalIdentity(
        versionIdentityRef.current.get(selected.device_id) ?? undefined,
        deviceIdentityOf.get(selected.device_id),
      )
    : null
  const match = selected ? matches.find(m => m.device.device_id === selected.device_id) ?? null : null
  const firmwares = match?.firmwares ?? []
  // 目标固件：受控选定（selectedFwId 必须在当前匹配列表内，否则视为未选定）
  const selectedFw: FirmwareItem | null = firmwares.find(fw => fw.id === selectedFwId) ?? null

  const handleSelectFw = useCallback((fw: FirmwareItem) => {
    setSelectedFwId(fw.id)
  }, [])

  const handleDownload = useCallback((fw: FirmwareItem) => {
    void dl.startDownload(fw)
  }, [dl])

  const handleCancelDownload = useCallback((fwId: number) => {
    void dl.cancelDownload(fwId)
  }, [dl])

  // ====== 刷写（任务队列化） ======
  // 刷写目标设备：选中设备（单台），须在线（跨模式不剔除——确认弹窗红字警示后由用户决定）。
  const flashTargets = useMemo(
    () => (selected && selected.state === 0 ? [selected] : []),
    [selected],
  )
  // 认领用 IP 列表只按选中设备（不看在线状态）：设备重启期/收口后掉线时
  // state 变化会让依赖 flashTargets 的列表清空 → 进度认领失效 → 终态横幅闪没。
  // flashTargets 保留在线过滤，仅用于提交入口。
  const flashTargetIPs = useMemo(() => (selected ? [selected.ip] : []), [selected])

  // 本页设备×选定固件的刷写进度（task:updated 驱动）
  const flashProgressMap = useFirmwareFlashProgress(flashTargetIPs, selectedFwId ?? 0)

  // 确认弹窗数据：每台的 deviceGen（最终身份）+ 跨模式标记
  const confirmDevices = useMemo<FlashConfirmDevice[]>(() => {
    const targetGen = selectedFw ? fwIdentitiesOf(selectedFw)?.gen ?? '' : ''
    return flashTargets.map(d => {
      const devIdentity = resolveFinalIdentity(
        versionIdentityRef.current.get(d.device_id) ?? undefined,
        deviceIdentityOf.get(d.device_id),
      )
      return {
        device: d,
        deviceGen: devIdentity?.gen ?? '',
        crossMode: !!targetGen && !!devIdentity?.gen && targetGen !== devIdentity.gen,
      }
    })
  }, [flashTargets, selectedFw, deviceIdentityOf, fwIdentitiesOf])

  const handleFlash = useCallback(() => {
    if (!selectedFw) return
    if (flashTargets.length === 0) {
      showToast(t('panel.flashNoDevice'), 'warning')
      return
    }
    setConfirmOpen(true)
  }, [selectedFw, flashTargets, t])

  const handleFlashConfirm = useCallback(() => {
    if (!selectedFw || confirmDevices.length === 0) return
    const targets: FlashTargetDevice[] = confirmDevices.map(d => ({
      deviceIp: d.device.ip,
      name: d.device.device_name,
      deviceGen: d.deviceGen,
    }))
    dl.submitFlash(selectedFw, targets).then(taskId => {
      showToast(t('panel.flashQueued', { count: targets.length }), 'success')
      void taskId
    }).catch((err: unknown) => {
      showToast(getErrorMessage(err), 'error')
    })
  }, [dl, selectedFw, confirmDevices, t])

  // firmwareFlash 任务终态 toast（进度由任务面板/面板进度条展示；终态统一反馈）。
  // 认领口径：任务 deviceIps 与本页设备有交集（Details.fwId 平铺顶层 fwId）。
  const deviceIPSetRef = useRef(new Set<string>())
  deviceIPSetRef.current = new Set(devices.map(d => d.ip))
  const seenTerminalRef = useRef(new Set<string>())
  // 记录各 firmwareFlash 任务上一帧状态：仅消费「非终态 → 终态」迁移，首次挂载见到的历史终态不重放 toast
  const prevFlashStatusRef = useRef(new Map<string, TaskStatus>())
  // 收口后延迟重查选中设备的版本信息：设备刷写完成仍在重启，立即查必失败；
  // 45s 给重启 + SDK 拉起留时间。只更新版本显示，卸载时取消。
  // selectedRef 按 render 期同步（与 deviceIPSetRef 同模式），供定时器回调读取最新选中。
  const selectedRef = useRef<DeviceState | null>(selected)
  selectedRef.current = selected
  const refreshTimerRef = useRef<ReturnType<typeof setTimeout> | null>(null)
  useEffect(() => () => {
    if (refreshTimerRef.current !== null) clearTimeout(refreshTimerRef.current)
  }, [])
  useEffect(() => {
    for (const task of tasks) {
      if (task.type !== 'firmwareFlash') continue
      const prevStatus = prevFlashStatusRef.current.get(task.id)
      prevFlashStatusRef.current.set(task.id, task.status)
      if (!isTerminal(task.status)) continue
      if (seenTerminalRef.current.has(task.id)) continue
      // 首次见到即终态（历史持久化任务）静默登记，避免切入固件页重放历史 toast
      if (prevStatus === undefined || isTerminal(prevStatus)) {
        seenTerminalRef.current.add(task.id)
        continue
      }
      const related = (task.deviceIps ?? []).filter(ip => deviceIPSetRef.current.has(ip))
      if (related.length === 0) continue
      seenTerminalRef.current.add(task.id)
      if (task.status === 'completed') {
        const version = (task as Record<string, unknown>).version as string
          || firmwareVersionsRef.current.get((task as Record<string, unknown>).fwId as number) || ''
        showToast(
          version
            ? t('panel.flashDone', { count: related.length, version })
            : t('panel.flashDoneNoVersion', { count: related.length }),
          'success',
        )
        // 收口后延迟重查（设备可能仍在重启）：更新选中设备的版本显示与身份。
        if (refreshTimerRef.current !== null) clearTimeout(refreshTimerRef.current)
        refreshTimerRef.current = setTimeout(() => {
          refreshTimerRef.current = null
          const sel = selectedRef.current
          if (!sel) return
          DeviceDetailService.RefreshDeviceInfo(sel.ip).then((info: any) => {
            if (sel.device_id !== selectedRef.current?.device_id) return
            const raw = info?.version || ''
            setCurrentVersion(normalizeFirmwareVersion(raw))
            const identity = parseFirmwareVersionIdentity(raw)
            versionIdentityRef.current.set(sel.device_id, identity)
            setVersionIdentityVersion(v => v + 1)
          }).catch(() => {
            // 设备重启后可能仍不可达，静默——版本错误态由既有查询流程负责
          })
        }, 45_000)
      } else if (task.status === 'failed') {
        showToast(t('panel.flashFailedToast', { count: related.length, reason: task.error || '' }), 'error')
      }
      // canceled 不 toast（用户主动取消，任务面板有终态）
    }
  }, [tasks, t])

  // ====== DeviceList 回调（singleSelect 单选模式，多选/容器链路传空实现） ======
  const handleToggleDeviceExpand = useCallback(() => {}, [])

  return (
    <div className="flex h-full">
      {/* 单选模式（固件页）：点行选中高亮，刷写目标 = 选中设备 */}
      <DeviceList
        devices={devices}
        selectedDevice={selected}
        selectedDeviceIds={EMPTY_IDS}
        viewMode={undefined}
        scanning={scanning}
        pendingDevices={[]}
        onSelect={setSelected}
        onToggleSelect={noop}
        onSelectAll={noop}
        onDeselectAll={noop}
        onCreateInstance={noopCreate}
        onRefresh={refreshDevices}
        onAuthEntry={null}
        onDeleteEntry={null}
        androidGroups={EMPTY_GROUPS}
        expandedDeviceIds={EMPTY_EXPANDED}
        onToggleDeviceExpand={handleToggleDeviceExpand}
        onToggleAndroidSelect={noop}
        onExcludeAndroidFromDevice={noopExclude}
        selectedAndroidIds={EMPTY_IDS}
        singleSelect
      />
      <div className="flex-1 min-w-0 overflow-auto p-5">
        <div className="mb-4">
          <h1 className="flex items-center gap-2 text-lg font-semibold text-gray-800">
            <Cpu size={18} className="text-blue-500" />
            {t('page.title')}
          </h1>
          <p className="mt-0.5 text-xs text-gray-400">{t('page.subtitle')}</p>
        </div>
        {!selected ? (
          <div className="flex flex-col items-center justify-center gap-2 py-24 text-sm text-gray-400">
            <Cpu size={28} className="text-gray-300" />
            {t('panel.noDevice')}
          </div>
        ) : (
          <div className="grid grid-cols-1 xl:grid-cols-[1fr_320px] gap-5">
            <section>
              <h2 className="mb-2.5 text-sm font-medium text-gray-700">
                {t('list.title')}
                {identity?.model && (
                  <span className="ml-1.5 text-[11px] text-gray-400">
                    ({identity.model.toUpperCase()}{identity.gen ? ` ${identity.gen.toUpperCase()}` : ''})
                  </span>
                )}
                {fwLoading && <Loader2 size={13} className="inline ml-2 animate-spin text-gray-400" />}
              </h2>
              <FirmwareVersionList
                firmwares={firmwares}
                currentVersion={currentVersion}
                deviceGen={identity?.gen ?? ''}
                loading={fwLoading}
                error={fwError}
                onRetry={reloadFirmwares}
                onDownload={handleDownload}
                onCancelDownload={handleCancelDownload}
                dlStates={dl.dlStates}
                cachedIds={dl.cachedIds}
                selectedFwId={selectedFwId}
                onSelect={handleSelectFw}
              />
            </section>
            <aside>
              <h2 className="mb-2.5 text-sm font-medium text-gray-700">{t('panel.title')}</h2>
              <FirmwareFlashPanel
                device={selected}
                identity={identity}
                currentVersion={currentVersion}
                versionLoading={versionLoading}
                versionError={versionError}
                selectedFw={selectedFw}
                cached={!!selectedFw && dl.cachedIds.has(selectedFw.id)}
                flashProgress={selected ? flashProgressMap.get(selected.ip) ?? null : null}
                onFlash={handleFlash}
              />
            </aside>
          </div>
        )}
      </div>
      <FirmwareFlashConfirm
        devices={confirmDevices}
        fw={selectedFw}
        targetGen={selectedFw ? fwIdentitiesOf(selectedFw)?.gen ?? '' : ''}
        open={confirmOpen}
        onClose={() => setConfirmOpen(false)}
        onConfirm={handleFlashConfirm}
      />
    </div>
  )
}

/** singleSelect 模式下 DeviceList 不会用到的多选/容器链路回调：统一空实现（同 RomPage 惯例） */
const noop = () => {}
const noopCreate = (_device: unknown) => {}
const noopExclude = (_androidId: string, _deviceId: string) => {}
const EMPTY_IDS: Set<string> = new Set()
const EMPTY_EXPANDED: Set<string> = new Set()
const EMPTY_GROUPS: Record<string, never[]> = {}
