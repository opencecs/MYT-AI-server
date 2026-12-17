package main

// setup_aux.go — 次级服务装配（镜像/机型/投屏/智能体/文件/维护），从 setup.go 拆出。

import (
	"log"
	"time"

	"github.com/moyunteng/myt/internal/config"
	"github.com/moyunteng/myt/internal/imagemgr"
	"github.com/moyunteng/myt/internal/maintenance"
	"github.com/moyunteng/myt/internal/screencast"
	"github.com/moyunteng/myt/internal/sdkver"
	"github.com/moyunteng/myt/internal/taskqueue"
	"github.com/moyunteng/myt/services/camerapush"
	"github.com/moyunteng/myt/services/discover"
	"github.com/moyunteng/myt/services/iscsisvc"
	"github.com/moyunteng/myt/services/maintsvc"
	"github.com/moyunteng/myt/services/mirrorimg"
	"github.com/moyunteng/myt/services/miscsvc"
	"github.com/moyunteng/myt/services/mytagent"
	"github.com/moyunteng/myt/services/phonemodel"
	"github.com/moyunteng/myt/services/screencastsvc"
	"github.com/moyunteng/myt/services/sdkapi"
	"github.com/moyunteng/myt/services/streamsvc"
	"github.com/moyunteng/myt/services/v4hostsvc"
)

// setupAuxServices 装配镜像/机型/投屏/智能体/文件/维护等次级服务。
// 从 setupServices 拆出（行数指标）。
func (r *serviceRegistry) setupAuxServices(cm *config.Manager, rootDir string, imgMgr *imagemgr.Service, refreshAndroids func(deviceIPs []string)) {
	passwordGetter := func(deviceIP string) string { return r.sdkApiSvc.GetDevicePassword(deviceIP) }
	// 其余服务
	r.imageSvc = mirrorimg.NewImageServiceWrapper(imgMgr, cm)
	r.imageSvc.SetGetDevicePassword(passwordGetter)
	r.vpcSvc = miscsvc.NewVpcServiceWrapper(r.sdkApiSvc)
	r.phoneModelSvc = phonemodel.NewPhoneModelService(cm, r.sdkApiSvc)
	r.screencastSvc = screencastsvc.NewScreencastServiceWrapper(cm)
	screencast.SetDataDir(rootDir)                // macOS: 让 findPlayer 优先搜数据目录（ExtractGoLegacy 提取到此）
	r.screencastSvc.SetMirrorService(r.mirrorSvc) // 注入镜像服务：特质版（真机）镜像强制 CPU 软解
	// 容器备注变更 → 刷新投屏窗口标题。下沉到 Go 侧：前端各入口（坑位表/卡片/创建）
	// 传的标识口径不一，靠前端调用会静默漏更新（2026-12-07 实测卡片改备注标题不变）。
	r.discoverSvc.SetOnAndroidNoteChanged(r.screencastSvc.RefreshProjectionTitleForInstance)
	// 侧边栏上传 APK 安装走 SDK /android/exec（与客户端 UploadToCloud 同路径），需要设备 SDK 密码
	r.screencastSvc.SetSdkPasswordProvider(func(deviceID string) string {
		return r.sdkApiSvc.GetDevicePassword(deviceID)
	})
	// 公网投屏：注入授权 token（网关统一接受 moyunteng.com 授权 token，不再登录网关）
	r.screencastSvc.SetPublicCredentialsFn(func() (string, string) {
		return cm.GetAuthCredentials()
	})
	// 公网投屏走 B 端网关（cloudapi.GatewayURL），复用独立直连的 B 端网关 access_token
	r.screencastSvc.SetTokenFn(func() (string, error) { return r.sdkApiSvc.CloudClient().EnsureValidToken() })
	r.agentSvc = mytagent.NewAgentServiceWrapper()
	r.mytAgentSvc = mytagent.NewMytAgentService(cm)
	r.mytAgentSvc.SetPaymentService(r.paymentSvc)
	// public 模式设备列表拉取依赖 MytAgentService 的授权 token（保留兼容）
	r.discoverSvc.SetMytAgentService(r.mytAgentSvc)
	// public 模式 SDK 调用走线上服务透传（保留兼容）
	r.sdkApiSvc.SetMytAgentService(r.mytAgentSvc)
	// B 端网关客户端直连 /v1/auth/login 与 /v1/auth/refresh 独立维护 token，
	// 彻底与 agent.opencecs.com 隔离（不再共用同一份一次性 refresh_token 互相顶掉）
	r.sdkApiSvc.CloudClient().SetCredentialsFn(cm.GetAuthCredentials)
	// discover 复用 sdkApiSvc 的共享网关客户端，避免重复登录
	r.discoverSvc.SetSdkApiService(r.sdkApiSvc)
	// 设备备注 SDK 读写工厂（local 直连 IP:8000，public 经网关透传 deviceID）
	r.discoverSvc.SetRemarkClientFactory(func(target string, timeout time.Duration) discover.DeviceRemarkClient {
		return r.sdkApiSvc.NewClientWithTimeout(target, timeout)
	})

	// 从内存恢复 IP 映射
	if cached := cm.GetDeviceList(); len(cached) > 0 {
		r.sdkApiSvc.RebuildIPMappings(cached)
	}

	r.uploadSvc = mirrorimg.NewUploadService(cm)
	r.uploadSvc.SetMirrorService(r.mirrorSvc)
	r.uploadSvc.SetSdkApiService(r.sdkApiSvc)
	r.fileSvc = sdkapi.NewFileService(cm)
	r.fileSvc.SetMirrorService(r.mirrorSvc)
	r.fileSvc.SetSdkApiService(r.sdkApiSvc)
	r.maintenanceSvc = maintsvc.NewMaintenanceServiceWrapper(cm)
	r.maintenanceSvc.SetSdkApiService(r.sdkApiSvc)
	// v2 模式魔云互联：前端传来的设备标识是序列号，SSH 链路先解析真实主机 IP。
	// 解析在 internal/maintenance 包入口（resolveHostIP，非 IP 即解析）——任务
	// 队列 handler 直调 maintenance 不经 wrapper，注入必须落在包级回调上
	// （设备列表 → ARP MAC 反查 → 81 systeminfo 兜底，见 v2_service_resolve.go）
	maintenance.SetV2HostIPResolver(r.v2Svc.ResolveV2HostIP)
	// v2 魔云互联已并入 SSH 链路（2026-09-22）：不再注入 81 插件分流
	// （initV2PanelOps 摘除，v2PanelOps 为 nil → Install/Uninstall/Check 三入口
	// 统一走 SSH 推二进制；v2_service_panel.go 暂留作回滚通道）。
	// 更新 check 接口按部署模式选型号：v2 → r1s_v2，其余 → r1s
	if cm.GetDeployMode() == "v2" {
		maintenance.SetPanelDeviceType("r1s_v2")
	}
	// 魔云互联面板形态（myt-panel-v2/-host-ip/-sdk-port/-port 8181 vs
	// myt-panel/-port 8081）按部署模式判定——模式可运行时切换，注入动态判定
	// 而非一次性布尔
	maintenance.SetPanelV2Mode(func() bool { return cm.GetDeployMode() == "v2" })
	// tebox-release 发布站基地址：基座安装/更新链路（teboxsdk_base.go /
	// update_check_base.go）按此判定配置缺失；与 SetPanelV2Mode 同区注入
	maintenance.SetTeboxReleaseBase(cm.GetTeboxReleaseURL())
	// tebox 安装：注入任务队列（右键「tebox 安装」提交任务）+ 安装锁释放钩子
	// （锁在提交侧获取、handler 终态释放——taskqueue 不能依赖 main，经钩子注入）
	r.maintenanceSvc.SetTaskQueueService(r.taskSvc)
	// v2 超级 SDK 安装：注入任务队列（InstallSuperSdk 提交 superSdkInstall 任务）
	r.v2Svc.SetTaskQueueService(r.taskSvc)
	// 固件刷写：注入任务队列（SubmitFlashTask 提交 firmwareFlash 任务，全走队列）
	r.fwSvc.SetTaskQueueService(r.taskSvc)
	taskqueue.SetTeboxInstallUnlock(maintsvc.UnlockTeboxInstall)
	// tebox 卸载：卸载锁释放钩子（与安装锁同型，teboxUninstall handler 终态释放）
	taskqueue.SetTeboxUninstallUnlock(maintsvc.UnlockTeboxUninstall)
	// SDK 版本客户端：升级判定基准（本地缓存的云端最新版）共享给 sdkApiSvc
	// （SdkCheckUpgrade 用它覆盖设备自报 latest，防老 SDK 自称最新）
	sdkVerClient := sdkver.NewClient(cm.UpdateSDKDir())
	r.sdkApiSvc.SetSdkVerClient(sdkVerClient)
	r.autoUpgradeSvc = miscsvc.NewAutoUpgradeService(cm, r.sdkApiSvc, sdkVerClient)
	r.iscsiSvc = iscsisvc.NewIscsiServiceWrapper(r.sdkApiSvc)
	r.iscsiSvc.SetConfigManager(cm)
	r.iscsiSvc.SetOnAndroidsChanged(refreshAndroids)
	// 注入 iscsiSvc 到 sdkApiSvc，使任务队列可调用挂载/卸载
	r.sdkApiSvc.SetIscsiService(r.iscsiSvc)
	iscsiTargetSvc, err := iscsisvc.NewIscsiTargetServiceWrapper(rootDir)
	if err != nil {
		// 数据面服务启动失败要能传到应用层日志：装配失败直接 panic 终止
		// （setupServices 无 error 返回通道，iSCSI 存储目录建不出来是部署级故障）
		log.Fatalf("[setup] iSCSI Target 服务初始化失败: %v", err)
	}
	r.iscsiTargetSvc = iscsiTargetSvc
	r.iscsiSvc.SetIscsiTargetManager(r.iscsiTargetSvc.GetIscsiTargetManager(), r.iscsiTargetSvc.GetIscsiTargetIQN())
	r.iscsiSvc.SetIscsiTargetService(r.iscsiTargetSvc)
	r.iscsiTargetSvc.SetIscsiService(r.iscsiSvc)

	r.groupCtrlSvc = maintsvc.NewGroupControlServiceWrapper(cm)

	// 流媒体服务
	r.streamSvc = streamsvc.NewStreamServiceWrapper()
	r.streamSvc.SetConfigManager(cm)

	// 摄像头+麦克风推流服务
	r.cameraMicSvc = camerapush.NewCameraMicServiceWrapper()
	r.cameraMicSvc.SetConfigManager(cm)

	// AppService 依赖注入（必须在 sdkApiSvc 和 autoUpgradeSvc 创建之后）
	r.appSvc.SetSdkApiService(r.sdkApiSvc)
	r.appSvc.SetDiscoverService(r.discoverSvc)
	r.appSvc.SetScreenshotService(r.screenshotSvc)
	r.appSvc.autoUpgradeSvc = r.autoUpgradeSvc
	r.appSvc.SetPaymentService(r.paymentSvc)
	// 模式切换 → eventws 对账：切 public 时新列表全为空 IP → Sync 停掉全部
	// 本地连接（防事件回灌/空转重拨）；切 local 时按缓存列表重建；切 v2 时
	// 全停（StopAll）——V2 主机是裸 Docker（无 8000 eventws 端点），不能拿
	// v2 列表 Sync 拨号（会按退避标离线，与 v2 UDP 心跳的状态写入打架，
	// 造成在线/离线横跳），只需停掉 local/public 旧连接。
	r.appSvc.SetEventwsResync(func() {
		mode := cm.GetDeployMode()
		// V4：先停掉 V3 连接池（协议不同、key 不同，绝不能让 V3 连接拨 V4 设备），
		// 再按 V4 设备列表对账（切到 v4 时列表刚切换，Sync 会停掉旧连接并按新列表建连）
		if mode == "v4" {
			r.eventwsSvc.StopAll()
			if r.v4wsSvc != nil {
				r.v4wsSvc.Sync(v4hostsvc.HostsOf(cm.GetDeviceList()))
			}
			return
		}
		// 从 v4 切走：停掉全部 V4 连接（V4 的 /ws/events 只在 v4 模式下使用）
		if r.v4wsSvc != nil {
			r.v4wsSvc.StopAll()
			r.v4Idx.DropAll()
		}
		if mode == "v2" {
			r.eventwsSvc.StopAll()
			return
		}
		r.eventwsSvc.Sync(cm.GetDeviceList())
	})
	// 切到 v2：容器列表被裁剪且 V2 主机无 WS 事件推送，按持久化勾选立即经
	// Docker API 补拉。后台执行（不阻塞切换返回）：RefreshSelected 同步等待整轮
	// 查询完成（16 并发，单台 81 通道常态 3s+、超时 20s+）。
	// （拆包时 SetOnSwitchToLocal/SetOnSwitchToV2 两条装配丢失，审计发现恢复；
	// SetOnSwitchToLocal 依赖 setup.go 的 refreshDeviceData 闭包，在 setup.go 装配。）
	r.appSvc.SetOnSwitchToV2(func() { r.androidListSvc.RefreshSelected() })

}
