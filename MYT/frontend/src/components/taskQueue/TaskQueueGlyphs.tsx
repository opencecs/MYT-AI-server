
// TaskQueueGlyphs（任务队列组件）：组件文件。
/** 任务队列通用线框图标（面板头部/空态与入口按钮共用，stroke 跟随 currentColor） */
export function ClockGlyph({ size = 12 }: { size?: number }) {
  return (
    <svg width={size} height={size} viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="2" strokeLinecap="round" strokeLinejoin="round">
      <circle cx="12" cy="12" r="10"/>
      <polyline points="12 6 12 12 16 14"/>
    </svg>
  )
}
