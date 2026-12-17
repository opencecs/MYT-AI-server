// iSCSI Target 状态 hook（轮询与刷新）。

import { useState, useEffect, useCallback } from 'react'
import { useTranslation } from 'react-i18next'
import * as IscsiTargetService from '../../../bindings/github.com/moyunteng/myt/services/iscsisvc/iscsitargetservicewrapper'
import { showToast } from '../../components/ui/Toast'

export interface TargetStatus {
  running: boolean
  iqn: string
  portal: string
  apiAddr: string
}

export interface DiskInfo {
  name: string
  lun: number
  size_gb: number
  type: string
  iqn: string
  storagePath: string
}

export interface IscsiTarget {
  status: TargetStatus
  disks: DiskInfo[]
  loading: boolean
  refreshStatus: () => Promise<void>
  refreshDisks: () => Promise<void>
  startTarget: () => Promise<void>
  stopTarget: () => Promise<void>
  createDisk: (name: string, sizeGB: number, storageDir: string, diskType?: string) => Promise<boolean>
  deleteDisk: (name: string, force?: boolean) => Promise<boolean>
  resizeDisk: (deviceIP: string, name: string, newSizeGB: number) => Promise<boolean>
}

/** iSCSI Target 状态 hook：目标列表/会话/端口轮询与刷新。 */
export function useIscsiTarget(): IscsiTarget {
  const { t } = useTranslation()
  const [status, setStatus] = useState<TargetStatus>({ running: false, iqn: '', portal: '', apiAddr: '' })
  const [disks, setDisks] = useState<DiskInfo[]>([])
  const [loading, setLoading] = useState(false)

  const refreshStatus = useCallback(async () => {
    try {
      const s = await IscsiTargetService.GetTargetStatus() as TargetStatus
      setStatus(s)
    } catch (e) {
      console.warn('[iSCSI Target] GetTargetStatus failed:', e)
    }
  }, [])

  const refreshDisks = useCallback(async () => {
    try {
      const list = await IscsiTargetService.ListDisks() as DiskInfo[]
      setDisks(list || [])
    } catch (e) {
      console.warn('[iSCSI Target] ListDisks failed:', e)
    }
  }, [])

  useEffect(() => {
    refreshStatus()
    refreshDisks()
  }, [refreshStatus, refreshDisks])

  const startTarget = async () => {
    setLoading(true)
    try {
      await IscsiTargetService.StartTarget()
      showToast(t('diskless:toast.targetStarted'))
      await refreshStatus()
    } catch (e: any) {
      showToast(t('diskless:toast.targetStartFailed', { error: e }), 'error')
    } finally {
      setLoading(false)
    }
  }

  const stopTarget = async () => {
    setLoading(true)
    try {
      await IscsiTargetService.StopTarget()
      showToast(t('diskless:toast.targetStopped'))
      await refreshStatus()
    } catch (e: any) {
      showToast(t('diskless:toast.targetStopFailed', { error: e }), 'error')
    } finally {
      setLoading(false)
    }
  }

  const createDisk = async (name: string, sizeGB: number, storageDir: string, diskType: string = 'fixed'): Promise<boolean> => {
    if (!name.trim()) { showToast(t('diskless:toast.enterDiskName'), 'error'); return false }
    const intSize = Math.floor(sizeGB)
    if (intSize <= 0 || intSize !== sizeGB) { showToast(t('diskless:toast.enterIntegerDiskSize'), 'error'); return false }
    setLoading(true)
    try {
      const result = await IscsiTargetService.CreateDisk(name.trim(), intSize, diskType, storageDir) as any
      showToast(t('diskless:toast.diskCreated', { lun: result?.lun ?? '-' }))
      await refreshDisks()
      return true
    } catch (e: any) {
      showToast(t('diskless:toast.createFailed', { error: e }), 'error')
      return false
    } finally {
      setLoading(false)
    }
  }

  const deleteDisk = async (name: string, force: boolean = false): Promise<boolean> => {
    if (!name.trim()) { showToast(t('diskless:toast.enterDiskName'), 'error'); return false }
    setLoading(true)
    try {
      await IscsiTargetService.DeleteDisk(name.trim(), force)
      showToast(t('diskless:toast.diskDeleted'))
      await refreshDisks()
      return true
    } catch (e: any) {
      showToast(t('diskless:toast.deleteFailed', { error: e }), 'error')
      return false
    } finally {
      setLoading(false)
    }
  }

  const resizeDisk = async (deviceIP: string, name: string, newSizeGB: number): Promise<boolean> => {
    if (!name.trim()) { showToast(t('diskless:toast.diskNameEmpty'), 'error'); return false }
    const intSize = Math.floor(newSizeGB)
    if (intSize <= 0 || intSize !== newSizeGB) { showToast(t('diskless:toast.enterValidNewSize'), 'error'); return false }
    setLoading(true)
    try {
      const res = await IscsiTargetService.ResizeDisk(deviceIP, name.trim(), intSize) as any
      if (res && res.success === false) {
        showToast(t('diskless:toast.resizeFailed', { error: res.warning || '设备端扩容返回失败' }), 'error')
        await refreshDisks()
        return false
      }
      if (res?.warning) {
        showToast(res.warning, 'warning')
      } else {
        showToast(t('diskless:toast.diskResized', { name, size: intSize }))
      }
      await refreshDisks()
      return true
    } catch (e: any) {
      showToast(t('diskless:toast.resizeFailed', { error: e }), 'error')
      return false
    } finally {
      setLoading(false)
    }
  }

  return {
    status, disks, loading,
    refreshStatus, refreshDisks,
    startTarget, stopTarget,
    createDisk, deleteDisk, resizeDisk,
  }
}
