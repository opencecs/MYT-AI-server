// 批量上传弹窗（多实例文件上传：支持记住本地目录快选 + 拖拽 + 任意文件添加）。

import { useState, useRef, useEffect, useCallback, useMemo } from 'react'
import { useTranslation } from 'react-i18next'
import {
  AlertCircle,
  Check,
  ChevronDown,
  ChevronUp,
  Folder,
  FolderOpen,
  FolderOutput,
  FolderSync,
  FolderUp,
  Plus,
  RefreshCw,
  RotateCcw,
  Search,
  Smartphone,
  Trash2,
  Upload,
  X,
} from 'lucide-react'
import { AndroidInfo } from '../../../../types/index'
import * as FileService from '../../../../../bindings/github.com/moyunteng/myt/services/sdkapi/file/fileservice'
import { UploadFileEntry } from '../../../../../bindings/github.com/moyunteng/myt/services/sdkapi/file/models'
import { useTaskQueue, registerTaskAbort, unregisterTaskAbort } from '../../../../hooks/taskQueue/useTaskQueue'
import type { DeviceProgress, TargetProgress } from '../../../../hooks/taskQueue/types'
import { showToast } from '../../../../components/ui/Toast'
import { getErrorMessage } from '../../../../utils/ui/error'
import { useModalEnter, animateModalOut } from '../../../../hooks/ui/anim/useModalAnimation'
import { Events } from '@wailsio/runtime'
import { UPLOAD_DEFAULT_DIR } from './uploadDirOptions'
import UploadDirChips from './UploadDirChips'

interface Props {
  selectedAndroids: AndroidInfo[]
  notes: Record<string, string>
  onClose: () => void
}

/** 窗口文件拖拽事件载荷（Go 端 registerFileDropHandler emit） */
interface DroppedFilesPayload {
  targetId: string
  entries: UploadFileEntry[]
}

/** 本地目录前端快速缓存键（与 Go config.json 持久层双写，避免首次渲染闪烁） */
const LOCAL_DIR_CACHE_KEY = 'myt:batch-upload:local-dir'
const MAX_VISIBLE_MACHINES = 6

const INSTALLABLE_EXTS = new Set(['.apk', '.apks', '.xapk', '.ipa'])
const MEDIA_EXTS = new Set(['.jpg', '.jpeg', '.png', '.gif', '.webp', '.bmp', '.mp4', '.mov', '.mkv', '.avi', '.mp3', '.wav', '.aac', '.flac'])
const ARCHIVE_EXTS = new Set(['.zip', '.rar', '.7z', '.tar', '.gz', '.bz2', '.xz'])

/** 字节数转 B/KB/MB/GB 可读文本。 */
function formatSize(bytes: number): string {
  if (bytes < 1024) return `${bytes}B`
  if (bytes < 1024 * 1024) return `${(bytes / 1024).toFixed(1)}KB`
  if (bytes < 1024 * 1024 * 1024) return `${(bytes / 1024 / 1024).toFixed(1)}MB`
  return `${(bytes / 1024 / 1024 / 1024).toFixed(2)}GB`
}

/** 路径归一化比较（Windows 忽略大小写与尾部斜杠） */
function samePath(a: string, b: string): boolean {
  const norm = (s: string) => s.trim().replace(/[\\/]+$/, '').replace(/\//g, '\\').toLowerCase()
  return norm(a) !== '' && norm(a) === norm(b)
}

/** 文件扩展名徽章配色与标签 */
function extBadgeStyle(extRaw: string): { label: string; cls: string; tag?: string } {
  const ext = (extRaw || '').toLowerCase()
  const label = ext.replace(/^\./, '').toUpperCase().slice(0, 5) || 'FILE'
  if (ext === '.apk' || ext === '.ipa') {
    return { label, cls: 'bg-[#ecfdf5] text-[#059669] border-[#a7f3d0]', tag: 'apk' }
  }
  if (ext === '.apks' || ext === '.xapk') {
    return { label, cls: 'bg-[#eef2ff] text-[#4f46e5] border-[#c7d2fe]', tag: 'apks' }
  }
  if (MEDIA_EXTS.has(ext)) {
    return { label, cls: 'bg-[#fff7ed] text-[#d97706] border-[#fed7aa]' }
  }
  if (ARCHIVE_EXTS.has(ext)) {
    return { label, cls: 'bg-[#f0f9ff] text-[#0284c7] border-[#bae6fd]' }
  }
  return { label, cls: 'bg-[#f3f4f6] text-[#4b5563] border-[#e5e7eb]' }
}

function BatchUploadModal({ selectedAndroids, notes, onClose }: Props) {
  const { t } = useTranslation()
  const rootRef = useRef<HTMLDivElement>(null)
  const closingRef = useRef(false)
  useModalEnter(rootRef)

  // 本地目录与目录内文件
  const [defaultDir, setDefaultDir] = useState('')
  const [localDir, setLocalDir] = useState(() => localStorage.getItem(LOCAL_DIR_CACHE_KEY) || '')
  const [dirFiles, setDirFiles] = useState<UploadFileEntry[]>([])
  const [dirLoading, setDirLoading] = useState(true)
  const [dirError, setDirError] = useState<string | null>(null)
  const [search, setSearch] = useState('')

  // 额外拖入或通过系统对话框选取的不在当前目录的文件
  const [extraFiles, setExtraFiles] = useState<UploadFileEntry[]>([])
  const extraFilesRef = useRef<UploadFileEntry[]>([])
  extraFilesRef.current = extraFiles
  const scanSeqRef = useRef(0)
  // 勾选的文件路径集合（来源可以是目录文件或外部文件）
  const [selectedPaths, setSelectedPaths] = useState<Set<string>>(() => new Set())

  const [picking, setPicking] = useState(false)
  const [pickingDir, setPickingDir] = useState(false)
  const [dragActive, setDragActive] = useState(false)
  const [machinesExpanded, setMachinesExpanded] = useState(false)

  // 上传选项
  const [autoGrant, setAutoGrant] = useState(false)
  const [targetDir, setTargetDir] = useState('')
  const { addTask, updateTask } = useTaskQueue()

  const requestClose = useCallback(() => {
    if (closingRef.current) return
    closingRef.current = true
    animateModalOut(rootRef.current, () => {
      closingRef.current = false
      onClose()
    })
  }, [onClose])

  // Escape 关闭弹窗
  useEffect(() => {
    const onKeyDown = (e: KeyboardEvent) => {
      if (e.key === 'Escape') requestClose()
    }
    window.addEventListener('keydown', onKeyDown)
    return () => window.removeEventListener('keydown', onKeyDown)
  }, [requestClose])

  // 扫描指定本地目录（使用序号守卫防止快切目录时旧请求晚到覆盖新目录结果）
  const scanDirectory = useCallback(async (dir: string) => {
    const seq = ++scanSeqRef.current
    setDirLoading(true)
    setDirError(null)
    try {
      const list = await FileService.ScanDirUploadFiles(dir)
      if (seq !== scanSeqRef.current) return
      const items = Array.isArray(list) ? list : []
      setDirFiles(items)
      // 剔除当前目录中已不存在的目录文件勾选，但始终保留外部拖入/添加文件的勾选
      const validPaths = new Set([
        ...items.map(f => f.path),
        ...extraFilesRef.current.map(f => f.path),
      ])
      setSelectedPaths(prev => {
        if (prev.size === 0) return prev
        const next = new Set<string>()
        for (const p of prev) {
          if (validPaths.has(p)) next.add(p)
        }
        return next
      })
    } catch (err) {
      if (seq !== scanSeqRef.current) return
      setDirFiles([])
      setDirError(getErrorMessage(err))
    } finally {
      if (seq === scanSeqRef.current) {
        setDirLoading(false)
      }
    }
  }, [])

  // 初始化读取默认目录与用户记忆的本地目录
  useEffect(() => {
    let alive = true
    ;(async () => {
      try {
        const [def, saved] = await Promise.all([
          FileService.GetUploadDir(),
          FileService.GetBatchUploadDir(),
        ])
        if (!alive) return
        const resolvedDef = def || ''
        const resolvedDir = saved || resolvedDef
        setDefaultDir(resolvedDef)
        setLocalDir(resolvedDir)
        if (resolvedDir) localStorage.setItem(LOCAL_DIR_CACHE_KEY, resolvedDir)
        await scanDirectory(resolvedDir)
      } catch (err) {
        if (!alive) return
        setDirLoading(false)
        setDirError(getErrorMessage(err))
      }
    })()
    return () => {
      alive = false
      scanSeqRef.current++
    }
  }, [scanDirectory])

  const dirFilePathSet = useMemo(() => new Set(dirFiles.map(f => f.path)), [dirFiles])

  // 当目录里出现了同名路径时，自动从 extraFiles 去重
  const visibleExtraFiles = useMemo(
    () => extraFiles.filter(f => !dirFilePathSet.has(f.path)),
    [extraFiles, dirFilePathSet],
  )

  // 合并列表：外部拖入/添加文件置顶，目录内文件紧随其后
  const allEntries = useMemo(
    () => [...visibleExtraFiles, ...dirFiles],
    [visibleExtraFiles, dirFiles],
  )

  // 搜索过滤
  const filteredEntries = useMemo(() => {
    const q = search.trim().toLowerCase()
    if (!q) return allEntries
    return allEntries.filter(f => f.name.toLowerCase().includes(q))
  }, [allEntries, search])

  // 最终将上传的已选文件（严格与界面勾选一致）
  const selectedFiles = useMemo(
    () => allEntries.filter(f => selectedPaths.has(f.path)),
    [allEntries, selectedPaths],
  )

  const totalSelectedSize = useMemo(
    () => selectedFiles.reduce((acc, f) => acc + (f.size || 0), 0),
    [selectedFiles],
  )

  // 合并新增文件（来自拖拽或系统文件选择对话框）：若已在目录中直接勾选，否则放入外部文件并勾选
  const mergeIncomingEntries = useCallback((incoming: UploadFileEntry[]) => {
    if (!incoming?.length) return
    const existingDirPaths = new Set(dirFiles.map(f => f.path))
    setExtraFiles(prev => {
      const seen = new Set(prev.map(f => f.path))
      const next = [...prev]
      for (const nf of incoming) {
        if (!existingDirPaths.has(nf.path) && !seen.has(nf.path)) {
          seen.add(nf.path)
          next.unshift(nf)
        }
      }
      return next
    })
    setSelectedPaths(prev => {
      const next = new Set(prev)
      for (const nf of incoming) next.add(nf.path)
      return next
    })
  }, [dirFiles])

  // 监听窗口文件拖拽：落点命中本弹窗 dropzone 时合并并自动勾选
  useEffect(() => {
    const off = Events.On('files-dropped', (ev: unknown) => {
      const payload = ((ev as { data?: DroppedFilesPayload })?.data ?? ev) as DroppedFilesPayload
      if (payload.targetId !== 'batch-upload-dropzone' || !payload.entries?.length) return
      setDragActive(false)
      mergeIncomingEntries(payload.entries)
    })
    return () => { off() }
  }, [mergeIncomingEntries])

  // 更改本地目录并持久化记忆
  const handleSelectLocalDir = async () => {
    if (pickingDir) return
    setPickingDir(true)
    try {
      const picked = await FileService.SelectDirectory(localDir || defaultDir)
      if (!picked) return
      await FileService.SetBatchUploadDir(picked)
      localStorage.setItem(LOCAL_DIR_CACHE_KEY, picked)
      setLocalDir(picked)
      setSearch('')
      // 切换目录时只保留外部拖入文件的勾选，避免残留上一个目录的不可见勾选
      setSelectedPaths(new Set(extraFilesRef.current.map(f => f.path)))
      await scanDirectory(picked)
      showToast(t('host:batchUpload.localDirSaved', { defaultValue: '已切换并记住本地目录' }), 'success')
    } catch (err) {
      const msg = getErrorMessage(err)
      if (!/取消|cancel/i.test(msg)) {
        showToast(msg, 'error')
      }
    } finally {
      setPickingDir(false)
    }
  }

  // 恢复默认本地目录
  const handleResetLocalDir = async () => {
    if (!defaultDir) return
    try {
      await FileService.SetBatchUploadDir('')
      localStorage.setItem(LOCAL_DIR_CACHE_KEY, defaultDir)
      setLocalDir(defaultDir)
      setSearch('')
      setSelectedPaths(new Set(extraFilesRef.current.map(f => f.path)))
      await scanDirectory(defaultDir)
      showToast(t('host:batchUpload.localDirReset', { defaultValue: '已恢复默认本地目录' }), 'success')
    } catch (err) {
      showToast(getErrorMessage(err), 'error')
    }
  }

  // 在系统资源管理器中打开当前本地目录
  const handleOpenLocalDir = async () => {
    try {
      await FileService.OpenLocalDir(localDir)
    } catch (err) {
      showToast(getErrorMessage(err), 'error')
    }
  }

  // 刷新当前目录（保留已勾选项中仍存在的目录文件 + 所有外部文件）
  const handleRefreshDir = async () => {
    await scanDirectory(localDir)
  }

  // 通过系统对话框追加任意文件
  const handlePickFiles = async () => {
    if (picking) return
    setPicking(true)
    try {
      const list = await FileService.SelectUploadFiles(localDir || '')
      if (Array.isArray(list) && list.length > 0) {
        mergeIncomingEntries(list)
      }
    } catch {
      // 用户取消或失败，静默处理
    } finally {
      setPicking(false)
    }
  }

  const toggleFile = (path: string) => {
    setSelectedPaths(prev => {
      const next = new Set(prev)
      if (next.has(path)) next.delete(path)
      else next.add(path)
      return next
    })
  }

  const handleRemoveExtra = (path: string) => {
    setExtraFiles(prev => prev.filter(f => f.path !== path))
    setSelectedPaths(prev => {
      if (!prev.has(path)) return prev
      const next = new Set(prev)
      next.delete(path)
      return next
    })
  }

  const allFilteredSelected =
    filteredEntries.length > 0 && filteredEntries.every(f => selectedPaths.has(f.path))
  const someFilteredSelected =
    filteredEntries.some(f => selectedPaths.has(f.path)) && !allFilteredSelected

  const handleToggleSelectAll = () => {
    setSelectedPaths(prev => {
      const next = new Set(prev)
      if (allFilteredSelected) {
        for (const f of filteredEntries) next.delete(f.path)
      } else {
        for (const f of filteredEntries) next.add(f.path)
      }
      return next
    })
  }

  const handleClearSelection = () => {
    setSelectedPaths(new Set())
    setExtraFiles([])
  }

  // 「自动授予运行时权限」仅对 .apk 生效（.apks/.xapk 走 /installapks 不支持 -g）
  const hasApk = selectedFiles.some(f => f.ext?.toLowerCase() === '.apk')
  const hasNonApkInstallable = selectedFiles.some(f => ['.apks', '.xapk'].includes(f.ext?.toLowerCase() || ''))
  // 目标目录对所有普通文件生效；仅当所选文件全部都是安装包时置灰（混选 APK + 普通文件仍可编辑）
  const allInstallable =
    selectedFiles.length > 0 && selectedFiles.every(f => INSTALLABLE_EXTS.has(f.ext?.toLowerCase() || ''))
  const targetDirEditable = !allInstallable
  const isCustomLocalDir = Boolean(localDir && defaultDir && !samePath(localDir, defaultDir))
  const effectiveTargetDir = targetDir.trim() || UPLOAD_DEFAULT_DIR

  const handleUpload = async () => {
    if (selectedFiles.length === 0 || selectedAndroids.length === 0) return

    const files = selectedFiles
    const normalizedTargetDir = targetDir.trim() === UPLOAD_DEFAULT_DIR ? '' : targetDir.trim()
    const tasks: { android: AndroidInfo; file: UploadFileEntry }[] = []
    for (const a of selectedAndroids) {
      for (const f of files) {
        tasks.push({ android: a, file: f })
      }
    }

    const total = tasks.length
    const fileCount = files.length
    const machineCount = selectedAndroids.length
    const deviceIps = [...new Set(selectedAndroids.map(a => a.ip))]
    // 初始化每设备 total（进度条分母）：该设备的任务数 = 云机数 × 文件数
    const dpInit: Record<string, { total: number; completed: number; failed: number; stage: string }> = {}
    for (const ip of deviceIps) dpInit[ip] = { total: tasks.filter(t => t.android.ip === ip).length, completed: 0, failed: 0, stage: 'pending' }
    const taskId = await addTask({
      type: 'uploadFile',
      targets: tasks.map(t => ({ deviceIp: t.android.ip, machines: [{ name: t.android.name }], filePath: t.file.path })),
      deviceIps,
      total,
      fileCount,
      machineCount,
      deviceProgress: dpInit,
    })
    const ac = new AbortController()
    registerTaskAbort(taskId, ac)
    updateTask(taskId, { status: 'running', startTime: Date.now(), deviceProgress: dpInit })

    onClose()
    showToast(t('host:toast.uploadTaskAdded', { fileCount, machineCount }), 'success')

    // 按（设备IP, 文件）分组：同组一次网络上传到共享目录，其余容器直接复制/安装（零传输）
    type UploadGroup = { ip: string; file: UploadFileEntry; androids: AndroidInfo[] }
    const groupMap = new Map<string, UploadGroup>()
    for (const item of tasks) {
      const key = `${item.android.ip}|${item.file.path}`
      const g = groupMap.get(key)
      if (g) g.androids.push(item.android)
      else groupMap.set(key, { ip: item.android.ip, file: item.file, androids: [item.android] })
    }
    const byDevice = new Map<string, UploadGroup[]>()
    for (const g of groupMap.values()) {
      const arr = byDevice.get(g.ip)
      if (arr) arr.push(g)
      else byDevice.set(g.ip, [g])
    }

    setTimeout(async () => {
      let completed = 0
      let failed = 0
      const dp: Record<string, DeviceProgress> = {}
      for (const [ip, init] of Object.entries(dpInit)) dp[ip] = { ...init }
      const tp: Record<string, TargetProgress> = {}
      const failedTargets: Array<{ deviceIp: string; machineName?: string; error: string; filePath?: string }> = []

      await Promise.all([...byDevice.values()].map(async devGroups => {
        for (const g of devGroups) {
          if (ac.signal.aborted) break
          const fileName = g.file.name || g.file.path.split(/[\\/]/).pop() || ''
          try {
            const r = await FileService.UploadToCloudBatch(g.ip, g.androids.map(a => a.name), g.file.path, autoGrant, normalizedTargetDir, taskId)
            const ok = r?.installed?.length ?? 0
            const bad = r?.failed?.length ?? 0
            completed += ok
            failed += bad
            const d = dp[g.ip] || { total: 0, completed: 0, failed: 0 }
            const nc = d.completed + ok
            const nf = d.failed + bad
            dp[g.ip] = { ...d, completed: nc, failed: nf, currentFile: fileName, currentProgress: Math.round((nc + nf) / Math.max(d.total, 1) * 100) }
            for (const name of r?.installed || []) {
              const entry: TargetProgress = { status: 'done', progress: 100, stage: 'done', fileName }
              tp[`${g.ip}|${name}`] = entry
              if (fileName) tp[`${g.ip}|${name}|${fileName}`] = entry
            }
            for (const x of r?.failed || []) {
              failedTargets.push({ deviceIp: g.ip, machineName: x.androidName, error: x.error, filePath: g.file.path })
              const entry: TargetProgress = { status: 'failed', progress: 0, stage: 'failed', fileName, error: x.error }
              tp[`${g.ip}|${x.androidName}`] = entry
              if (fileName) tp[`${g.ip}|${x.androidName}|${fileName}`] = entry
            }
          } catch (err) {
            if (ac.signal.aborted) break
            failed += g.androids.length
            const d = dp[g.ip] || { total: 0, completed: 0, failed: 0 }
            const nc = d.completed
            const nf = d.failed + g.androids.length
            dp[g.ip] = { ...d, completed: nc, failed: nf, currentFile: fileName, currentProgress: Math.round((nc + nf) / Math.max(d.total, 1) * 100) }
            const msg = getErrorMessage(err)
            for (const a of g.androids) {
              failedTargets.push({ deviceIp: g.ip, machineName: a.name, error: msg, filePath: g.file.path })
              const entry: TargetProgress = { status: 'failed', progress: 0, stage: 'failed', fileName, error: msg }
              tp[`${g.ip}|${a.name}`] = entry
              if (fileName) tp[`${g.ip}|${a.name}|${fileName}`] = entry
            }
          }
          if (completed + failed < total) {
            const pct = Math.min(99, Math.round((completed + failed) / total * 100))
            updateTask(taskId, { progress: pct, completed, failed, status: 'running', deviceProgress: { ...dp }, targetProgress: { ...tp }, failedTargets: [...failedTargets] })
          }
        }
      }))

      if (ac.signal.aborted) {
        updateTask(taskId, { status: 'canceled', endTime: Date.now(), deviceProgress: { ...dp }, targetProgress: { ...tp }, failedTargets: [...failedTargets] })
      } else {
        updateTask(taskId, { status: failed === 0 ? 'completed' : 'failed', progress: 100, completed, failed, endTime: Date.now(), deviceProgress: { ...dp }, targetProgress: { ...tp }, failedTargets: [...failedTargets] })
      }
      unregisterTaskAbort(taskId)
    }, 0)
  }

  const visibleAndroids = machinesExpanded
    ? selectedAndroids
    : selectedAndroids.slice(0, MAX_VISIBLE_MACHINES)
  const hiddenMachineCount = selectedAndroids.length - visibleAndroids.length

  return (
    <div
      ref={rootRef}
      onClick={requestClose}
      className="fixed inset-0 bg-black/30 backdrop-blur-[2px] flex items-center justify-center z-50 modal-overlay"
    >
      <div
        role="dialog"
        aria-modal="true"
        onClick={e => e.stopPropagation()}
        className="bg-white rounded-[16px] shadow-[0_0_0_1px_rgba(15,23,42,0.06),0_20px_56px_-12px_rgba(15,23,42,0.25)] w-[680px] max-w-[calc(100vw-32px)] max-h-[86vh] flex flex-col modal-content overflow-hidden"
      >
        {/* 头部 */}
        <div className="px-5 py-3.5 border-b border-[#f0f2f5] flex items-center justify-between gap-3 shrink-0">
          <div className="flex items-center gap-2.5 min-w-0">
            <span className="w-8 h-8 rounded-[9px] bg-[#eaf3ff] text-[#1677ff] flex items-center justify-center shrink-0">
              <Upload size={16} />
            </span>
            <div className="min-w-0">
              <div className="flex items-center gap-2">
                <h2 className="text-[15px] font-semibold text-[#111827] leading-tight truncate">
                  {t('host:batchUpload.title')}
                </h2>
                <span className="text-[11px] font-medium px-2 py-0.5 rounded-full bg-[#eaf3ff] text-[#1677ff] shrink-0">
                  {t('host:batchUpload.selectedMachines', { count: selectedAndroids.length })}
                </span>
              </div>
            </div>
          </div>
          <button
            type="button"
            onClick={requestClose}
            aria-label={t('button.close')}
            className="w-7 h-7 flex items-center justify-center rounded-lg text-[#6b7280] hover:text-[#111827] hover:bg-[#f3f4f6] cursor-pointer transition-colors shrink-0"
          >
            <X size={16} />
          </button>
        </div>

        {/* 主内容区 */}
        <div className="flex-1 overflow-y-auto scrollbar-thin px-5 py-4 space-y-3.5 min-h-0">
          {/* 所选云机（紧凑可折叠条） */}
          <div className="flex items-start gap-2 bg-[#f8fafc] border border-[#edf0f5] rounded-[10px] px-3 py-2">
            <span className="inline-flex items-center gap-1 text-[11.5px] font-medium text-[#6b7280] shrink-0 pt-0.5">
              <Smartphone size={12.5} className="text-[#9ca3af]" />
              {t('host:batchUpload.targetMachinesLabel', { defaultValue: '目标云机' })}
            </span>
            <div className="flex flex-wrap items-center gap-1.5 min-w-0 flex-1">
              {visibleAndroids.map(a => (
                <span
                  key={a.id}
                  title={a.name}
                  className="text-[11.5px] bg-white text-[#374151] border border-[#e5e7eb] px-2 py-0.5 rounded-[6px] max-w-[160px] truncate"
                >
                  {notes[a.id] || a.name}
                </span>
              ))}
              {selectedAndroids.length > MAX_VISIBLE_MACHINES && (
                <button
                  type="button"
                  onClick={() => setMachinesExpanded(v => !v)}
                  className="inline-flex items-center gap-0.5 text-[11.5px] text-[#1677ff] hover:text-[#0958d9] px-1.5 py-0.5 rounded-[6px] hover:bg-[#eaf3ff] transition-colors cursor-pointer"
                >
                  {machinesExpanded ? (
                    <>
                      <span>{t('host:batchUpload.collapse', { defaultValue: '收起' })}</span>
                      <ChevronUp size={12} />
                    </>
                  ) : (
                    <>
                      <span>+{hiddenMachineCount}</span>
                      <ChevronDown size={12} />
                    </>
                  )}
                </button>
              )}
            </div>
          </div>

          {/* 本地目录 + 文件勾选 + 拖拽区（统一卡片） */}
          <div
            id="batch-upload-dropzone"
            data-file-drop-target
            onDragOver={e => { e.preventDefault(); if (!dragActive) setDragActive(true) }}
            onDragLeave={() => setDragActive(false)}
            onDrop={() => setDragActive(false)}
            className={`rounded-[12px] border transition-colors overflow-hidden bg-white ${
              dragActive
                ? 'border-[#1677ff] ring-2 ring-[#1677ff]/15 bg-[#f5f9ff]'
                : 'border-[#e5e7eb]'
            }`}
          >
            {/* 顶部本地目录栏 */}
            <div className="bg-[#f8fafc] border-b border-[#edf0f5] px-3.5 py-2.5 space-y-2">
              <div className="flex items-center justify-between gap-2">
                <div className="flex items-center gap-1.5 min-w-0">
                  <Folder size={14} className="text-[#1677ff] shrink-0" />
                  <span className="text-[12.5px] font-semibold text-[#111827] shrink-0">
                    {t('host:batchUpload.localDirLabel', { defaultValue: '本地目录' })}
                  </span>
                  <span
                    className={`text-[10.5px] px-1.5 py-0.5 rounded-full shrink-0 ${
                      isCustomLocalDir
                        ? 'bg-[#eaf3ff] text-[#1677ff]'
                        : 'bg-[#f1f5f9] text-[#64748b]'
                    }`}
                  >
                    {isCustomLocalDir
                      ? t('host:batchUpload.localDirRemembered', { defaultValue: '已记住' })
                      : t('host:batchUpload.localDirDefault', { defaultValue: '默认' })}
                  </span>
                </div>

                <div className="flex items-center gap-1 shrink-0">
                  {isCustomLocalDir && (
                    <button
                      type="button"
                      onClick={handleResetLocalDir}
                      className="h-7 px-2 inline-flex items-center gap-1 text-[11.5px] text-[#6b7280] hover:text-[#111827] hover:bg-[#eef2f6] rounded-[7px] transition-colors cursor-pointer"
                      title={t('host:batchUpload.resetLocalDir', { defaultValue: '恢复默认目录' })}
                    >
                      <RotateCcw size={12} />
                      <span>{t('host:batchUpload.resetShort', { defaultValue: '恢复默认' })}</span>
                    </button>
                  )}
                  <button
                    type="button"
                    onClick={handleOpenLocalDir}
                    className="h-7 px-2 inline-flex items-center gap-1 text-[11.5px] text-[#6b7280] hover:text-[#111827] hover:bg-[#eef2f6] rounded-[7px] transition-colors cursor-pointer"
                    title={t('button.openDirectory')}
                  >
                    <FolderOpen size={12.5} />
                    <span>{t('button.openDirectory')}</span>
                  </button>
                  <button
                    type="button"
                    onClick={handleRefreshDir}
                    disabled={dirLoading}
                    className="w-7 h-7 flex items-center justify-center rounded-[7px] text-[#6b7280] hover:text-[#1677ff] hover:bg-[#eef2f6] transition-colors cursor-pointer disabled:opacity-40"
                    title={t('button.refresh')}
                  >
                    <RefreshCw size={12.5} className={dirLoading ? 'animate-spin' : ''} />
                  </button>
                </div>
              </div>

              {/* 路径展示条 + 更换目录按钮 */}
              <div className="flex items-center gap-2">
                <div
                  title={localDir}
                  className="flex-1 min-w-0 h-8 px-2.5 bg-white border border-[#e5e7eb] rounded-[8px] flex items-center text-[11.5px] font-mono text-[#374151] truncate select-all"
                >
                  <span className="truncate">{localDir || '...'}</span>
                </div>
                <button
                  type="button"
                  onClick={handleSelectLocalDir}
                  disabled={pickingDir}
                  className="h-8 px-3 inline-flex items-center gap-1.5 text-[12px] font-medium rounded-[8px] bg-[#eaf3ff] text-[#1677ff] hover:bg-[#dbeafe] transition-colors cursor-pointer shrink-0 disabled:opacity-50"
                >
                  <FolderSync size={13} />
                  <span>{pickingDir ? t('host:batchUpload.picking') : t('host:batchUpload.changeLocalDir', { defaultValue: '选择目录' })}</span>
                </button>
              </div>
            </div>

            {/* 文件列表工具条：全选 + 搜索 + 添加其他文件 */}
            <div className="px-3.5 py-2 border-b border-[#f1f5f9] flex items-center justify-between gap-2 bg-white">
              <div className="flex items-center gap-2.5 min-w-0">
                <button
                  type="button"
                  onClick={handleToggleSelectAll}
                  disabled={filteredEntries.length === 0}
                  className="inline-flex items-center gap-1.5 text-[12px] text-[#374151] hover:text-[#111827] disabled:opacity-40 disabled:cursor-not-allowed cursor-pointer shrink-0"
                >
                  <span
                    className={`w-4 h-4 rounded-[5px] border flex items-center justify-center transition-colors ${
                      allFilteredSelected
                        ? 'bg-[#1677ff] border-[#1677ff] text-white'
                        : someFilteredSelected
                          ? 'bg-[#eaf3ff] border-[#1677ff] text-[#1677ff]'
                          : 'bg-white border-[#cbd5e1]'
                    }`}
                  >
                    {allFilteredSelected ? (
                      <Check size={11} strokeWidth={3} />
                    ) : someFilteredSelected ? (
                      <span className="w-2 h-0.5 bg-[#1677ff] rounded-full" />
                    ) : null}
                  </span>
                  <span>{t('host:batchUpload.selectAll', { defaultValue: '全选' })}</span>
                </button>
                <span className="text-[11.5px] text-[#8c95a4] tabular-nums shrink-0">
                  {t('host:batchUpload.selectedRatio', {
                    selected: selectedFiles.length,
                    total: allEntries.length,
                    defaultValue: `已选 ${selectedFiles.length} / ${allEntries.length}`,
                  })}
                </span>
              </div>

              <div className="flex items-center gap-1.5 min-w-0">
                {allEntries.length > 0 && (
                  <div className="relative w-[170px]">
                    <Search size={12.5} className="absolute left-2.5 top-1/2 -translate-y-1/2 text-[#9ca3af] pointer-events-none" />
                    <input
                      type="text"
                      value={search}
                      onChange={e => setSearch(e.target.value)}
                      placeholder={t('host:batchUpload.searchPlaceholder', { defaultValue: '筛选文件名...' })}
                      className="w-full h-7 pl-7 pr-6 text-[11.5px] rounded-[7px] border border-[#e5e7eb] bg-[#f8fafc] focus:bg-white text-[#111827] placeholder:text-[#9ca3af] focus:outline-none focus:border-[#1677ff] transition-colors"
                    />
                    {search && (
                      <button
                        type="button"
                        onClick={() => setSearch('')}
                        className="absolute right-1.5 top-1/2 -translate-y-1/2 text-[#9ca3af] hover:text-[#4b5563] cursor-pointer"
                      >
                        <X size={12} />
                      </button>
                    )}
                  </div>
                )}
                <button
                  type="button"
                  onClick={handlePickFiles}
                  disabled={picking}
                  className="h-7 px-2.5 inline-flex items-center gap-1 text-[11.5px] font-medium rounded-[7px] border border-[#e5e7eb] bg-white text-[#374151] hover:border-[#93c5fd] hover:text-[#1677ff] hover:bg-[#f8fbff] transition-colors cursor-pointer shrink-0 disabled:opacity-40"
                >
                  <Plus size={12} />
                  <span>{t('host:batchUpload.pickExtraFiles', { defaultValue: '添加其他文件' })}</span>
                </button>
              </div>
            </div>

            {/* 文件列表主体 */}
            <div className="max-h-[224px] min-h-[144px] overflow-y-auto scrollbar-thin">
              {dirError && allEntries.length === 0 ? (
                <div className="px-4 py-8 text-center space-y-2.5">
                  <div className="w-9 h-9 mx-auto rounded-full bg-[#fef2f2] text-[#ef4444] flex items-center justify-center">
                    <AlertCircle size={18} />
                  </div>
                  <p className="text-[12.5px] font-medium text-[#374151]">
                    {t('host:batchUpload.localDirReadError', { defaultValue: '无法读取当前本地目录' })}
                  </p>
                  <p className="text-[11px] text-[#8c95a4] max-w-[380px] mx-auto truncate" title={dirError}>
                    {dirError}
                  </p>
                  <div className="flex items-center justify-center gap-2 pt-1">
                    <button
                      type="button"
                      onClick={handleSelectLocalDir}
                      className="h-7 px-3 text-[12px] font-medium rounded-[7px] bg-[#1677ff] text-white hover:bg-[#0958d9] transition-colors cursor-pointer"
                    >
                      {t('host:batchUpload.changeLocalDir', { defaultValue: '选择目录' })}
                    </button>
                    {isCustomLocalDir && (
                      <button
                        type="button"
                        onClick={handleResetLocalDir}
                        className="h-7 px-3 text-[12px] rounded-[7px] border border-[#e5e7eb] text-[#4b5563] hover:bg-[#f9fafb] transition-colors cursor-pointer"
                      >
                        {t('host:batchUpload.resetLocalDir', { defaultValue: '恢复默认目录' })}
                      </button>
                    )}
                  </div>
                </div>
              ) : dirLoading && allEntries.length === 0 ? (
                <div className="py-10 flex flex-col items-center justify-center gap-2 text-[#8c95a4]">
                  <RefreshCw size={18} className="animate-spin text-[#1677ff]" />
                  <span className="text-[12px]">{t('host:batchUpload.scanningDir', { defaultValue: '正在读取目录文件...' })}</span>
                </div>
              ) : allEntries.length === 0 ? (
                <div className="px-4 py-8 text-center">
                  <div className="w-10 h-10 mx-auto mb-2.5 rounded-[10px] bg-[#eaf3ff] text-[#1677ff] flex items-center justify-center">
                    <FolderUp size={20} />
                  </div>
                  <p className="text-[12.5px] font-medium text-[#374151]">
                    {t('host:batchUpload.dirEmptyTitle', { defaultValue: '当前目录暂无文件' })}
                  </p>
                  <p className="text-[11.5px] text-[#8c95a4] mt-1">
                    {t('host:batchUpload.dirEmptyDesc', { defaultValue: '可将文件拖入此处，点击「打开目录」放入文件，或点击「添加其他文件」' })}
                  </p>
                </div>
              ) : filteredEntries.length === 0 ? (
                <div className="py-10 text-center text-[12px] text-[#8c95a4]">
                  {t('host:batchUpload.noSearchMatch', { defaultValue: '未找到匹配的文件' })}
                </div>
              ) : (
                <div className="divide-y divide-[#f3f4f6]">
                  {filteredEntries.map(f => {
                    const checked = selectedPaths.has(f.path)
                    const isExtra = !dirFilePathSet.has(f.path)
                    const badge = extBadgeStyle(f.ext)
                    return (
                      <div
                        key={f.path}
                        onClick={() => toggleFile(f.path)}
                        className={`flex items-center gap-2.5 px-3.5 py-2 cursor-pointer transition-colors group ${
                          checked ? 'bg-[#f0f7ff]/80 hover:bg-[#e8f3ff]' : 'hover:bg-[#f8fafc]'
                        }`}
                      >
                        <span
                          className={`w-4 h-4 rounded-[5px] border flex items-center justify-center shrink-0 transition-colors ${
                            checked
                              ? 'bg-[#1677ff] border-[#1677ff] text-white'
                              : 'bg-white border-[#cbd5e1] group-hover:border-[#93c5fd]'
                          }`}
                        >
                          {checked && <Check size={11} strokeWidth={3} />}
                        </span>
                        <span className={`text-[10px] font-semibold tracking-wide shrink-0 w-11 text-center rounded-[5px] border py-0.5 ${badge.cls}`}>
                          {badge.label}
                        </span>
                        <span className="text-[12.5px] text-[#1f2937] truncate flex-1 min-w-0" title={f.path}>
                          {f.name}
                        </span>
                        {badge.tag === 'apk' && (
                          <span className="text-[10px] px-1.5 py-0.5 rounded bg-[#ecfdf5] text-[#059669] shrink-0">
                            {t('host:batchUpload.badgeAutoInstall', { defaultValue: '自动安装' })}
                          </span>
                        )}
                        {badge.tag === 'apks' && (
                          <span className="text-[10px] px-1.5 py-0.5 rounded bg-[#eef2ff] text-[#4f46e5] shrink-0">
                            {t('host:batchUpload.badgePackInstall', { defaultValue: '打包安装' })}
                          </span>
                        )}
                        {isExtra && (
                          <span className="text-[10px] px-1.5 py-0.5 rounded bg-[#f1f5f9] text-[#64748b] shrink-0">
                            {t('host:batchUpload.badgeExternal', { defaultValue: '外部' })}
                          </span>
                        )}
                        <span className="text-[11.5px] text-[#8c95a4] tabular-nums shrink-0 w-16 text-right">
                          {formatSize(f.size)}
                        </span>
                        {isExtra && (
                          <button
                            type="button"
                            onClick={e => { e.stopPropagation(); handleRemoveExtra(f.path) }}
                            title={t('button.remove')}
                            className="shrink-0 w-5 h-5 rounded flex items-center justify-center text-[#9ca3af] hover:text-[#ef4444] hover:bg-[#fef2f2] transition-colors cursor-pointer"
                          >
                            <X size={12.5} />
                          </button>
                        )}
                      </div>
                    )
                  })}
                </div>
              )}
            </div>

            {/* 卡片底栏：拖拽提示 + 清空已选 */}
            <div className="bg-[#fafbfc] border-t border-[#f1f5f9] px-3.5 py-1.5 flex items-center justify-between gap-2 text-[11px] text-[#8c95a4]">
              <span>
                {dragActive
                  ? t('host:batchUpload.dropRelease', { defaultValue: '松开鼠标即可添加到上传列表' })
                  : t('host:batchUpload.dropHint', { defaultValue: '支持直接拖入文件到上方区域，勾选即可上传' })}
              </span>
              {(selectedFiles.length > 0 || extraFiles.length > 0) && (
                <button
                  type="button"
                  onClick={handleClearSelection}
                  className="inline-flex items-center gap-1 text-[#6b7280] hover:text-[#ef4444] transition-colors cursor-pointer shrink-0"
                >
                  <Trash2 size={11} />
                  <span>{t('host:batchUpload.clearSelection', { defaultValue: '清空已选' })}</span>
                </button>
              )}
            </div>
          </div>

          {/* 云机目标目录 & 安装选项（卡片化重设计） */}
          <div className="rounded-[12px] border border-[#e5e7eb] bg-[#fafbfc] p-3.5 space-y-2.5">
            <div className="flex items-center justify-between gap-2">
              <div className="flex items-center gap-1.5">
                <FolderOutput size={14} className={targetDirEditable ? 'text-[#1677ff]' : 'text-[#9ca3af]'} />
                <span className="text-[12.5px] font-semibold text-[#111827]">
                  {t('host:batchUpload.targetDirLabel')}
                </span>
              </div>
              {targetDirEditable ? (
                <span className="text-[11px] font-mono px-2 py-0.5 rounded-full bg-white border border-[#e5e7eb] text-[#4b5563] truncate max-w-[280px]" title={effectiveTargetDir}>
                  {effectiveTargetDir}
                </span>
              ) : (
                <span className="text-[11px] px-2 py-0.5 rounded-full bg-[#f3f4f6] text-[#6b7280]">
                  {t('host:batchUpload.targetDirInstallOnly', { defaultValue: '当前仅含安装包，自动安装无需目录' })}
                </span>
              )}
            </div>

            {/* 目标路径输入框 */}
            <div
              className={`flex items-center gap-2 h-9 px-2.5 rounded-[9px] border transition-all ${
                targetDirEditable
                  ? 'bg-white border-[#dbe2ea] focus-within:border-[#1677ff] focus-within:ring-2 focus-within:ring-[#1677ff]/10'
                  : 'bg-[#f3f4f6] border-[#e5e7eb] opacity-70 cursor-not-allowed'
              }`}
            >
              <Folder size={13.5} className="text-[#9ca3af] shrink-0" />
              <input
                type="text"
                value={targetDir}
                disabled={!targetDirEditable}
                onChange={e => setTargetDir(e.target.value)}
                title={allInstallable ? t('host:batchUpload.targetDirApkHint') : undefined}
                placeholder={t('host:batchUpload.targetDirPlaceholder', { defaultValue: UPLOAD_DEFAULT_DIR })}
                className="flex-1 min-w-0 bg-transparent text-[12px] font-mono text-[#111827] placeholder:text-[#9ca3af] focus:outline-none disabled:cursor-not-allowed"
              />
              {targetDirEditable && targetDir.trim() !== '' && targetDir.trim() !== UPLOAD_DEFAULT_DIR && (
                <button
                  type="button"
                  onClick={() => setTargetDir('')}
                  title={t('host:batchUpload.resetTargetDir', { defaultValue: '恢复默认 /sdcard/upload' })}
                  className="text-[#9ca3af] hover:text-[#4b5563] p-0.5 rounded cursor-pointer shrink-0"
                >
                  <X size={13} />
                </button>
              )}
            </div>

            {/* 常用目录快捷选择 */}
            <UploadDirChips value={targetDir} disabled={!targetDirEditable} onPick={setTargetDir} />

            {/* 分隔线 + APK 权限开关 + 精简规则说明 */}
            <div className="pt-2.5 border-t border-[#e5e7eb]/80 flex flex-wrap items-center justify-between gap-2">
              <label
                className={`inline-flex items-center gap-2 text-[12px] select-none ${
                  hasApk ? 'text-[#374151] cursor-pointer' : 'text-[#9ca3af] cursor-not-allowed'
                }`}
              >
                <input
                  type="checkbox"
                  checked={autoGrant && hasApk}
                  disabled={!hasApk}
                  onChange={e => setAutoGrant(e.target.checked)}
                  className="size-3.5 accent-[#1677ff] rounded"
                />
                <span>
                  {t('host:batchUpload.autoGrant')}
                  {hasNonApkInstallable && (
                    <span className="text-[#8c95a4] ml-1">{t('host:batchUpload.autoGrantOnlyApk')}</span>
                  )}
                </span>
              </label>

              <span className="text-[11px] text-[#8c95a4]">
                {t('host:batchUpload.compactRule', { defaultValue: '.apk/.apks/.xapk 自动安装 · 其他文件存入目标目录' })}
              </span>
            </div>
          </div>
        </div>

        {/* 底部操作栏 */}
        <div className="px-5 py-3.5 border-t border-[#f0f2f5] bg-white flex items-center justify-between gap-3 shrink-0">
          <div className="text-[12px] text-[#6b7280] tabular-nums truncate">
            {selectedFiles.length > 0 ? (
              <span>
                {t('host:batchUpload.footerSummary', {
                  count: selectedFiles.length,
                  size: formatSize(totalSelectedSize),
                  machines: selectedAndroids.length,
                  defaultValue: `已选 ${selectedFiles.length} 个文件（${formatSize(totalSelectedSize)}）→ ${selectedAndroids.length} 台云机`,
                })}
              </span>
            ) : (
              <span className="text-[#9ca3af]">
                {t('host:batchUpload.footerEmpty', { defaultValue: '请勾选上方文件或拖入文件开始上传' })}
              </span>
            )}
          </div>
          <div className="flex items-center gap-2 shrink-0">
            <button
              type="button"
              onClick={requestClose}
              className="h-8 px-4 text-[13px] rounded-[8px] border border-[#e5e7eb] bg-white text-[#4b5563] hover:bg-[#f9fafb] hover:border-[#d1d5db] transition-colors cursor-pointer"
            >
              {t('button.cancel')}
            </button>
            <button
              type="button"
              onClick={handleUpload}
              disabled={selectedFiles.length === 0}
              className="h-8 px-4 inline-flex items-center gap-1.5 text-[13px] font-medium rounded-[8px] bg-[#1677ff] text-white hover:bg-[#0958d9] transition-colors cursor-pointer disabled:opacity-40 disabled:hover:bg-[#1677ff] disabled:cursor-not-allowed shadow-[0_1px_2px_rgba(22,119,255,0.2)]"
            >
              <Upload size={13.5} />
              <span>
                {selectedFiles.length > 0
                  ? `${t('button.upload')} (${selectedFiles.length})`
                  : t('button.upload')}
              </span>
            </button>
          </div>
        </div>
      </div>
    </div>
  )
}

export default BatchUploadModal
