// device_state_reporter.go — 事件推送（eventws）的在线性判定与 SDK 过期即时恢复。
//
// 从 setup.go 的内嵌闭包拆出（2026-09-08，CLAUDE.md 行数指标 + 可测试性）：
// setup.go 只留装配接线（NewDeviceStateReporter + 三个 Set* 注入），实现收敛于此，
// 原闭包局部状态（复核记忆 wsProbeOK / emit 防抖）字段化，测试经函数注入解耦
// devicedetail/screenshot 等具体服务。
package devicesvc

import (
	"net"
	"sync"
	"time"

	"github.com/moyunteng/myt/internal/config"
	"github.com/moyunteng/myt/internal/device/devicedetail"
	"github.com/moyunteng/myt/internal/eventws"
	"github.com/moyunteng/myt/internal/util"
	"github.com/moyunteng/myt/services/containerdomain"
)

// probeMemoryInterval 复核成功记忆时长：老 SDK 设备（WS 404 但 HTTP 可达）的
// 在线确认节流——404 每轮退避（1~10s）都上报离线，探测分支若不记忆会秒级
// HTTP 轰炸设备；记忆期内重复上报直接忽略（也不重复写状态）。
const probeMemoryInterval = 60 * time.Second

// probeBackoffSteps 死设备探测退避阶梯：连续复核失败 N 次（从 2 起）后，
// skipUntil 按 step[N-2] 顺延。设备恢复在线（WS 上报在线/探测成功）或被删除
// 时清零记忆。250 台死设备 × 30s 兜底 ≈ 8.3 req/s 的洪峰，经退避封顶 10min
// 后收敛到 ≈ 0.42 req/s（每设备首 2 次仍即时探测，保证短时闪断不被误压）。
var probeBackoffSteps = []time.Duration{30 * time.Second, time.Minute, 2 * time.Minute, 5 * time.Minute, 10 * time.Minute}

// probeFailState 探测失败记忆（按设备 ID）。
// count 与 dialFailCount 分开计数（2026-12 review fix）：querySync 不可达（8s
// HTTP 超时）与 dial 失败（1s TCP 探活）是两条失败链，混用会让「第 1 轮
// querySync 失败 + 第 2 轮 dial 失败」提前凑满 dial 迟滞阈值——单次 dial 失败
// 即写离线，违背「短闪断不误标」。skipUntil 退避到期两条链共享（退避语义一致）。
type probeFailState struct {
	count         int
	dialFailCount int
	skipUntil     time.Time
}

// deviceStateReporter eventws 状态上报的消费端（setup 装配后注入 eventwsSvc）。
type deviceStateReporter struct {
	cm            *config.Manager
	containers    containerdomain.ContainerMutationStore
	dd            *devicedetail.Service
	emit          EmitFn // 事件推送（setup 注入，原 sdkApiSvc.emitEvent）
	screenshotSvc *ScreenshotServiceWrapper

	// 函数注入面（默认真实现，测试替换）——serviceRegistry 装配后由 setup 注入。
	querySync   func(deviceID, ip string) int   // 探测（devicedetail.QueryDeviceSync：0=在线 1=认证 2=不可达）
	queryOnce   func(deviceID, ip string)       // 上线详情拉取（devicedetail.QueryDevice）
	invalidate  func(keyPrefix string) []string // 截图缓存失效（screenshot.InvalidateDevice，返回被清 key）
	trigger     func()                          // 截图立即刷新（screenshot.TriggerNow）
	dial        func(ip string) bool            // 轻量探活（2c TCP dial，测试替换）
	refreshCont func(deviceID, ip string)       // 容器列表补拉（androidlist.QueryDevice：老 SDK 翻在线重建容器，见 probeOffline case 0）

	wsProbeOK sync.Map // deviceID → time.Time（上次 HTTP 复核成功时间）
	// wsProbeFailMu/wsProbeFail 探测失败记忆（1a：死设备指数退避，锁内访问）。
	// 语义：连续复核「不可达」次数 + 下次允许探测的最早时间；成功/在线/删除清零。
	wsProbeFailMu sync.Mutex
	wsProbeFail   map[string]probeFailState
	emitMu        struct { // devicelist:updated 广播防抖：批量翻在线时合并成一条
		sync.Mutex
		pending bool
	}
}

// NewDeviceStateReporter 构造（依赖注入后由 setup 接线）。
func NewDeviceStateReporter(cm *config.Manager, dd *devicedetail.Service,
	emit EmitFn, screenshotSvc *ScreenshotServiceWrapper) *deviceStateReporter {
	r := &deviceStateReporter{
		cm:            cm,
		dd:            dd,
		emit:          emit,
		screenshotSvc: screenshotSvc,
		wsProbeFail:   make(map[string]probeFailState),
	}
	r.querySync = dd.QueryDeviceSync
	r.queryOnce = dd.QueryDevice
	r.invalidate = screenshotSvc.InvalidateDevice
	r.trigger = screenshotSvc.TriggerNow
	r.dial = dialDevice
	return r
}

// SetContainerRefresher 注入容器列表补拉回调（androidlist.QueryDevice）。
// 老 SDK 设备离线时容器缓存已被清空（RemoveAndroidsByDevice）、WS 无 snapshot
// 可用（404），HTTP 复核翻在线后必须主动补拉一次，否则容器列表/截图目标集
// 一直为空，用户看到设备在线但云机全空、截图全「加载中」，直到手动刷新。
// setup.go 装配处闭包 al（androidlist.Service）；nil 时跳过（测试/未注入）。
func (r *deviceStateReporter) SetContainerRefresher(fn func(deviceID, ip string)) {
	r.refreshCont = fn
}

// Handle StateReporter 主体（eventwsSvc.SetStateReporter 注入）。
// 在线性判定（替代 httpbeat）：WS 心跳即存活信号——snapshot 在流=在线、
// 401=认证失败；判离线（拨号失败/90s 无帧/断连/404）前先 HTTP 探测复核：
// 老 SDK（<208，WS 404）设备 WS 连不上但 HTTP API 仍可达，在线性以 API
// 可达为准（2026-09-08 用户决策），不误标离线。
func (r *deviceStateReporter) Handle(deviceID string, state int) {
	cm, dev := r.cm, r.cm.GetDevice(deviceID)
	// v4 模式守卫：V4 的在线性只由 v4ws 连接状态决定（见 v4_state_reporter.go）。
	// V3 eventws 对 V4 设备（只监听 8088）拨 8000 必然失败，若让它把状态刷成离线，
	// 就会出现「设备离线但投屏正常」——这里直接丢弃 V3 通道的 V4 上报。
	if cm.GetDeployMode() == "v4" {
		return
	}
	if dev == nil {
		// 跨模式残余上报（切模式后旧连接的迟到离线上报）：不写不 emit——
		// UpdateDeviceFields 对不存在设备本就 no-op，但 emit 会把（可能为空的）
		// 当前列表推给前端：切 public 后这条空列表事件会提前解除前端加载态并
		// 清空已渲染列表。真实数据由新模式首轮发现负责。
		return
	}
	// 认证失败（State=2）不被离线上报（state=1）覆盖；
	// 但若 eventws 已握手成功并收到 snapshot（state=0），说明设备 8000 鉴权已实际通过，
	// 必须允许从 State=2 自动自愈恢复在线，避免偶发误标后永远锁死在「待认证」。
	if dev.State == 2 && state == 1 {
		return // 离线探活不覆盖认证态（沿用 httpbeat 语义）
	}
	if state == 1 && dev != nil && dev.IP != "" && cm.GetDeployMode() == "local" {
		// 死设备退避（1a）：退避期内不探测、不抢 HTTP 槽——skipUntil 未到期
		// 直接 return。离线清理（容器/截图缓存）在首次失败时已执行过，跳过无副作用。
		if !r.probeAllowed(deviceID) {
			return
		}
		ip := dev.IP
		startMode := cm.GetDeployMode()
		util.GoSafe(func() { r.probeOffline(deviceID, ip, startMode) })
		return
	}
	if state == 0 {
		r.wsProbeOK.Delete(deviceID)         // WS 连上（设备升级了）：清复核记忆
		r.clearProbeFail(deviceID)           // 设备回来了：清失败退避记忆（1a）
		r.setSdkUnreachable(deviceID, false) // WS 恢复：清 SDK 不可达警示（2026-12）
	}
	// 状态变化守卫（公网离线风暴）：public 设备（IP 空）走不到 HTTP 复核分支，
	// 30s 兜底 + Sync 重置会让离线上报每轮强制转发——无条件 emit 会让 K 台离线
	// 公网设备随自动轮询每轮 K 条全量 devicelist:updated。状态真没变就不写不广播。
	if dev.State != state {
		r.cm.UpdateDeviceFields(deviceID, "", "", "", "", state)
		r.emit("devicelist:updated", r.cm.GetDeviceList())
	}
	if state == 0 {
		// 设备（重新）在线：拉一次设备详情（30s 轮询之外加速）；容器列表由 snapshot 覆盖
		if dev := r.cm.GetDevice(deviceID); dev != nil && dev.IP != "" {
			util.GoSafe(func() { r.queryOnce(deviceID, dev.IP) })
		}
		r.trigger()
		return
	}
	// 离线（state=1）：清该设备容器缓存 + 截图缓存（2026-09-05 用户决策，方案B）。
	// 不做 wasOnline（翻转前在线）判定——启动加载的缓存设备默认 State=1，但
	// reporter 由 manager 两级去重保护，每次触发都是「确认离线」信号；启动时对
	// 已离线设备的首次上报同样触发，磁盘加载的残留容器缓存必须清掉（否则
	// 离线设备显示僵尸云机）。恢复在线由 snapshot 整体覆盖重建。
	// 截图 key 前缀：local 用设备 IP，public（IP 空）用 device_id。
	if state == 1 {
		if r.containerStore().RemoveAndroidsByDevice(deviceID) > 0 {
			r.notifyContainers()
		}
		if dev != nil {
			keyPrefix := dev.IP
			if keyPrefix == "" {
				keyPrefix = deviceID // public：容器列表与截图 key 前缀同为 device_id
			}
			// wrapper.InvalidateDevice 内部对被清 key 逐个推 screenshot:invalidated
			// （前端删版本号+清缓存 → 卡片回「加载中」，不再挂着版本静止的旧图）
			r.invalidate(keyPrefix)
		}
	}
}

// probeAllowed 该设备当前是否允许发起 HTTP 复核（1a 死设备退避）。
// skipUntil 未到期 = false；无失败记忆 = true。
func (r *deviceStateReporter) probeAllowed(deviceID string) bool {
	r.wsProbeFailMu.Lock()
	defer r.wsProbeFailMu.Unlock()
	st, ok := r.wsProbeFail[deviceID]
	return !ok || time.Now().After(st.skipUntil)
}

// recordProbeFail 记一次复核失败并计算下次退避到期时间：
// 第 1 次失败不退避（下一轮 30s 兜底立刻复核），第 2 次起按阶梯翻倍，10min 封顶。
func (r *deviceStateReporter) recordProbeFail(deviceID string) {
	r.wsProbeFailMu.Lock()
	defer r.wsProbeFailMu.Unlock()
	st := r.wsProbeFail[deviceID]
	st.count++
	st.dialFailCount = 0 // 本轮 dial 已通过才走到 querySync：dial 失败连击断链
	if st.count >= 2 {
		shift := st.count - 2
		if shift > len(probeBackoffSteps)-1 {
			shift = len(probeBackoffSteps) - 1
		}
		st.skipUntil = time.Now().Add(probeBackoffSteps[shift])
	}
	r.wsProbeFail[deviceID] = st
}

// recordDialFail 记一次 dial 探活失败（dial 失败迟滞计数，独立于 querySync 的
// count——见 probeFailState 注释）。退避推进与 recordProbeFail 同阶梯。
func (r *deviceStateReporter) recordDialFail(deviceID string) {
	r.wsProbeFailMu.Lock()
	defer r.wsProbeFailMu.Unlock()
	st := r.wsProbeFail[deviceID]
	st.dialFailCount++
	if st.dialFailCount >= 2 {
		shift := st.dialFailCount - 2
		if shift > len(probeBackoffSteps)-1 {
			shift = len(probeBackoffSteps) - 1
		}
		st.skipUntil = time.Now().Add(probeBackoffSteps[shift])
	}
	r.wsProbeFail[deviceID] = st
}

// clearProbeFail 清除失败退避记忆（设备恢复在线 / 复核成功 / 设备删除）。
func (r *deviceStateReporter) clearProbeFail(deviceID string) {
	r.wsProbeFailMu.Lock()
	delete(r.wsProbeFail, deviceID)
	r.wsProbeFailMu.Unlock()
}

// probeOffline 离线上报的 HTTP 复核（异步执行）。
// 可达=老 SDK 设备：写在线（State=0）——HTTP 可达即在线（8000 端口正常，
// 只是没有 WS 协议；启动加载的缓存 State=1 若不显式写回在线，会永远显示
// 离线）+ 记忆复核结果；不可达=真离线，走原离线清理（容器缓存/截图失效）。
// startMode 为发起时的部署模式：探测期间模式已切换则丢弃本轮结果（跨模式
// 数据污染，见 dial/querySync 分支的 stale 复查）。
func (r *deviceStateReporter) probeOffline(deviceID, ip string, startMode string) {
	if t, ok := r.wsProbeOK.Load(deviceID); ok && time.Since(t.(time.Time)) < probeMemoryInterval {
		return // 记忆期内已确认在线（老 SDK）：不重复探测，也不重复写状态
	}
	// 轻量探活前置（2c）：先 TCP dial :8000（1s 超时）。死设备成本 8s HTTP 超时
	// → 1s dial 失败；dial 不通直接计失败（退避照旧推进），dial 通才发 HTTP 复核。
	// 注意：dial 通 ≠ HTTP 可达（端口开着但 HTTP 挂了），仍需 querySync 判定。
	if !r.dial(ip) {
		r.wsProbeOK.Delete(deviceID)
		// dial 失败迟滞（2026-12 fix）：「主机活着 + 8000 关闭」时设备真实在线
		// （SSH 可登录），state 停留旧在线值会悬挂（原实现直接 return）。连续 2 次
		// （对齐 v2 心跳 offlineThreshold）即写离线；单次只记退避（短闪断不误标）。
		// 计数独立于 querySync 的 count（2026-12 review fix，见 probeFailState
		// 注释）：避免 querySync 失败残留计数凑满 dial 迟滞（单次 dial 失败即写离线）。
		r.recordDialFail(deviceID)
		if r.dialFailCount(deviceID) >= dialOfflineThreshold {
			r.markProbeOffline(deviceID, ip, startMode)
		}
		return
	}
	// 写入/广播前的模式守卫：探测（8s 超时 × 网络）期间模式已切换则丢弃
	stale := func() bool { return r.cm.GetDeployMode() != startMode }
	switch r.querySync(deviceID, ip) {
	case 0: // HTTP 可达：设备在线（老 SDK 无 WS），写在线 + 记忆
		r.wsProbeOK.Store(deviceID, time.Now())
		r.clearProbeFail(deviceID)           // 复核成功：清死设备退避记忆（1a）
		r.setSdkUnreachable(deviceID, false) // HTTP 可达即恢复：清警示
		if stale() {
			return
		}
		if d := r.cm.GetDevice(deviceID); d != nil && d.State != 0 {
			wasOffline := d.State == 1
			r.cm.UpdateDeviceFields(deviceID, "", "", "", "", 0)
			r.emit("devicelist:updated", r.cm.GetDeviceList())
			// 离线→在线翻转：离线时容器缓存已清空（老 SDK 无 WS snapshot 可用），
			// 必须补拉一次容器列表，否则截图目标集为空、1s 轮询空转（对齐 WS 路径
			// Handle state==0 的 queryOnce+trigger）。仅翻转时触发：老 SDK 每次复核
			// 成功都进这里，60s 记忆节流挡不住 30s 兜底转发的重复探测，不能每次都查。
			if wasOffline && r.refreshCont != nil {
				util.GoSafe(func() {
					r.refreshCont(deviceID, ip)
					r.trigger()
				})
			}
		}
	case 1: // 认证失败：fetchSingle 已写 state=2，补推前端
		r.clearProbeFail(deviceID)           // 401 = HTTP 可达，是活设备：清退避记忆（1a）
		r.setSdkUnreachable(deviceID, false) // HTTP 可达（401 也是通）：清警示
		if stale() {
			return
		}
		r.emit("devicelist:updated", r.cm.GetDeviceList())
	default: // 真不可达：离线 + 清理
		r.wsProbeOK.Delete(deviceID)
		r.recordProbeFail(deviceID) // 记失败 + 推进退避（1a：死设备不再每 30s 轰炸）
		r.markProbeOffline(deviceID, ip, startMode)
	}
}

// dialOfflineThreshold dial 失败判离线的迟滞阈值：对齐 v2 心跳 offlineThreshold。
// 计数为独立的 probeFailState.dialFailCount（见 probeOffline dial 分支注释）。
const dialOfflineThreshold = 2

// dialFailCount 该设备当前连续 dial 失败计数（无记忆 = 0）。
func (r *deviceStateReporter) dialFailCount(deviceID string) int {
	r.wsProbeFailMu.Lock()
	defer r.wsProbeFailMu.Unlock()
	return r.wsProbeFail[deviceID].dialFailCount
}

// markProbeOffline 复核判死（querySync 不可达 / dial 连续失败达标）后的离线落定：
// 清理（容器/截图缓存）+ 写离线 + 广播。清理幂等便宜，不受状态守卫限制（启动
// 加载的设备默认 State=1，守卫会把清理想进去）；清理按键前缀隔离于模式，不参与
// stale 复查；状态写入必须复查（探测期间可能已切换模式，见 probeOffline 注释）。
func (r *deviceStateReporter) markProbeOffline(deviceID, ip, startMode string) {
	// 必须先校验部署模式再清理容器/截图缓存，防止切出 local（如 local→public 同 deviceID 或 local→v2/v4 同 IP）误清目标模式数据
	if r.cm.GetDeployMode() != startMode {
		return
	}
	r.setSdkUnreachable(deviceID, true) // 复核失败：记警示，恢复（复核成功/WS 上线）即清
	if r.containerStore().RemoveAndroidsByDevice(deviceID) > 0 {
		r.notifyContainers()
	}
	r.invalidate(ip) // wrapper 内部对被清 key 推 screenshot:invalidated（前端清图回加载态）
	if d := r.cm.GetDevice(deviceID); d != nil && d.State != 1 && d.State != 2 {
		r.cm.UpdateDeviceFields(deviceID, "", "", "", "", 1)
		r.emit("devicelist:updated", r.cm.GetDeviceList())
	}
}

// setSdkUnreachable 更新设备的 SDK 不可达警示（config 设备缓存，脏标记落档）。
// 值变化才补推列表事件（state 不变的场景警示翻转没有其他广播通道）；v2 的
// SDK 状态由 super_sdk_ready 承载，本字段仅 local 复核链维护。
func (r *deviceStateReporter) setSdkUnreachable(deviceID string, unreachable bool) {
	if r.cm.GetDeployMode() != "local" {
		return
	}
	if !r.cm.UpdateDeviceSdkUnreachableChecked(deviceID, unreachable) {
		return
	}
	r.emit("devicelist:updated", r.cm.GetDeviceList())
}

// OnSdkExpired 「SDK 过期设备 HTTP 可达」即时恢复钩子（sdkApiSvc.SetOnSdkExpired 注入）。
// 版本查询成功且 < 208（老 SDK，无 WS 端点）——离线中的这类设备立即写回在线，
// 不等离线兜底转发（30s）。场景：SDK 回退/降级重启期间首次探测失败写离线，
// 设备起来后用户进列表查到版本 204，过期判定即证据——立刻翻橙。
// 版本达标（≥208）设备不触发（notifySdkExpired 侧已过滤）：其在线性由
// WS/探测链路自管。写状态幂等（State 守卫），认证态(2)不碰。
// emit 经 100ms 防抖合并：进列表页会批量查询多台离线老 SDK 设备，每台一条
// 全量广播会连发（事件风暴）——窗口内合并成一条（全量快照语义，安全）。
func (r *deviceStateReporter) OnSdkExpired(deviceID, deviceIP string) {
	if r.cm.GetDeployMode() != "local" {
		return
	}
	if d := r.cm.GetDevice(deviceID); d != nil && d.State == 1 {
		r.wsProbeOK.Store(deviceID, time.Now()) // 复核成功记忆：兜底转发不再重复探测
		r.clearProbeFail(deviceID)              // HTTP 可达 = 活设备：清死设备退避记忆（1a）
		r.setSdkUnreachable(deviceID, false)    // HTTP 可达即恢复：清警示
		r.cm.UpdateDeviceFields(deviceID, "", "", "", "", 0)
		// 离线→在线翻转：同步补拉容器列表并触发截图刷新，避免抢在 probeOffline 前写在线后老 SDK 容器永久空白
		if r.refreshCont != nil && deviceIP != "" {
			r.refreshCont(deviceID, deviceIP)
		}
		if r.trigger != nil {
			r.trigger()
		}
		r.emitMu.Lock()
		if !r.emitMu.pending {
			r.emitMu.pending = true
			time.AfterFunc(100*time.Millisecond, func() {
				r.emitMu.Lock()
				r.emitMu.pending = false
				r.emitMu.Unlock()
				if r.cm.GetDeployMode() != "local" {
					return
				}
				r.emit("devicelist:updated", r.cm.GetDeviceList())
			})
		}
		r.emitMu.Unlock()
	}
}

// ForgetProbeState 设备删除：清探测失败退避记忆（1a，防 map 无界增长）。
func (r *deviceStateReporter) ForgetProbeState(deviceID string) {
	r.clearProbeFail(deviceID)
}

// probeDialTimeout 轻量探活超时（2c）
const probeDialTimeout = 1 * time.Second

// dialDevice 轻量探活（2c）：TCP dial 设备 8000 端口，独立短连接（纯端口
// 连通性检查，不经共享 Transport），用完即关。
func dialDevice(ip string) bool {
	if ip == "" {
		return false
	}
	conn, err := net.DialTimeout("tcp", net.JoinHostPort(ip, "8000"), probeDialTimeout)
	if err != nil {
		return false
	}
	_ = conn.Close()
	return true
}

// OnHello hello 帧：身份字段落详情缓存 + SDK 版本实时推送前端。
// 设备重启（升级/回退）必经 WS 重连 hello——「版本变了」最权威的失效信号
// （升级完成后前端版本缓存若停留旧值，橙点/徽章不会自动消失；老 SDK 设备
// 无 hello，靠 HTTP 版本查询兜底，两源互补）。专用频道（不进
// devicelist:updated——列表事件铁律），仅 useSdkVersions 订阅，幂等合并。
func (r *deviceStateReporter) OnHello(deviceID string, h *eventws.HelloFrame) {
	r.dd.HandleHello(deviceID, h)
	if v := h.SDKVersionNum(); v > 0 {
		r.emit("sdkversion:updated", map[string]any{"deviceId": deviceID, "version": v})
	}
}

// containerStore/notifyContainers：容器域访问兜底（生产注入 *ContainerDomains，
// 测试未装配时回退 shared config.Manager）。
func (r *deviceStateReporter) containerStore() containerdomain.ContainerMutationStore {
	if r.containers != nil {
		return r.containers
	}
	return r.cm
}
func (r *deviceStateReporter) notifyContainers() {
	if domains, ok := r.containers.(*containerdomain.ContainerDomains); ok {
		domains.NotifyUpdated()
		return
	}
	if r.emit != nil {
		r.emit("androidlist:updated", r.cm.GetAndroidList())
	}
}

// 装配注入（setup.go 用；字段 unexported 保持行为测试只经构造器）。
func (r *deviceStateReporter) SetContainers(cs containerdomain.ContainerMutationStore) {
	r.containers = cs
}
func (r *deviceStateReporter) SetInvalidateFn(fn func(ipPrefix string) []string) { r.invalidate = fn } // 截图失效回调
func (r *deviceStateReporter) SetTriggerFn(fn func())                            { r.trigger = fn }    // 立即抓图回调
