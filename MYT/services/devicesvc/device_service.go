// Package devicesvc 设备侧 Wails 服务层：设备详情、截图（HTTP 直出）、
// 容器列表 wrapper 与 WS 状态上报消费端。
package devicesvc

import (
	"context"
	"fmt"
	"log"
	"sync"
	"time"

	"github.com/moyunteng/myt/internal/config"
	"github.com/moyunteng/myt/internal/device/devicedetail"
	"github.com/moyunteng/myt/internal/sdkapi"
	"github.com/wailsapp/wails/v3/pkg/application"
)

// DeviceDetailServiceWrapper 设备信息查询服务包装
type DeviceDetailServiceWrapper struct {
	service        *devicedetail.Service
	sdkApiSvc      DeviceInfoSource
	cm             *config.Manager
	app            *application.App
	onAuthResolved func(deviceID, ip string)

	// statsEmitMu/statsLastEmit：devicestats:updated 增量推送节流状态
	statsEmitMu   sync.Mutex
	statsLastEmit time.Time
}

// emitDeviceStatsIncremental 增量推送 devicestats:updated：仅下发本窗口内发生指标变化的
// 设备 ID + 磁盘/内存四字段，彻底替代全量 DeviceCache 列表序列化与广播。
func (s *DeviceDetailServiceWrapper) emitDeviceStatsIncremental(deviceIDs []string) {
	if s.app == nil || s.app.Event == nil || s.cm == nil || len(deviceIDs) == 0 {
		return
	}
	patches := s.cm.GetDeviceStatsPatches(deviceIDs)
	if len(patches) == 0 {
		return
	}
	s.statsEmitMu.Lock()
	s.statsLastEmit = time.Now()
	s.statsEmitMu.Unlock()
	s.app.Event.Emit("devicestats:updated", patches)
}

// NewDeviceDetailServiceWrapper 创建设备详情 wrapper。
func NewDeviceDetailServiceWrapper(s *devicedetail.Service) *DeviceDetailServiceWrapper {
	return &DeviceDetailServiceWrapper{service: s}
}

// SetSdkApiService 注入 SDK 客户端工厂。
func (s *DeviceDetailServiceWrapper) SetSdkApiService(svc DeviceInfoSource) {
	s.sdkApiSvc = svc
}

// SetConfigManager 注入配置管理器。
func (s *DeviceDetailServiceWrapper) SetConfigManager(cm *config.Manager) {
	s.cm = cm
}

// SetApp 注入 Wails 应用实例。
func (s *DeviceDetailServiceWrapper) SetApp(app *application.App) {
	s.app = app
}

// SetOnAuthResolved 设置认证成功后的回调（联动安卓列表、截图等）
func (s *DeviceDetailServiceWrapper) SetOnAuthResolved(fn func(deviceID, ip string)) {
	s.onAuthResolved = fn
}

// Start 启动详情轮询。
func (s *DeviceDetailServiceWrapper) Start() {
	// 设备指标更新（WS system/stats 心跳流）增量推送——专用 devicestats:updated 事件：
	// devicedetail 内部按 500ms 窗口聚合变更 deviceID，此处仅提取变更设备的四字段增量广播。
	s.service.SetOnStatsUpdated(func(deviceIDs []string) {
		s.emitDeviceStatsIncremental(deviceIDs)
	})
	// 单设备 devicedetail:updated 已下线：唯一消费者（设备详情弹窗）改为打开时
	// 主动调 RefreshDeviceInfo（心跳流经门控 emit 的 6 次/秒 IPC 白付问题随之消除）。
	s.service.Start()
}

// RefreshDeviceInfo 设备详情弹窗主动拉取（打开/刷新按钮），返回 *sdkapi.DeviceInfo。
// local 模式：REST /info/device 全量查询 → 磁盘/内存/详情缓存落库，返回权威快照；
//   - 走 FetchDeviceInfoDirect 旁路（1c：不与后台批量流量抢全局槽位）
//   - 12s 总 ctx 超时（4）：抢槽+网络合计兜底，超时返回结构化错误文案
//
// public/v2 降级：SDK 网关查询（newClient 已按模式分发，仅显示不落缓存）；
// v4：SDK 无设备信息端点，返回既有的「暂不支持」明确错误。
// 失败时返回 (nil, err)，前端展示错误（与原 GetDeviceInfo 调用行为一致）。
func (s *DeviceDetailServiceWrapper) RefreshDeviceInfo(deviceIdent string) (*sdkapi.DeviceInfo, error) {
	// 标识解析：local 模式弹窗传设备 IP；也容忍 deviceID（查列表双键匹配）
	deviceID, ip := s.resolveDeviceIdent(deviceIdent)
	if s.cm != nil && s.cm.GetDeployMode() == "local" && ip != "" {
		ctx, cancel := context.WithTimeout(context.Background(), refreshDeviceTotalTimeout)
		defer cancel()
		info, code, err := s.service.FetchDeviceInfoDirectCtx(ctx, deviceID, ip)
		if err != nil {
			// 结构化超时错误：ctx.DeadlineExceeded 语义透传给前端文案
			//（前端 getErrorMessage 已按 "deadline exceeded" 展示为设备无响应）
			if ctx.Err() == context.DeadlineExceeded {
				return nil, fmt.Errorf("设备 %s 无响应（%v 超时）：设备可能离线或网络不通", ip, refreshDeviceTotalTimeout)
			}
			return nil, err
		}
		if info != nil {
			return info, nil
		}
		// fetchSingle 遇 401 已写 state=2（fetchAuth 路径），此处补推列表变更
		//（对齐 device_state_reporter 的 probeOffline case 1：写状态后必须广播，
		// 否则不订阅 devicestats 心跳的页面看不到「待认证」翻转）
		if code == 1 && s.app != nil && s.app.Event != nil && s.cm != nil {
			s.app.Event.Emit("devicelist:updated", s.cm.GetDeviceList())
		}
		return nil, fmt.Errorf("设备查询失败 code=%d（1=待认证 2=不可达 3=请求繁忙）", code)
	}
	// public/v2 降级：SDK 网关查询（仅显示）
	if s.sdkApiSvc != nil {
		return s.sdkApiSvc.GetDeviceInfo(deviceIdent)
	}
	return nil, fmt.Errorf("设备查询服务不可用")
}

// resolveDeviceIdent 弹窗标识 → (deviceID, ip)：先按 deviceID 查，再按 IP 查，
// 都查不到时原样作为 IP 处理（未入库设备直连场景）。
func (s *DeviceDetailServiceWrapper) resolveDeviceIdent(ident string) (deviceID, ip string) {
	if s.cm == nil {
		return "", ident
	}
	if dev := s.cm.GetDevice(ident); dev != nil {
		return dev.DeviceID, dev.IP
	}
	if dev := s.cm.GetDeviceByIP(ident); dev != nil {
		return dev.DeviceID, dev.IP
	}
	return "", ident
}

// Stop 停止轮询。
func (s *DeviceDetailServiceWrapper) Stop() {
	s.service.Stop()
}

// VerifyDeviceAuth 验证设备密码：暂存候选密码 → 触发单次查询 → 认证通过则保留并恢复 State=0，
// 失败则回滚到原密码，避免把用户误输入的错误密码持久化到 config.json。
// 返回 true 表示认证成功（设备已恢复在线），false 表示仍然认证失败
func (s *DeviceDetailServiceWrapper) VerifyDeviceAuth(deviceID, deviceIP, password string) bool {
	var prevPwd string
	if s.sdkApiSvc != nil {
		if deviceID != "" {
			prevPwd = s.sdkApiSvc.GetDevicePassword(deviceID)
		} else if deviceIP != "" {
			prevPwd = s.sdkApiSvc.GetDevicePassword(deviceIP)
		}
		_ = s.sdkApiSvc.UpdateDevicePassword(deviceID, deviceIP, password)
	}

	var verified bool
	isPublic := (s.cm != nil && s.cm.GetDeployMode() == "public") || deviceIP == ""
	if isPublic {
		// public 模式设备无 LAN IP，devicedetail.QueryDeviceSyncDirect 会因 ip=="" 直接失败；
		// 改走 sdkApiSvc.GetDeviceInfo(deviceID) 经公网网关带 Bearer JWT + X-Device-Password 验证 8000 密码。
		if s.sdkApiSvc != nil && deviceID != "" {
			if _, err := s.sdkApiSvc.GetDeviceInfo(deviceID); err == nil {
				verified = true
			} else {
				log.Printf("[detailSvc] public 设备认证探测失败: id=%s err=%v", safeID(deviceID), err)
			}
		}
	} else {
		// local 模式：触发单次查询（1c 旁路：用户主动操作，不与后台批量流量抢槽）
		verified = s.service.QueryDeviceSyncDirect(deviceID, deviceIP) == 0
	}

	if verified {
		// 认证通过，恢复 State=0
		if s.cm != nil {
			s.cm.UpdateDeviceState(deviceID, 0)
		}
		log.Printf("[detailSvc] ★ 设备认证成功，恢复在线: id=%s ip=%s", safeID(deviceID), deviceIP)
		// 广播列表变更（对齐 MarkAuthFailed）：不订阅 devicestats 心跳的页面
		//（如维护页）只靠 devicelist:updated 感知状态，不推会一直显示「待认证」
		if s.app != nil && s.app.Event != nil && s.cm != nil {
			s.app.Event.Emit("devicelist:updated", s.cm.GetDeviceList())
		}
		// 触发上线回调（联动安卓列表、截图等）
		if s.onAuthResolved != nil {
			s.onAuthResolved(deviceID, deviceIP)
		}
		return true
	}

	if s.sdkApiSvc != nil {
		_ = s.sdkApiSvc.UpdateDevicePassword(deviceID, deviceIP, prevPwd)
	}
	log.Printf("[detailSvc] 设备认证仍然失败: id=%s ip=%s", safeID(deviceID), deviceIP)
	return false
}

// MarkAuthFailed 标记设备认证失败（State=2），供前端在调用设备接口遇到 401 时调用。
// 标记后设备列表与设置页均显示“待认证”，后续 fetchDetailsFor 会按 state!==0 跳过该设备。
func (s *DeviceDetailServiceWrapper) MarkAuthFailed(deviceID string) {
	if s.cm == nil {
		return
	}
	s.cm.UpdateDeviceState(deviceID, 2)
	log.Printf("[detailSvc] 设备标记待认证: id=%s", safeID(deviceID))
	if s.app != nil && s.app.Event != nil {
		s.app.Event.Emit("devicelist:updated", s.cm.GetDeviceList())
	}
}

func safeID(id string) string {
	if len(id) > 12 {
		return id[:12]
	}
	return id
}

// ScreenshotServiceWrapper 截图服务包装。
// 注册为 Wails Service 时带 Route="/screenshots"：Service 自身实现 http.Handler
// （internal/device/screenshot/screenshot_http.go），Wails 把它挂到内部 asset
// server，前端 img src 直连 http://wails.localhost/screenshots/{key}?v={version}
