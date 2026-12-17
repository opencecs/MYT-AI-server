package main

import (
	"github.com/moyunteng/myt/services/maintsvc"
	"github.com/moyunteng/myt/services/terminalhub"

	"github.com/moyunteng/myt/services/iscsisvc"

	"github.com/moyunteng/myt/services/v2hostsvc"

	"github.com/moyunteng/myt/services/streamsvc"

	"github.com/moyunteng/myt/services/sdkapi"

	"github.com/moyunteng/myt/services/screencastsvc"

	"github.com/moyunteng/myt/services/phonemodel"

	"github.com/moyunteng/myt/services/paymentauth"

	"github.com/moyunteng/myt/services/mytagent"

	"github.com/moyunteng/myt/services/mirrorimg"

	"github.com/moyunteng/myt/services/miscsvc"

	"github.com/moyunteng/myt/services/discover"

	"github.com/moyunteng/myt/services/devicesvc"

	"github.com/moyunteng/myt/services/camerapush"

	"github.com/moyunteng/myt/services/v4hostsvc"

	"github.com/moyunteng/myt/services/containerdomain"
	"log"

	"github.com/moyunteng/myt/internal/clientreport"
	"github.com/moyunteng/myt/internal/config"
	"github.com/moyunteng/myt/internal/eventws"
	"github.com/moyunteng/myt/internal/mcpserver"
	"github.com/moyunteng/myt/internal/taskqueue"
	"github.com/moyunteng/myt/internal/util"
	"github.com/moyunteng/myt/internal/v4ws"
)

// serviceRegistry 组装所有服务、绑定依赖、注册到 Wails
type serviceRegistry struct {
	appSvc           *AppService
	discoverSvc      *discover.DiscoverServiceWrapper
	detailSvc        *devicesvc.DeviceDetailServiceWrapper
	fwSvc            *mirrorimg.FirmwareServiceWrapper
	authSvc          *paymentauth.AuthServiceWrapper
	mirrorSvc        *mirrorimg.MirrorServiceWrapper
	screenshotSvc    *devicesvc.ScreenshotServiceWrapper
	containerDomains *containerdomain.ContainerDomains
	ownerDataSvc     *containerdomain.OwnerDataServiceWrapper
	slotSvc          *paymentauth.SlotServiceWrapper
	androidListSvc   *devicesvc.AndroidListServiceWrapper
	paymentSvc       *paymentauth.PaymentServiceWrapper
	sdkApiSvc        *sdkapi.SdkApiServiceWrapper
	imageSvc         *mirrorimg.ImageServiceWrapper
	vpcSvc           *miscsvc.VpcServiceWrapper
	phoneModelSvc    *phonemodel.PhoneModelService
	screencastSvc    *screencastsvc.ScreencastServiceWrapper
	agentSvc         *mytagent.AgentServiceWrapper
	mytAgentSvc      *mytagent.MytAgentService
	uploadSvc        *mirrorimg.UploadService
	fileSvc          *sdkapi.FileService
	maintenanceSvc   *maintsvc.MaintenanceServiceWrapper
	autoUpgradeSvc   *miscsvc.AutoUpgradeService
	iscsiSvc         *iscsisvc.IscsiServiceWrapper
	iscsiTargetSvc   *iscsisvc.IscsiTargetServiceWrapper
	groupCtrlSvc     *maintsvc.GroupControlServiceWrapper
	streamSvc        *streamsvc.StreamServiceWrapper
	cameraMicSvc     *camerapush.CameraMicServiceWrapper
	taskSvc          *taskqueue.Service
	eventwsSvc       *eventws.Service
	v4wsSvc          *v4ws.Service
	v4Adapter        *v4hostsvc.V4EventAdapter
	v4Idx            *sdkapi.V4Indexer
	v4StateRep       *v4hostsvc.V4StateReporter
	clientReportSvc  *clientreport.Reporter
	v2Svc            *v2hostsvc.V2ServiceWrapper
	v4Svc            *v4hostsvc.V4ServiceWrapper
	mcpSvc           *miscsvc.MCPService
}

func setupServices(cm *config.Manager, rootDir string, enableDebug bool) *serviceRegistry {
	r := &serviceRegistry{appSvc: NewAppService(cm)}

	// 核心服务创建 + wrapper 层 + 代理/SDK API/任务队列 装配拆至 setup_core.go（行数指标）
	dd, al, imgMgr, d, containers, refreshAndroids := r.setupCoreServices(cm, rootDir)
	r.sdkApiSvc.SetOnAndroidsChanged(refreshAndroids)
	// 结构变更刷新（move/rename）：坑位号/容器名变更不产生 docker lifecycle 事件，
	// WS 事件通道无从感知——查询是唯一感知途径（refreshAndroids 现在各模式都查询）。
	r.sdkApiSvc.SetOnStructureChanged(func(deviceIPs []string) {
		if cm.GetDeployMode() == "public" {
			refreshAndroids(deviceIPs) // public 无 WS：网关查询（deviceIPs 实为 device_id）
			return
		}
		for _, ip := range deviceIPs {
			deviceID := r.sdkApiSvc.GetDeviceIDByIP(ip)
			if deviceID == "" {
				continue
			}
			util.GoSafe(func() { al.QueryDevice(deviceID, ip) })
		}
	})
	// 前端直调设备 API 的操作（批量创建等）完成后经此触发容器列表刷新
	r.androidListSvc.SetOnChanged(refreshAndroids)
	// v4 刷新按钮：选中哪个只刷新哪个（前端传选中主机 IP；Replace 语义与
	// refreshAndroids v4 分支同构）。未传（前端未勾选设备时按钮已禁用，
	// 理论不会到这）直接返回空失败列表。
	r.androidListSvc.SetV4Refresh(func(ips []string) []string {
		var failedIPs []string
		for _, raw := range ips {
			ip := v4hostsvc.HostIP(raw)
			if ip == "" {
				continue
			}
			list, err := r.sdkApiSvc.ListAndroidsV4(ip)
			if err != nil {
				log.Printf("[refreshV4] 主机 %s 实例列表查询失败: %v", ip, err)
				failedIPs = append(failedIPs, ip)
				continue
			}
			containers.ReplaceAndroidListForDevice(ip, list)
		}
		containers.NotifyUpdated()
		return failedIPs
	})
	// 刷新按钮联动：列表刷新完成后同步重抓选中设备的截图
	r.androidListSvc.SetScreenshotService(r.screenshotSvc)

	// 公网模式 androidlist 走网关查询（注入回调，避免 internal 包直接依赖 main 包）
	al.SetPublicListAndroids(func(deviceID string) ([]config.AndroidInfo, error) {
		return r.sdkApiSvc.ListAndroids(deviceID)
	})

	// V2 模式服务：主机/容器数据源 = Docker 2375（androidlist 查询回调 + 模式判定注入）
	// 发现复用同一个 UDP Discoverer（V2 主机回复 _v2 后缀，ScanV2Hosts 内按版本过滤）
	r.v2Svc = v2hostsvc.NewV2ServiceWrapper(cm, d)
	r.v2Svc.SetContainers(containers)
	al.SetV2ListAndroids(r.v2Svc.ListAndroidsForDevice)
	al.SetDeployModeGetter(cm.GetDeployMode)
	// v2 的"发现" = 网段扫描（新主机进待添加，已添加的刷新状态），对齐本地模式语义。
	// 后台扫描走静默入口：抢不到扫描锁（用户扫描/刷新在跑）直接放弃，用户扫描优先
	r.discoverSvc.SetV2Refresher(func() { r.v2Svc.ScanV2HostsQuiet() })
	r.discoverSvc.SetOnPendingAdded(r.v2Svc.OnPendingAdded)

	// V4 模式服务：UDP 7678 广播发现候选 IP + 8088 /health 验证（方案 A）。
	// 发现主流程（discoverAndUpdate 的 v4 分支）走静默扫描入口（抢不到锁即跳过），
	// 手动添加走定向探测（只探 IP，不做 UDP 单播/版本过滤）。
	r.v4Svc = v4hostsvc.NewV4ServiceWrapper(cm, d)
	r.discoverSvc.SetV4Scanner(r.v4Svc.ScanForDiscover)
	r.discoverSvc.SetV4Prober(r.v4Svc.ProbeV4IPs)
	// 创建云机后的 REST 补拉（复用 refreshAndroids 的 v4 分支：全量覆盖 + 推前端）
	r.v4Svc.SetRefreshInstances(func(ip string) {
		util.GoSafe(func() { refreshAndroids([]string{ip}) })
	})
	// v2 模式设备信息弹窗：GetDeviceInfo 转发到 myt_sdk :81/systeminfo
	// v2 主机面板的云端插件元数据需要登录 token（注入模式，同 authSvc）
	r.v2Svc.SetTokenGetter(func() (string, error) {
		return r.paymentSvc.GetToken()
	})
	// v2 主机上线后立即重查容器列表（reporter 离线首报会清缓存，v2 无 8000 通道
	// 的 queryOnce 兜底——启动/心跳恢复在线后必须主动拉，否则截图全无 + 容器
	// 显示「开机中」要手动刷新）
	r.v2Svc.SetAndroidsRefresher(r.androidListSvc.QueryDeviceByIdent)
	// v2 主机离线后清该主机截图缓存（v2 状态由 v2Svc 直写，reporter 的离线
	// InvalidateDevice 分支对 v2 永不触发；v2 截图 key 前缀即主机 IP）
	// P2-7：主机离线 → 关闭该主机的全部 v2t 终端会话（terminalhub 单例，main 已 import）
	r.v2Svc.SetTerminalCloser(func(hostIP string) { terminalhub.TermHub.CloseADBByHost(hostIP) })
	r.v2Svc.SetScreenshotInvalidator(func(ip string) {
		r.screenshotSvc.InvalidateDevice(ip)
	})
	// v2 模式「SDK 升级」= 超级 SDK 插件更新（SdkApiServiceWrapper 的 v2 回调，
	// taskqueue 批量升级传 deviceIP）
	r.sdkApiSvc.SetV2UpgradeFn(func(deviceIP string) (bool, error) {
		return r.v2Svc.UpgradeSuperSdkByIP(deviceIP)
	})
	// v2 容器操作直连 2375：sdkapi v2 派发层经此回调拿到 v2host.Client
	//（容器操作 dockerops 实现全部走 Docker Engine API，81 仅保留数据面）
	r.sdkApiSvc.SetV2OpsProvider(r.v2Svc.DockerOps)
	// v2 SDK 自动部署与安装链路按设备粒度互斥（不同设备可并发，同设备防并发冲突）
	r.v2Svc.SetInstallMutex(r.sdkApiSvc.InstallMutex())
	r.v2Svc.SetDeviceInstallLocker(r.sdkApiSvc.TryLockDeviceInstall, r.sdkApiSvc.UnlockDeviceInstall)
	r.sdkApiSvc.SetV2DeviceInfoGetter(r.v2Svc.DeviceInfoByIP)
	// v2 SDK 自动安装触发：版本查询失败（/info 不可用）时经状态机决策后台安装
	r.sdkApiSvc.SetV2AutoInstallTrigger(r.v2Svc.MaybeAutoInstallV2Sdk)
	// 手动安装成功重置自动安装状态机（清失败计数/放弃标记）
	r.sdkApiSvc.SetV2AutoInstallReset(r.v2Svc.ResetV2SdkAutoState)

	// V3 设备 WS 事件通道装配拆至 setup_eventws.go（行数指标）
	r.setupEventwsChannel(cm, containers, dd, al)

	// iSCSI 磁盘用量回调：devicedetail 轮询时为已挂载设备获取正确的磁盘数据。
	// 模式闸门（双保险）：非 local 不回调 GetIscsiStatus（updateDeviceDisk 已有
	// 同款闸门，此闭包可能被其他路径触发，再挡一层）。
	dd.SetIscsiDiskUsageGetter(func(deviceIP string) (int64, int64, bool) {
		if cm.GetDeployMode() != "local" {
			return 0, 0, false
		}
		status, err := r.iscsiSvc.GetIscsiStatus(deviceIP)
		if err != nil || !status.IsMounted {
			return 0, 0, false
		}
		return status.UsedMB * 1024 * 1024, status.TotalMB * 1024 * 1024, true
	})

	r.discoverSvc.SetIPMappingSetter(func(ip, deviceID string) {
		r.sdkApiSvc.UpdateIPMapping(ip, deviceID)
	})

	// 事件联动
	// refreshDeviceData 单设备数据级联（新发现设备 / 切回 local 的勾选设备共用）：
	// 设备详情 + 容器列表 + 容器落库后重抓截图（截图 TriggerNow 在容器查询完成
	// 之后串行触发，保证截图轮询取到最新容器列表）。
	refreshDeviceData := func(deviceID, ip string) {
		util.GoSafe(func() { dd.QueryDevice(deviceID, ip) })
		util.GoSafe(func() { al.QueryDevice(deviceID, ip); r.screenshotSvc.TriggerNow(); r.ownerDataSvc.TriggerAll() })
	}
	// 切回 local：按持久化勾选（order>0）立即 REST 补拉容器列表/详情。
	// 拆包时该装配丢失（审计发现恢复）：容器列表被 PruneAndroidsOutsideDeviceList
	// 裁剪后 WS 快照要等建连（老 SDK 404 无 WS），且勾选集合与公网会话相同时前端
	// 不会重发 SetSelectedDevices（queryDevicesByID 只查新增），不补拉列表空白。
	r.appSvc.SetOnSwitchToLocal(func() {
		for _, d := range selectedDevicesWithIP(cm.GetDeviceList()) {
			refreshDeviceData(d.DeviceID, d.IP)
		}
	})
	// iSCSI 服务注入 AppService：SetDeployMode 切换钩子失效 IQN→IP 映射缓存
	r.appSvc.SetIscsiService(r.iscsiSvc)
	r.discoverSvc.SetOnNewDevice(func(deviceID, ip string) {
		// v4 模式：不建 V3 eventws 连接（V4 设备只监听 8088，拨 8000 必然失败并
		// 经 device_state_reporter 把状态刷成离线——这正是「投屏正常却显示离线」
		// 的根因）。V4 的连接由 v4ws 负责，状态由 v4StateReporter 落库。
		// 实例列表仍要拉（al.QueryDevice 内部按模式路由到 8088 REST），拉到后触发一轮截图
		// （V4 截图走 8088 /android/:id/screenshot，见 v4_screenshot.go）；
		// 设备详情不适用 V4（8088 无 /info 设备详情）。
		if cm.GetDeployMode() == "v4" {
			util.GoSafe(func() { al.QueryDevice(deviceID, ip); r.screenshotSvc.TriggerNow(); r.ownerDataSvc.TriggerAll() })
			return
		}
		refreshDeviceData(deviceID, ip)
		r.eventwsSvc.Connect(deviceID, ip)
	})
	r.discoverSvc.SetPaymentService(r.paymentSvc)
	// 坑位到期查询：V4 没有「坑位」概念（无订阅/无坑位授权），只在其余模式挂接
	r.discoverSvc.SetSlotQueryFn(func(deviceIDs []string) {
		if cm.GetDeployMode() == "v4" {
			return
		}
		r.slotSvc.QuerySlotInfo(deviceIDs)
	})
	r.paymentSvc.SetDiscoverService(r.discoverSvc)
	r.detailSvc.SetOnAuthResolved(func(deviceID, ip string) {
		util.GoSafe(func() {
			// 密码更新并认证通过后立即重建该设备的 eventws 连接，不等待退避重连
			r.eventwsSvc.Disconnect(deviceID)
			r.eventwsSvc.Connect(deviceID, ip)
			al.QueryDevice(deviceID, ip)
		})
		r.screenshotSvc.TriggerNow()
		r.ownerDataSvc.TriggerAll()
	})

	// 次级服务装配拆至 setup_aux.go（行数指标）
	r.setupAuxServices(cm, rootDir, imgMgr, refreshAndroids)

	r.paymentSvc.SetAppService(r.appSvc)

	// 自建 MCP server：业务工具依赖各 Wrapper（窄接口注入，mcpserver 不反向依赖 main）
	r.mcpSvc = miscsvc.NewMCPService(cm, rootDir, &mcpserver.BizDeps{
		AndroidList: r.androidListSvc,
		Discover:    r.discoverSvc,
		Screenshot:  r.screenshotSvc,
		SDK:         r.sdkApiSvc,
		Tasks:       r.taskSvc,
		Mirror:      r.mirrorSvc,
		Maintenance: r.maintenanceSvc,
		Iscsi:       r.iscsiSvc,
		StreamGet:   func() any { return r.streamSvc.GetActiveStreams() },
		StreamStop:  func(ips []string) any { return r.streamSvc.StopDevicePlay(ips) },
		Screencast:  newWinshotDeps(r),
		CastKeys:    r.screencastSvc.ScreencastRunningKeys,
	})

	return r
}
