package sdkapi

// v4support.go — V4 支撑类型（与 v4hostsvc 域共享同一份实例，setup 注入）。
// sdkapi 与 v4hostsvc 两条写入路径（REST 补拉 / WS 快照）必须共用同一 Indexer，
// 才能保证截图 key（"IP_indexNum"）稳定不漂移。

import "github.com/moyunteng/myt/services/v4hostsvc"

// V4Indexer 权威实现在 v4hostsvc 包（别名，便于本包签名书写）。
type V4Indexer = v4hostsvc.V4Indexer

// V4ClipboardEcho 防回声记录，权威实现在 v4hostsvc 包。
type V4ClipboardEcho = v4hostsvc.V4ClipboardEcho

// NewV4Indexer 创建 Indexer（setup 创建一份，sdkapi 与 v4hostsvc 共享）。
var NewV4Indexer = v4hostsvc.NewV4Indexer

// NewV4ClipboardEcho 创建防回声记录。
var NewV4ClipboardEcho = v4hostsvc.NewV4ClipboardEcho
