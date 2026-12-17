package main

// setup_eventws.go — V3 设备 WS 事件通道装配（从 setup.go 拆出，行数指标 ≤400）。

import (
	"github.com/moyunteng/myt/internal/androidlist"
	"github.com/moyunteng/myt/internal/cloudapi"
	"github.com/moyunteng/myt/internal/config"
	"github.com/moyunteng/myt/internal/device/devicedetail"
	"github.com/moyunteng/myt/services/containerdomain"
	"github.com/moyunteng/myt/services/devicesvc"
	"github.com/moyunteng/myt/services/v4hostsvc"
)

// setupEventwsChannel 装配 eventws WS 事件通道（V3 设备 WS：密码/拨号/状态上报/对账）。
// 从 setupServices 拆出（行数指标）。
func (r *serviceRegistry) setupEventwsChannel(cm *config.Manager, containers containerdomain.ContainerMutationStore, dd *devicedetail.Service, al *androidlist.Service) {
	// 设备列表更新后立即刷新容器列表（加速公网模式容器加载）
	r.discoverSvc.SetOnDeviceListUpdated(func() { al.TriggerNow() })

	r.detailSvc.SetSdkApiService(r.sdkApiSvc)
	r.detailSvc.SetConfigManager(cm)

	// 密码回调：devicedetail / androidlist / eventws 共用
	passwordGetter := func(deviceIP string) string { return r.sdkApiSvc.GetDevicePassword(deviceIP) }
	dd.SetPasswordGetter(passwordGetter)
	al.SetPasswordGetter(passwordGetter)
	r.eventwsSvc.SetPasswordGetter(passwordGetter)
	// 公网 WS 透传（帧协议与本地同构）：直接复用 cloudapi 独立维护的 B 端网关 access_token；
	// 遇 401 经 VerifyOrRefresh 先验 B 端 token 健康度（健康则零轮换直接判设备 8000 密码错，
	// 真正失效才刷新），避免 3 台密码错设备触发 refresh 风暴把其他正常设备全部顶成 State=2。
	r.eventwsSvc.SetPublicDialer(func() (string, error) {
		return r.sdkApiSvc.CloudClient().EnsureValidToken()
	}, cloudapi.GatewayURL)
	r.eventwsSvc.SetPublicTokenRefresher(func(staleToken string) (string, error) {
		return r.sdkApiSvc.CloudClient().VerifyOrRefresh(staleToken)
	})
	r.eventwsSvc.SetHandlers(al)
	// WS 健康门控：勾选/切页/操作后补查跳过 WS 健康在线的设备，仅 WS 断连或老 SDK 回退 HTTP
	al.SetWSHealthyChecker(r.eventwsSvc.IsHealthy)
	// 设备面板指标：system/stats 事件（20s 推送，与 /info/device 动态字段同构）+ hello 身份字段
	// 替代 devicedetail 30s 轮询；静态字段（memtotal 基准等）由上线一次性 QueryDevice 建立
	r.eventwsSvc.SetSystemStatsHandler(dd.HandleSystemStats)
	// 在线性判定 + SDK 过期即时恢复 + hello 版本推送：实现拆至
	// device_state_reporter.go（CLAUDE.md 行数指标 + 可测试性——闭包状态字段化）。
	rep := devicesvc.NewDeviceStateReporter(cm, dd, func(event string, data any) { r.sdkApiSvc.EmitEvent(event, data) }, r.screenshotSvc)
	rep.SetContainers(containers)
	rep.SetInvalidateFn(r.screenshotSvc.InvalidateDevice)
	rep.SetTriggerFn(func() { r.screenshotSvc.TriggerNow(); r.ownerDataSvc.TriggerAll() })
	// 老 SDK 设备 HTTP 复核翻在线后的容器补拉（离线时容器缓存已清空，无 WS
	// snapshot 可用，不补拉则截图目标集为空、云机全空直到手动刷新）
	rep.SetContainerRefresher(func(deviceID, ip string) { al.QueryDevice(deviceID, ip) })
	r.eventwsSvc.SetHelloHandler(rep.OnHello)
	r.eventwsSvc.SetStateReporter(rep.Handle)
	r.sdkApiSvc.SetOnSdkExpired(rep.OnSdkExpired)
	// WS 事件日志 → 前端 console（调试观察用）。
	// 生产构建不注入：事件链源头关闭，省 IPC 与前端节流器开销（前端 App.tsx 的
	// [ws] 订阅保留，dev 用；生产无事件自然空转）。
	if IsDevBuild() {
		r.eventwsSvc.SetLogHandler(func(deviceID, line string) {
			r.sdkApiSvc.EmitEvent("eventws:log", map[string]string{"deviceId": deviceID, "line": line})
		})
	}
	// 在线性对账查询：manager 去重时读 config 实际状态——
	// 状态被外部（认证链路/迁移）写歪后，下一个心跳帧（stats 20s）自动纠正
	r.eventwsSvc.SetStateQueryer(cm.GetDeviceState)
	// 发现完成 → eventws 对账（新设备建连；替代 httpbeat TriggerNow）。
	// 对账范围用全部设备（非 GetOnlineDevices）：WS 拨号本身就是探测——
	// 拨通+snapshot=在线，拨号失败=离线。缓存中 State=1 的设备也参与拨号，避免启动死锁
	// （旧模型 State=1 等 httpbeat 确认，httpbeat 已撤）。
	// public 设备（IP 空）经网关透传建连（SetPublicDialer 已配置），local 设备直连。
	// v2 模式跳过：V2 主机是裸 Docker（无 eventws 端点），拨号只会空转报错。
	r.discoverSvc.SetEventwsSyncer(func() {
		// v4 模式：走独立的 V4 WS 连接池（协议不同，见 internal/v4ws）
		if cm.GetDeployMode() == "v4" {
			if r.v4wsSvc != nil {
				r.v4wsSvc.Sync(v4hostsvc.HostsOf(cm.GetDeviceList()))
			}
			return
		}
		if cm.GetDeployMode() == "v2" {
			return
		}
		r.eventwsSvc.Sync(cm.GetDeviceList())
	})
	// 手动刷新时唤醒处于离线/待认证退避睡眠中的 WS 连接（不动已健康在线的连接）
	r.discoverSvc.SetEventwsReconnect(func() {
		mode := cm.GetDeployMode()
		if mode == "v2" || mode == "v4" {
			return
		}
		r.eventwsSvc.ReconnectUnhealthy(cm.GetDeviceList())
	})
	// 设备删除 → 断开对应 WS 连接
	r.discoverSvc.SetEventwsDisconnect(func(deviceID string) {
		if r.v4wsSvc != nil && cm.GetDeployMode() == "v4" {
			r.v4wsSvc.Disconnect(deviceID) // V4 的 key 是 IP，deviceID 字段值即 IP
			return
		}
		r.eventwsSvc.Disconnect(deviceID)
	})
	// 设备删除 → 清理各服务进程内状态标记（L2：devicedetail.diskFrameSeen 按设备
	// 累积且从不清理，删设备场景反复添加/删除时无界增长）+ 探测失败退避记忆（1a）
	// + v4 的 /health 兜底探测记忆（缺口 3：V4 的 deviceID 即 IP，删除后 IP 复用时
	// 旧记忆会跳过新设备的首次兜底探测）
	r.discoverSvc.SetOnDeviceForgotten(func(deviceID string) {
		dd.ForgetDevice(deviceID)
		rep.ForgetProbeState(deviceID)
		if r.v4StateRep != nil {
			r.v4StateRep.ForgetProbeState(deviceID)
		}
	})

	// V4 WS 事件通道装配拆至 setup_v4ws.go（行数指标）
	r.setupV4WSChannel(cm, containers, al)

}
