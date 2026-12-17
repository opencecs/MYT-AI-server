package main

// setup_core.go — 核心 internal 服务与 wrapper 层装配，从 setup.go 拆出。

import (
	"context"
	"log"

	"github.com/moyunteng/myt/internal/account/payment"
	"github.com/moyunteng/myt/internal/account/slot"
	"github.com/moyunteng/myt/internal/androidlist"
	"github.com/moyunteng/myt/internal/auth"
	"github.com/moyunteng/myt/internal/clientreport"
	"github.com/moyunteng/myt/internal/config"
	"github.com/moyunteng/myt/internal/device/devicedetail"
	mytdiscover "github.com/moyunteng/myt/internal/device/discover"
	"github.com/moyunteng/myt/internal/device/screenshot"
	"time"

	"github.com/moyunteng/myt/internal/eventws"
	"github.com/moyunteng/myt/internal/imagemgr"
	"github.com/moyunteng/myt/internal/mirror"
	"github.com/moyunteng/myt/internal/proxy"
	"github.com/moyunteng/myt/internal/taskqueue"
	"github.com/moyunteng/myt/internal/util"
	"github.com/moyunteng/myt/internal/v2host"
	"github.com/moyunteng/myt/services/containerdomain"
	"github.com/moyunteng/myt/services/devicesvc"
	"github.com/moyunteng/myt/services/discover"
	"github.com/moyunteng/myt/services/mirrorimg"
	"github.com/moyunteng/myt/services/paymentauth"
	"github.com/moyunteng/myt/services/sdkapi"
	"github.com/moyunteng/myt/services/v4hostsvc"
)

// setupCoreServices 创建核心 internal 服务与 wrapper 层，返回 setupServices
// 后续段仍要用的局部依赖。从 setupServices 拆出（行数指标）。
func (r *serviceRegistry) setupCoreServices(cm *config.Manager, rootDir string) (dd *devicedetail.Service, al *androidlist.Service, imgMgr *imagemgr.Service, d *mytdiscover.Discoverer, containers containerdomain.ContainerDomainMutator, refreshAndroids func(deviceIPs []string)) {
	// 核心服务创建
	d = mytdiscover.NewDiscoverer()
	dd = devicedetail.NewService(cm)
	// 拆包注入：containerdomain 经包级函数变量解耦 v4host 域（拆自 root 的
	// v4ScreenshotTargets/newV4ScreenshotFetcher），装配时赋值；漏赋会在
	// ownerDataSvc.Configure 里调 nil 函数 panic（2026-09-22 启动 panic 根因）
	containerdomain.V4TargetsBuilder = v4hostsvc.V4ScreenshotTargets
	containerdomain.TargetFetcherFactory = v4hostsvc.NewV4ScreenshotFetcher
	a := auth.NewAuthService()
	ms := mirror.NewService()
	imgMgr = imagemgr.NewService(rootDir)
	// 镜像存储路径持久化配置优先（方案 A：不迁移旧文件，旧文件留在原目录）
	if cfgPath := cm.GetImageStoragePath(); cfgPath != "" {
		if err := imgMgr.SetImagesDir(cfgPath); err != nil {
			// 启动失败不阻断：记日志回退默认目录（exe 根目录下 data/images）
			log.Printf("初始化配置的镜像存储目录失败，回退默认目录: %v", err)
		}
	}
	if err := imgMgr.Load(); err != nil {
		log.Printf("初始化镜像目录失败: %v", err)
	}
	imgMgr.CleanupStaleDownloads()
	ss := screenshot.NewService()
	r.containerDomains = containerdomain.NewContainerDomains(cm)
	al = androidlist.NewService(r.containerDomains)
	sl := slot.NewService()
	sl.SetConfigManager(cm)
	ps := payment.NewService()
	ps.SetSlotService(sl)

	// Wrapper 层
	r.detailSvc = devicesvc.NewDeviceDetailServiceWrapper(dd)
	r.discoverSvc = discover.NewDiscoverServiceWrapper(d, cm)
	r.fwSvc = mirrorimg.NewFirmwareServiceWrapper()
	r.authSvc = paymentauth.NewAuthServiceWrapper(a)
	r.authSvc.SetDeviceIPsGetter(func() []string { return cm.GetOnlineDeviceIPs() })
	r.mirrorSvc = mirrorimg.NewMirrorServiceWrapper(ms, cm)
	r.mirrorSvc.LoadCache()
	// V1 镜像接口需要登录 token（壳子同款分类字段 type/ttype/sort 依赖它）；
	// paymentSvc 在下方创建，这里用闭包延迟取值
	r.mirrorSvc.SetTokenGetter(func() (string, error) { return r.paymentSvc.GetToken() })
	r.screenshotSvc = devicesvc.NewScreenshotServiceWrapper(ss)
	r.screenshotSvc.SetConfigManager(cm)
	ss.SetContainerGetter(func() []screenshot.ContainerTarget {
		return containerdomain.ScreenshotTargets(cm, cm)
	})
	// V4 抓图通道：8088 GET /android/:id/screenshot?backend=（按主机限并发）
	ss.SetTargetFetcher(v4hostsvc.NewV4ScreenshotFetcher(cm))
	// 公网模式截图走网关透传（避免直连设备 IP）
	ss.SetPublicSnap(func(deviceID string, indexNum int) ([]byte, error) {
		return r.sdkApiSvc.PublicSnap(deviceID, indexNum)
	})
	r.slotSvc = paymentauth.NewSlotServiceWrapper(sl, cm)
	r.androidListSvc = devicesvc.NewAndroidListServiceWrapper(al, cm)
	r.androidListSvc.SetContainerDomains(r.containerDomains)
	r.ownerDataSvc = containerdomain.NewOwnerDataServiceWrapper(r.containerDomains, al)
	r.ownerDataSvc.SetSharedScreenshot(ss)
	r.screenshotSvc.SetOwnerDataService(r.ownerDataSvc)
	// 截图设置初值下发：config 持久化值 → 三实例（shared + owner host/maintenance）。
	// 必须在 ownerDataSvc 创建并注入之后调用，否则 owner 域两实例拿不到持久化的 level/intervalSec。
	r.screenshotSvc.ApplyStartupSettings(cm)
	// 截图事件联动：
	//   - invalidate=true（start/stop/die/destroy）→ 清坑位截图缓存，防残留旧帧；
	//   - triggerFetch=true（start / boot completed/ready/timeout / stats 翻 running）→ 单槽位异步抓图
	//     （绕过 realtimePaused 定时开关、不与主轮询抢锁被丢弃）。
	al.SetScreenshotEventCallback(func(deviceIP string, indexNum int, invalidate bool, triggerFetch bool) {
		if invalidate {
			r.screenshotSvc.InvalidateSlot(deviceIP, indexNum)
		}
		if triggerFetch {
			r.screenshotSvc.FetchSlotAsync(deviceIP, indexNum)
		}
	})
	// 事件推送：WS 连接所有在线 local 设备，实时维护容器状态（androidlist 实现 Handlers）
	r.eventwsSvc = eventws.NewService()
	r.paymentSvc = paymentauth.NewPaymentServiceWrapper(ps, cm)
	// 客户端启动上报：dev 构建同样上报（dev 也算日活）。
	// uid 从 paymentSvc 取（登录后才有值），登录成功后 wrapper 会触发补报。
	r.clientReportSvc = clientreport.New(clientreport.Options{
		Store:   cm,
		Version: Version,
		UID:     r.paymentSvc.CurrentUID,
		Enabled: true,
	})
	r.paymentSvc.SetClientReport(r.clientReportSvc)
	// 授权同步（手动）：推的是「当前登录账号」的 token，故从 paymentSvc 注入来源——
	// auth 包不 import payment（反向已依赖），靠 wrapper 注入，同 screencast/cloudapi 的 SetTokenFn
	r.authSvc.SetTokenGetter(func() (string, error) { return r.paymentSvc.GetToken() })

	// 代理 & SDK API
	proxySvc := proxy.NewService()
	if err := proxySvc.Start(); err != nil {
		log.Fatalf("启动代理服务失败: %v", err)
	}
	r.sdkApiSvc = sdkapi.NewSdkApiServiceWrapper(proxySvc)
	r.sdkApiSvc.SetConfigManager(cm)
	r.sdkApiSvc.SetMirrorService(r.mirrorSvc)
	r.sdkApiSvc.UpdateDevicePasswords(cm.GetDevicePasswordsMap())

	// 任务队列服务
	taskQueue := taskqueue.NewQueue(cm)
	r.taskSvc = taskqueue.NewService(taskQueue)
	r.taskSvc.SetSdk(r.sdkApiSvc)
	// 模式域能力注入（taskqueue 共享包不 import v4host/v2host，依赖方向：
	// setup 已 import 两边）。v2 安装器固定装配（supersdk handler 自身的模式
	// 校验在 v2 域内部，非 v2 主机调用自然失败）。tebox SDK 自更新（v4）已改
	// 为「发布站镜像重建基座」（maintenance.InstallTeboxSdk 重放安装编排，无
	// ports 注入——teboxSdkUpgrade/teboxInstall 同链路）。
	taskqueue.SetSuperSDKInstaller(superSDKInstallerAdapter{c: v2host.NewClient()})
	// 超级 SDK 安装任务终态 → v2Svc 落库+广播（P1-1：任务路径绕过探测冷却；
	// v2Svc 在 setup.go:142 创建，晚于此处——用函数字面量延迟取值）
	taskqueue.SetSuperSdkReadyNotifier(func(ip string, ready bool) {
		r.v2Svc.NotifySuperSdkReady(ip, ready)
	})
	// ROM 整包直拉（romZipPull 任务）：v4Svc 闭包延迟取值——此注入点早于 v4Svc
	// 创建（第 281 行），直接传值会在任务执行时 panic，必须运行时再取。
	r.taskSvc.SetRomZipPull(v4hostsvc.NewRomZipPullAdapter(func() *v4hostsvc.V4ServiceWrapper { return r.v4Svc }))
	r.sdkApiSvc.SetTaskQueueService(r.taskSvc)
	r.ownerDataSvc.Configure(cm, r.sdkApiSvc.PublicSnap)
	containers = r.containerDomains // *ContainerDomains 实现 ContainerDomainMutator
	r.sdkApiSvc.SetContainers(containers)
	r.discoverSvc.SetContainers(containers)
	r.discoverSvc.SetScreenshotInvalidator(r.screenshotSvc.InvalidateDeviceWithDeselect)
	r.appSvc.containers = containers
	r.appSvc.ownerDataSvc = r.ownerDataSvc
	// 容器列表即时刷新回调（sdkApiSvc 和 iscsiSvc 共用）
	refreshAndroids = func(deviceIPs []string) {
		// v4 模式：deviceIPs 是主机 IP。V4 的 WS 事件通道会推状态，但「刚创建的实例」
		// 事件可能滞后（甚至先于快照到达），操作后的 REST 全量补拉是权威事实。
		if cm.GetDeployMode() == "v4" {
			for _, ip := range deviceIPs {
				list, err := r.sdkApiSvc.ListAndroidsV4(ip)
				if err != nil {
					log.Printf("[refreshAndroids] v4 查询失败 ip=%s err=%v", ip, err)
					continue
				}
				// 用 Replace（而非 Merge）：REST 全量返回即该主机的完整实例集合，
				// Merge 在「合并后为空」时保留旧数据，会让删除后的幽灵条目留在列表里
				containers.ReplaceAndroidListForDevice(v4hostsvc.HostIP(ip), list)
			}
			containers.NotifyUpdated()
			return
		}
		// v2 模式：设备无 WS 事件通道，操作后的即时刷新走注入的 v2 容器查询
		// （deviceIPs 实为设备标识——序列号或 IP，androidlist 内部按设备表解析）
		if cm.GetDeployMode() == "v2" {
			for _, ident := range deviceIPs {
				r.androidListSvc.QueryDeviceByIdent(ident)
			}
			return
		}
		// public 模式：deviceIPs 是 device_id；WS 透传健康时事件已实时推送，跳过冗余网关全量查
		if cm.GetDeployMode() == "public" {
			updated := false
			for _, deviceID := range deviceIPs {
				if r.eventwsSvc != nil && r.eventwsSvc.IsHealthy(deviceID) {
					util.Debugf("[refreshAndroids] public 设备 %s WS 健康在线，跳过冗余 HTTP 补查", deviceID)
					continue
				}
				list, err := r.sdkApiSvc.ListAndroids(deviceID)
				if err != nil {
					log.Printf("[refreshAndroids] public 查询失败 deviceID=%s err=%v", deviceID, err)
					continue
				}
				containers.MergeAndroidList([]config.DeviceAndroidResult{
					{DeviceID: deviceID, Androids: list},
				}, time.Time{})
				updated = true
			}
			if updated {
				containers.NotifyUpdated()
			}
			return
		}
		// local 模式：WS 健康在线时 container/boot/stats 事件已权威驱动（含 5s 状态兜底），
		// 直接跳过操作后的立即+2s 双发 HTTP GET /android（避免 12 台批量操作引发 24 次 N+1 inspect 风暴与状态回退）；
		// 仅当 WS 未健康（断连/退避/老 SDK 404）时保留立即 + 2s HTTP 兜底。
		for _, ip := range deviceIPs {
			deviceID := r.sdkApiSvc.GetDeviceIDByIP(ip)
			if deviceID == "" {
				if dev := cm.GetDeviceByIP(ip); dev != nil {
					deviceID = dev.DeviceID
				}
			}
			if deviceID == "" {
				log.Printf("[refreshAndroids] local 未解析到 deviceID ip=%s，跳过保底查询", ip)
				continue
			}
			if r.eventwsSvc != nil && r.eventwsSvc.IsHealthy(deviceID) {
				util.Debugf("[refreshAndroids] local 设备 %s(%s) WS 健康在线，跳过操作后双发 HTTP 补查", deviceID, ip)
				continue
			}
			// QueryDevice 内部同步 HTTP（8s 超时）：GoSafe 异步执行，避免阻塞
			// NotifyAndroidsChanged 的前端调用（该回调是同步分发的）
			util.GoSafe(func() { al.QueryDevice(deviceID, ip) })
			time.AfterFunc(2*time.Second, func() { al.QueryDevice(deviceID, ip) })
		}
	}
	return dd, al, imgMgr, d, containers, refreshAndroids
}

// superSDKInstallerAdapter v2host.Client → taskqueue.SuperSDKInstaller 的适配
// （EnsureResult 载荷 taskqueue 不消费字段，转换仅满足接口签名）。
type superSDKInstallerAdapter struct{ c *v2host.Client }

// EnsureSuperSdk 检测并部署超级 SDK。
func (a superSDKInstallerAdapter) EnsureSuperSdk(ctx context.Context, ip string, onProgress func(stage, message string)) (*taskqueue.SuperSDKEnsureResult, error) {
	_, err := a.c.EnsureSuperSdk(ctx, ip, onProgress)
	return &taskqueue.SuperSDKEnsureResult{}, err
}
