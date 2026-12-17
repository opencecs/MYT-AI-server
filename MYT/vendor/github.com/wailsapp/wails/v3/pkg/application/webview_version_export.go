//go:build windows

package application

// webview_version_export.go — [vendor-patch] 导出 internal/webview2/webviewloader 的
// WebView2 Runtime 版本检测 API（业务侧需要做「Runtime 过旧」提示，internal 包
// 无法被外部 import；上游未导出此能力）。每次 go mod vendor 后由
// scripts/vendor-patch.sh 重新写入（见该脚本第 7 步）。

import "github.com/wailsapp/wails/v3/internal/webview2/webviewloader"

// GetAvailableCoreWebView2BrowserVersionString 返回已安装 WebView2 Runtime 的版本串
// （如 "131.0.2903.40"，含 Beta/Dev/Canary 通道名）；browserExecutableFolder 传空串
// 查系统安装的 Runtime；空串返回 = 未安装。
func GetAvailableCoreWebView2BrowserVersionString(browserExecutableFolder string) (string, error) {
	return webviewloader.GetAvailableCoreWebView2BrowserVersionString(browserExecutableFolder)
}

// CompareBrowserVersions 比较两个版本串：-1 = v1 < v2，0 = 相等，1 = v1 > v2。
func CompareBrowserVersions(v1, v2 string) (int, error) {
	return webviewloader.CompareBrowserVersions(v1, v2)
}
