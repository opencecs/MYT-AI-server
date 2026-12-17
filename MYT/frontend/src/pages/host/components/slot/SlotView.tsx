// 坑位表（单设备，分组/摊平两模式）。

import { useState, useEffect, useMemo, memo } from 'react'
import { useTranslation } from 'react-i18next'
import * as DiscoverService from '../../../../../bindings/github.com/moyunteng/myt/services/discover/discoverservicewrapper'
import * as SlotService from '../../../../../bindings/github.com/moyunteng/myt/services/paymentauth/slotservicewrapper'
import * as SdkApiService from '../../../../../bindings/github.com/moyunteng/myt/services/sdkapi/sdkapiservicewrapper'
import { DeviceState, AndroidInfo, SlotExpiry, MirrorItem } from '../../../../types/index'
import { useDeployMode } from '../../../../hooks/ui/useDeployMode'
import { getDeviceId } from '../../../../utils/device/deviceId'
import ConfirmDialog from '../../../../components/ui/ConfirmDialog'
import ImportModal from '../../operations/data/ImportModal'
import { expireColor, expireLabel } from '../../../../utils/slots/slotHelpers'
import { useAndroidNotes } from '../../../../hooks/device/useNoteSync'
import { useSlotTags, saveAndroidTags } from '../../../../hooks/slots/useSlotTags'
import SlotTagChips from '../../../../components/tags/SlotTagChips'
import SlotTagEditor from '../../../../components/tags/SlotTagEditor'
import { useConfirm } from '../../../../hooks/ui/useConfirm'
import { useTaskQueueActions } from '../../../../hooks/taskQueue/useTaskQueue'
import { runSwitchOrStartTask } from '../../operations/system/slotActions'
import { showToast } from '../../../../components/ui/Toast'
import { useInlineEdit } from '../../../../hooks/ui/useInlineEdit'
import { containerDisplayName } from '../../../../utils/device/containerName'
import { btnPrimary, btnDanger } from '../../../../utils/ui/buttonStyles'
import { formatOsVer } from '../../../mirror/constants'
import { androidFormOf } from '../../../../utils/device/androidForm'
import { SlotGroup, isMytNetwork, statusBadge, parseImage, buildMirrorLookup, COL, COL_WIDE, COL_FLAT, SLOT_CHILD_PAD, FLAT_PAD } from './detail/slotViewUtils'
import SlotTableHeader from './detail/SlotTableHeader'
import { MoreHorizontal, Power, ChevronDown, ChevronRight } from 'lucide-react'
import { SlotDialogs } from './detail/SlotDialogs'
import { SlotContextMenu } from './detail/SlotContextMenu'
import AndroidNoteModal from '../screenshot/detail/cards/AndroidNoteModal'
import { useSlotTargets } from './detail/useSlotTargets'
import { useSlotCollapse } from './detail/useSlotCollapse'

interface Props {
  device: DeviceState
  devices: DeviceState[]
  androids: AndroidInfo[]
  slotExpiry: SlotExpiry[]
  mirrors: MirrorItem[]
  selectedIds?: Set<string>
  onToggleSelect?: (id: string) => void
  onSetSelectedIds?: (ids: Set<string>) => void
  rowActions?: (a: AndroidInfo) => React.ReactNode
  /** 宿主批量传入的坑位数（多设备视图统一并行获取，避免每个实例各发一次 IPC） */
  slotCount?: number
  onlyRunning?: boolean
  flat?: boolean
  hideHeader?: boolean
  searchKw?: string
  onCreateInSlot?: (slot: number) => void
}

/** 坑位表（单设备）：坑位分组/折叠动画 + 行渲染（列网格）+ 全部操作弹窗。 */
function SlotView({ device, devices, androids, slotExpiry, mirrors, selectedIds: externalIds, onToggleSelect: externalToggle, onSetSelectedIds: externalSet, rowActions, slotCount: externalSlotCount, onlyRunning = false, flat = false, hideHeader = false, searchKw = '', onCreateInSlot }: Props) {
  const { t } = useTranslation()
  const { mode } = useDeployMode()
  const deviceId = getDeviceId(device, mode)
  // 勾选三件套可选注入：宿主页面（云机 tab 的 ActionBar）传外部状态；不传时本地自持
  const [localSelected, setLocalSelected] = useState<Set<string>>(new Set())
  const selectedIds = externalIds ?? localSelected
  const onToggleSelect = externalToggle ?? ((id: string) => setLocalSelected(prev => {
    const next = new Set(prev)
    if (next.has(id)) next.delete(id)
    else next.add(id)
    return next
  }))
  const onSetSelectedIds = externalSet ?? setLocalSelected
  const targets = useSlotTargets()
  const { confirmAction, setConfirmAction, ask } = useConfirm()
  const { addTask, updateTask } = useTaskQueueActions()
  const { notes, setNoteLocal } = useAndroidNotes()
  // 容器标签（设备端下发，随 androidlist:updated/WS 推送同步；写入走 saveAndroidTags
  // → POST /android/label，public 模式网关透传）。useSlotTags 的本地映射仅用于聚合
  // 「全局已有标签」快速复用。
  const { tags: slotTags } = useSlotTags()
  const allTags = useMemo(() => {
    const set = new Set<string>()
    for (const list of Object.values(slotTags)) for (const tag of list) set.add(tag)
    return [...set].sort((a, b) => a.localeCompare(b, 'zh-Hans-CN'))
  }, [slotTags])
  // 备注落档（设备端 SetAndroidNote）+ 本地映射同步 + 投屏窗口标题同步；
  // 行内编辑（useInlineEdit）与备注弹窗（AndroidNoteModal）共用同一实现。
  // 投屏窗口标题由 Go 侧 SetAndroidNote 统一同步（discover 的 onAndroidNoteChanged
  // 回调），前端不再各自调用——各入口传的标识口径不一，靠前端会静默漏更新。
  const persistNote = async (id: string, value: string) => {
    await DiscoverService.SetAndroidNote(id, value)
    setNoteLocal(id, value)
  }
  // V4 剪贴板：读本机剪贴板 → POST /android/clipboard（paste=true 直贴云机焦点输入框）。
  // readText 需要 WebView2 的 clipboard-read 权限，被拒/失败时 toast 明确提示。
  // 与卡片右键 ScreenshotCard.pasteLocalClipboard 同源实现。
  const pasteLocalClipboard = async (android: AndroidInfo) => {
    try {
      const text = await navigator.clipboard.readText()
      if (!text) { showToast(t('host:screenshot.contextMenu.clipboardEmpty'), 'error'); return }
      await SdkApiService.SetAndroidClipboard(getDeviceId(android, mode), android.name, text, true)
      showToast(t('host:toast.opSuccess', { op: t('host:screenshot.contextMenu.pasteClipboard') }), 'success')
    } catch (err) {
      showToast(String(t('host:screenshot.contextMenu.clipboardReadFailed', { error: String(err) })), 'error')
    }
  }
  const { editingId, editValue, setEditValue, startEdit: rawStartEdit, cancelEdit, saveNote: rawSaveNote } = useInlineEdit(persistNote)
  const startEdit = (id: string, e: React.MouseEvent) => { rawStartEdit(id, e); setEditValue(notes[id] || '') }

  const [localSlotCount, setLocalSlotCount] = useState(12)
  // 坑位数可由宿主批量传入（多设备坑位视图统一并行获取，避免每个实例各发一次 IPC）
  const slotCount = externalSlotCount ?? localSlotCount

  // 坑位分组与折叠（slotGroups / collapsedSlots / gsap 动画，见 useSlotCollapse.ts）
  const { slotGroups, collapsedSlots, toggleSlotCollapsed, slotBodyRefs } = useSlotCollapse({
    device, androids, slotExpiry, slotCount, onlyRunning,
  })

  const mirrorLookup = buildMirrorLookup(mirrors)

  useEffect(() => {
    // 宿主已批量传入坑位数时不再各实例 IPC（多设备视图下 N 个实例 = N 次跨进程往返）
    if (externalSlotCount !== undefined) return
    SlotService.GetSlotCount(device.device_id).then((count: number) => {
      setLocalSlotCount(count)
    }).catch(() => {})
  }, [device.device_id, externalSlotCount])

  const saveNote = () => { rawSaveNote().catch(() => {}) }

  // 行含扩展操作时列网格取加宽版（操作列容纳注入按钮）
  const colClass = rowActions ? COL_WIDE : COL

  // 摊平模式（云机 tab 列表）：多一列「坑位」，行是顶层——不再嵌在坑位分组下，故用 px-4 而非子级缩进
  const rowGrid = flat ? COL_FLAT : colClass
  const rowPad = flat ? FLAT_PAD : SLOT_CHILD_PAD

  const searchKwTrimmed = searchKw.trim().toLowerCase()
  // searchKw（主机 tab 列表模式）：实例名 / IP / 云机备注 搜索，写法与 MultiDeviceSlotView / ScreenshotView 同款。
  const slotGroupsFiltered = useMemo(() => {
    if (searchKwTrimmed === '') return slotGroups
    const kw = searchKwTrimmed
    const match = (a: AndroidInfo) =>
      a.name.toLowerCase().includes(kw) ||
      a.ip.toLowerCase().includes(kw) ||
      (notes[a.id] || '').toLowerCase().includes(kw)
    return slotGroups.map(g => ({ ...g, androids: g.androids.filter(match) }))
  }, [slotGroups, searchKwTrimmed, notes])

  // ── 单个云机行（分组渲染与摊平渲染共用同一份行 JSX，防两处演化分叉）──────────
  const renderRow = (a: AndroidInfo, isFirst: boolean, group: SlotGroup) => {
    const matched = mirrorLookup.get(a.image)
    const fallback = parseImage(a.image)
    const mirrorName = matched?.name || fallback.mirror
    const osVer = formatOsVer(matched?.os_ver || fallback.ver)
    // 形态判定统一入口：androidType 优先（V3=模拟器 / V2=容器），空时镜像反查
    const form = androidFormOf(a, mirrors, [])
    const note = notes[a.id]
    const checked = selectedIds.has(a.id)
    // 关机云机恢复可勾选（勾选源头闸门撤除）：上传等批量操作有 Go 侧护栏兜底，
    // ADB 批量由 ActionBar 执行前过滤跳过（见 batchSelectGate 注释）。
    // 标签绑容器（设备端 /android/label）：写入不再要求容器运行
    const rowTags = a.tags ?? []
    const expire = group.expireSlot
    return (
      <div key={a.id} className={`${rowGrid} ${rowPad} py-2 ${isFirst ? '' : 'border-t border-gray-50'} hover:bg-gray-50/50`}>
        <input type="checkbox" checked={checked} onChange={() => onToggleSelect(a.id)} aria-label={t('a11y.selectInstance', { name: a.name })} className={`w-3.5 h-3.5 border-gray-300 text-blue-500 focus:ring-blue-400 cursor-pointer`} title={t('host:screenshot.clickToSelect')} />
        {/* 摊平模式：坑位号 + 到期状态进列（原来挂在坑位分组头上） */}
        {flat && (
          <div className="flex items-center gap-1 justify-center min-w-0">
            <span className="text-xs text-gray-600">{a.indexNum}</span>
            {expire && expire.state !== undefined
              ? <span className={`text-[10px] whitespace-nowrap ${expireColor(expire.state)}`}>{expireLabel(expire.state)}</span>
              : <span className="text-[10px] text-gray-400 whitespace-nowrap">{t('host:slotView.unsubscribed')}</span>}
          </div>
        )}
        {editingId === a.id ? (
          <input type="text" value={editValue} onChange={(e) => setEditValue(e.target.value)}
            onBlur={saveNote} onKeyDown={(e) => { if (e.key === 'Enter') saveNote(); if (e.key === 'Escape') cancelEdit() }}
            onClick={(e) => e.stopPropagation()} autoFocus placeholder={note || a.name}
            className="text-sm px-1 py-0.5 w-full border border-blue-300 rounded outline-none focus:border-blue-500 bg-white" />
        ) : (
          <span onClick={(e) => startEdit(a.id, e)}
            className="text-sm truncate cursor-pointer text-gray-700 hover:text-blue-600 transition-colors"
            title={note ? a.name + ' - ' + note : t('host:deviceList.setNote')}>{note || containerDisplayName(a.name, a.deviceId, a.indexNum)}</span>
        )}
        <span className="text-xs text-gray-500 truncate text-center" title={a.image}>{mirrorName}</span>
        <div className="flex justify-center">
          {form !== 'unknown' ? (
            form === 'emulator' ? (
              <span className="text-[10px] px-1 py-px rounded bg-amber-50 text-amber-600">{t('host:slotView.emulator')}</span>
            ) : (
              <span className="text-[10px] px-1 py-px rounded bg-teal-50 text-teal-600">{t('host:slotView.container')}</span>
            )
          ) : (
            <span className="text-[10px] px-1 py-px rounded bg-gray-50 text-gray-400" title={t('host:slotView.unknownMirrorHint')}>{t('host:slotView.unknown')}</span>
          )}
        </div>
        <span className="text-xs text-gray-400 truncate text-center" title={osVer}>{osVer}</span>
        <div className="flex items-center gap-1 justify-center">{isMytNetwork(a.networkName) ? <span className="text-[10px] px-1 py-px rounded bg-blue-50 text-blue-500">{t('host:slotView.bridge')}</span> : <span className="text-[10px] px-1 py-px rounded bg-gray-50 text-gray-400">{t('host:slotView.nat')}</span>}</div>
        <span className="text-xs text-gray-500 truncate text-center" title={a.containerIP || '-'}>{a.containerIP || '-'}</span>
        <div className="flex justify-center">{statusBadge(a.status)}</div>
        {/* 标签列：点击开编辑浮层（写入设备端，不再限制运行中；停机容器标签同样可编辑） */}
        <div className="flex justify-center min-w-0">
          <button
            onClick={(e) => { e.stopPropagation(); targets.setTagEditor({ android: a, x: e.clientX, y: e.clientY }) }}
            className="px-1 py-0.5 rounded hover:bg-gray-100 transition-colors cursor-pointer max-w-full"
            title={t('host:tags.setTags')}
          >
            {rowTags.length > 0
              ? <SlotTagChips tags={rowTags} max={2} />
              : <span className="text-[10px] text-gray-300">+ {t('host:slotView.colTags')}</span>}
          </button>
        </div>
        <span className="text-xs text-gray-400 truncate text-center" title={a.modelPath}>{a.modelPath || '-'}</span>
        <div className="flex justify-end gap-1">
          {rowActions?.(a)}
          {a.status !== 'running' && (
            <button onClick={(e) => {
              e.stopPropagation()
              ask(t('host:confirm.start.title'), t('host:confirm.start.message', { name: a.name }),
                async () => {
                  const ok = await runSwitchOrStartTask(mode, addTask, updateTask, a, undefined, { start: t('host:slotView.switchStepStart', { name: a.name }) })
                  if (!ok) showToast(t('host:toast.startFailed'), 'error')
                })
            }} className="text-green-500 hover:text-green-600 hover:bg-green-50 rounded p-1 transition-colors cursor-pointer" title={t('host:slotView.start')} aria-label={t('host:slotView.start')}>
              <Power size={14} />
            </button>
          )}
          <button onClick={(e) => { e.stopPropagation(); targets.setMenuAndroid({ android: a, x: e.clientX, y: e.clientY }) }} className="text-gray-400 hover:text-gray-700 hover:bg-gray-200 rounded p-1 transition-colors cursor-pointer" title={t('host:screenshot.contextMenu.apiDetail')} aria-label={t('a11y.moreActions')}>
            <MoreHorizontal size={14} />
          </button>
        </div>
      </div>
    )
  }

  return (
    <>
      <div>
        {/* 列头（吸顶）：多设备列表模式由 MultiDeviceSlotView 在最上层统一渲染，此处跳过 */}
        {!hideHeader && <SlotTableHeader grid={rowGrid} pad={rowPad} flat={flat} />}

        {/* 行区与列头贴合（表格观感），坑位分组之间留呼吸间距。
            表格外框一律不画（2026-09-25 用户要求「内层表格边框隐藏」），行分隔线保留 */}
        <div className="space-y-2">
        {/* 摊平模式：全部行一张扁平列表（无坑位分组头、无折叠）；否则按坑位分组渲染 */}
        {flat ? (
          <div>
            {slotGroupsFiltered.flatMap(g => g.androids.map((a, i) => renderRow(a, i === 0, g)))}
          </div>
        ) : slotGroupsFiltered.map(group => {
          // 坑位分组全选 = 该组全量容器（关机恢复可选，与行级复选框同口径）
          const groupIds = group.androids.map(a => a.id)
          const allSelected = groupIds.length > 0 && groupIds.every(id => selectedIds.has(id))
          const someSelected = groupIds.some(id => selectedIds.has(id)) && !allSelected
          const collapsed = collapsedSlots.has(group.index)
          const runningCount = group.androids.filter(a => a.status === 'running').length
          return (
          <div key={group.index}>
            <div className="flex items-center justify-between px-4 py-1.5 bg-gray-50/60 border-b border-gray-100">
              <div className="flex items-center gap-2">
                {group.androids.length > 0 && (
                  <input type="checkbox"
                    checked={allSelected} ref={el => { if (el) el.indeterminate = someSelected }}
                    aria-label={t('a11y.selectAllInSlot', { index: group.index })}
                    onChange={() => {
                      const next = new Set(selectedIds)
                      if (allSelected) groupIds.forEach(id => next.delete(id))
                      else groupIds.forEach(id => next.add(id))
                      onSetSelectedIds(next)
                    }}
                    className="w-3.5 h-3.5 border-gray-300 text-blue-500 focus:ring-blue-400 cursor-pointer" />
                )}
                <button onClick={() => toggleSlotCollapsed(group.index)}
                  className="flex items-center gap-1 text-xs font-medium text-gray-500 hover:text-gray-800 transition-colors cursor-pointer select-none"
                  title={collapsed ? t('host:slotView.expandSlot') : t('host:slotView.collapseSlot')}>
                  {collapsed ? <ChevronRight size={13} /> : <ChevronDown size={13} />}
                  <span>{t('host:slotView.slot', { index: group.index })}</span>
                </button>
                {group.expireSlot && group.expireSlot.state !== undefined ? (
                  <span className={`text-xs ${expireColor(group.expireSlot.state)}`}>{expireLabel(group.expireSlot.state)}</span>
                ) : (
                  <span className="text-xs text-gray-400">{t('host:slotView.unsubscribed')}</span>
                )}
                {collapsed && group.androids.length > 0 && (
                  <span className="text-[10px] px-1.5 py-px rounded bg-gray-100 text-gray-500">
                    {t('host:slotView.slotSummary', { total: group.androids.length, running: runningCount })}
                  </span>
                )}
              </div>
              <div className="flex items-center gap-2">
                {someSelected || allSelected ? (
                  <button onClick={() => {
                    const targetsSel = group.androids.filter(a => selectedIds.has(a.id))
                    ask(t('host:confirm.batchDeleteSlots.title'), t('host:confirm.batchDeleteSlots.message', { slot: group.index, count: targetsSel.length }), async () => {
                      for (const a of targetsSel) {
                        try { await SdkApiService.DeleteAndroid(deviceId, a.name) } catch { /* ignore */ }
                      }
                      const next = new Set(selectedIds); groupIds.forEach(id => next.delete(id)); onSetSelectedIds(next)
                    })
                  }} className={btnDanger}>{t('host:slotView.batchDeleteCount', { count: groupIds.filter(id => selectedIds.has(id)).length })}</button>
                ) : null}
                <button onClick={() => targets.setImportTarget(group.index)} className={btnPrimary}>{t('host:slotView.importAndroid')}</button>
              </div>
            </div>

            <div ref={el => {
              if (el) slotBodyRefs.current.set(group.index, el)
              else slotBodyRefs.current.delete(group.index)
            }} className={`slot-body ${collapsed ? 'h-0 invisible' : ''}`}>
            {group.androids.length === 0 && (
              <div className={`${SLOT_CHILD_PAD} py-3 flex items-center gap-2`}>
                <span className="text-xs text-gray-300">{t('host:slotView.idle')}</span>
                {onCreateInSlot && (
                  /* 空坑位创建入口：样式对齐截图模式占位卡的创建按钮（CardActionBar），
                     小一号更轻量；仅空坑位显示，已有实例的坑位不出现 */
                  <button
                    onClick={() => onCreateInSlot(group.index)}
                    className="whitespace-nowrap rounded bg-blue-500 px-2 py-0.5 text-xs text-white hover:brightness-110 transition-all cursor-pointer"
                    title={t('button.create')}
                  >
                    {t('button.create')}
                  </button>
                )}
              </div>
            )}

            {group.androids.map((a, ai) => renderRow(a, ai === 0, group))}
            </div>
          </div>
          )
        })}
        </div>
      </div>

      {confirmAction && (
        <ConfirmDialog title={confirmAction.title} message={confirmAction.message} confirmLabel={t('button.confirm')}
          onConfirm={() => { confirmAction.onConfirm(); setConfirmAction(null) }}
          onCancel={() => setConfirmAction(null)} />
      )}
      {targets.importTarget !== null && (
        <ImportModal deviceIP={deviceId} slotIndex={targets.importTarget} onClose={() => targets.setImportTarget(null)} />
      )}
      {targets.noteTarget && (
        <AndroidNoteModal android={targets.noteTarget} note={notes[targets.noteTarget.id] || ''} onSave={persistNote}
          onClose={() => targets.setNoteTarget(null)} />
      )}
      {targets.tagEditor && (() => {
        const editor = targets.tagEditor
        return (
        <SlotTagEditor
          x={editor.x}
          y={editor.y}
          /* 浮层持有的 android 是打开时的快照：保存成功后权威推送（androidlist:updated）
             会用新对象替换 androids 里的旧条目，快照的 tags 永远不变 → 新标签看起来
             「加了没反应」。渲染时按 id 找回最新条目取 tags，找不到（实例被删）再退快照。 */
          tags={androids.find(a => a.id === editor.android.id)?.tags ?? editor.android.tags ?? []}
          allTags={allTags}
          onSave={async (next) => {
            // 写设备端 /android/label（local 直连 / public 网关透传 / v2 走翻译层）；
            // Go 端 SetAndroidLabels 成功后统一乐观回填缓存并推 androidlist:updated
            // （androids props 换新 → 浮层即时收敛），同时 notifyAndroidsChanged
            // 触发容器列表查询，设备端真实 tags 秒级回灌
            try {
              // 标识必须与 RenameModal 同款走 getDeviceId：local 模式传 IP 直连，
              // 传 device_id（序列号）会 dial http://<序列号>:8000 → no such host
              await saveAndroidTags(deviceId, [editor.android.name], next)
              showToast(t('host:toast.tagSaveSuccess'))
            } catch (e) {
              showToast(t('host:toast.tagSaveFailed', { error: String(e) }), 'error')
            }
          }}
          onClose={() => targets.setTagEditor(null)}
        />
        )
      })()}
      {targets.menuAndroid && (
        <SlotContextMenu
          target={targets.menuAndroid} ask={ask} onClose={() => targets.setMenuAndroid(null)}
          onCast={(ip, slot) => targets.setCastTarget({ ip, slot })}
          onTerminal={targets.setTerminalTarget} onFileManager={targets.setFileManagerTarget} onUploadFile={targets.setUploadTarget}
          onSwitchModel={targets.setSwitchModelTarget} onSwitchBackup={targets.setSwitchBackupTarget} onUpgrade={targets.setUpgradeTarget}
          onMove={targets.setMoveTarget} onCopy={targets.setCopyTarget} onExport={targets.setExportTarget}
          onRename={targets.setRenameTarget} onVpc={targets.setVpcTarget} onStream={targets.setStreamTarget}
          onGps={targets.setGpsTarget} onGoogleCert={targets.setGoogleCertTarget} onS5={targets.setS5Target}
          onReset={targets.setResetTarget} onApiDetail={targets.setApiDetailTarget}
          onPasteClipboard={a => { pasteLocalClipboard(a) }}
          onDeviceProfile={targets.setProfileTarget}
          onUpdateConfig={targets.setUpdateConfigTarget}
          onEditTags={(a) => {
            const pos = targets.menuAndroid!
            targets.setTagEditor({ android: a, x: pos.x, y: pos.y })
          }}
          onSetNote={targets.setNoteTarget}
        />
      )}
      <SlotDialogs
        device={device} androids={androids} devices={devices} slotExpiry={slotExpiry} mirrors={mirrors} notes={notes} ask={ask}
        castTarget={targets.castTarget} moveTarget={targets.moveTarget} exportTarget={targets.exportTarget} copyTarget={targets.copyTarget}
        uploadTarget={targets.uploadTarget}
        upgradeTarget={targets.upgradeTarget} terminalTarget={targets.terminalTarget} switchModelTarget={targets.switchModelTarget}
        vpcTarget={targets.vpcTarget} fileManagerTarget={targets.fileManagerTarget} apiDetailTarget={targets.apiDetailTarget}
        streamTarget={targets.streamTarget} renameTarget={targets.renameTarget} switchBackupTarget={targets.switchBackupTarget}
        resetTarget={targets.resetTarget} s5Target={targets.s5Target} gpsTarget={targets.gpsTarget} googleCertTarget={targets.googleCertTarget}
        profileTarget={targets.profileTarget}
        updateConfigTarget={targets.updateConfigTarget}
        onClose={targets.dialogClosers}
      />
    </>
  )
}

// memo：多设备坑位视图下同时挂 N 个实例，心跳/截图事件频繁触发的父级重渲染
// 不应连带重建每个设备的整张坑位表（props 由宿主 useMemo/useCallback 稳定）
export default memo(SlotView)
