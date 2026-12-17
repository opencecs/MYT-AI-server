package devicesvc

import (
	"fmt"
	"log"
	"strings"

	"github.com/moyunteng/myt/internal/config"
	"github.com/moyunteng/myt/internal/device/screenshot"
	"github.com/moyunteng/myt/internal/util"
	"github.com/moyunteng/myt/services/containerdomain"
	"github.com/wailsapp/wails/v3/pkg/application"
)

// DeviceDetailServiceWrapper 设备信息查询服务包装// 取二进制图（绕开 base64 dataURL 过 IPC 的 1.33x 膨胀与字符串拷贝）。
type ScreenshotServiceWrapper struct {
	service       *screenshot.Service
	app           *application.App
	configManager *config.Manager                          // 标识解析（v2 序列号 → IP），InvalidateSlot 用
	ownerDataSvc  *containerdomain.OwnerDataServiceWrapper // 操作/删除时同步清 host/maintenance
}

// NewScreenshotServiceWrapper 创建截图 wrapper（Route=/screenshots）。
func NewScreenshotServiceWrapper(s *screenshot.Service) *ScreenshotServiceWrapper {
	return &ScreenshotServiceWrapper{service: s}
}

// SetConfigManager 注入配置管理器（标识解析：v2 序列号 → 真实 IP）
func (s *ScreenshotServiceWrapper) SetConfigManager(cm *config.Manager) {
	s.configManager = cm
}

// SetApp 注入 Wails 应用实例。
func (s *ScreenshotServiceWrapper) SetApp(app *application.App) {
	s.app = app
}

// Start 启动截图轮询（增量版本映射推送，前端免全量 GetScreenshotVersions 拉取）。
func (s *ScreenshotServiceWrapper) Start() {
	s.service.SetOnVersionsUpdated(func(changed map[string]int64) {
		if s.app != nil && s.app.Event != nil && len(changed) > 0 {
			s.app.Event.Emit("screenshot:updated", changed)
		}
	})
	s.service.Start()
}

// Stop 停止截图轮询。
func (s *ScreenshotServiceWrapper) Stop() {
	s.service.Stop()
}

// resolveIP 兼容设备标识：v2 模式前端或调用方可能传设备序列号（deviceID），
// 而截图缓存 key 统一使用主机真实 IP（ContainerTarget.DeviceIP）。
func (s *ScreenshotServiceWrapper) resolveIP(ident string) string {
	if s.configManager != nil && ident != "" && s.configManager.GetDeviceByIP(ident) == nil {
		if dev := s.configManager.GetDevice(ident); dev != nil && dev.IP != "" {
			return dev.IP
		}
	}
	return ident
}

// resolveDeviceIdents 同时解析缓存前缀（真实 IP）与选择集标识（DeviceID）。
// v2 模式选择集存序列号、缓存 key 存主机 IP，二者同时解析可避免删除/离线时只撤除一半。
func (s *ScreenshotServiceWrapper) resolveDeviceIdents(ident string) (cachePrefix string, deviceID string) {
	cachePrefix, deviceID = ident, ident
	if s.configManager == nil || ident == "" {
		return cachePrefix, deviceID
	}
	if dev := s.configManager.GetDeviceByIP(ident); dev != nil {
		if dev.DeviceID != "" {
			deviceID = dev.DeviceID
		}
		return cachePrefix, deviceID
	}
	if dev := s.configManager.GetDevice(ident); dev != nil {
		if dev.IP != "" {
			cachePrefix = dev.IP
		}
		if dev.DeviceID != "" {
			deviceID = dev.DeviceID
		}
	}
	return cachePrefix, deviceID
}

// GetScreenshot 读取单张截图（base64），兼容 v2 序列号解析。
func (s *ScreenshotServiceWrapper) GetScreenshot(deviceIP string, indexNum int) (string, error) {
	return s.service.GetScreenshot(s.resolveIP(deviceIP), indexNum)
}

// GetScreenshotVersions 返回全部截图版本号。
func (s *ScreenshotServiceWrapper) GetScreenshotVersions() map[string]int64 {
	result := s.service.GetScreenshotVersions()
	if util.DebugEnabled {
		// DEBUG: 记录特定设备的版本号
		for k, v := range result {
			if strings.Contains(k, "192.0.2.46") {
				log.Printf("[screenshot:wrapper:DEBUG] GetScreenshotVersions: key=%s version=%d", k, v)
			}
		}
	}
	return result
}

// GetScreenshots 批量读取截图。
func (s *ScreenshotServiceWrapper) GetScreenshots(keys []string) map[string]string {
	result := s.service.GetScreenshots(keys)
	if util.DebugEnabled {
		// DEBUG: 记录特定设备的截图数据
		for k, v := range result {
			if strings.Contains(k, "192.0.2.46") {
				log.Printf("[screenshot:wrapper:DEBUG] GetScreenshots: key=%s dataLen=%d", k, len(v))
			}
		}
	}
	return result
}

// TriggerNow 立即触发一轮抓图（异步）。
func (s *ScreenshotServiceWrapper) TriggerNow() {
	s.service.TriggerNow()
}

// FetchSlotAsync 事件驱动单槽位异步抓图（绕过 realtimePaused 与主轮询忙态丢弃，兼容序列号解析）。
func (s *ScreenshotServiceWrapper) FetchSlotAsync(deviceIP string, indexNum int) {
	s.service.FetchSlotAsync(s.resolveIP(deviceIP), indexNum)
}

// RefreshNow 同步执行一轮截图轮询（刷新按钮联动：列表刷新完成后串行重抓截图）。
// force=true（刷新按钮语义）：本轮抓到的图跳过字节比对，即使内容未变也翻新版本号
// 强推前端——用户点刷新 =「强制替换截图」，内容一样的图也要换到最新一帧。
func (s *ScreenshotServiceWrapper) RefreshNow(force ...bool) {
	s.service.RefreshNow(len(force) > 0 && force[0])
}

// ClearCache 清除所有截图缓存（模式切换时调用，避免旧模式缓存残留）
func (s *ScreenshotServiceWrapper) ClearCache() {
	s.service.ClearCache()
}

// InvalidateSlot 清除指定坑位的截图缓存，并立即通知前端刷新。
// deviceIP 参数兼容设备标识：v2 模式前端传的是序列号（getDeviceId 语义），
// 而截图缓存 key 用真实 IP（ContainerTarget.DeviceIP）——不解析的话失效指令落空，
// 表现为操作后卡片不显示「加载中」过渡、旧截图残留到下一轮版本对比。
func (s *ScreenshotServiceWrapper) InvalidateSlot(deviceIP string, indexNum int) {
	ident := s.resolveIP(deviceIP)
	key := fmt.Sprintf("%s_%d", ident, indexNum)
	s.service.InvalidateSlot(ident, indexNum)
	s.emitInvalidated([]string{key})
	if s.ownerDataSvc != nil && !s.ownerDataSvc.UsesSharedScreenshot() {
		s.ownerDataSvc.InvalidateAllSlots(ident, indexNum)
	}
}

// InvalidateDevice 清除指定设备的全部截图缓存（设备离线清数据用，setup 状态翻转回调调用）。
// 被清除的每个 key 推一条 screenshot:invalidated：前端收到后删版本号+清缓存 → 卡片
// 立即回「加载中」空态。若不发事件，前端 versionMap 里还留着旧版本号，poll 判「未变」
// → 旧图一直挂着（版本静止的僵尸截图）。
func (s *ScreenshotServiceWrapper) InvalidateDevice(ipPrefix string) []string {
	return s.invalidateDevice(ipPrefix, false)
}

// invalidateDevice 删除设备时精准撤除该单个设备的选择（DeselectDevice），
// 不再清空用户同时勾选的其他设备，阻断失效后的立即补抓重建旧缓存。
// 兼容 v2 模式（选择集按序列号、缓存 key 按主机 IP）：双标识同步撤除与失效。
func (s *ScreenshotServiceWrapper) invalidateDevice(ipPrefix string, deselect bool) []string {
	cachePrefix, deviceID := s.resolveDeviceIdents(ipPrefix)
	if s.ownerDataSvc != nil && !s.ownerDataSvc.UsesSharedScreenshot() {
		s.ownerDataSvc.InvalidateAllDevices(cachePrefix, deselect)
		if deviceID != "" && deviceID != cachePrefix {
			s.ownerDataSvc.InvalidateAllDevices(deviceID, deselect)
		}
	}
	if deselect {
		s.service.DeselectDevice(ipPrefix)
		if deviceID != "" && deviceID != ipPrefix {
			s.service.DeselectDevice(deviceID)
		}
		if cachePrefix != "" && cachePrefix != ipPrefix && cachePrefix != deviceID {
			s.service.DeselectDevice(cachePrefix)
		}
	}
	removed := s.service.InvalidateDevice(cachePrefix)
	if ipPrefix != "" && ipPrefix != cachePrefix {
		removed = append(removed, s.service.InvalidateDevice(ipPrefix)...)
	}
	s.emitInvalidated(removed)
	return removed
}

// emitInvalidated 批量推送 screenshot:invalidated（前端按单 key 处理：删版本号 + 清缓存）。
func (s *ScreenshotServiceWrapper) emitInvalidated(keys []string) {
	if s.app == nil || s.app.Event == nil {
		return
	}
	for _, key := range keys {
		s.app.Event.Emit("screenshot:invalidated", key)
	}
}

// SetSelectedDevices 设置前端勾选的设备ID列表，并立即触发截图
func (s *ScreenshotServiceWrapper) SetSelectedDevices(deviceIDs []string) {
	s.service.SetSelectedDevices(deviceIDs)
	s.service.TriggerNow()
}

// SetVisibleKeys 设置前端视口内（含保护集）的截图 key 集合：非空时轮询只抓这些 key，
// 空集退回勾选全集（device 布局不上报）。见 internal/device/screenshot SetVisibleKeys。
func (s *ScreenshotServiceWrapper) SetVisibleKeys(keys []string) {
	s.service.SetVisibleKeys(keys)
}
