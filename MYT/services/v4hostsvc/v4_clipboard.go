package v4hostsvc

import (
	"sync"
)

// --- V4 剪贴板双向链路 ---
//
// 两条路径：
//  1. 本机→云机（主动）：前端右键「粘贴本机剪贴板」→ navigator.clipboard.readText()
//     → SetAndroidClipboard（POST /android/clipboard，paste=true 直贴焦点输入框）
//  2. 云机→本机（回灌）：WS clipboard/push 事件 → 防回声比对 → 写系统剪贴板
//     （Wails Clipboard.SetText，vendor 跨平台实现）→ 推 v4:clipboard 事件 toast
//
// 范围约定（与 V3 对齐——V3 客户端没有自动剪贴板同步，只有设备端 mytos API 的
// 手动设置）：不做自动双向同步，仅上述两条显式路径。

// V4ClipboardEcho 防回声记录：本机主动 set 过的最近文本（按 主机/实例键控）。
// WS 回灌推来的文本与记录一致时忽略——那是我们自己刚写进去的，不是云机侧新复制。
type V4ClipboardEcho struct {
	mu   sync.Mutex
	last map[string]string
}

// NewV4ClipboardEcho 创建 V4 剪贴板回显器。
func NewV4ClipboardEcho() *V4ClipboardEcho {
	return &V4ClipboardEcho{last: make(map[string]string)}
}

// remember 记录主动设置的文本
func (e *V4ClipboardEcho) Remember(hostIP, instanceKey, text string) {
	e.mu.Lock()
	e.last[hostIP+"/"+instanceKey] = text
	e.mu.Unlock()
}

// isEcho 判断推送文本是否为本机刚设置的（命中则顺带清除记录——同一文本只挡一次，
// 云机侧再次复制同样内容仍应回灌）
func (e *V4ClipboardEcho) IsEcho(hostIP, instanceKey, text string) bool {
	e.mu.Lock()
	defer e.mu.Unlock()
	key := hostIP + "/" + instanceKey
	if prev, ok := e.last[key]; ok && prev == text {
		delete(e.last, key)
		return true
	}
	return false
}

// ClipboardWriter 剪贴板写入 + 事件推送落点（sdkapi 域实现经 ClipboardSink 注入）。
type ClipboardWriter interface {
	SetSystemClipboard(text string) bool
	EmitClipboardEvent(hostIP, instanceKey, text string)
}

// OnClipboardPush WS clipboard/push 回灌入口（V4EventAdapter.OnClipboard 调用）：
// 防回声比对 → 异步写系统剪贴板 → 推 v4:clipboard 事件（前端 toast 提示）。
// echo 记录挂在 sink 上（sdkapi 域的 v4Clip），本包只做分发。
func OnClipboardPush(sink ClipboardSink, hostIP, instanceKey, text string) {
	if sink == nil || text == "" {
		return
	}
	sink.OnV4ClipboardPush(hostIP, instanceKey, text)
}
