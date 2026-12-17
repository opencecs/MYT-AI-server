package main

// setup_wails.go — Wails 应用装配（窗口创建/服务注册/尺寸计算）。
// 从 setup.go 拆出（行数指标 ≤400）。

import (
	"os"
	"path/filepath"

	"github.com/moyunteng/myt/internal/config"
	"github.com/moyunteng/myt/internal/mcpserver/winshot"
	"github.com/moyunteng/myt/services/screencastsvc"
	"github.com/moyunteng/myt/services/terminalhub"
	"github.com/wailsapp/wails/v3/pkg/application"
)

// selectedDevicesWithIP 提取持久化勾选（order>0）且有局域网 IP 的设备。
// 切回 local 的数据补拉用：order 是前后端共同的勾选持久化字段（全选/单选都写
// order），IP 为空的是 public 残留条目（REST 直连不可达，跳过）。
func selectedDevicesWithIP(list []config.DeviceCache) []config.DeviceCache {
	var selected []config.DeviceCache
	for _, d := range list {
		if d.Order > 0 && d.IP != "" {
			selected = append(selected, d)
		}
	}
	return selected
}

func (r *serviceRegistry) toWailsServices() []application.Service {
	services := []application.Service{
		application.NewService(r.appSvc),
		application.NewService(r.discoverSvc),
		application.NewService(r.detailSvc),
		application.NewService(r.fwSvc),
		application.NewService(r.authSvc),
		application.NewService(r.mirrorSvc),
		// 带 Route：内部 asset server 挂 /screenshots 二进制图片通道（img src 直连，见
		// device_service.go 的 ScreenshotServiceWrapper 注释与 screenshot_http.go）
		application.NewServiceWithOptions(r.screenshotSvc, application.ServiceOptions{Route: "/screenshots"}),
		application.NewService(r.slotSvc),
		application.NewService(r.androidListSvc),
		application.NewServiceWithOptions(r.ownerDataSvc, application.ServiceOptions{Name: "OwnerDataService", Route: "/owner-screenshots"}),
		application.NewService(r.paymentSvc),
		application.NewService(r.sdkApiSvc),
		application.NewService(r.imageSvc),
		application.NewService(r.vpcSvc),
		application.NewService(r.phoneModelSvc),
		application.NewService(r.screencastSvc),
		application.NewService(r.uploadSvc),
		application.NewService(r.fileSvc),
		application.NewService(r.maintenanceSvc),
		application.NewService(r.agentSvc),
		application.NewService(r.mytAgentSvc),
		application.NewService(r.iscsiSvc),
		application.NewService(r.iscsiTargetSvc),
		application.NewService(r.groupCtrlSvc),
		application.NewService(r.v2Svc),
		application.NewService(r.v4Svc),
	}
	services = append(services, application.NewService(r.streamSvc))
	services = append(services, application.NewService(r.cameraMicSvc))
	services = append(services, application.NewService(r.taskSvc))
	services = append(services, application.NewService(r.mcpSvc))
	return services
}

func (r *serviceRegistry) setApp(app *application.App) {
	r.imageSvc.SetApp(app)
	r.fwSvc.SetApp(app) // 固件下载进度事件推送（firmware:download-*）
	r.appSvc.SetApp(app)
	r.paymentSvc.SetApp(app)
	r.slotSvc.SetApp(app)
	r.screenshotSvc.SetApp(app)
	r.ownerDataSvc.SetApp(app)
	r.androidListSvc.SetApp(app)
	r.sdkApiSvc.SetApp(app)
	r.discoverSvc.SetApp(app)
	r.v2Svc.SetApp(app)
	r.v4Svc.SetApp(app)
	// 共享 ADB 终端会话中心（terminal_hub.go）：V2/V4 终端事件推送同用
	terminalhub.TermHub.SetApp(app)
	r.groupCtrlSvc.SetApp(app)
	r.detailSvc.SetApp(app)
	r.agentSvc.SetApp(app)
	r.mytAgentSvc.SetApp(app)
	r.streamSvc.SetApp(app)
	r.screencastSvc.SetApp(app)
	r.fileSvc.SetApp(app)
	r.taskSvc.SetApp(app)
	r.taskSvc.Restore()
}

func newWailsApp(r *serviceRegistry, rootDir string, enableDebug bool, enableMCPCDP bool) *application.App {
	winOpts := application.WindowsOptions{
		WebviewUserDataPath: filepath.Join(rootDir, "cache", "webview2"),
	}
	// WebView2 CDP 远程调试端口（仅绑 127.0.0.1，截图/自动化取证用）：
	// dev 与生产构建统一固定 9333，与 dev.sh 的 WEBVIEW2_ADDITIONAL_BROWSER_ARGUMENTS 一致；
	// 原 enableDebug 分支（--debug/APP_DEBUG）行为不变，与默认合并。
	// MCP UI 级工具场景例外：端口 0 = 随机，实际端口由 WebView2 写入
	// WebviewUserDataPath 下的 DevToolsActivePort 文件（mcpserver 轮询读取）。
	// 仅窗口创建时生效——运行中才打开 MCP 开关的场景 CDP 不可用。
	switch {
	case enableMCPCDP:
		winOpts.AdditionalBrowserArgs = []string{"--remote-debugging-port=0"}
	default:
		winOpts.AdditionalBrowserArgs = []string{"--remote-debugging-port=9333"}
	}
	// 软件渲染回退开关（客服指导）：老显卡 GPU 合成花屏时，设置环境变量
	// MYT_WEBVIEW_SOFTWARE_RENDER=1（或 true）追加 --disable-gpu-compositing。
	// 限制：窗口创建时生效，改完需重启。注意 Go loader 会清空
	// WEBVIEW2_ADDITIONAL_BROWSER_ARGUMENTS，所以只认我们自定义的这个变量名。
	if v := os.Getenv("MYT_WEBVIEW_SOFTWARE_RENDER"); v == "1" || v == "true" {
		winOpts.AdditionalBrowserArgs = append(winOpts.AdditionalBrowserArgs, "--disable-gpu-compositing")
	}
	return application.New(application.Options{
		Name:        "MYT",
		Description: "魔云腾ARM算力服务器管理客户端",
		// Linux：g_set_prgname。Frameless 窗口下 vendor 的 setTitle 会跳过
		// gtk_window_set_title（见 linux_cgo.go:1297 / linux_cgo_gtk3.go:1698），
		// GTK 回退标题为 prgname，未设置时显示二进制文件名（如 myt-linux）。
		Linux: application.LinuxOptions{
			ProgramName: "魔云腾",
		},
		Services: r.toWailsServices(),
		Assets: application.AssetOptions{
			Handler: application.AssetFileServerFS(assets),
		},
		Mac: application.MacOptions{
			ApplicationShouldTerminateAfterLastWindowClosed: true,
		},
		Windows: winOpts,
	})
}

// 主窗口尺寸基准。
//
// 默认放大到 1720x1000：云机 tab 的工具条按钮较多（模式切换 + 投屏/批量控制/主控选择/
// 全选/刷新 + 批量操作两行），多选时还会多出「主控选择」下拉，1600 宽下容易换行成三行。
// 实际取值再按主屏工作区收窄（见 mainWindowSize），避免小屏上窗口超出屏幕。
const (
	mainWindowPreferredW = 1720
	mainWindowPreferredH = 1000
	mainWindowMinW       = 1400
	mainWindowMinH       = 920
)

// mainWindowSize 计算主窗口默认尺寸：取基准值，但不超过主屏工作区的 92%。
// 屏幕信息在 application.New 时已缓存（platformNew → processAndCacheScreens），
// 故此处（窗口创建前）可安全读取；取不到时退回基准值。
func mainWindowSize(app *application.App) (int, int) {
	width, height := mainWindowPreferredW, mainWindowPreferredH
	if app == nil || app.Screen == nil {
		return width, height
	}
	screen := app.Screen.GetPrimary()
	if screen == nil {
		return width, height
	}
	work := screen.WorkArea
	if work.Width <= 0 || work.Height <= 0 {
		return width, height
	}
	if maxW := work.Width * 92 / 100; width > maxW {
		width = maxW
	}
	if maxH := work.Height * 92 / 100; height > maxH {
		height = maxH
	}
	// 兜底不低于最小尺寸：极小屏上宁可超出一点，也不要出现比最小尺寸还小的窗口
	if width < mainWindowMinW {
		width = mainWindowMinW
	}
	if height < mainWindowMinH {
		height = mainWindowMinH
	}
	return width, height
}

func newMainWindow(app *application.App, enableDebug bool) *application.WebviewWindow {
	width, height := mainWindowSize(app)
	return app.Window.NewWithOptions(application.WebviewWindowOptions{
		Title:               "魔云腾",
		Width:               width,
		Height:              height,
		MinWidth:            mainWindowMinW,
		MinHeight:           mainWindowMinH,
		InitialPosition:     application.WindowCentered,
		CloseButtonState:    application.ButtonEnabled,
		MinimiseButtonState: application.ButtonEnabled,
		MaximiseButtonState: application.ButtonHidden,
		Frameless:           true,
		Windows: application.WindowsWindow{
			Permissions: map[application.CoreWebView2PermissionKind]application.CoreWebView2PermissionState{
				application.CoreWebView2PermissionKindMicrophone: application.CoreWebView2PermissionStateAllow,
			},
		},
		Mac: application.MacWindow{
			InvisibleTitleBarHeight: 0,
			TitleBar:                application.MacTitleBarHidden,
		},
		BackgroundColour:           application.NewRGB(255, 255, 255),
		URL:                        "/",
		DevToolsEnabled:            enableDebug,
		DefaultContextMenuDisabled: !enableDebug,
		EnableFileDrop:             true,
	})
}

// newWinshotDeps 组装投屏业务工具依赖：容器标识归一化（winshot.resolveAndroid，
// 数据源 = 运行中容器清单）、投屏 key → 控制端口、发起投屏透传（UI
// 「单击卡片→投屏」同款 StartBatchIndividualProjections 单台路径）。
func newWinshotDeps(r *serviceRegistry) *winshot.Deps {
	return &winshot.Deps{
		RunningAndroids: r.androidListSvc.GetRunningAndroids,
		RunningKeys:     r.screencastSvc.ScreencastRunningKeys,
		ControlPortOf:   r.screencastSvc.ScreencastProjectionControlPort,
		StartCast: func(deviceIP string, indexNum int) error {
			return r.screencastSvc.StartBatchIndividualProjections(
				[]screencastsvc.BatchProjectionItem{{DeviceIP: deviceIP, IndexNum: indexNum, Orientation: "portrait"}}, 1.0, true)
		},
	}
}
