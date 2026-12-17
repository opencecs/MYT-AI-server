package screencastsvc

// screencast_service_batch_layout.go — 本地/公网批量投屏的共享布局段。
//
// 两处调用方（screencast_service_batch.go 本地版 / screencast_service_public.go
// 公网版）的以下段逐行同构，收敛于此：
//   - SetSideW/SetLandscape（排列按钮读取的全局布局参数）
//   - launches→positions 计算（含单台横/竖屏分支）——公网版此前缺单台竖屏
//     分支（真实漂移：竖屏单台走 8 台网格尺寸，窗口偏大），提取后自然补齐
//   - 首帧错开启动的 UDP 通知连接生命周期（ListenUDP + defer Close）
//
// 两端差异部分（本地：未开机过滤/ffmpeg 路径/StartMatrixProjectionWindow；
// 公网：GetMobilePorts/registerPublicSession）各自保留。

import (
	"net"

	"github.com/moyunteng/myt/internal/screencast"
)

// batchLayoutPlan 一次批量投屏的布局计划（positions 与 launches 一一对应，
// 启动失败的设备由调用方回退位置索引）。
type batchLayoutPlan struct {
	sideW     int
	noSidebar bool
	arrange   bool
	// positions 与 launches 等长；零值 W=0 → 调用方不传尺寸（fit 撑大）。
	positions []screencast.WindowPos
}

// openBatchNotifyConn 多台投屏时开 UDP 监听（首帧错开启动的通知通道）。
// 返回 nil 表示单台无需错开；调用方 defer closeBatchNotifyConn 关闭。
func openBatchNotifyConn(launchCount int) (*net.UDPConn, int) {
	if launchCount <= 1 {
		return nil, 0
	}
	if conn, err := net.ListenUDP("udp", &net.UDPAddr{IP: net.IPv4(127, 0, 0, 1), Port: 0}); err == nil {
		return conn, conn.LocalAddr().(*net.UDPAddr).Port
	}
	return nil, 0
}

// closeBatchNotifyConn 关闭通知连接（nil 安全）。
func closeBatchNotifyConn(conn *net.UDPConn) {
	if conn != nil {
		conn.Close()
	}
}

// defaultSingleCastScale 单台竖屏的默认画面倍率（与 config.GetSingleCastScale
// 的无配置默认一致：基准 686x1140 × 0.7 → 画面 448x798，高度对齐壳子画面）。
// ComputeSinglePortraitLayout 直接乘 scale，传 0 会把窗口算成 ≈0 尺寸
//（回归排查实证：public 版曾传 0 导致竖屏单台窗口只剩边框）——0 在此归一。
const defaultSingleCastScale = 0.7

// planBatchLayout 计算批量投屏布局（本地/公网共用）。
// singleScale 仅单台分支使用：本地版传 s.cm.GetSingleCastScale()（≤0 时 config
// 已回落 0.7）；公网版传 0 → 竖屏单台用 defaultSingleCastScale，横屏单台不做
// 二次缩放（保持公网历史 1:1 行为——公网窗口尺寸由网关流分辨率决定）。
func (s *ScreencastServiceWrapper) planBatchLayout(launches []screencast.SlotRef, scale float64, landscape bool, singleScale float64) batchLayoutPlan {
	noSidebar := s.cm.GetNoSidebar()
	sideW := 0
	if !noSidebar {
		sideW = screencast.SideCollapsedW
	}
	// SetSideW 同步给排列按钮用（doArrangePlayerWindows 读 GetSideW）。
	// SetLandscape 同理：排列按钮按本批投屏的横竖屏排格子（横屏=1280x720 格）。
	screencast.SetSideW(sideW)
	screencast.SetLandscape(landscape)
	arrange := len(launches) > 1

	var positions []screencast.WindowPos
	switch {
	case len(launches) == 1 && landscape:
		// 单台横屏：视频原生 1:1 大窗（~1348x799，非网格）——
		// 用户期望单台吃满剩余屏宽 + 侧栏展开后高度足够不滚动。
		pos := screencast.ComputeSingleLandscapeLayout(sideW)
		if singleScale > 0 {
			pos.W = int(float64(pos.W) * singleScale)
			pos.H = int(float64(pos.H) * singleScale)
		}
		positions = []screencast.WindowPos{pos}
		arrange = false // 单台居中（哨兵）
	case len(launches) == 1:
		// 单台竖屏：统一按标准 9:16（VideoAspect）预计算 -winw/-winh（scale=0.7 → 449x798），
		// 所有云机窗口外观整齐一致；播放器严格等比 letterbox 不再非等比拉伸。
		if singleScale <= 0 {
			singleScale = defaultSingleCastScale
		}
		positions = []screencast.WindowPos{screencast.ComputeSinglePortraitLayout(sideW, singleScale)}
		arrange = false // 单台居中（哨兵）
	default:
		// 批量网格：少量窗口（<基准台数）用基准台数网格尺寸作为标准大小，
		// 避免 1~3 台时窗口占满全屏高度太大。
		gridCount := len(launches)
		baseCount := singleDefaultCount
		if landscape {
			baseCount = landscapeSingleDefaultCount
		}
		if gridCount < baseCount {
			gridCount = baseCount
		}
		layout := screencast.ComputeGridLayout(gridCount, scale, 0, sideW, landscape)
		positions = layout.LayoutPositions()
	}
	return batchLayoutPlan{
		sideW:     sideW,
		noSidebar: noSidebar,
		arrange:   arrange,
		positions: positions,
	}
}

// applyWindowPos 把布局计划的窗口几何写入 cfg（统一传尺寸 WinW>0 → go_legacy
// 跳过 fit 撑大，避免与排列互相拉扯；多台传网格位置，单台留哨兵居中）。
func (p batchLayoutPlan) applyWindowPos(cfg *screencast.ProjectionConfig, pos screencast.WindowPos) {
	cfg.WinW = pos.W
	cfg.WinH = pos.H
	if p.arrange {
		cfg.WinX = pos.X
		cfg.WinY = pos.Y
	} else {
		cfg.WinX = screencast.WinPosUnset
		cfg.WinY = screencast.WinPosUnset
	}
}
