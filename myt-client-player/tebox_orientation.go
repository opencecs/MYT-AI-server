package main

import "sync/atomic"

// tebox_orientation.go — tebox 投屏模式的画面方向自适应。
//
// 两种服务端形态（2026-11 按官方参考实现 cast_view.c 对齐）：
//
//  1. 旧形态（无旋转元数据）：guest 转横屏 → QEMU GPU 预旋转 dma-buf →
//     tebox-cast 推流分辨率直接变横屏（如 1600x720），线协议不变。客户端唯一
//     可感知的信号是解码分辨率变化——与 V3 RTSP 流的横屏形态一致（1280x720
//     侧躺存储，Rotated=true 走 D3D11 顺时针旋转管线转正 + 鼠标坐标转置映射）。
//
//  2. 新形态（codec=48 元数据）：流分辨率恒为 guest 物理竖屏（如 720x1600），
//     guest 旋转时 API 在流内推 CAST_CODEC_ROTATION（四分之一圈数 0..3 =
//     0/90/180/270°，连接时也注入一次）。参考实现把竖帧按 rot 转正显示
//     （rot 90/270 → 横屏显示），输入映射按 rot 反变换回 guest 坐标。
//
// 方向策略（元数据一旦出现即接管，本会话内不回退宽高比兜底）：
//   - 收到 codec=48 后：q90/q270 → Rotated=true + rotPortrait=true（竖帧
//     转正为横屏显示），q0 → Rotated=false；q180 → 保持当前值并告警（见下）。
//   - 未收到过元数据：按解码分辨率宽高比兜底（宽>高→true，宽<高→false，
//     宽==高→保持当前），rotPortrait 恒 false（旧形态帧方向跟随分辨率，
//     横帧走 V3 旋转惯例）。
//   - 元数据形态与新旧混合的边界：同一连接里元数据与分辨率信号可能交替到达，
//     teboxRotMeta 置位后宽高比兜底永久失效，只信元数据。
//
// 用户强制旋转（2026-11 userOverride，teboxUserRotOverride）：
//   - 侧边栏「旋转」按钮在 tebox 下同样生效（此前 -landscape/按钮均被忽略，
//     方向只由流决定）。
//   - 三态 override：teboxRotOverrideNone=0 无覆盖（零值即默认，走自动：
//     元数据优先/宽高比兜底）、teboxRotOverridePortrait=1 强制竖屏显示、
//     teboxRotOverrideLandscape=2 强制横屏显示。按钮循环语义见 ToggleRotate。
//   - 有覆盖时覆盖自动信号：override 决定最终方向，自动信号（元数据/分辨率）
//     只更新 teboxAutoRotated/teboxAutoPortrait 记录（解除覆盖时恢复用），
//     不落地渲染；无覆盖时自动信号照常落地。
//   - 强横覆盖统一落地 Rotated=true + rotPortrait=true（RotMode 2 竖帧
//     转正/横帧直通，见 app_control.go teboxApplyOverride）；强竖落地
//     Rotated=false + rotPortrait=false。覆盖只管显示方向，鼠标映射无需
//     单独处理——scaleMouseCoords 按 Rotated/rotPortrait 反变换，方向翻转后
//     触点自动对齐（与元数据路径同机制）。
//
// q180 取舍：布尔 Rotated 只支持单向 90°旋转。180° 时画面上下颠倒、鼠标映射
// 完全镜像，无法用布尔管线正确显示。guest 实际只会出 0/90（Android 正常旋转），
// 参考实现虽支持 180（渲染转 180° + gx/gy 双翻转），但我们的 D3D11/GDI/Metal
// 管线均无此路径。收到 180 时保持当前旋转态（至少不乱翻转），日志告警标注
// 画面颠倒、映射不镜像，等待下一次 0/90 元数据恢复——「尽力而为」而非完整支持。
//
// 翻转时机：元数据在 teboxcast 读循环 goroutine 到达（经 SetOnRotation 桥接），
// 分辨率兜底在 decodeLoop 出帧路径（app_connect_cb.go）——两路都最终经
// applyTeboxRotated：CAS 串行化 + 幂等（同值不重算），Rotated 翻转先于该帧
// 进入渲染管线，帧渲染、lbGeo 重算、鼠标映射（ScaleMouseCoords 每次实时读
// Rotated）三者始终一致，无过渡态。
//
// D3D11 管线同步：app.Rotated 翻转后立即 setRendererRotation（现有方法，
// 内部调 D3D11Renderer.SetRotation → C 侧 D3D11R_SetRotation 旋转开关 +
// lbStale 重算 letterbox），SetRotation 对同值幂等。GDI/Metal/Linux 渲染器
// 同样有 SetRotation，共用此入口。
//
// -landscape 参数在 tebox 模式被忽略：方向由元数据/流分辨率决定，不由参数决定
// （main.go 的 tebox 分支固定 Rotated=false 起步）；用户可通过侧边栏「旋转"
// 按钮强制覆盖方向（teboxUserRotOverride，见 ToggleRotate）。

// teboxOrientationMu 串行化方向翻转：codec=48 回调（teboxcast 读循环 goroutine）
// 与分辨率兜底（decodeLoop goroutine）两路并发入口，CAS 保证翻转原子。
var teboxOrientationMu atomic.Bool

// tebox userOverride 三态（App.teboxUserRotOverride 取值）。
const (
	teboxRotOverrideNone      int32 = 0 // 无覆盖（零值）：走自动信号（元数据优先/宽高比兜底）
	teboxRotOverridePortrait  int32 = 1 // 强制竖屏显示（Rotated=false + rotPortrait=false）
	teboxRotOverrideLandscape int32 = 2 // 强制横屏显示（Rotated=true + 按帧形态决定 portrait）
)

// teboxOrientationFor 纯方向判定（宽高比兜底路径）：给定解码分辨率与当前状态，
// 返回新 Rotated 值。宽>高→true（横屏流走 V3 旋转管线）；宽<高→false；
// 宽==高→保持 current（正方形流无方向语义，翻转会抖动）。返回 changed 表示
// 状态需要更新。
func teboxOrientationFor(w, h int32, current bool) (rotated, changed bool) {
	switch {
	case w > h:
		return true, !current
	case w < h:
		return false, current
	default: // w == h
		return current, false
	}
}

// ApplyTeboxOrientation tebox 方向自适应入口（分辨率兜底路径）。
// 未收到过旋转元数据时按解码分辨率宽高比判定；一旦收到过元数据（onceRotated
// 置位）分辨率信号永久失效（只信元数据）。返回是否发生翻转（供日志）。
//
// 调用点：decodeLoop 每个有效解码帧（SendFrame 之前）——分辨率中途切换
// （竖↔横）时下一帧立即生效。不用 SPS 预判（SPS 只给编码分辨率，与解码输出
// 可能有裁剪差异，且需引入完整 SPS parser；首帧只晚几十 ms）。
func (a *App) ApplyTeboxOrientation(w, h int32) bool {
	if a.CastMode != CastModeTebox {
		return false
	}
	if w <= 0 || h <= 0 {
		return false
	}
	if a.teboxRotMeta.Load() {
		return false // 元数据形态：分辨率兜底永久失效
	}
	// 单调用方（decodeLoop），CAS 防御与元数据路径并发。
	if !teboxOrientationMu.CompareAndSwap(false, true) {
		return false
	}
	defer teboxOrientationMu.Store(false)

	autoRot, _ := teboxOrientationFor(w, h, a.teboxAutoRotated.Load())
	// 自动信号照常记录（解除用户覆盖时按此恢复），但只在无覆盖时落地渲染。
	a.teboxAutoRotated.Store(autoRot)
	a.teboxAutoPortrait.Store(false)
	if a.teboxUserRotOverride.Load() != teboxRotOverrideNone {
		return false // 用户覆盖生效中：自动信号不落地
	}
	cur := a.Rotated.Load()
	next, changed := teboxOrientationFor(w, h, cur)
	if !changed {
		return false
	}
	a.applyTeboxRotated(next, false, "aspect")
	return true
}

// SetTeboxRotation 旋转元数据入口（codec=48 回调路径）。
// q 四分之一圈数（0..3）。q90/q270 → Rotated=true；q0 → false；q180 → 保持
// 当前值并告警。首次收到元数据置 teboxRotMeta（此后分辨率兜底永久失效），
// 结论记入自动态（teboxAutoRotated/teboxAutoPortrait），无用户覆盖时落地渲染。
//
// 调用点：teboxcast 读循环 goroutine（tebox_source.go 桥接），与 decodeLoop
// 的分辨率兜底并发，CAS 串行化。
func (a *App) SetTeboxRotation(q int) {
	if a.CastMode != CastModeTebox {
		return
	}
	// 首次置位：此后分辨率宽高比兜底永久失效（元数据优先）。
	a.teboxRotMeta.Store(true)
	if !teboxOrientationMu.CompareAndSwap(false, true) {
		return
	}
	defer teboxOrientationMu.Store(false)

	cur := a.Rotated.Load()
	switch q {
	case 1, 3: // 90°/270°：横屏显示（参考实现 rot 90/270 都是宽高互换显示）。
		// 旧形态（QEMU 预旋转）下流分辨率此时已变横屏 → Rotated=true，
		// rotPortrait=false：横帧按 V3 惯例旋转，竖帧正立。
		// 新形态（codec=48 元数据，帧恒竖屏）→ Rotated=true + rotPortrait=true：
		// 竖帧旋转为横屏显示（参考实现 rot=90/270 的「竖帧转正」）。
		a.teboxAutoRotated.Store(true)
		a.teboxAutoPortrait.Store(true)
		a.applyTeboxRotatedIfNoOverride(true, true, "meta")
	case 0: // 0°：竖屏正立。
		a.teboxAutoRotated.Store(false)
		a.teboxAutoPortrait.Store(false)
		a.applyTeboxRotatedIfNoOverride(false, false, "meta")
	case 2: // 180°：布尔管线无法正确显示（上下颠倒、映射镜像），保持当前态
		logf("[tebox] rotation 180° received: bool rotation pipeline cannot render "+
			"upside-down correctly; keeping rotated=%v (expect inverted picture + "+
			"mirrored touch until next 0/90 meta)\n", cur)
	default:
		logf("[tebox] unexpected rotation quadrant %d, ignored\n", q)
	}
}

// applyTeboxRotatedIfNoOverride 自动信号的落地门：用户覆盖生效中不落地
// （方向由 override 决定，自动结论已记入 teboxAutoRotated/teboxAutoPortrait）。
func (a *App) applyTeboxRotatedIfNoOverride(next, portrait bool, source string) {
	if a.teboxUserRotOverride.Load() != teboxRotOverrideNone {
		logf("[tebox] orientation (%s) suppressed by user override=%d\n", source, a.teboxUserRotOverride.Load())
		return
	}
	a.applyTeboxRotated(next, portrait, source)
}

// applyTeboxRotated 落地旋转态（CAS 已持有）：rotated=是否按横帧转正显示
// （V3 布尔语义，驱动 setRendererRotation）；portrait=tebox 元数据形态的竖帧
// 转正（仅 tebox 分支出现；驱动渲染器 SetRotationPortrait，C 侧三态守卫）。
// 同值幂等。source 仅用于日志（"meta"=元数据，"aspect"=宽高比兜底）。
func (a *App) applyTeboxRotated(next, portrait bool, source string) {
	a.setRendererRotation(next)
	a.setRendererRotationPortrait(portrait)
	// 强制覆盖生效中画面拉伸填满窗口（2026-11-12 用户需求：强制旋转不该有
	// 大黑边）；解除覆盖恢复阈值 letterbox（含 ≤10% 受限填满）。setRendererForceFill
	// 内部幂等（同值不重算）。CAS 已持有，与 teboxToggleRotOverride 互斥。
	a.setRendererForceFill(a.teboxUserRotOverride.Load() != teboxRotOverrideNone)
	if a.Rotated.Swap(next) == next {
		return
	}
	logf("[tebox] orientation (%s): rotated=%v portrait=%v\n", source, next, portrait)
}
