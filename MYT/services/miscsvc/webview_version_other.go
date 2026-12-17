//go:build !windows

// webview_version_other.go — 非 Windows 平台的 WebView2 版本检测空实现。
// macOS 用 WKWebView、Linux 用 WebKitGTK，由系统 WebKit 渲染，不存在
// WebView2 Runtime 版本过旧问题（Tailwind v4 的 Chromium ≥111 约束不适用），
// 一律返回「正常」。
package miscsvc

// WebviewVersionInfo WebView2 Runtime 检测结果（仅 Windows 有实义；见
// webview_version.go 的 godoc）。非 Windows 平台恒为零值。
type WebviewVersionInfo struct {
	Version   string `json:"version"`
	Installed bool   `json:"installed"`
	TooOld    bool   `json:"tooOld"`
}

// CheckWebviewVersion 非 Windows 平台的空实现：无 WebView2 概念，返回 Installed=true、
// TooOld=false（前端据此不发警告）。
func CheckWebviewVersion() WebviewVersionInfo {
	return WebviewVersionInfo{Installed: true}
}
