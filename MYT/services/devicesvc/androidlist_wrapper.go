package devicesvc

import (
	"log"

	"github.com/moyunteng/myt/internal/androidlist"
	"github.com/moyunteng/myt/internal/config"
	"github.com/moyunteng/myt/services/containerdomain"
	"github.com/wailsapp/wails/v3/pkg/application"
)

// DeviceDetailServiceWrapper 设备信息查询服务包装// AndroidListServiceWrapper 安卓列表服务包装
type AndroidListServiceWrapper struct {
	service       *androidlist.Service
	configManager *config.Manager
	app           *application.App
	onChanged     func(deviceIPs []string)  // 容器列表即时刷新回调（setup 注入 refreshAndroids）
	screenshotSvc *ScreenshotServiceWrapper // 刷新按钮联动刷新截图（setup 注入）
	domains       *containerdomain.ContainerDomains
	v4Refresh     func(ips []string) []string // v4 模式刷新按钮回调（setup 注入 RefreshV4Hosts）
}

// NewAndroidListServiceWrapper 创建容器列表 wrapper。
func NewAndroidListServiceWrapper(s *androidlist.Service, cm *config.Manager) *AndroidListServiceWrapper {
	return &AndroidListServiceWrapper{service: s, configManager: cm}
}

// SetApp 注入 Wails 应用实例（事件推送）。
func (s *AndroidListServiceWrapper) SetApp(app *application.App) {
	s.app = app
}

// SetContainerDomains 注入容器三域。
func (s *AndroidListServiceWrapper) SetContainerDomains(domains *containerdomain.ContainerDomains) {
	s.domains = domains
}

// SetOnChanged 注入容器列表刷新回调（setup.go 的 refreshAndroids 闭包：
// public 模式网关查询 + androidlist:updated 事件；local 模式操作后零查询，事件推送接管）。
func (s *AndroidListServiceWrapper) SetOnChanged(fn func(deviceIPs []string)) {
	s.onChanged = fn
}

// SetScreenshotService 注入截图服务（刷新按钮联动刷新截图）
//
//wails:ignore
func (s *AndroidListServiceWrapper) SetScreenshotService(svc *ScreenshotServiceWrapper) {
	s.screenshotSvc = svc
}

// NotifyAndroidsChanged 通知容器列表已变化，触发即时刷新（立即查询+补查+追踪）。
// 供前端直调设备 API 的操作（如批量创建 POST /android）完成后调用——
// 这类操作绕过了 Go service 的 notifyAndroidsChanged，需要显式触发，否则 UI 只能手动刷新。
func (s *AndroidListServiceWrapper) NotifyAndroidsChanged(deviceIPs []string) {
	if s.onChanged != nil && len(deviceIPs) > 0 {
		s.onChanged(deviceIPs)
	}
}

// QueryDeviceByIdent 按设备标识（IP 或序列号）触发一次容器列表查询。
// v2 模式操作后即时刷新用：调用方持有的标识可能是序列号（getDeviceId 语义），
// 先解析为设备表的 (deviceID, ip) 再走 QueryDevice（v2 分支 → 81 dc list）。
func (s *AndroidListServiceWrapper) QueryDeviceByIdent(ident string) {
	for _, d := range s.configManager.GetDeviceList() {
		if d.IP == ident || d.DeviceID == ident {
			go s.service.QueryDevice(d.DeviceID, d.IP)
			return
		}
	}
	log.Printf("[androidlist] QueryDeviceByIdent 未匹配到设备: %s", ident)
}

// Start 启动轮询。
func (s *AndroidListServiceWrapper) Start() {
	s.service.SetOnUpdated(func() {
		s.NotifyUpdated()
	})
	s.service.Start()
}

// Stop 停止轮询。
func (s *AndroidListServiceWrapper) Stop() {
	s.service.Stop()
}

// GetAndroidList 返回容器列表。
func (s *AndroidListServiceWrapper) GetAndroidList() []config.AndroidInfo {
	return s.configManager.GetAndroidList()
}

// GetRunningAndroids 返回运行中容器。
func (s *AndroidListServiceWrapper) GetRunningAndroids() []config.AndroidInfo {
	return s.configManager.GetRunningAndroids()
}

// GetAndroidsByDevice 返回指定设备容器。
func (s *AndroidListServiceWrapper) GetAndroidsByDevice(deviceID string) []config.AndroidInfo {
	return s.configManager.GetAndroidsByDevice(deviceID)
}

// SetSelectedDevices 设置前端勾选的设备ID，新选中的设备立即查询一次。
func (s *AndroidListServiceWrapper) SetSelectedDevices(deviceIDs []string) {
	s.service.SetSelectedDevices(deviceIDs)
}

// QuerySelectedDevicesNow 强制立即查询指定设备的容器列表（用户点击/选中设备行时调用）。
// force 语义：绕过在线状态过滤与离线退避（对齐 RefreshSelected）；结果合并进缓存
// 后推 androidlist:updated——云机列表与截图目标列表吃同一份查询结果。
func (s *AndroidListServiceWrapper) QuerySelectedDevicesNow(deviceIDs []string) {
	s.service.QuerySelectedDevicesNow(deviceIDs)
}

// RefreshSelected 刷新当前选中的设备（刷新按钮调用），返回失败设备 IP 列表（空=全部成功）。
// 手动刷新是优先级最高且强制的：跳过离线退避与在线状态过滤（设备可能实际在线只是
// 状态表滞后）、CAS 冲突等待抢占、查询前清失败退避。列表直连设备查询（不走缓存）；
// 完成后同步重抓选中设备的截图（RefreshNow：立即轮询一轮，图片数据保留避免闪烁，
// 新图按版本号替换）。
func (s *AndroidListServiceWrapper) RefreshSelected() []string {
	failedIPs := s.service.RefreshSelected()
	if s.screenshotSvc != nil {
		s.screenshotSvc.RefreshNow(true)
	}
	return failedIPs
}

// SetV4Refresh 注入 v4 模式刷新按钮回调（setup 注入 RefreshV4Hosts，
// 避免本 wrapper 直接依赖 sdkApiSvc 的 REST 客户端）。
func (s *AndroidListServiceWrapper) SetV4Refresh(fn func(ips []string) []string) {
	s.v4Refresh = fn
}

// RefreshV4Hosts v4 模式刷新按钮：**选中哪个只刷新哪个**——前端传入选中设备
// （主机）IP 集合，逐台 REST 全量补拉（Replace 语义：RefreshSelected 的 Merge
// 清不掉删除后的幽灵条目），完成后推 androidlist:updated。
// 返回失败主机 IP 列表（空=全部成功）；未注入回调（理论不会发生）返回 nil，
// 避免静默假成功。
func (s *AndroidListServiceWrapper) RefreshV4Hosts(ips []string) []string {
	if s.v4Refresh == nil {
		log.Printf("[androidlist] v4 刷新回调未注入，跳过本轮")
		return nil
	}
	failedIPs := s.v4Refresh(ips)
	if s.screenshotSvc != nil {
		s.screenshotSvc.RefreshNow(true)
	}
	return failedIPs
}

// NotifyUpdated 安卓列表数据变化后由 configManager 调用，推事件+数据给前端
func (s *AndroidListServiceWrapper) NotifyUpdated() {
	if s.domains != nil {
		s.domains.NotifyUpdated()
		return
	}
	if s.app != nil && s.app.Event != nil {
		s.app.Event.Emit("androidlist:updated", s.configManager.GetAndroidList())
	}
}

// PatchAndroidTags 乐观回填容器标签：客户端写入 /android/label 成功后立即调用，
// 设备端 WS 推回新 tags 前的过渡窗口内，前端以补丁值渲染（写后即读的 UI 即时性）。
// 返回命中的容器名列表；未命中（容器刚重建/已删除）为空，由权威推送最终收敛。
func (s *AndroidListServiceWrapper) PatchAndroidTags(deviceIP string, names []string, tags []string) []string {
	if s.domains != nil {
		return s.domains.PatchAndroidTags(deviceIP, names, tags)
	}
	return s.configManager.PatchAndroidTags(deviceIP, names, tags)
}

// SetOwnerDataService 注入 owner 三域截图联动（setup 装配）。
//
//wails:ignore
func (s *ScreenshotServiceWrapper) SetOwnerDataService(o *containerdomain.OwnerDataServiceWrapper) {
	s.ownerDataSvc = o
}

// InvalidateDeviceWithDeselect 导出版 invalidateDevice（deselect 语义：设备删除
// 场景先撤选择阻断补抓；discover 域删除设备时使用）。
func (s *ScreenshotServiceWrapper) InvalidateDeviceWithDeselect(ipPrefix string, deselect bool) []string {
	return s.invalidateDevice(ipPrefix, deselect)
}
