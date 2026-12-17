// 平台判定工具（Windows/macOS/Linux 分支常量）。

const platform = navigator.platform || ''

export const isMac = platform.includes('Mac')
export const isWindows = platform.includes('Win')
