package main

import (
	"github.com/moyunteng/myt/services/sdkapi"

	"github.com/moyunteng/myt/services/paymentauth"

	"github.com/moyunteng/myt/services/miscsvc"

	"github.com/moyunteng/myt/services/discover"

	"github.com/moyunteng/myt/services/devicesvc"

	"embed"
	"fmt"
	"github.com/moyunteng/myt/services/containerdomain"
	"log"
	"os"
	"sync"
	"time"

	"github.com/moyunteng/myt/internal/config"
	"github.com/moyunteng/myt/internal/maintenance"
	"github.com/moyunteng/myt/internal/screencast"
	internalsdkapi "github.com/moyunteng/myt/internal/sdkapi"
	"github.com/moyunteng/myt/internal/sdkver"
	"github.com/moyunteng/myt/internal/updater"
	"github.com/moyunteng/myt/internal/util"
	"github.com/moyunteng/myt/services/iscsisvc"
	"github.com/wailsapp/wails/v3/pkg/application"
)

// Version 由构建时 -ldflags 注入，dev 模式为 "dev"
var Version = "dev"

// BuildTime 由构建时 -ldflags 注入
var BuildTime = ""

//go:embed all:frontend/dist
var assets embed.FS

// AppService 暴露应用级信息给前端
type AppService struct {
	cm             *config.Manager
	containers     containerdomain.ContainerMutationStore
	ownerDataSvc   *containerdomain.OwnerDataServiceWrapper
	app            *application.App
	autoUpgradeSvc *miscsvc.AutoUpgradeService
	sdkApiSvc      *sdkapi.SdkApiServiceWrapper
	paymentSvc     *paymentauth.PaymentServiceWrapper
	discoverSvc    *discover.DiscoverServiceWrapper
	screenshotSvc  *devicesvc.ScreenshotServiceWrapper
	// iscsiSvc 切模式钩子用：失效 iSCSI IQN→IP 映射缓存（iscsi 是 local 专属，
	// 跨模式残留映射指向已不在当前模式设备列表里的 IP）
	iscsiSvc *iscsisvc.IscsiServiceWrapper
	// eventwsResync 模式切换对账回调（setup 注入 eventwsSvc.Sync）：
	// 切 public 停掉全部本地连接，切 local 按缓存列表重建
	eventwsResync func()
	resyncMu      sync.Mutex // 串行化异步 resync，避免快速连续切模式时旧 resync 反杀新模式连接
	// onSwitchToLocal 切回 local 后的选中设备数据刷新回调（setup 注入）：
	// 容器列表已被切换清空，按持久化勾选（order>0）REST 补拉
	onSwitchToLocal func()
	// onSwitchToV2 切到 v2 后的选中设备数据刷新回调（setup 注入）：
	// 容器列表已被切换清空且无 WS 事件，按持久化勾选（order>0）经 Docker API 补拉
	onSwitchToV2 func()
}

// NewAppService 创建应用级服务（版本/设置/更新入口/部署模式切换）。
func NewAppService(cm *config.Manager) *AppService {
	return &AppService{cm: cm}
}

// SetApp 注入 Wails 应用实例。
func (s *AppService) SetApp(app *application.App) {
	s.app = app
}

// SetSdkApiService 注入 SDK API 服务。
//
//wails:ignore
func (s *AppService) SetSdkApiService(svc *sdkapi.SdkApiServiceWrapper) {
	s.sdkApiSvc = svc
}

// SetDiscoverService 注入发现服务。
//
//wails:ignore
func (s *AppService) SetDiscoverService(svc *discover.DiscoverServiceWrapper) {
	s.discoverSvc = svc
}

// SetScreenshotService 注入截图服务。
//
//wails:ignore
func (s *AppService) SetScreenshotService(svc *devicesvc.ScreenshotServiceWrapper) {
	s.screenshotSvc = svc
}

// SetEventwsResync 注入模式切换对账回调（eventwsSvc.Sync 的闭包包装，
// 避免本服务直接依赖 eventws 包）。
func (s *AppService) SetEventwsResync(fn func()) {
	s.eventwsResync = fn
}

// SetOnSwitchToLocal 注入切回 local 后的数据刷新回调（setup 注入：
// 按持久化勾选设备补拉容器列表/详情）。public 方向不需要——
// discoverFromCloud 阶段1 已触发 TriggerNow 网关查询。
func (s *AppService) SetOnSwitchToLocal(fn func()) {
	s.onSwitchToLocal = fn
}

// SetOnSwitchToV2 注入切到 v2 后的数据刷新回调（setup 注入：勾选设备经 Docker API 补拉容器列表）
func (s *AppService) SetOnSwitchToV2(fn func()) {
	s.onSwitchToV2 = fn
}

// SetIscsiService 注入 iSCSI 服务（仅用于 SetDeployMode 切换钩子失效 IQN 映射缓存）。
//
//wails:ignore
func (s *AppService) SetIscsiService(svc *iscsisvc.IscsiServiceWrapper) {
	s.iscsiSvc = svc
}

// GetVersion 返回客户端版本号（构建时注入）。
func (s *AppService) GetVersion() string { return Version }

// GetBuildTime 返回构建时间。
func (s *AppService) GetBuildTime() string { return BuildTime }

// GetWebviewVersion 检测本机 WebView2 Runtime 版本（Tailwind v4 要求 Chromium ≥111，
// 过旧则前端样式大面积失效；非 Windows 平台恒为正常态）。实现见 services/miscsvc。
func (s *AppService) GetWebviewVersion() miscsvc.WebviewVersionInfo {
	return miscsvc.CheckWebviewVersion()
}

// GetDataStoragePath 返回数据存储路径。
func (s *AppService) GetDataStoragePath() string { return s.cm.GetDataStoragePath() }

// SetDataStoragePath 修改数据目录并迁移。
func (s *AppService) SetDataStoragePath(newPath string) error {
	return s.cm.SetDataStoragePath(newPath)
}

// OpenDataDirectory 打开数据目录（资源管理器）。
func (s *AppService) OpenDataDirectory() error {
	dir := s.cm.GetDataStoragePath()
	if err := os.MkdirAll(dir, 0755); err != nil {
		return fmt.Errorf("创建数据目录失败: %w", err)
	}
	return s.cm.OpenDirectory(dir)
}

// GetAutoStart 返回开机自启开关。
func (s *AppService) GetAutoStart() bool { return s.cm.GetAutoStart() }

// SetAutoStart 设置开机自启。
func (s *AppService) SetAutoStart(enabled bool) error { return s.cm.SetAutoStart(enabled) }

// GetCloseBehavior 返回关闭按钮行为。
func (s *AppService) GetCloseBehavior() string { return s.cm.GetCloseBehavior() }

// SetCloseBehavior 设置关闭按钮行为。
func (s *AppService) SetCloseBehavior(b string) error { return s.cm.SetCloseBehavior(b) }

// GetDeployMode 返回部署模式。
func (s *AppService) GetDeployMode() string { return s.cm.GetDeployMode() }

// SetDeployMode 切换部署模式。双列表隔离后，local/public 各自独立存储，切换不清空数据。
// public 模式不做本地缓存兑底：不提前 emit 缓存列表，直接拉接口后由 discoverFromCloud emit 真实列表。
// 加载状态由前端遮罩控制：等第一次 devicelist:updated 后取消遮罩。
func (s *AppService) SetDeployMode(mode string) error {
	// 代际必须在 mode 落定之前 bump：进行中的发现轮次（public 网关拉取可耗时数秒）
	// 结束时先校验 generation 再校验 mode。若先 SetDeployMode 后 BumpGeneration，
	// 中间这段窗口（含 eventwsResync + emit，公网慢时可放大到百毫秒级）里完成的
	// 旧模式轮次 generation 校验仍通过，而 SetDeviceList 已按新模式取指针 →
	// 公网列表写进 device_list_local.json 并 5s 落档，本地设备被整表抹掉。
	// 提前 bump 后：切模式一开始就让所有进行中的轮次作废，不存在该窗口。
	if s.discoverSvc != nil {
		s.discoverSvc.BumpGeneration()
	}
	if err := s.cm.SetDeployMode(mode); err != nil {
		return err
	}
	start := time.Now()
	stage := func(name string) {
		log.Printf("[app] SetDeployMode(%s) %s 耗时 %v", mode, name, time.Since(start))
	}
	// 刷新投屏的 V2 模式标志与魔云互联更新型号（切模式时同步更新，避免下载错误型号二进制）
	screencast.SetV2Mode(mode == "v2")
	if mode == "v2" {
		maintenance.SetPanelDeviceType("r1s_v2")
	} else {
		maintenance.SetPanelDeviceType("r1s")
	}
	if s.eventwsResync != nil {
		resync := s.eventwsResync
		stage("resync 派发(异步)")
		go func() {
			s.resyncMu.Lock()
			defer s.resyncMu.Unlock()
			resync()
			if pruned := s.containerStore().PruneAndroidsOutsideDeviceList(); pruned > 0 {
				log.Printf("[app] 切换模式 resync 后补裁跨模式残留容器 %d 个", pruned)
			}
		}()
	} else {
		stage("resync 派发(异步)")
	}
	// 容器列表已按模式隔离（android_list_<mode>.json），切换模式**不再清空**——
	// 各模式容器各自保留，切回来还是原来的数据（旧实现共用一份文件，只能整表清空，
	// 切回 local 得重新查一遍且期间容器列表空白）。
	// 但残留污染仍需处理：旧模式连接的残余 snapshot/容器事件会写进新模式的数据桶
	// （MergeAndroidList 不校验设备是否属于当前列表），故按「当前模式设备列表」裁剪
	// 一次——不属于当前模式设备的容器一律丢弃，当前模式自己的缓存原样保留。
	if pruned := s.containerStore().PruneAndroidsOutsideDeviceList(); pruned > 0 {
		log.Printf("[app] 切换模式清理跨模式残留容器 %d 个", pruned)
	}
	stage("Prune 完成")
	// 截图缓存必须清：本地模式 key="IP_indexNum"，公网模式 key="device_id_indexNum"，
	// 混用会导致截图/投屏取到别的设备的图。
	if s.screenshotSvc != nil {
		s.screenshotSvc.ClearCache()
	}
	if s.ownerDataSvc != nil {
		s.ownerDataSvc.ClearAll()
	}
	// iSCSI IQN→IP 映射缓存跨模式失效：映射由挂载/卸载变化，切模式后残留映射
	// 会指向已不在当前模式设备列表里的 IP（iscsi 整链已加非 local 模式闸门，
	// 切回 local 时失效缓存保证立即按新模式重建）。
	if s.iscsiSvc != nil {
		s.iscsiSvc.InvalidateIQNCache()
	}
	s.notifyContainers()
	stage("notifyContainers 完成")
	// local / v2 / v4 模式：立即推送当前列表（本地发现前先显示已有设备；v2/v4 列表来自
	// 各自独立数据桶的缓存，随后由 RefreshNow 的单次发现增量刷新）
	if (mode == "local" || mode == "v2" || mode == "v4") && s.app != nil && s.app.Event != nil {
		s.app.Event.Emit("devicelist:updated", s.cm.GetDeviceList())
	}
	// 分组按模式过滤（v2 与 local 共桶、public 独立），切换模式后过滤结果变化——
	// 前端 useDeviceGroups 只订 devicegroups:updated，不补发这一条会出现
	// 「切到 v2 分组全消失」（前端缓存还是 local 的过滤结果）的现象
	if s.app != nil && s.app.Event != nil {
		s.app.Event.Emit("devicegroups:updated", s.cm.GetDeviceGroups())
	}
	// 预登录网关：切到 public 时立即用魔云腾账号登录，token 缓存到 cloudClient。
	// 后台执行（不阻塞切换返回）：token 未缓存时走 moyunteng.com 登录（15s 超时），
	// 同步执行会卡住整个切换——首轮发现（StartAutoPoll 的 discoverFromCloud）
	// 自带 EnsureCloudLogin，此处只是提前预热，放 goroutine 无序也无碍。
	if mode == "public" && s.sdkApiSvc != nil {
		go func() {
			if err := s.sdkApiSvc.EnsureCloudLogin(); err != nil {
				log.Printf("[app] 预登录网关失败（不影响功能，后台会重试）: %v", err)
			}
		}()
	}
	// 重启自动轮询：StopAutoPoll 停旧模式轮询协程（代际已在函数入口 bump，
	// 使进行中的旧轮次丢弃结果），按新模式立即发现一次。
	// public 走 StartAutoPoll（cloud 拉取需要轮询保持在线）；
	// local / v2 / v4 走 RefreshNow（单次发现）：local = UDP 广播 + v3 过滤，
	// v2 = 主机定向探测，v4 = UDP 7678 广播候选 IP + 8088 /health 验证
	// （见 discover_service_core.go 的 v4 分支）。
	if s.discoverSvc != nil {
		s.discoverSvc.StopAutoPoll()
		if mode == "public" {
			s.discoverSvc.StartAutoPoll()
		} else {
			s.discoverSvc.RefreshNow()
		}
	}
	stage("发现派发 完成")
	// 切回 local：按持久化勾选（order>0）立即 REST 补拉容器列表/详情——
	// 容器列表刚被清空，WS 快照要等建连（老 SDK 404 无 WS）；且勾选集合与公网
	// 会话相同时前端不会重发 SetSelectedDevices，queryDevicesByID（只查新增）不触发。
	// 用列表 order 派生勾选而非后端 selectedIDs——后者此刻还停留在公网会话的 ID。
	if mode == "local" && s.onSwitchToLocal != nil {
		stage("onSwitchToLocal 前")
		s.onSwitchToLocal()
		stage("onSwitchToLocal 完成")
	}
	// 切到 v2：容器列表刚被清空且无 WS 事件推送，按持久化勾选立即经 Docker API 补拉。
	// 后台执行（不阻塞切换返回）：RefreshSelected 同步等待整轮查询完成
	// （16 并发，单台 81 通道常态 3s+、超时 20s+），同步会卡住整个切换；
	// 完成后由既有 onUpdated 链路 emit androidlist:updated。
	if mode == "v2" && s.onSwitchToV2 != nil {
		go s.onSwitchToV2()
	}
	return nil
}

// GetLogLevel 返回运行日志级别。
func (s *AppService) GetLogLevel() string { return s.cm.GetLogLevel() }

// GetStartAndroidIntervalSec 返回批量开机/重启串行间隔秒数（0=不排队）。
func (s *AppService) GetStartAndroidIntervalSec() int { return s.cm.GetStartAndroidIntervalSec() }

// SetStartAndroidIntervalSec 设置批量开机/重启串行间隔秒数并持久化（0~120，越界裁剪）。
func (s *AppService) SetStartAndroidIntervalSec(sec int) error {
	return s.cm.SetStartAndroidIntervalSec(sec)
}

// GetRefreshBootID 返回开机/重启等操作是否自动刷新 Boot ID（默认 false）。
func (s *AppService) GetRefreshBootID() bool { return s.cm.GetRefreshBootID() }

// SetRefreshBootID 设置开机/重启刷新 Boot ID 开关并持久化，同时刷新运行时请求头开关。
func (s *AppService) SetRefreshBootID(enabled bool) error {
	if err := s.cm.SetRefreshBootID(enabled); err != nil {
		return err
	}
	internalsdkapi.SetRefreshBootID(enabled)
	return nil
}

// SetLogLevel 设置运行日志级别。
func (s *AppService) SetLogLevel(level string) error {
	if err := s.cm.SetLogLevel(level); err != nil {
		return err
	}
	// 立即生效：运行时级别门槛驱动 util.Debugf（见 internal/util/log.go）
	util.SetRuntimeLevel(level)
	return nil
}

// GetTeboxReleaseURL tebox-release 发布站基地址（前端 releaseApi.ts 读配置用）。
func (s *AppService) GetTeboxReleaseURL() string { return s.cm.GetTeboxReleaseURL() }

// SetTeboxReleaseURL 设置发布站基地址并持久化；保存后立即重新注入 maintenance
// 包级变量（tebox 基座安装/更新链路运行时刷新，无需重启客户端）。
func (s *AppService) SetTeboxReleaseURL(url string) error {
	if err := s.cm.SetTeboxReleaseURL(url); err != nil {
		return err
	}
	maintenance.SetTeboxReleaseBase(s.cm.GetTeboxReleaseURL())
	return nil
}

// SetPaymentService 注入授权服务。
//
//wails:ignore
func (s *AppService) SetPaymentService(svc *paymentauth.PaymentServiceWrapper) {
	s.paymentSvc = svc
}

// ClearAllCache 清空全部本地缓存。
func (s *AppService) ClearAllCache() error {
	if err := s.cm.ClearAllCache(); err != nil {
		return err
	}
	// 清理缓存会清除登录凭证，需同步登出状态
	if s.paymentSvc != nil {
		s.paymentSvc.OnCacheCleared()
	}
	return nil
}

// GetAutoCheckUpdate 返回自动检查更新开关。
func (s *AppService) GetAutoCheckUpdate() bool { return s.cm.GetAutoCheckUpdate() }

// SetAutoCheckUpdate 设置自动检查更新开关。
func (s *AppService) SetAutoCheckUpdate(e bool) error { return s.cm.SetAutoCheckUpdate(e) }

// GetAutoDownloadUpdate 返回自动下载更新开关。
func (s *AppService) GetAutoDownloadUpdate() bool { return s.cm.GetAutoDownloadUpdate() }

// SetAutoDownloadUpdate 设置自动下载更新开关。
func (s *AppService) SetAutoDownloadUpdate(e bool) error { return s.cm.SetAutoDownloadUpdate(e) }

// GetAutoUpgradeSDK 返回设备 SDK 自动升级开关。
func (s *AppService) GetAutoUpgradeSDK() bool { return s.cm.GetAutoUpgradeSDK() }

// GetPlatform 返回运行平台标识。
func (s *AppService) GetPlatform() string { return updater.GetPlatform() }

// SetAutoUpgradeSDK 设置设备 SDK 自动升级开关。
func (s *AppService) SetAutoUpgradeSDK(enabled bool) error {
	if err := s.cm.SetAutoUpgradeSDK(enabled); err != nil {
		return err
	}
	if s.autoUpgradeSvc == nil {
		s.autoUpgradeSvc = miscsvc.NewAutoUpgradeService(s.cm, s.sdkApiSvc, sdkver.NewClient(s.cm.UpdateSDKDir()))
	}
	s.autoUpgradeSvc.SetEnabled(enabled)
	return nil
}

// ManualUpgradeSDK 手动触发一次 SDK 升级轮询（通知后台 goroutine 立即执行，复用已下载的 SDK 文件）
func (s *AppService) ManualUpgradeSDK() error {
	if s.autoUpgradeSvc == nil {
		return fmt.Errorf("SDK升级服务未初始化")
	}
	log.Println("[app-service] 手动触发SDK升级轮询")
	s.autoUpgradeSvc.TriggerManual()
	return nil
}

// ManualUpgradeDevice 手动升级单台设备（立即执行，不依赖轮询周期）
func (s *AppService) ManualUpgradeDevice(deviceID string) miscsvc.ManualUpgradeResult {
	if s.autoUpgradeSvc == nil {
		return miscsvc.ManualUpgradeResult{DeviceID: deviceID, Status: "failed", Message: "SDK升级服务未初始化"}
	}
	log.Printf("[app-service] 手动升级设备: %s", deviceID)
	return s.autoUpgradeSvc.ManualUpgradeDevice(deviceID)
}

// GetSDKUpgradeStatus 查询多台设备的 SDK 升级状态（并查询版本）。
// deviceIdentifiers 为设备 IP 或 device_id（public 模式）。
func (s *AppService) GetSDKUpgradeStatus(deviceIdentifiers []string) []SDKUpgradeStatus {
	results := make([]SDKUpgradeStatus, 0, len(deviceIdentifiers))
	if s.sdkApiSvc == nil {
		return results
	}
	for _, id := range deviceIdentifiers {
		status := SDKUpgradeStatus{DeviceID: id, Online: true}
		info, err := s.sdkApiSvc.SdkCheckUpgrade(id)
		if err != nil {
			status.Online = false
			results = append(results, status)
			continue
		}
		status.CurrentVersion = info.CurrentVersion
		status.LatestVersion = info.LatestVersion
		status.NeedsUpgrade = info.LatestVersion > info.CurrentVersion
		results = append(results, status)
	}
	return results
}

// containerStore/notifyContainers：容器域访问兜底（生产注入 *ContainerDomains，
// 测试未装配时回退 shared config.Manager）。
func (s *AppService) containerStore() containerdomain.ContainerMutationStore {
	if s.containers != nil {
		return s.containers
	}
	return s.cm
}
func (s *AppService) notifyContainers() {
	if domains, ok := s.containers.(*containerdomain.ContainerDomains); ok {
		domains.NotifyUpdated()
		return
	}
	if s.app != nil && s.app.Event != nil {
		s.app.Event.Emit("androidlist:updated", s.cm.GetAndroidList())
	}
}
