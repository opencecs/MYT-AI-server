// 缓存清理面板内容。

import { useState, useEffect } from 'react'
import * as MaintenanceService from '../../../../bindings/github.com/moyunteng/myt/services/maintsvc/maintenanceservicewrapper'
import { showToast } from '../../../components/ui/Toast'
import ConfirmDialog from '../../../components/ui/ConfirmDialog'
import { useConfirm } from '../../../hooks/ui/useConfirm'
import { useTranslation } from 'react-i18next'
import { useTaskQueue } from '../../../hooks/taskQueue/useTaskQueue'

interface CacheItem { key: string; label: string; sizeMB: number }

/** 缓存清理面板内容：展示设备缓存占用并执行清理（MaintenanceModal 内嵌页）。 */
export function CacheContent({ deviceIP, androidName, onClose }: { deviceIP: string; androidName: string; onClose?: () => void }) {
  const { t } = useTranslation()
  const { addTask, openPanel } = useTaskQueue()
  const [items, setItems] = useState<CacheItem[]>([])
  const [checked, setChecked] = useState<Record<string, boolean>>({})
  const [loading, setLoading] = useState(true)
  // 清理缓存二次确认（useConfirm 收编）
  const { confirmAction, setConfirmAction, ask } = useConfirm()

  const fetch = async () => {
    setLoading(true)
    try {
      const r = await MaintenanceService.GetAndroidCacheUsage(deviceIP, androidName) as any
      if (r.success && Array.isArray(r.items)) {
        setItems(r.items)
        setChecked(prev => {
          if (Object.keys(prev).length > 0) return prev
          const next: Record<string, boolean> = {}
          r.items.forEach((i: any) => { next[i.key] = true })
          return next
        })
      }
    } catch {} finally { setLoading(false) }
  }

  useEffect(() => { fetch() }, [deviceIP, androidName])

  const totalMB = items.reduce((s, i) => checked[i.key] ? s + i.sizeMB : s, 0)
  const allChecked = items.length > 0 && items.every(i => checked[i.key])

  const handleClean = () => {
    const categories = items.filter(i => checked[i.key] && i.sizeMB > 0).map(i => i.key)
    if (categories.length === 0) { showToast(t('maintenance:cache.selectItems')); return }
    ask(t('maintenance:cache.cleanTitle'), t('maintenance:cache.cleanMsg', { name: androidName, count: categories.length }), async () => {
      const taskId = await addTask({
        type: 'cleanCache',
        targets: [{ deviceIp: deviceIP, name: androidName, categories }],
        deviceIps: [deviceIP],
        total: 1,
      })
      if (taskId) {
        showToast(t('maintenance:cache.cleanTriggered'), 'success')
        openPanel(taskId)
        onClose?.()
      }
    }, t('maintenance:cache.confirmClean'))
  }

  return (
    <div className="space-y-3">
      <div className="text-xs text-gray-500">{t('maintenance:cache.android', { name: androidName })}</div>
      {loading ? <div className="text-xs text-gray-400 text-center py-4">{t('status.loading')}</div> : (
        <>
          <div className="flex items-center gap-2">
            <input type="checkbox" checked={allChecked} onChange={() => {
              const next: Record<string, boolean> = {}
              items.forEach(i => { next[i.key] = !allChecked })
              setChecked(next)
            }} className="w-3 h-3 border-gray-300 text-blue-500 focus:ring-blue-400" />
            <span className="text-[10px] text-gray-500">{t('button.selectAll')}</span>
          </div>
          <div className="divide-y divide-gray-100 border border-gray-200 rounded-lg overflow-hidden">
          {items.map(item => (
            <div key={item.key} className="px-3 py-2.5 flex items-center justify-between text-xs">
              <div className="flex items-center gap-2">
                <input type="checkbox" checked={!!checked[item.key]} onChange={() => setChecked(p => ({ ...p, [item.key]: !p[item.key] }))}
                  className="w-3 h-3 border-gray-300 text-blue-500 focus:ring-blue-400" />
                <span className="text-gray-600">{item.label}</span>
              </div>
              <span className="text-gray-400">{item.sizeMB > 0 ? `${item.sizeMB.toFixed(1)}MB` : '0MB'}</span>
            </div>
          ))}
        </div>
        </>
      )}
      <div className="flex items-center justify-between pt-2">
        <span className="text-[10px] text-gray-400">{t('maintenance:cache.selectedTotal', { size: totalMB > 0 ? `${totalMB.toFixed(1)}MB` : '0' })}</span>
        <div className="flex gap-2">
          <button onClick={fetch} disabled={loading} className="px-3 py-1.5 text-xs bg-white border border-gray-200 rounded hover:bg-blue-50 disabled:opacity-50 cursor-pointer">{t('button.refresh')}</button>
          <button onClick={handleClean} disabled={totalMB === 0}
            className="px-3 py-1.5 text-xs bg-orange-500 text-white rounded hover:bg-orange-600 disabled:opacity-50 cursor-pointer">
            {t('maintenance:cache.cleanSelected')}
          </button>
        </div>
      </div>
      {confirmAction && <ConfirmDialog title={confirmAction.title} message={confirmAction.message} confirmLabel={confirmAction.confirmLabel} onConfirm={() => { confirmAction.onConfirm(); setConfirmAction(null) }} onCancel={() => setConfirmAction(null)} />}
    </div>
  )
}
