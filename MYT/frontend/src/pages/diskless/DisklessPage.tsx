// 无盘（iSCSI）页壳。

import { useState, useEffect, useMemo, useRef, useCallback, memo } from 'react'
import { useTranslation } from 'react-i18next'
import { Events } from '@wailsio/runtime'
import * as DiscoverService from '../../../bindings/github.com/moyunteng/myt/services/discover/discoverservicewrapper'
import * as IscsiService from '../../../bindings/github.com/moyunteng/myt/services/iscsisvc/iscsiservicewrapper'
import * as SdkApiService from '../../../bindings/github.com/moyunteng/myt/services/sdkapi/sdkapiservicewrapper'
import { DeviceState } from '../../types/index'
import { mergeDeviceList } from '../../utils/device/deviceMerge'
import { useActiveTab } from '../../hooks/ui/useNavigation'
import { usePollingWhenActive } from '../../hooks/ui/usePolling'

import DeviceSidebar from '../../components/sidebar/DeviceSidebar'
import { useIscsiManager } from './useIscsiManager'
import { useIscsiTarget } from './useIscsiTarget'
import { IscsiWizardModal } from './IscsiWizardModal'
import { TargetPanel } from './TargetPanel'

interface OccupiedDisk {
  iqn: string
  deviceIP: string
}

/** 无盘（iSCSI）页壳：目标面板 + 向导弹窗 + 状态轮询。 */
function DisklessPage() {
  const { t } = useTranslation()
  const activeTab = useActiveTab()
  const [devices, setDevices] = useState<DeviceState[]>([])
  const [selectedIP, setSelectedIP] = useState('')
  const [showWizard, setShowWizard] = useState(false)
  const [occupiedDisks, setOccupiedDisks] = useState<Record<string, string>>({})
  const selectedIPRef = useRef(selectedIP)
  selectedIPRef.current = selectedIP

  const refreshOccupiedDisks = async () => {
    try {
      const list = await IscsiService.GetOccupiedDisks() as OccupiedDisk[]
      const map: Record<string, string> = {}
      if (Array.isArray(list)) {
        for (const d of list) map[d.iqn] = d.deviceIP
      }
      setOccupiedDisks(map)
    } catch (e) { console.warn('[iSCSI] GetOccupiedDisks failed:', e); setOccupiedDisks({}) }
  }

  const activeTabRef = useRef(activeTab)
  activeTabRef.current = activeTab

  const loadDevices = useCallback(async () => {
    try {
      const list = await DiscoverService.GetDeviceList() as DeviceState[]
      const online = list.filter(d => d.state === 0)
      setDevices(prev => mergeDeviceList(prev, online))
      if (online.length === 0) {
        if (selectedIPRef.current) setSelectedIP('')
        return
      }
      if (!selectedIPRef.current) setSelectedIP(online[0].ip)
      else if (!online.find(d => d.ip === selectedIPRef.current)) setSelectedIP(online[0].ip)
    } catch {}
  }, [])

  useEffect(() => {
    loadDevices()
    const off = Events.On('devicelist:updated', (ev: any) => {
      if (activeTabRef.current !== 'diskless') return
      const list = ev.data ?? ev
      if (Array.isArray(list)) setDevices(prev => mergeDeviceList(prev, list.filter((d: DeviceState) => d.state === 0)))
    })
    return () => { off() }
  }, [loadDevices])

  const wasActiveRef = useRef(activeTab === 'diskless')
  useEffect(() => {
    const isActive = activeTab === 'diskless'
    const was = wasActiveRef.current
    wasActiveRef.current = isActive
    if (isActive && !was) loadDevices()
  }, [activeTab, loadDevices])

  const selectedDevice = useMemo(() => devices.find(d => d.ip === selectedIP), [devices, selectedIP])
  const [sdkState, setSdkState] = useState<{ status: 'loading' | 'ok' | 'too_low' | 'error'; version: number; error: string }>({
    status: 'loading',
    version: 0,
    error: '',
  })
  useEffect(() => {
    if (!selectedIP) {
      setSdkState({ status: 'loading', version: 0, error: '' })
      return
    }
    let cancelled = false
    setSdkState({ status: 'loading', version: 0, error: '' })
    SdkApiService.GetAPIVersionInfo(selectedIP).then((info: any) => {
      if (cancelled) return
      const v = info?.currentVersion ?? 0
      setSdkState({ status: v >= 126 ? 'ok' : 'too_low', version: v, error: '' })
    }).catch((err: any) => {
      if (!cancelled) {
        setSdkState({ status: 'error', version: 0, error: String(err?.message ?? err ?? '') })
      }
    })
    return () => { cancelled = true }
  }, [selectedIP])
  const mgr = useIscsiManager(selectedIP)
  const target = useIscsiTarget()

  useEffect(() => {
    if (activeTab !== 'diskless') mgr.stopMountPolling()
  }, [activeTab, mgr.stopMountPolling])

  useEffect(() => {
    if (activeTab === 'diskless') refreshOccupiedDisks()
  }, [activeTab, selectedIP, mgr.storageStatus?.isMounted])
  // 常规轮询（usePollingWhenActive 收编：失活停摆，切回/切设备立即补刷一次）
  usePollingWhenActive('diskless', refreshOccupiedDisks, 5000, selectedIP !== '')

  const handleRefresh = () => {
    target.refreshStatus()
    target.refreshDisks()
    mgr.refreshSessions()
    mgr.refreshStorageMode()
    refreshOccupiedDisks()
  }

  return (
    <div className="flex h-full">
      <DeviceSidebar selectedIP={selectedIP} onSelect={setSelectedIP} activeTab="diskless" />
      <div className="flex-1 flex flex-col overflow-hidden p-5">
        {!selectedDevice ? (
          <div className="flex-1 flex flex-col items-center justify-center gap-2">
            <div className="w-12 h-12 rounded-full bg-gray-100 flex items-center justify-center">
              <svg className="w-6 h-6 text-gray-300" fill="none" viewBox="0 0 24 24" stroke="currentColor" strokeWidth={1.5}>
                <path strokeLinecap="round" strokeLinejoin="round" d="M5.25 14.25h13.5m-13.5 0a3 3 0 01-3-3m3 3a3 3 0 100 6h13.5a3 3 0 100-6m-16.5-3a3 3 0 013-3h13.5a3 3 0 013 3" />
              </svg>
            </div>
            <div className="text-sm text-gray-400">{t('diskless:page.selectDevice')}</div>
          </div>
        ) : sdkState.status === 'loading' ? (
          <div className="flex-1 flex flex-col items-center justify-center gap-2">
            <div className="text-sm text-gray-400">{t('diskless:page.loadingSdkVersion')}</div>
          </div>
        ) : sdkState.status === 'error' ? (
          <div className="flex-1 flex flex-col items-center justify-center gap-2">
            <div className="w-12 h-12 rounded-full bg-gray-100 flex items-center justify-center">
              <svg className="w-6 h-6 text-gray-300" fill="none" viewBox="0 0 24 24" stroke="currentColor" strokeWidth={1.5}>
                <path strokeLinecap="round" strokeLinejoin="round" d="M12 9v3.75m-9.303 3.376c-.866 1.5.217 3.374 1.948 3.374h14.71c1.73 0 2.813-1.874 1.948-3.374L13.949 3.378c-.866-1.5-3.032-1.5-3.898 0L2.697 16.126zM12 15.75h.007v.008H12v-.008z" />
              </svg>
            </div>
            <div className="text-sm text-gray-500 max-w-md text-center">{t('diskless:page.sdkCheckFailed', { error: sdkState.error })}</div>
          </div>
        ) : sdkState.status === 'too_low' ? (
          <div className="flex-1 flex flex-col items-center justify-center gap-2">
            <div className="w-12 h-12 rounded-full bg-gray-100 flex items-center justify-center">
              <svg className="w-6 h-6 text-gray-300" fill="none" viewBox="0 0 24 24" stroke="currentColor" strokeWidth={1.5}>
                <path strokeLinecap="round" strokeLinejoin="round" d="M12 9v3.75m-9.303 3.376c-.866 1.5.217 3.374 1.948 3.374h14.71c1.73 0 2.813-1.874 1.948-3.374L13.949 3.378c-.866-1.5-3.032-1.5-3.898 0L2.697 16.126zM12 15.75h.007v.008H12v-.008z" />
              </svg>
            </div>
            <div className="text-sm text-gray-400">{t('diskless:page.sdkVersionTooLow', { version: sdkState.version > 0 ? sdkState.version : t('diskless:page.unknownVersion') })}</div>
            <div className="text-xs text-gray-300">{t('diskless:page.sdkUpgradeHint')}</div>
          </div>
        ) : (
          <>
            <div className="flex items-center gap-3 mb-4 shrink-0">
              <h2 className="text-base font-semibold text-gray-800">{selectedDevice.ip}</h2>
              <span className="text-[10px] text-gray-400 bg-gray-100 px-1.5 py-0.5 rounded">{selectedDevice.device_type.toUpperCase()}</span>
              {mgr.storageStatus?.isMounted && (
                <span className="flex items-center gap-1 text-[10px] text-green-600 bg-green-50 px-1.5 py-0.5 rounded">
                  <span className="w-1.5 h-1.5 rounded-full bg-green-500" />
                  {t('diskless:page.disklessMode')}
                </span>
              )}
              <div className="flex-1" />
              <button onClick={handleRefresh} className="px-2.5 py-1 text-xs rounded-lg border border-gray-200 text-gray-500 hover:bg-gray-50 cursor-pointer">
                {t('button.refresh')}
              </button>
              {mgr.storageStatus !== null && !mgr.storageStatus.isMounted && (
                <button onClick={() => setShowWizard(true)} className="px-3 py-1 text-xs rounded-lg bg-blue-500 text-white hover:bg-blue-600 cursor-pointer">
                  {t('diskless:page.configureStorage')}
                </button>
              )}
            </div>
            <TargetPanel target={target} mgr={mgr} occupiedDisks={occupiedDisks} onRefreshOccupied={refreshOccupiedDisks} deviceIP={selectedIP} />
          </>
        )}
      </div>
      {showWizard && selectedDevice && (
        <IscsiWizardModal mgr={mgr} occupiedDisks={occupiedDisks} onClose={() => setShowWizard(false)} />
      )}
    </div>
  )
}

export default memo(DisklessPage)
