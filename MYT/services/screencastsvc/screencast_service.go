// Package screencastsvc 投屏服务：批量投屏编排、窗口矩阵排列、公网投屏
// 会话与 V4 投屏通道，底层经 internal/screencast。
package screencastsvc

import (
	"fmt"
	"log"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/moyunteng/myt/internal/config"
	"github.com/moyunteng/myt/internal/screencast"
	"github.com/moyunteng/myt/internal/util"
	"github.com/moyunteng/myt/services/camerapush"
	"github.com/moyunteng/myt/services/mirrorimg"
	"github.com/wailsapp/wails/v3/pkg/application"
)

// BatchProjectionItem 批量投屏参数
type BatchProjectionItem struct {
	DeviceIP    string `json:"deviceIP"`
	IndexNum    int    `json:"indexNum"`
	Orientation string `json:"orientation"` // "portrait" | "landscape" | ""
}

// ScreencastServiceWrapper Wails 服务包装器，暴露投屏功能给前端
type ScreencastServiceWrapper struct {
	svc       *screencast.Service
	cm        *config.Manager
	app       *application.App
	publicMgr *screencast.PublicScreencastMgr

	mirrorSvc mirrorimg.MirrorLookup // 用于按镜像特质版判断（特质版=真机镜像，D3D11VA 解出黑帧，强制 CPU 软解）

	accessibilityChecked bool
	accessibilityMu      sync.Mutex

	// 公网投屏会话注册表（端口过期双保险刷新，详见 screencast_service_public_session.go）
	publicMu       sync.Mutex
	publicSessions map[string]*publicSession
	refresherStop  chan struct{}

	// v2/local 异常退出自动重启限流（60s 内每 key 最多 2 次，防重启风暴）
	localRestartMu  sync.Mutex
	localRestartLog map[string][]time.Time
}

// NewScreencastServiceWrapper 创建投屏服务。
func NewScreencastServiceWrapper(cm *config.Manager) *ScreencastServiceWrapper {
	svc := screencast.NewService(cm)
	// V2 模式标志注入（共享包不读模式字符串，见 internal/screencast.SetV2Mode）；
	// 模式切换后新窗口由 appSvc.SetDeployMode 链路重新创建 wrapper 前先刷新此标志——
	// 这里同步设置一次（服务创建时点）。
	screencast.SetV2Mode(cm.GetDeployMode() == "v2")
	// 摄像头推流：ffmpeg.exe 可用时全局启用
	if camFFmpeg, err := camerapush.EnsureFFmpegExe(); err == nil && camFFmpeg != "" {
		svc.SetCamPushExe(camFFmpeg)
		log.Printf("[screencast] camera push enabled globally: %s", camFFmpeg)
	}
	return &ScreencastServiceWrapper{
		svc:             svc,
		cm:              cm,
		publicSessions:  make(map[string]*publicSession),
		localRestartLog: make(map[string][]time.Time),
	}
}

// SetMirrorService 注入镜像服务（用于按镜像特质版判断真机镜像）。
func (s *ScreencastServiceWrapper) SetMirrorService(ms mirrorimg.MirrorLookup) {
	s.mirrorSvc = ms
}

// SetSdkPasswordProvider 注入设备 SDK 密码查询（侧边栏上传 APK 安装走 SDK
// /android/exec 需 Basic Auth；由 setup.go 挂接 sdkApiSvc.GetDevicePassword）。
func (s *ScreencastServiceWrapper) SetSdkPasswordProvider(fn func(deviceID string) string) {
	s.svc.SetSdkPasswordProvider(fn)
}

// isSpecialMirror 判断 image 是否为特质版镜像（真机镜像）。
// 特质版镜像经 D3D11VA 硬解会解出黑帧（Y≈0）导致 GPU 闪屏，CPU 软解正常，
// 故特质版强制走 CPU 软解。镜像元数据 sys_ver_des=="特质版" 即特质版（与前端 isSpecialMirror 对齐）。
// 查不到元数据（客户端未缓存该镜像）则按非特质版处理（保持硬解，靠 player 黑帧回退兜底）。
func (s *ScreencastServiceWrapper) isSpecialMirror(image string) bool {
	if s.mirrorSvc == nil || image == "" {
		return false
	}
	for _, m := range s.mirrorSvc.GetCachedMirrors() {
		if m.URL == image {
			return m.SysVerDes == "特质版"
		}
	}
	return false
}

// gpuAccelFor 计算指定镜像的 GPU 硬解开关：全局开关开启且非特质版镜像时才用硬解。
// 特质版（真机镜像）D3D11VA 硬解会闪黑屏，强制 CPU 软解。
func (s *ScreencastServiceWrapper) gpuAccelFor(image string) bool {
	return s.cm.GetGpuAccel() && !s.isSpecialMirror(image)
}

// SetPublicCredentialsFn 注入魔云腾账号密码（保留兼容，实际鉴权改用 token）
func (s *ScreencastServiceWrapper) SetPublicCredentialsFn(fn func() (string, string)) {
	s.publicMgr = screencast.NewPublicScreencastMgr(fn, nil)
}

// SetTokenFn 注入授权 token 获取函数（由 setup.go 注入 paymentSvc.GetToken）。
// 网关侧已统一接受 moyunteng.com 授权 token，公网投屏不再调用 /api/ai/login。
func (s *ScreencastServiceWrapper) SetTokenFn(fn func() (string, error)) {
	if s.publicMgr == nil {
		s.publicMgr = screencast.NewPublicScreencastMgr(func() (string, string) { return "", "" }, fn)
		return
	}
	s.publicMgr.SetTokenFn(fn)
}

// SetApp 设置应用实例（用于投屏退出事件推送）
func (s *ScreencastServiceWrapper) SetApp(app *application.App) {
	s.app = app
	// 投屏窗口退出时，通知前端
	// 公网窗口退出：
	// - 正常关闭（用户关窗）→ 注销会话
	// - 异常退出（崩溃等）→ 被动保险：重拉端口自动重启
	// - 刷新后 15s 内的退出是"预期退出"（进程替换），忽略
	s.svc.SetOnProjectionExit(func(key string, exitCode int, failed bool, cfg *screencast.ProjectionConfig) {
		// 正常关窗（exitCode==0）：elapsed<5s 的干净退出是用户主动关闭而非崩溃，
		// 不能触发公网自动重启（否则快速关窗会立即重开僵尸窗口），且必须注销会话
		// （否则端口刷新器到期时会把窗口拉起来）。真正异常退出（非 0 退出码）才重启。
		cleanExit := exitCode == 0
		s.publicMu.Lock()
		sess, isPublic := s.publicSessions[key]
		suppress := sess != nil && time.Since(sess.refreshAt) < 15*time.Second
		if isPublic && !suppress && (!failed || cleanExit) {
			delete(s.publicSessions, key)
		}
		s.publicMu.Unlock()

		if isPublic && failed && !cleanExit && !suppress {
			log.Printf("[screencast] 公网投屏 %s 异常退出 (code=%d)，尝试自动重启", key, exitCode)
			go s.refreshPublicSessionByKey(key)
		}

		// v2/local 模式：异常退出（failed = 启动后 5s 内非正常退出，播放器崩溃/异常）
		// 按原配置自动重启。公网无次数限制（会话注销后端口刷新器兜底），本地直接
		// 重启进程，加次数限制防「端口不通/设备不可达」时无限重启风暴：
		// 60s 内最多 2 次，超限则放弃并推送退出事件（前端标记失败）。
		// tebox（V4 投屏）failed 语义=后端端口不通/实例关闭，属预期错误不该重开窗口。
		// 分派按 cfg.SessionKind 显式标注（构造点已全量赋值）；Kind 为空（过渡期
		// 兜底，防漏赋值改变行为）回落旧三信号反推：publicSessions 表 + WebURL
		// （公网专有，会话注册前的竞态窗口）+ CastMode=="tebox"。
		isLocal := cfg != nil && cfg.SessionKind == screencast.SessionKindLocal
		if cfg != nil && cfg.SessionKind == "" {
			isLocal = !isPublic && cfg.WebURL == "" && cfg.CastMode != "tebox"
		}
		if isLocal && failed && !cleanExit {
			if s.allowLocalRestart(key) {
				log.Printf("[screencast] 本地投屏 %s 异常退出 (code=%d)，自动重启", key, exitCode)
				go func(c screencast.ProjectionConfig, k string) {
					time.Sleep(500 * time.Millisecond) // 让旧进程资源（端口/GPU）释放完
					ref, ok := slotRefFromKey(k)
					if !ok {
						log.Printf("[screencast] 本地投屏 %s 自动重启失败: 无法解析投屏标识", k)
						return
					}
					if err := s.svc.StartProjectionWithConfig(ref, c); err != nil {
						log.Printf("[screencast] 本地投屏 %s 自动重启失败: %v", k, err)
					}
				}(*cfg, key)
				return
			}
			log.Printf("[screencast] 本地投屏 %s 异常退出 (code=%d)，60s 内重启次数已达上限，放弃重启", key, exitCode)
		}

		if s.app != nil && s.app.Event != nil {
			s.app.Event.Emit("screencast:exited", map[string]any{
				"key":    key,
				"failed": failed,
			})
		}
	})
}

// slotRefFromKey 从投屏 key（"ip_indexNum"，SlotRef.String 格式）解析回 SlotRef。
// 本地模式 DeviceIP 为 IPv4/主机名（不含下划线），LastIndex('_') 分割安全。
func slotRefFromKey(key string) (screencast.SlotRef, bool) {
	i := strings.LastIndex(key, "_")
	if i <= 0 || i == len(key)-1 {
		return screencast.SlotRef{}, false
	}
	n, err := strconv.Atoi(key[i+1:])
	if err != nil {
		return screencast.SlotRef{}, false
	}
	return screencast.SlotRef{DeviceIP: key[:i], IndexNum: n}, true
}

// allowLocalRestart v2/local 异常退出自动重启的次数限流：60s 滑动窗口内
// 每 key 最多 2 次。公网路径无此限制（会话注销 + 端口刷新器兜底，重启由
// refreshPublicSessionByKey 幂等管理），本地直接拉进程，必须自己防风暴：
// 设备不可达/端口不通时无限重启会打爆设备与 UI。
func (s *ScreencastServiceWrapper) allowLocalRestart(key string) bool {
	s.localRestartMu.Lock()
	defer s.localRestartMu.Unlock()
	now := time.Now()
	logs := s.localRestartLog[key]
	kept := logs[:0]
	for _, t := range logs {
		if now.Sub(t) < 60*time.Second {
			kept = append(kept, t)
		}
	}
	if len(kept) >= 2 {
		s.localRestartLog[key] = kept
		return false
	}
	s.localRestartLog[key] = append(kept, now)
	return true
}

// StopProjection 停止指定投屏
func (s *ScreencastServiceWrapper) StopProjection(deviceIP string, indexNum int) {
	deviceIP = s.resolveSlotDeviceIP(deviceIP)
	if util.DebugEnabled {
		log.Printf("[screencast:DEBUG] StopProjection: deviceIP=%s indexNum=%d", deviceIP, indexNum)
	}
	// 公网模式：先注销会话（防退出事件触发自动重启）。
	// RTSP 端口组在网关自动过期（600s），无需主动释放
	if s.cm != nil && s.cm.GetDeployMode() == "public" {
		s.publicMu.Lock()
		delete(s.publicSessions, fmt.Sprintf("%s_%d", deviceIP, indexNum))
		s.publicMu.Unlock()
	}
	s.svc.StopProjection(screencast.SlotRef{DeviceIP: deviceIP, IndexNum: indexNum})
}

// StopAllProjections 停止所有投屏
func (s *ScreencastServiceWrapper) StopAllProjections() {
	// 公网模式：先清空会话注册表（防停止过程中触发自动重启）。
	// RTSP 端口组在网关自动过期（600s），无需主动释放
	if s.cm != nil && s.cm.GetDeployMode() == "public" {
		s.clearPublicSessions()
	}
	s.svc.StopAll()
}

// ArrangeMatrixWindows 按指定缩放比例重新排列当前矩阵投屏窗口。
func (s *ScreencastServiceWrapper) ArrangeMatrixWindows(scale float64) {
	if scale < 0.3 {
		scale = 0.3
	}
	if scale > 1.0 {
		scale = 1.0
	}
	screencast.ArrangePlayerWindows(scale, true)
}

// GetProjectionCount 获取当前投屏窗口数量
// ScreencastRunningKeys 当前投屏 key 列表（MCP screenshot_window 报错引导用）
func (s *ScreencastServiceWrapper) ScreencastRunningKeys() []string {
	return s.svc.GetRunningKeys()
}

// ScreencastProjectionPID 投屏 key → go_legacy 播放器进程 PID（不在投屏返回 0）
func (s *ScreencastServiceWrapper) ScreencastProjectionPID(key string) int {
	return s.svc.ProjectionPID(key)
}

// ScreencastProjectionControlPort 投屏 key → 播放器本地控制 HTTP 端口
// （不在投屏/未启用返回 0）
func (s *ScreencastServiceWrapper) ScreencastProjectionControlPort(key string) int {
	return s.svc.ProjectionControlPort(key)
}

// GetProjectionCount 返回当前投屏数量。
func (s *ScreencastServiceWrapper) GetProjectionCount() int {
	return s.svc.GetRunningCount()
}

// UpdateProjectionTitle 实时更新投屏窗口标题（前端更改/清空备注时调用）。
// 旧签名把裸标题挂标识后缀；V4 路径换传实例 ID + 备注，由 Go 端统一取 android、
// 套「备注优先 → 短名」规则（清备注时回退 ContainerDisplayName，与启动标题一致）。
func (s *ScreencastServiceWrapper) UpdateProjectionTitle(deviceIP string, indexNum int, title string) {
	ref := screencast.SlotRef{DeviceIP: s.resolveSlotDeviceIP(deviceIP), IndexNum: indexNum}
	if a := s.findRunningAndroid(ref); a != nil {
		base := title
		if note := s.cm.GetAndroidNote(a.ID); note != "" {
			base = note
		}
		title = screencast.WithDeviceIdentifier(config.ContainerDisplayName(base, a.DeviceID, a.IndexNum), a.IP)
	}
	s.svc.UpdateProjectionTitle(ref, title)
}

// UpdateProjectionTitleByInstanceID 切换云机/开机后按新实例刷新投屏窗口标题。
// 投屏窗口按「设备_坑位」复用（切换实例不重建窗口，播放器自动重连新容器），
// 标题只在启动时算一次 → 不刷新会停留在旧实例的名称/备注。
// 按实例 ID 从全量容器列表取名称/备注/IP 重算——不走 findRunningAndroid：
// 切换刚完成时新实例可能还没被标记 running，运行列表快照查不到。
// 该坑位没有投屏窗口时无副作用。
func (s *ScreencastServiceWrapper) UpdateProjectionTitleByInstanceID(deviceIP string, indexNum int, instanceID string) {
	for _, instance := range s.cm.GetAndroidList() {
		if instance.ID != instanceID {
			continue
		}
		ref := screencast.SlotRef{DeviceIP: s.resolveSlotDeviceIP(deviceIP), IndexNum: indexNum}
		s.svc.UpdateProjectionTitleForInstance(ref, instance)
		return
	}
}

// RefreshProjectionTitleForInstance 按实例 ID 刷新该实例所在坑位的投屏窗口标题。
// 设备标识与坑位号都从容器列表反查——备注变更等「只有实例 ID」的场景用，
// 调用方无需知道设备标识口径（local=IP / public=device_id / v2=序列号）。
// 该实例没有投屏窗口时无副作用。
func (s *ScreencastServiceWrapper) RefreshProjectionTitleForInstance(instanceID string) {
	for _, instance := range s.cm.GetAndroidList() {
		if instance.ID != instanceID {
			continue
		}
		ref := screencast.SlotRef{DeviceIP: s.resolveSlotDeviceIP(instance.IP), IndexNum: instance.IndexNum}
		s.svc.UpdateProjectionTitleForInstance(ref, instance)
		return
	}
}

// IsProjectionRunning 检查指定投屏是否正在运行
func (s *ScreencastServiceWrapper) IsProjectionRunning(deviceIP string, indexNum int) bool {
	return s.svc.IsRunning(screencast.SlotRef{DeviceIP: s.resolveSlotDeviceIP(deviceIP), IndexNum: indexNum})
}

// BringProjectionToFront 将指定投屏窗口置顶
func (s *ScreencastServiceWrapper) BringProjectionToFront(deviceIP string, indexNum int) {
	s.svc.BringToFront(screencast.SlotRef{DeviceIP: s.resolveSlotDeviceIP(deviceIP), IndexNum: indexNum})
}

// GetRunningProjectionKeys 获取所有正在运行的投屏 key
func (s *ScreencastServiceWrapper) GetRunningProjectionKeys() []string {
	return s.svc.GetRunningKeys()
}

// GetNoSidebar 获取投屏侧边栏开关状态
func (s *ScreencastServiceWrapper) GetNoSidebar() bool {
	return s.cm.GetNoSidebar()
}

// BlowToPlayer 「自动吹一吹」：向指定投屏的播放器下发吹气指令（POST /mic_blow）。
// 未在投屏返回错误，前端提示先开投屏。
func (s *ScreencastServiceWrapper) BlowToPlayer(deviceIP string, indexNum int) error {
	ref := screencast.SlotRef{DeviceIP: s.resolveSlotDeviceIP(deviceIP), IndexNum: indexNum}
	return s.svc.BlowToPlayer(ref)
}
