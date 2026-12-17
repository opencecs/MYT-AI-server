import { memo } from 'react'
import StorageSection from './StorageSection'
import McpSection from './McpSection'
import AlertsSection from './AlertsSection'
import GeneralSection from './GeneralSection'
import AboutSection from './AboutSection'
import type { WebviewCheckResult } from '../../app/webviewWarning'

/** 设置页壳：通用/存储/警告/关于/MCP 分区纵向排列。 */
function SettingsPage({ webviewInfo }: { webviewInfo?: WebviewCheckResult | null }) {
  return (
    <div className="p-5 h-full flex flex-col">
      <div className="grid grid-cols-2 gap-4 items-stretch">
        {/* 左列：存储（高度大）+ MCP 紧跟其后平衡布局 */}
        <div className="space-y-4 flex flex-col">
          <StorageSection />
          {/* MCP 服务（新自建 MCPService，热启停；状态加载在组件内部） */}
          <McpSection />
          {/* 警告（设备级告警逐项启停，localStorage 持久化） */}
          <AlertsSection />
        </div>
        <GeneralSection />
      </div>
      <div className="mt-auto pt-4">
        <AboutSection webviewInfo={webviewInfo} />
      </div>
    </div>
  )
}

export default memo(SettingsPage)
