// V4（tebox）容器详情区块：GET /android 真实数据（资源配额/宿主映射端口/三件套）。
//
// 数据来源是 GetAndroidDetail（Go 侧反查 REST 列表），字段语义见
// tobox_player api.json 的 InstanceInfo / HostPorts：
//   - host_ports 是宿主侧映射端口（云机实例才有，外部直连口径）；
//     非云机（null）回落固定全局端口 9901/9904/9905（与投屏播放器一致）。
//   - adb_port / cast_port 是容器内侧端口，宿主 loopback 才能连，仅作展示。

import { useTranslation } from 'react-i18next'
import type { AndroidInfo } from '../../../../bindings/github.com/moyunteng/myt/internal/config/models'
import { formatSize } from '../../../utils/ui/format'

interface Props {
  detail: AndroidInfo | null
  /** 主机 IP（访问地址前缀） */
  hostIP: string
}

/** V4 服务端口行（展示口径与 v4host/backend.go 的回落规则一致） */
function portRows(d: AndroidInfo, t: (k: string) => string): { key: string; name: string; container: string; host: number | null }[] {
  const hp = d.hostPorts ?? null
  return [
    { key: 'adb', name: t('host:diagnose.apiDetail.v4.ports.adb'), container: d.adbPort ? String(d.adbPort) : '—', host: hp?.adb || null },
    { key: 'grpc', name: t('host:diagnose.apiDetail.v4.ports.grpc'), container: '50051', host: hp?.grpc || null },
    { key: 'cast', name: t('host:diagnose.apiDetail.v4.ports.cast'), container: '9901', host: hp?.cast || 9901 },
    { key: 'audio', name: t('host:diagnose.apiDetail.v4.ports.audio'), container: '9904', host: hp?.audio || 9904 },
    { key: 'control', name: t('host:diagnose.apiDetail.v4.ports.control'), container: '9905', host: hp?.control || 9905 },
  ]
}

/** V4 容器详情正文（「容器详情」弹窗在 V4 模式下的内容区）。 */
export default function V4DetailSection({ detail, hostIP }: Props) {
  const { t } = useTranslation()
  if (!detail) {
    return <div className="text-xs text-gray-400">{t('host:diagnose.apiDetail.v4.noInfo')}</div>
  }
  const running = detail.status === 'running'
  const diskUsedMB = detail.diskUsageMB ?? 0
  const diskQuotaMB = detail.diskQuotaMB ?? 0

  return (
    <>
      {/* 资源配置（V4 配额创建即定，stopped 也有值；PID 仅运行中） */}
      <div className="mb-3 p-3 bg-gray-50 rounded-md">
        <div className="text-[11px] font-medium text-gray-500 mb-2">{t('host:diagnose.apiDetail.v4.resQuota')}</div>
        <div className="grid grid-cols-3 gap-3">
          <ResItem label={t('host:diagnose.apiDetail.v4.cpuCores')} value={detail.cpuQuota ? `${detail.cpuQuota}` : '—'} />
          <ResItem label={t('host:diagnose.apiDetail.v4.memQuota')} value={detail.memLimit ? formatSize(detail.memLimit) : '—'} />
          <ResItem label={t('host:diagnose.apiDetail.v4.diskUsed')} value={diskUsedMB ? `${diskUsedMB} MB` : '—'} />
        </div>
        <div className="grid grid-cols-3 gap-3 mt-2">
          <ResItem label={t('host:diagnose.apiDetail.v4.diskQuota')} value={diskQuotaMB ? `${diskQuotaMB} MB` : '—'} />
          <ResItem label={t('host:diagnose.apiDetail.v4.pid')} value={running && detail.pid ? String(detail.pid) : '—'} />
          <ResItem label={t('host:diagnose.apiDetail.v4.variant')} value={detail.variant || '—'} />
        </div>
      </div>

      {/* 端口表：宿主映射端口（直连口径）+ 容器内端口 */}
      <table className="w-full text-xs">
        <thead>
          <tr className="text-gray-400 border-b border-gray-100">
            <th className="text-left py-1.5 font-medium">{t('host:diagnose.apiDetail.colService')}</th>
            <th className="text-left py-1.5 font-medium">{t('host:diagnose.apiDetail.v4.containerPort')}</th>
            <th className="text-left py-1.5 font-medium">{t('host:diagnose.apiDetail.v4.colHostPort')}</th>
            <th className="text-left py-1.5 font-medium">{t('host:diagnose.apiDetail.colAccessAddr')}</th>
          </tr>
        </thead>
        <tbody>
          {portRows(detail, t).map(r => (
            <tr key={r.key} className="border-b border-gray-50 hover:bg-gray-50/50">
              <td className="py-1.5 font-medium text-gray-700">{r.name}</td>
              <td className="py-1.5 text-gray-400 font-mono">{r.container}</td>
              <td className="py-1.5 text-gray-700 font-mono">{r.host ?? '—'}</td>
              <td className="py-1.5 font-mono text-gray-700">{r.host != null ? `${hostIP}:${r.host}` : <span className="text-gray-300">—</span>}</td>
            </tr>
          ))}
        </tbody>
      </table>

      {/* 镜像三件套（旧 SDK 不下发则为空，整块隐藏） */}
      {(detail.systemImage || detail.vendorImage || detail.initramfsImage) && (
        <div className="mt-3 p-3 bg-gray-50 rounded-md">
          <div className="text-[11px] font-medium text-gray-500 mb-2">{t('host:diagnose.apiDetail.v4.images')}</div>
          <div className="space-y-1 text-[11px] font-mono text-gray-600 break-all">
            {detail.systemImage && <div>system: {detail.systemImage}</div>}
            {detail.vendorImage && <div>vendor: {detail.vendorImage}</div>}
            {detail.initramfsImage && <div>initramfs: {detail.initramfsImage}</div>}
          </div>
        </div>
      )}
    </>
  )
}

/** 单个配置项（与 V3 ResourceItem 同款样式） */
function ResItem({ label, value }: { label: string; value: string }) {
  return (
    <div>
      <div className="text-[10px] text-gray-400 mb-0.5">{label}</div>
      <div className="text-sm font-medium text-gray-700 font-mono">{value}</div>
    </div>
  )
}
