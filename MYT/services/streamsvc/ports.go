package streamsvc

// 跨域消费口。

// DataDirGetter 平台数据目录（main_windows/darwin/linux 提供，setup 注入）。
// nil 时回退 exe 同目录（与原 getDarwinDataDir 行为一致）。
var DataDirGetter func() string
