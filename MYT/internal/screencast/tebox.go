package screencast

import (
	"fmt"
	"log"
)

// tebox 投屏模式（V4 / tobox_player 的实例投屏）。
//
// tebox 是 QEMU Android 模拟器，投屏协议与 ARM 设备 RTSP 完全不同：
//   - 视频：TCP 全局端口（默认 9901），TEBOX-CAST/1 握手 + 大端帧记录
//   - 音频：TCP 全局端口（默认 9904），TEBOX-AUDIO/1 握手
//   - 控制：TCP+UDP 全局端口（默认 9905），UDP 无握手，事件自带 id/seq
//
// 关键语义：实例的 cast_port/control_port 是**宿主机 loopback 内部端口**，外部
// 播放器不能直连；一律连 host 侧映射端口（云机实例 host_ports 下发，非云机固定
// 9901/9905）并在握手行里带实例 id，由服务端按 id 路由。
//
// 本文件只负责拼装 go_legacy 的 tebox 启动参数并复用现有进程管理拉起，
// 不触碰 RTSP/矩阵路径的任何逻辑。

// tebox 协议默认端口（非云机实例的固定连接端口；云机实例用 host_ports，
// 见 v4host.CastPortsByInstance）
const (
	TeboxDefaultCastPort  = 9901
	TeboxDefaultCtrlPort  = 9905
	TeboxDefaultAudioPort = 9904
)

// TeboxParams tebox 投屏参数（嵌入 ProjectionConfig，buildArgs 按_cast-mode 分支）。
type TeboxParams struct {
	CastMode      string // "tebox"（空/其他 = RTSP 原有路径）
	CastHost      string // tebox-api 主机
	CastID        string // 实例 id（握手行 + UDP 事件 id）
	CastPort      int    // 视频 TCP 端口（0 = 默认 9901）
	CastCtrlPort  int    // 控制 UDP 端口（0 = 默认 9905）
	CastAudioPort int    // 独立音频 TCP 端口（0 = 不连，旧部署 cast 流内 codec=16；
	//                        新部署（上游 0360f5e 拆分后）传 9904/9914… 连 TEBOX-AUDIO/1）
}

// TeboxCastRequest V4 实例投屏请求（Wails 层 → 服务层）。
//
// Key 用于投屏去重与停止：必须是「主机 IP + 后端 + 实例 id」的组合，因为不同后端
// 可以有同名实例 id，同一实例也可能在不同主机上重名。Key 为空时按
// TeboxRef(host, backend, instanceID) 生成。
type TeboxCastRequest struct {
	Host       string
	Backend    string
	InstanceID string
	// 三个端口由调用方按实例 host_ports 解析（v4hostsvc.InstanceCastPorts，非云机
	// 回落默认值）；0 = 用默认值
	CastPort  int
	CtrlPort  int
	AudioPort int
	Title     string
	// WinW/WinH 窗口初始尺寸（可选透传，0 = 播放器用默认 464x780 + tebox 一次性
	// fit 按流比例自适应）。tebox 请求里没有分辨率字段：v4host Instance/info 均无
	// 实例分辨率元数据（实测契约 720x1600 仅见于截图路径注释），调用方有可靠来源
	// （如前端/上层透传）时可填，按「视频区宽 412 + sideW 52 / 高 = 412×(H/W) +
	// navH 48 + chrome 28」折算后传入，播放器侧窗口一开即接近目标比例。
	WinW int
	WinH int
	// WinX/WinY 窗口初始位置（可选透传）：哨兵 WinPosUnset = 未设（播放器居中），
	// 与 ProjectionConfig.WindowLayout 同语义。0 是合法位置，必须用哨兵判断。
	WinX int
	WinY int
}

// TeboxRef tebox 投屏的 SlotRef（key = "tebox:<host>/<backend>/<id>_0"）。
//
// 与 RTSP 的 "IP_indexNum" 语义隔离（前缀 tebox:），互不冲突；同一实例重复点击
// 命中同一 key → StartProjectionWithConfig 的「已在投屏则跳过」天然去重。
func TeboxRef(host, backend, instanceID string) SlotRef {
	return SlotRef{DeviceIP: fmt.Sprintf("tebox:%s/%s/%s", host, backend, instanceID), IndexNum: 0}
}

// StartTeboxCast 拉起 V4 实例的投屏窗口（复用现有 ProjectionWindow 进程管理：
// 日志/退出回调/自动移除）。已在投屏时直接返回（不重复开窗）。
func (s *Service) StartTeboxCast(req TeboxCastRequest) error {
	if req.Host == "" || req.InstanceID == "" {
		return fmt.Errorf("tebox cast: host and instanceID are required")
	}
	castPort := req.CastPort
	if castPort <= 0 {
		castPort = TeboxDefaultCastPort
	}
	ctrlPort := req.CtrlPort
	if ctrlPort <= 0 {
		ctrlPort = TeboxDefaultCtrlPort
	}
	title := req.Title
	if title == "" {
		title = "tebox " + req.InstanceID
	}

	cfg := ProjectionConfig{
		SessionKind: SessionKindTebox,
		Title:       title,
		// tebox 是 QEMU 模拟器实例（无镜像概念，无「特质版真机镜像」问题），
		// darwin/windows 均按全局硬解开关走 GPU 硬解（用户已确认 darwin 也要硬解）。
		GpuAccel: s.configMgr.GetGpuAccel(),
		TeboxParams: TeboxParams{
			CastMode:      "tebox",
			CastHost:      req.Host,
			CastID:        req.InstanceID,
			CastPort:      castPort,
			CastCtrlPort:  ctrlPort,
			CastAudioPort: req.AudioPort,
		},
	}
	// 窗口初始尺寸：调用方透传（可选）。分辨率不在 tebox 协议握手行、v4host 也无
	// 实例分辨率元数据，主程序不猜测硬编码；0 时播放器走默认尺寸 + tebox 一次性
	// fit 按流比例自适应（darwin/windows 一致）。
	if req.WinW > 0 && req.WinH > 0 {
		cfg.WinW = req.WinW
		cfg.WinH = req.WinH
	}
	// 窗口位置：哨兵语义透传（WinPosUnset = 居中；0 是合法位置必须保留）。
	// 零值 TeboxCastRequest 的 WinX/WinY=0 会被误传成 -winx 0 -winy 0（左上角），
	// 调用方未显式设置时归一化为哨兵（WinPosUnset），与 window_*_args.go 的
	// `WinX != WinPosUnset` 透传条件对齐。
	cfg.WinX, cfg.WinY = req.WinX, req.WinY
	if req.WinX == 0 && req.WinY == 0 {
		cfg.WinX, cfg.WinY = WinPosUnset, WinPosUnset
	}
	ref := TeboxRef(req.Host, req.Backend, req.InstanceID)
	// StartProjectionWithConfig 内部已做「key 已存在则跳过」的去重（并记日志）
	if err := s.StartProjectionWithConfig(ref, cfg); err != nil {
		return err
	}
	log.Printf("[screencast] tebox projection started: key=%s host=%s id=%s cast=%d ctrl=%d audio=%d",
		ref.String(), req.Host, req.InstanceID, castPort, ctrlPort, req.AudioPort)
	return nil
}

// IsTeboxCastRunning 该 V4 实例是否已在投屏（前端按钮态/去重用）
func (s *Service) IsTeboxCastRunning(host, backend, instanceID string) bool {
	key := TeboxRef(host, backend, instanceID).String()
	s.mu.Lock()
	defer s.mu.Unlock()
	_, ok := s.projections[key]
	return ok
}

// BringTeboxCastToFront 把已开的 tebox 投屏窗口置顶（重复点击时调用）
func (s *Service) BringTeboxCastToFront(host, backend, instanceID string) {
	s.BringToFront(TeboxRef(host, backend, instanceID))
}

// StopTeboxCast 停止该实例的投屏窗口（未在投屏时无副作用）
func (s *Service) StopTeboxCast(host, backend, instanceID string) {
	s.StopProjection(TeboxRef(host, backend, instanceID))
}
