//go:build windows

// webview_version.go — WebView2 Runtime 版本检测（方案 C）。
//
// 背景：前端 Tailwind v4 大面积使用 oklch 颜色与 @property（无回退），硬性要求
// Chromium ≥111；WebView2 Runtime 过旧时界面样式大面积失效。启动时检测并提示升级。
//
// 实现：经 vendor-patch 导出的 wails application 包 API（webviewloader 在 wails
// internal 包不可直接 import，scripts/vendor-patch.sh 第 7 步在 pkg/application
// 写入导出门面）：
//   - GetAvailableCoreWebView2BrowserVersionString("")：已安装 Runtime 的版本串
//     （如 "131.0.2903.40"，Evergreen/固定版本均可；含 Beta/Dev/Canary 通道名）。
//     返回空串 = Runtime 未装；error = 检测本身失败（loader 加载问题等）。
//   - CompareBrowserVersions(v1, v2)：-1/0/1 三态比较。
package miscsvc

import (
	"github.com/wailsapp/wails/v3/pkg/application"
)

// MinWebviewVersion 前端可用的最低 WebView2 Runtime 版本。
// 依据：Tailwind CSS v4 官方浏览器支持基线为 Chromium 111（oklch/@property
// 大面积使用且无回退），WebView2 Runtime 的 Chromium 版本即其内核版本。
const MinWebviewVersion = "111.0.0.0"

// WebviewVersionInfo WebView2 Runtime 检测结果（设置页展示 + 启动警告条判定）。
type WebviewVersionInfo struct {
	// Version 检测到的 Runtime 版本串（如 "131.0.2903.40" 或 "131.0.2903.40 Beta"）；
	// 未装/检测失败时为空串。
	Version string `json:"version"`
	// Installed Runtime 是否已安装（Version 非空）。false 时界面无法渲染，用户需先装 Runtime。
	Installed bool `json:"installed"`
	// TooOld 已安装但低于 MinWebviewVersion（Tailwind v4 要求 Chromium ≥111）。
	// 仅 Installed 时才可能为 true；未装时为 false（用 Installed 区分）。
	TooOld bool `json:"tooOld"`
}

// CheckWebviewVersion 检测本机 WebView2 Runtime 版本。
// 检测失败（error 非空）与未安装（空串）同样归入 Installed=false，前端统一按
// 「未装/不可用」提示。
func CheckWebviewVersion() WebviewVersionInfo {
	version, err := application.GetAvailableCoreWebView2BrowserVersionString("")
	if err != nil || version == "" {
		return WebviewVersionInfo{}
	}
	info := WebviewVersionInfo{Version: version, Installed: true}
	cmp, err := application.CompareBrowserVersions(version, MinWebviewVersion)
	if err == nil && cmp < 0 {
		info.TooOld = true
	}
	return info
}
