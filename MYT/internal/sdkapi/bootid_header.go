package sdkapi

import (
	"net/http"
	"strings"
	"sync/atomic"
)

// HeaderRefreshBootID 通知设备 SDK 在容器开机/重启前刷新 modelData/cfg.json 的 overlay.bootid。
const HeaderRefreshBootID = "X-Myt-Refresh-Bootid"

var refreshBootIDEnabled atomic.Bool

// SetRefreshBootID 更新运行时开机刷新 Boot ID 开关（启动初始化 & 设置页变更时调用）。
func SetRefreshBootID(enabled bool) {
	refreshBootIDEnabled.Store(enabled)
}

// GetRefreshBootID 返回当前运行时开机刷新 Boot ID 开关状态。
func GetRefreshBootID() bool {
	return refreshBootIDEnabled.Load()
}

// normalizeSDKPath 剥离 query 与公网网关透传前缀 /v1/devices/{id}/passthrough，归一化为 SDK 原路径。
func normalizeSDKPath(rawPath string) string {
	p := rawPath
	if idx := strings.IndexByte(p, '?'); idx >= 0 {
		p = p[:idx]
	}
	if strings.HasPrefix(p, "/v1/devices/") {
		const passthrough = "/passthrough"
		if idx := strings.Index(p, passthrough); idx >= 0 {
			p = p[idx+len(passthrough):]
		}
	}
	if p == "" {
		return "/"
	}
	return p
}

// shouldAttachRefreshBootIDHeader 仅对可能触发容器开机/重启的 SDK 接口附带控制头。
func shouldAttachRefreshBootIDHeader(method, rawPath string) bool {
	m := strings.ToUpper(strings.TrimSpace(method))
	p := normalizeSDKPath(rawPath)
	switch m {
	case http.MethodPost:
		switch p {
		case "/android/start",
			"/android/restart",
			"/android/switchImage",
			"/android/change-image",
			"/android/switchModel",
			"/android/move",
			"/android",
			"/android/import",
			"/android/importLocal",
			"/android/importLegacy",
			"/android/importByUrl",
			"/android/modifyInfo",
			"/androidV2",
			"/androidV2/switchImage",
			"/androidV2/change-image",
			"/androidV2/move",
			"/androidV2/import",
			"/androidV2/importLocal",
			"/macvlan",
			"/mytMacvlan":
			return true
		}
	case http.MethodPut:
		switch p {
		case "/android",
			"/androidV2",
			"/macvlan",
			"/mytMacvlan":
			return true
		}
	}
	return false
}

// bootIDRoundTripper 包装底层 Transport，按全局开关自动向开机/重启类请求注入 X-Myt-Refresh-Bootid: 1。
type bootIDRoundTripper struct {
	base http.RoundTripper
}

func (t *bootIDRoundTripper) RoundTrip(req *http.Request) (*http.Response, error) {
	if refreshBootIDEnabled.Load() && req != nil && req.URL != nil && shouldAttachRefreshBootIDHeader(req.Method, req.URL.Path) {
		cloned := req.Clone(req.Context())
		cloned.Header.Set(HeaderRefreshBootID, "1")
		req = cloned
	}
	base := t.base
	if base == nil {
		base = DeviceTransport
	}
	return base.RoundTrip(req)
}

// deviceRoundTripper 供本地 V3 与公网透传 http.Client 共用；底层直接委托导出的 DeviceTransport，
// 以保持外部测试对 sdkapi.DeviceTransport.DialContext 的劫持兼容。
var deviceRoundTripper http.RoundTripper = &bootIDRoundTripper{base: DeviceTransport}
