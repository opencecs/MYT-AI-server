import { useCallback, useEffect, useMemo, useState } from 'react'
import * as MCPService from '../../../bindings/github.com/moyunteng/myt/services/miscsvc/mcpservice'
import { MCPStatus } from '../../../bindings/github.com/moyunteng/myt/services/miscsvc/models'
import { useTranslation } from 'react-i18next'
import Switch from '../../components/ui/Switch'
import ConfirmDialog from '../../components/ui/ConfirmDialog'
import { useConfirm } from '../../hooks/ui/useConfirm'

/** token 打码显示：保留首尾各 4 位，中间用 • 遮盖 */
function maskToken(token: string): string {
  if (token.length <= 8) return '••••••••'
  return `${token.slice(0, 4)}••••${token.slice(-4)}`
}

/** 合法监听地址：空（恢复默认）、localhost、0.0.0.0 或合法 IPv4 */
function isValidListenHost(host: string): boolean {
  if (host === '') return true
  if (host === 'localhost' || host === '0.0.0.0') return true
  // IPv4
  const v4 = /^(\d{1,3})\.(\d{1,3})\.(\d{1,3})\.(\d{1,3})$/.exec(host)
  if (v4) return v4.slice(1).every(seg => Number(seg) <= 255)
  return false // IPv6 裸地址冒号易与端口混淆，暂不支持
}

/**
 * McpSection 「MCP 服务」区块：折叠头部行 + 常显地址行 + 精简展开区。
 * 接自建 MCPService（热启停，无需重启客户端）：
 * - enabled = 配置开关；running = server 实际监听中
 * - url 为实际地址（端口被占时非默认端口）；token 用于客户端鉴权
 * - cdpReady=false 表示界面控制类工具（截图/点击/读界面）需重启客户端后可用
 *
 * 布局要点（解决「展开后撑底」）：监听地址（链接地址 + 修改按钮）常显在
 * 头部行下方，不藏进展开区；展开区只留 token 管理与提示，高度可控。
 */
function McpSection() {
  const { t } = useTranslation()
  const [status, setStatus] = useState<MCPStatus | null>(null)
  const [busy, setBusy] = useState(false) // 切换/保存/重新生成进行中，防重复提交
  const [showToken, setShowToken] = useState(false)
  // token 重新生成二次确认（useConfirm 收编）
  const { confirmAction, setConfirmAction, ask } = useConfirm()
  const askRegen = () => ask(t('settings:mcpRegenToken'), t('settings:mcpRegenConfirmMsg'), () => void regenerateToken())
  const [copiedKey, setCopiedKey] = useState<string | null>(null)
  // 监听地址行内编辑：null=展示态；否则为编辑态（draft 草稿值），feedback 给保存反馈
  const [hostEdit, setHostEdit] = useState<{ draft: string; feedback: 'ok' | 'invalid' | 'error' | null } | null>(null)
  // 详情折叠：默认收起只留一行摘要（压缩设置页高度，避免把「关于」区块挤出视口）
  const [expanded, setExpanded] = useState(false)

  const refresh = useCallback(async () => {
    try {
      setStatus(await MCPService.GetMCPStatus())
    } catch (err) {
      console.error('Failed to get MCP status:', err)
    }
  }, [])

  useEffect(() => {
    void refresh()
  }, [refresh])

  // 进入编辑态：以当前实际地址为初值
  const startHostEdit = () => {
    if (!status) return
    setHostEdit({ draft: status.host ?? '', feedback: null })
  }

  // 保存监听地址：后端运行中会自动重启服务使新地址生效
  const saveHost = async () => {
    if (busy || !status || !hostEdit) return
    const host = hostEdit.draft.trim()
    if (!isValidListenHost(host)) {
      setHostEdit({ ...hostEdit, feedback: 'invalid' })
      return
    }
    setBusy(true)
    try {
      await MCPService.SetMCPHost(host)
      await refresh()
      setHostEdit(null) // 成功即退回展示态
    } catch (err) {
      console.error('Failed to set MCP host:', err)
      setHostEdit({ ...hostEdit, feedback: 'error' })
    } finally {
      setBusy(false)
    }
  }

  // 复刻 autoStart 模式：先等接口返回，成功后再刷新本地状态；失败仅记录
  const toggleMCP = async () => {
    if (busy || !status) return
    const next = !status.enabled
    setBusy(true)
    try {
      await MCPService.SetMCPEnabled(next)
      await refresh()
    } catch (err) {
      console.error('Failed to set MCP enabled:', err)
    } finally {
      setBusy(false)
    }
  }

  const regenerateToken = async () => {
    setBusy(true)
    try {
      await MCPService.RegenerateMCPToken()
      await refresh()
    } catch (err) {
      console.error('Failed to regenerate MCP token:', err)
    } finally {
      setBusy(false)
    }
  }

  const copyText = async (text: string, key: string) => {
    try {
      await navigator.clipboard.writeText(text)
      setCopiedKey(key)
      setTimeout(() => setCopiedKey(null), 1500)
    } catch (err) {
      console.error('Failed to copy:', err)
    }
  }

  // 示例 JSON 配置：用实际 url + token 拼接（Claude Desktop / Cursor 的 mcpServers 格式）
  const exampleConfig = useMemo(() => {
    const url = status ? `${status.url}?token=${status.token}` : ''
    return JSON.stringify({ mcpServers: { 'myt-client': { url } } }, null, 2)
  }, [status])

  const enabled = status?.enabled ?? false
  const copyBtn = (key: string, text: string) => (
    <button
      onClick={() => void copyText(text, key)}
      className="text-[10px] px-2 py-0.5 border border-gray-200 rounded bg-white text-gray-500 hover:text-blue-500 hover:border-blue-300 transition-colors shrink-0"
    >
      {copiedKey === key ? t('settings:copied') : t('settings:copy')}
    </button>
  )

  return (
    <div className="space-y-2 flex flex-col">
      <h3 className="text-xs font-semibold text-gray-500 uppercase tracking-wider">{t('settings:mcpDebug')}</h3>
      <div className="bg-gray-50 rounded-lg p-3 space-y-2 flex-1">
        {/* 头部一行：标题 + 状态摘要（运行徽标/工具数）+ 开关 + 展开箭头 */}
        <button
          type="button"
          onClick={() => setExpanded(v => !v)}
          className="w-full flex items-center justify-between gap-2 cursor-pointer text-left group"
        >
          <div className="min-w-0 flex items-center gap-1.5">
            <span className="text-xs text-gray-600 shrink-0">{t('settings:mcpDebug')}</span>
            {enabled && status && (
              <>
                <span
                  className={`inline-block size-1.5 rounded-full shrink-0 ${status.running ? 'bg-green-500' : 'bg-gray-300'}`}
                />
                <span className={`text-[10px] shrink-0 ${status.running ? 'text-green-600' : 'text-gray-400'}`}>
                  {status.running ? t('settings:mcpRunning') : t('settings:mcpStopped')}
                </span>
                <span className="text-[10px] text-gray-400 truncate">
                  {t('settings:mcpToolsCount')}：{status.tools}
                </span>
              </>
            )}
            {!enabled && <span className="text-[10px] text-gray-400 truncate">{t('settings:mcpDisabledShort')}</span>}
          </div>
          <div className="flex items-center gap-2 shrink-0">
            <div onClick={e => e.stopPropagation()}>
              <Switch checked={enabled} onChange={toggleMCP} disabled={busy} />
            </div>
            <svg
              width="10"
              height="10"
              viewBox="0 0 10 10"
              fill="none"
              stroke="currentColor"
              strokeWidth="1.5"
              strokeLinecap="round"
              className={`text-gray-400 transition-transform ${expanded ? 'rotate-180' : ''}`}
            >
              <polyline points="2,4 5,7 8,4" />
            </svg>
          </div>
        </button>

        {/* 链接地址 + 监听地址修改：常显（折叠展开都可见可改），不再藏进展开区 */}
        {enabled && status && (
          <div className="space-y-1">
            <div className="flex items-center gap-2 min-w-0">
              <span className="text-[10px] text-gray-400 shrink-0">{t('settings:mcpListenHost')}</span>
              {hostEdit ? (
                <div className="flex-1 min-w-0 flex items-center gap-1.5">
                  <input
                    type="text"
                    autoFocus
                    value={hostEdit.draft}
                    onChange={e => setHostEdit({ ...hostEdit, draft: e.target.value, feedback: null })}
                    onKeyDown={e => {
                      if (e.key === 'Enter') void saveHost()
                      if (e.key === 'Escape') setHostEdit(null)
                    }}
                    placeholder={t('settings:mcpListenHostPlaceholder')}
                    disabled={busy}
                    className="w-full min-w-0 text-[10px] font-mono text-gray-600 bg-white border border-gray-200 rounded px-2 py-0.5 focus:outline-none focus:border-blue-300 disabled:opacity-50"
                  />
                  <button
                    onClick={() => void saveHost()}
                    disabled={busy}
                    className="text-[10px] px-2 py-0.5 border border-gray-200 rounded bg-white text-gray-500 hover:text-blue-500 hover:border-blue-300 transition-colors disabled:opacity-40 shrink-0"
                  >
                    {t('settings:set')}
                  </button>
                  <button
                    onClick={() => setHostEdit(null)}
                    className="text-[10px] px-2 py-0.5 border border-gray-200 rounded bg-white text-gray-500 hover:text-gray-700 transition-colors shrink-0"
                  >
                    {t('settings:mcpHostCancel')}
                  </button>
                </div>
              ) : (
                <span className="flex-1 min-w-0 text-[10px] font-mono text-gray-600 truncate">{status.url}</span>
              )}
            </div>
            {hostEdit?.feedback === 'invalid' && (
              <div className="text-[9px] text-red-500">{t('settings:mcpHostInvalid')}</div>
            )}
            {hostEdit?.feedback === 'error' && (
              <div className="text-[9px] text-red-500">{t('settings:mcpHostSaveFailed')}</div>
            )}
            {!hostEdit && (
              <div className="flex items-center gap-2">
                <span className="text-[9px] text-gray-400 truncate flex-1 min-w-0">{t('settings:mcpListenHostDesc')}</span>
                <button
                  onClick={startHostEdit}
                  className="text-[10px] px-2 py-0.5 border border-gray-200 rounded bg-white text-gray-500 hover:text-blue-500 hover:border-blue-300 transition-colors shrink-0"
                >
                  {t('settings:mcpEditHost')}
                </button>
              </div>
            )}
          </div>
        )}

        {/* 展开区：精简为 token 管理 + 提示 + 复制示例（不再放示例代码块/独立状态卡） */}
        {expanded && (
          <>
            <div className="text-[10px] text-gray-400">{t('settings:mcpDebugDesc')}</div>
            {enabled && status && (
              <>
                {/* token 行：打码/明文 + 显示/隐藏 + 复制 + 重新生成（原状态卡压缩为一行） */}
                <div className="flex items-center justify-between gap-2 bg-white border border-gray-200 rounded px-2 py-1.5">
                  <div className="min-w-0 flex items-center gap-1.5">
                    <span className="text-[10px] text-gray-400 shrink-0">{t('settings:mcpToken')}</span>
                    <span
                      className="text-[10px] font-mono text-gray-600 truncate cursor-pointer select-none"
                      onClick={() => setShowToken(v => !v)}
                      title={showToken ? t('settings:mcpHideToken') : t('settings:mcpShowToken')}
                    >
                      {showToken ? status.token : maskToken(status.token)}
                    </span>
                  </div>
                  <div className="flex items-center gap-1.5 shrink-0">
                    <button
                      onClick={() => setShowToken(v => !v)}
                      className="text-[10px] px-2 py-0.5 border border-gray-200 rounded bg-white text-gray-500 hover:text-blue-500 hover:border-blue-300 transition-colors"
                    >
                      {showToken ? t('settings:mcpHideToken') : t('settings:mcpShowToken')}
                    </button>
                    {copyBtn('token', status.token)}
                    <button
                      onClick={askRegen}
                      disabled={busy}
                      className="text-[10px] px-2 py-0.5 border border-gray-200 rounded bg-white text-gray-500 hover:text-red-500 hover:border-red-300 transition-colors disabled:opacity-40"
                    >
                      {t('settings:mcpRegenToken')}
                    </button>
                  </div>
                </div>
                {/* 使用说明：连接 URL + 示例配置，均为复制按钮（不展示代码块） */}
                <div className="flex items-center justify-between gap-2">
                  <div className="min-w-0 flex items-center gap-1.5">
                    <span className="text-[10px] text-gray-400 shrink-0">{t('settings:mcpConnUrl')}</span>
                    <span className="text-[10px] font-mono text-gray-600 truncate">{status.url}</span>
                  </div>
                  {copyBtn('url', status.url)}
                </div>
                <div className="flex items-center justify-between gap-2">
                  <span className="text-[10px] text-gray-400 truncate">{t('settings:mcpExampleConfig')}</span>
                  {copyBtn('config', exampleConfig)}
                </div>
                {/* 提示合并为一行：安全警示（含 CDP 调试端口风险） */}
                <div className="text-[10px] text-amber-600">
                  {t('settings:mcpSecurityHint')}
                  {!status.cdpReady && ` ${t('settings:mcpCdpHint')}`}
                </div>
              </>
            )}
          </>
        )}
      </div>
      {confirmAction && (
        <ConfirmDialog
          title={confirmAction.title}
          message={confirmAction.message}
          confirmLabel={confirmAction.confirmLabel}
          onConfirm={() => { confirmAction.onConfirm(); setConfirmAction(null) }}
          onCancel={() => setConfirmAction(null)}
        />
      )}
    </div>
  )
}

export default McpSection
