package containerdomain

import (
	"fmt"
	"net/http"
	"strings"

	"github.com/moyunteng/myt/internal/androidlist"
	"github.com/moyunteng/myt/internal/config"
	"github.com/moyunteng/myt/internal/device/screenshot"
	"github.com/moyunteng/myt/internal/util"
	"github.com/wailsapp/wails/v3/pkg/application"
)

// OwnerDataServiceWrapper 是 host/maintenance 容器与截图的 Wails 入口。
// 内部已收敛为共享单一 screenshot.Service 实例（按 owner 隔离选择集与视口过滤集），
// 消除 3 套独立后台抓图循环、3 份图片缓存与重复抓图开销。
type OwnerDataServiceWrapper struct {
	domains    *ContainerDomains
	android    *androidlist.Service
	sharedShot *screenshot.Service
	ownedShot  bool // true=本实例自建（单测兜底），false=共享主 screenshot.Service
	app        *application.App
}

// NewOwnerDataServiceWrapper 创建 owner 域数据服务（Route=/owner-screenshots）。
func NewOwnerDataServiceWrapper(domains *ContainerDomains, android *androidlist.Service) *OwnerDataServiceWrapper {
	return &OwnerDataServiceWrapper{
		domains:    domains,
		android:    android,
		sharedShot: screenshot.NewService(),
		ownedShot:  true,
	}
}

// SetSharedScreenshot 注入共享主 screenshot.Service（生产装配调用，消除多余实例与重复抓图）。
func (s *OwnerDataServiceWrapper) SetSharedScreenshot(shot *screenshot.Service) {
	if shot == nil {
		return
	}
	s.sharedShot = shot
	s.ownedShot = false
}

// UsesSharedScreenshot 返回是否共享主 screenshot.Service（供 ScreenshotServiceWrapper 避免重复失效/重复推送）。
func (s *OwnerDataServiceWrapper) UsesSharedScreenshot() bool {
	return !s.ownedShot
}

// SetApp 注入 Wails 应用实例。
func (s *OwnerDataServiceWrapper) SetApp(app *application.App) {
	s.app = app
	s.domains.SetApp(app)
}

// Configure 注入依赖（生产共享主 screenshot.Service 时已由 setup_core 配置，无需重复注入）。
func (s *OwnerDataServiceWrapper) Configure(cm *config.Manager, publicSnap func(string, int) ([]byte, error)) {
	if !s.ownedShot {
		return
	}
	s.sharedShot.SetContainerGetter(func() []screenshot.ContainerTarget {
		return ownerScreenshotTargets(cm, s.domains)
	})
	s.sharedShot.SetPublicSnap(publicSnap)
	if TargetFetcherFactory != nil {
		s.sharedShot.SetTargetFetcher(TargetFetcherFactory(cm))
	}
}

// Start 启动轮询（共享主实例时由 ScreenshotServiceWrapper 统一启停，此处零额外协程）。
func (s *OwnerDataServiceWrapper) Start() {
	if !s.ownedShot {
		return
	}
	s.sharedShot.SetOnVersionsUpdated(func(changed map[string]int64) {
		if s.app != nil && s.app.Event != nil {
			s.app.Event.Emit("screenshot:updated", changed)
		}
	})
	s.sharedShot.Start()
}

// Stop 停止轮询（共享主实例时由 ScreenshotServiceWrapper 统一停止）。
func (s *OwnerDataServiceWrapper) Stop() {
	if !s.ownedShot {
		return
	}
	s.sharedShot.Stop()
}

func (s *OwnerDataServiceWrapper) validOwner(owner string) bool {
	return owner == OwnerHost || owner == OwnerMaintenance
}

// GetAndroidList 返回 owner 域容器列表。
func (s *OwnerDataServiceWrapper) GetAndroidList(owner string) []config.AndroidInfo {
	return s.domains.GetAndroidListForOwner(owner)
}

// GetAndroidsByDevice 返回 owner 域指定设备容器。
func (s *OwnerDataServiceWrapper) GetAndroidsByDevice(owner, deviceID string) []config.AndroidInfo {
	return s.domains.GetAndroidsByDeviceForOwner(owner, deviceID)
}

// SetSelectedDevices 设置勾选设备（限定该 owner 作用域的抓图范围）。
// 新增进入选择集的设备按 WS 健康门控：WS 已健康的跳过 HTTP 列表查，仅对 WS 断连/老 SDK/v2/v4 补拉；
// 同时异步补抓一轮截图（绕过 realtimePaused，保证关闭定时轮询时新勾选/切回也能出图）。
func (s *OwnerDataServiceWrapper) SetSelectedDevices(owner string, ids []string) {
	if !s.validOwner(owner) {
		return
	}
	util.Debugf("[shot-diag] SetSelectedDevices owner=%s count=%d ids=%v", owner, len(ids), ids)
	var added []string
	if s.android != nil {
		added = s.android.SetSelectedDevicesForOwner(owner, ids)
	}
	s.sharedShot.SetOwnerSelectedDevices(owner, ids)
	if len(added) > 0 {
		if s.android != nil {
			addedCopy := append([]string(nil), added...)
			util.GoSafe(func() { s.android.RefreshDevicesIfNeeded(addedCopy) })
		}
		if s.sharedShot.IsRunning() {
			util.GoSafe(func() { s.sharedShot.RefreshNow(true) })
			return
		}
	}
	if len(ids) > 0 {
		s.sharedShot.TriggerNow()
	}
}

// RefreshSelected 立即刷新勾选设备容器与截图。
func (s *OwnerDataServiceWrapper) RefreshSelected(owner string, ids []string) []string {
	if !s.validOwner(owner) {
		return nil
	}
	util.Debugf("[shot-diag] RefreshSelected owner=%s count=%d ids=%v", owner, len(ids), ids)
	if s.android != nil {
		s.android.SetSelectedDevicesForOwner(owner, ids)
	}
	s.sharedShot.SetOwnerSelectedDevices(owner, ids)
	var failed []string
	if s.android != nil {
		failed = s.android.RefreshDevicesNow(ids)
	}
	util.Debugf("[shot-diag] RefreshSelected done owner=%s failed=%v", owner, failed)
	s.sharedShot.RefreshNow(true)
	return failed
}

// GetScreenshotVersions 返回全部截图版本号。
func (s *OwnerDataServiceWrapper) GetScreenshotVersions(owner string) map[string]int64 {
	if !s.validOwner(owner) {
		return map[string]int64{}
	}
	return s.sharedShot.GetScreenshotVersions()
}

// GetScreenshots 批量读取截图（保留兼容，前端主通道已切纯 HTTP URL）。
func (s *OwnerDataServiceWrapper) GetScreenshots(owner string, keys []string) map[string]string {
	if !s.validOwner(owner) {
		return map[string]string{}
	}
	res := s.sharedShot.GetScreenshots(keys)
	util.Debugf("[shot-diag] GetScreenshots owner=%s keys=%d hit=%d", owner, len(keys), len(res))
	return res
}

// SetVisibleKeys 设置该 owner 的前端可见截图 key。
func (s *OwnerDataServiceWrapper) SetVisibleKeys(owner string, keys []string) {
	if !s.validOwner(owner) {
		return
	}
	s.sharedShot.SetOwnerVisibleKeys(owner, keys)
}

// TriggerNow 立即触发一轮抓图。
func (s *OwnerDataServiceWrapper) TriggerNow(owner string) {
	if !s.validOwner(owner) {
		return
	}
	s.sharedShot.TriggerNow()
}

// InvalidateAllSlots 清除指定坑位截图缓存并通知前端。
func (s *OwnerDataServiceWrapper) InvalidateAllSlots(deviceIP string, indexNum int) {
	key := fmt.Sprintf("%s_%d", deviceIP, indexNum)
	s.sharedShot.InvalidateSlot(deviceIP, indexNum)
	s.emitInvalidated([]string{key})
	s.sharedShot.TriggerNow()
}

// InvalidateAllDevices 清除指定设备截图缓存（deselect=true 时精准移除单个设备，不误清其他已勾选设备）。
func (s *OwnerDataServiceWrapper) InvalidateAllDevices(prefix string, deselect bool) {
	if deselect {
		s.sharedShot.DeselectDevice(prefix)
	}
	removed := s.sharedShot.InvalidateDevice(prefix)
	s.emitInvalidated(removed)
}

// TriggerAll 触发全量抓图。
func (s *OwnerDataServiceWrapper) TriggerAll() {
	s.sharedShot.TriggerNow()
}

// ApplyScreenshotSettings 下发截图设置（共享主实例时由 ScreenshotServiceWrapper 统一下发）。
func (s *OwnerDataServiceWrapper) ApplyScreenshotSettings(level int, intervalSec int) {
	if !s.ownedShot {
		return
	}
	s.sharedShot.SetSnapLevel(level)
	s.sharedShot.SetPollIntervalSec(intervalSec, func() { s.sharedShot.TriggerNow() })
}

// ClearAll 清空截图缓存。
func (s *OwnerDataServiceWrapper) ClearAll() {
	s.sharedShot.ClearCache()
}

func (s *OwnerDataServiceWrapper) emitInvalidated(keys []string) {
	if s.app == nil || s.app.Event == nil {
		return
	}
	for _, key := range keys {
		s.app.Event.Emit("screenshot:invalidated", key)
	}
}

// ServeHTTP Wails 剥离 /owner-screenshots 后，再剥离 owner，委托共享单一截图缓存直出。
func (s *OwnerDataServiceWrapper) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	parts := strings.SplitN(strings.TrimPrefix(r.URL.Path, "/"), "/", 2)
	if len(parts) != 2 || !s.validOwner(parts[0]) {
		http.NotFound(w, r)
		return
	}
	clone := r.Clone(r.Context())
	clone.URL.Path = "/" + parts[1]
	s.sharedShot.ServeHTTP(w, clone)
}
