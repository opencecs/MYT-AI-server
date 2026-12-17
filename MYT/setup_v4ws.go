package main

// setup_v4ws.go — V4 WS 事件通道装配（从 setup.go 拆出，行数指标 ≤400）。

import (
	"github.com/moyunteng/myt/internal/androidlist"
	"github.com/moyunteng/myt/internal/config"
	"github.com/moyunteng/myt/internal/v4ws"
	"github.com/moyunteng/myt/services/containerdomain"
	"github.com/moyunteng/myt/services/sdkapi"
	"github.com/moyunteng/myt/services/v4hostsvc"
)

// setupV4WSChannel 装配 V4 WS 事件通道（tobox_player /ws/events，8088）。
// 从 setupServices 拆出（行数指标）。
func (r *serviceRegistry) setupV4WSChannel(cm *config.Manager, containers containerdomain.ContainerMutationStore, al *androidlist.Service) {
	// --- V4 WS 事件通道（tobox_player /ws/events，8088）---
	// 与 V3 的 eventws 完全独立：协议不同（snake_case 字段、instance/clipboard/system
	// 事件、快照基准 seq），V4 以 IP 为设备 key。看门狗按「数据帧 + 协议层 ping」
	// 双通道判活（tobox 空闲无数据帧，V3 只看数据帧的做法会误杀）。
	v4User, v4Pass := v4hostsvc.V4Creds()
	v4Idx := sdkapi.NewV4Indexer()
	r.v4Idx = v4Idx
	r.sdkApiSvc.SetV4Indexer(v4Idx)
	r.v4wsSvc = v4ws.NewService(v4User, v4Pass)
	r.v4Adapter = v4hostsvc.NewV4EventAdapter(cm, v4Idx, func(name string, data any) {
		if r.appSvc != nil && r.appSvc.app != nil && r.appSvc.app.Event != nil {
			r.appSvc.app.Event.Emit(name, data)
		}
	})
	r.v4Adapter.SetContainers(containers)
	// 剪贴板回灌：WS clipboard/push → 防回声 → 写系统剪贴板（Wails Clipboard）
	r.sdkApiSvc.SetV4ClipboardEcho(sdkapi.NewV4ClipboardEcho())
	r.v4Adapter.SetClipboardSink(r.sdkApiSvc)
	r.v4wsSvc.SetHandlers(r.v4Adapter)
	// V4 实例状态事件 → 清对应实例截图缓存 + 立即重抓（V3 同款语义，见 v4_screenshot.go）。
	// 状态转换意味着画面变化（开机完成/重启/关机），不清缓存会残留旧画面。
	r.v4Adapter.SetScreenshotInvalidator(func(hostIP, containerID string) {
		v4hostsvc.V4ScreenshotInvalidator(cm, r.screenshotSvc)(hostIP, containerID)
	})
	// 生产构建不注入（同 eventws:log：源头关闭省 IPC）
	if IsDevBuild() {
		r.v4wsSvc.SetLogHandler(func(host, line string) {
			r.sdkApiSvc.EmitEvent("v4ws:log", map[string]string{"deviceId": v4hostsvc.HostIP(host), "line": line})
		})
	}
	// 在线性判据（用户口径 2026-10）：v4ws 连上并收到 snapshot = 在线，断开/重连中
	// = 离线（离线上报后有一次 /health 兜底复核，见 v4_state_reporter.go）。
	// 修复前这里只打日志、没有任何东西写 config.State，而 V3 的 eventws 会去拨
	// V4 设备的 8000 端口（不存在）把状态刷成离线 → 设备永远显示离线但投屏正常。
	r.v4StateRep = v4hostsvc.NewV4StateReporter(cm, func(name string, data any) {
		if r.appSvc != nil && r.appSvc.app != nil && r.appSvc.app.Event != nil {
			r.appSvc.app.Event.Emit(name, data)
		}
	})
	r.v4StateRep.SetContainers(containers)
	// 主机翻在线 → 立即重抓一轮截图（在线过滤下离线主机不进目标集，上线要主动触发首图）
	r.v4StateRep.SetTriggerFn(func() { r.screenshotSvc.TriggerNow(); r.ownerDataSvc.TriggerAll() })
	// 主机离线 → 清该主机截图缓存并推 screenshot:invalidated（前端删版本号回加载态）
	r.v4StateRep.SetInvalidateFn(r.screenshotSvc.InvalidateDevice)
	r.v4wsSvc.SetStateChangeHandler(r.v4StateRep.Handle)
	// V4 容器列表的 REST 兜底查询（WS 未连上/事件缺口时）
	al.SetV4ListAndroids(func(deviceID, ip string) ([]config.AndroidInfo, error) {
		return r.sdkApiSvc.ListAndroidsV4(ip)
	})

}
