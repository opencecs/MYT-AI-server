//go:build !windows

package miscsvc

// EnsureWebviewRuntime 非 Windows 平台无 WebView2 依赖，直接放行启动。
func EnsureWebviewRuntime(_ string) bool {
	return true
}
