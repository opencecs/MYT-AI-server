package devicesvc

// device_state_reporter_test.go — StateReporter 拆分后的行为回归测试。
// 原实现是 setup.go 内嵌闭包（局部状态，不可测）：记忆节流/过期钩子守卫/
// 状态守卫此前零覆盖，拆分字段化 + 函数注入后解锁。

import (
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/moyunteng/myt/internal/config"
)

// newTestReporter 测试构造：注入假探测/截图/emit，cm 用临时目录。
func newTestReporter(t *testing.T) (*deviceStateReporter, *config.Manager, *probeRecorder) {
	t.Helper()
	cm := config.NewManager(t.TempDir())
	if err := cm.InitDirs(); err != nil {
		t.Fatalf("InitDirs: %v", err)
	}
	rec := &probeRecorder{}
	r := &deviceStateReporter{
		cm:            cm,
		emit:          func(string, any) {}, // 事件 no-op
		screenshotSvc: nil,
		wsProbeFail:   make(map[string]probeFailState),
	}
	// 函数注入面（devicedetail/screenshot 不引入，纯行为测试）
	r.querySync = rec.querySync
	r.queryOnce = rec.queryOnce
	r.invalidate = rec.invalidate
	r.trigger = rec.trigger
	r.refreshCont = rec.refreshCont
	r.dial = func(string) bool { return true } // 测试不做真 dial
	return r, cm, rec
}

// probeRecorder 探测/清理调用的记录器。
type probeRecorder struct {
	mu           sync.Mutex
	probeCalls   int
	dialCalls    int
	queryCalls   int
	invalidated  []string
	triggers     int
	refreshCalls int
	result       int // querySync 返回值：0=在线 1=认证 2=不可达
	dialOK       bool
}

func (p *probeRecorder) querySync(deviceID, ip string) int {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.probeCalls++
	return p.result
}

// dialProbe 计数的探活假实现（dial 失败路径不发 HTTP，等待依据用 dialCalls）。
func (p *probeRecorder) dialProbe(string) bool {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.dialCalls++
	return p.dialOK
}

func (p *probeRecorder) dials() int { p.mu.Lock(); defer p.mu.Unlock(); return p.dialCalls }
func (p *probeRecorder) queryOnce(deviceID, ip string) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.queryCalls++
}
func (p *probeRecorder) invalidate(keyPrefix string) []string {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.invalidated = append(p.invalidated, keyPrefix)
	return []string{keyPrefix + "_1"}
}
func (p *probeRecorder) trigger() {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.triggers++
}
func (p *probeRecorder) refreshCont(deviceID, ip string) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.refreshCalls++
}

func (p *probeRecorder) probes() int { p.mu.Lock(); defer p.mu.Unlock(); return p.probeCalls }

// addDevice 建设备并等待异步探测落定（Handle 的探测在 goroutine 里）。
func waitProbes(t *testing.T, rec *probeRecorder, want int) {
	t.Helper()
	deadline := probeLoop(50, func() bool { return rec.probes() >= want })
	if !deadline {
		t.Fatalf("探测次数不足：期望 %d，实际 %d", want, rec.probes())
	}
}

func probeLoop(intervalMs int, cond func() bool) bool {
	for i := 0; i < 200; i++ {
		if cond() {
			return true
		}
		sleepMs(intervalMs)
	}
	return cond()
}

// TestProbeMemoryThrottle 回归：复核成功记忆 60s——记忆期内重复离线上报
// 不再探测（防 404 退避循环秒级 HTTP 轰炸设备）。
func TestProbeMemoryThrottle(t *testing.T) {
	r, cm, rec := newTestReporter(t)
	cm.SetDeviceList([]config.DeviceCache{{DeviceID: "d1", IP: "10.0.0.1", State: 0}})
	rec.result = 0 // 探测成功（老 SDK 在线）

	r.Handle("d1", 1) // WS 判离线 → 探测
	waitProbes(t, rec, 1)
	if got := cm.GetDevice("d1").State; got != 0 {
		t.Fatalf("探测成功应写在线：state=%d", got)
	}
	// 记忆期内的重复离线上报：不重复探测（probeCalls 不增长）
	for i := 0; i < 3; i++ {
		r.Handle("d1", 1)
	}
	if got := rec.probes(); got != 1 {
		t.Fatalf("记忆期内重复上报不应重复探测：probes=%d（期望恒 1）", got)
	}
}

// TestProbeUnreachableWritesOffline 回归：探测不可达写离线 + 清理；
// 重复上报（30s 兜底转发）不再重复写状态（守卫）。
func TestProbeUnreachableWritesOffline(t *testing.T) {
	r, cm, rec := newTestReporter(t)
	cm.SetDeviceList([]config.DeviceCache{{DeviceID: "d1", IP: "10.0.0.1", State: 1}})
	rec.result = 2 // 不可达

	r.Handle("d1", 1)
	waitProbes(t, rec, 1)
	if got := cm.GetDevice("d1").State; got != 1 {
		t.Fatalf("探测失败应维持离线：state=%d", got)
	}
	if len(rec.invalidated) == 0 {
		t.Fatalf("探测失败应失效截图缓存")
	}
}

// TestOnlineReportSkipsProbe 回归：在线上报（state=0）不走探测分支，
// 且清记忆（设备升级出 WS 端点后恢复 WS 链路）。
func TestOnlineReportSkipsProbe(t *testing.T) {
	r, cm, rec := newTestReporter(t)
	cm.SetDeviceList([]config.DeviceCache{{DeviceID: "d1", IP: "10.0.0.1", State: 1}})

	r.Handle("d1", 0)
	if got := rec.probes(); got != 0 {
		t.Fatalf("在线上报不应触发探测：probes=%d", got)
	}
	if got := cm.GetDevice("d1").State; got != 0 {
		t.Fatalf("在线上报应写在线：state=%d", got)
	}
	if rec.triggers == 0 {
		t.Fatalf("在线上报应触发截图刷新")
	}
}

// TestAuthStateNotOverwritten 回归：认证态(2)设备非 2 上报被忽略
// （认证链路独占管理，探活不覆盖）。
func TestAuthStateNotOverwritten(t *testing.T) {
	r, cm, rec := newTestReporter(t)
	cm.SetDeviceList([]config.DeviceCache{{DeviceID: "d1", IP: "10.0.0.1", State: 2}})

	r.Handle("d1", 1) // 离线上报打在认证态设备上
	if got := cm.GetDevice("d1").State; got != 2 {
		t.Fatalf("认证态不应被探活覆盖：state=%d", got)
	}
	if got := rec.probes(); got != 0 {
		t.Fatalf("认证态设备不应触发探测：probes=%d", got)
	}
}

// TestAuthStateHealsOnWSOnline 回归：State=2 设备当 eventws 握手成功并收到 snapshot（state=0）
// 时，说明 8000 鉴权已实际通过，必须自动恢复在线（避免偶发误标后永远锁死在待认证）。
func TestAuthStateHealsOnWSOnline(t *testing.T) {
	r, cm, rec := newTestReporter(t)
	cm.SetDeviceList([]config.DeviceCache{{DeviceID: "pub1", IP: "", State: 2}})

	r.Handle("pub1", 0)
	if got := cm.GetDevice("pub1").State; got != 0 {
		t.Fatalf("WS 握手成功上报 state=0 应自愈 State=2 → 0，实际 state=%d", got)
	}
	if rec.triggers == 0 {
		t.Fatalf("自愈恢复在线后应触发截图刷新")
	}
}

// TestOnSdkExpiredImmediateRecovery 回归：过期钩子（版本查询成功+<208）
// 立即写在线——不等 30s 兜底（用户报障「查到 204 应立刻变」）。
func TestOnSdkExpiredImmediateRecovery(t *testing.T) {
	r, cm, _ := newTestReporter(t)
	cm.SetDeviceList([]config.DeviceCache{{DeviceID: "d1", IP: "10.0.0.1", State: 1}})

	r.OnSdkExpired("d1", "10.0.0.1")
	if got := cm.GetDevice("d1").State; got != 0 {
		t.Fatalf("过期钩子应立即写在线：state=%d", got)
	}
	// 幂等：State 已 0，再触发不产生变化（守卫跳过）
	r.OnSdkExpired("d1", "10.0.0.1")
	if got := cm.GetDevice("d1").State; got != 0 {
		t.Fatalf("重复触发应幂等：state=%d", got)
	}
}

// TestOnSdkExpiredSkipsAuthState 回归：认证态设备不碰过期钩子。
func TestOnSdkExpiredSkipsAuthState(t *testing.T) {
	r, cm, _ := newTestReporter(t)
	cm.SetDeviceList([]config.DeviceCache{{DeviceID: "d1", IP: "10.0.0.1", State: 2}})

	r.OnSdkExpired("d1", "10.0.0.1")
	if got := cm.GetDevice("d1").State; got != 2 {
		t.Fatalf("认证态不应被过期钩子覆盖：state=%d", got)
	}
}

func sleepMs(ms int) { time.Sleep(time.Duration(ms) * time.Millisecond) }

// TestProbeOnlineFlipRefreshesContainers（薄弱点 1）：老 SDK 设备探测翻在线
// （State 1→0）必须补拉容器列表 + 触发截图——离线时容器缓存已清空，无 WS
// snapshot 可用，不补拉则云机全空、截图目标集为空直到手动刷新。
func TestProbeOnlineFlipRefreshesContainers(t *testing.T) {
	r, cm, rec := newTestReporter(t)
	cm.SetDeviceList([]config.DeviceCache{{DeviceID: "d1", IP: "10.0.0.1", State: 1}})
	rec.result = 0 // 探测成功（老 SDK 在线）

	r.Handle("d1", 1) // WS 判离线 → 探测翻在线
	waitProbes(t, rec, 1)
	if got := cm.GetDevice("d1").State; got != 0 {
		t.Fatalf("探测成功应写在线：state=%d", got)
	}
	deadline := probeLoop(50, func() bool { return rec.refreshCalls >= 1 && rec.triggers >= 1 })
	if !deadline {
		t.Fatalf("翻在线应补拉容器+触发截图：refresh=%d trigger=%d", rec.refreshCalls, rec.triggers)
	}

	// 在线维持（State 已 0）的重复探测（30s 兜底转发记忆期满再进来）：
	// 只写状态守卫跳过，不再重复补拉。
	r.wsProbeOK.Delete("d1") // 清记忆让探测可再次执行
	r.Handle("d1", 1)
	waitProbes(t, rec, 2)
	if got := rec.refreshCalls; got != 1 {
		t.Fatalf("非翻转的重复复核不应补拉容器：refresh=%d（期望恒 1）", got)
	}
}

// TestProbeOnlineFlipNilRefresher 回归：未注入容器补拉回调（refreshCont=nil）
// 时翻在线不炸（nil 守卫）。
func TestProbeOnlineFlipNilRefresher(t *testing.T) {
	r, cm, rec := newTestReporter(t)
	r.refreshCont = nil // 显式清掉 newTestReporter 的默认注入
	cm.SetDeviceList([]config.DeviceCache{{DeviceID: "d1", IP: "10.0.0.1", State: 1}})
	rec.result = 0

	r.Handle("d1", 1)
	waitProbes(t, rec, 1)
	if got := cm.GetDevice("d1").State; got != 0 {
		t.Fatalf("未注入回调时仍应正常翻在线：state=%d", got)
	}
	if got := rec.triggers; got != 0 {
		t.Fatalf("nil 回调不应触发截图联动：triggers=%d", got)
	}
}

// TestProbeDialFailHysteresisWritesOffline（2026-12 fix）：dial 失败盲区回归。
// 「主机活着 + 8000 关闭」时 device 真实在线（state 旧值 0），dial 失败必须
// 走迟滞：连续 2 次（对齐 v2 心跳 offlineThreshold）才写离线+清理；单次失败
// 不写（短闪断不误标）。计数载体 probeFailState.count（与 querySync 不可达
// 同源，无共存场景），dial 恢复（Handle 上报在线）即清零。
func TestProbeDialFailHysteresisWritesOffline(t *testing.T) {
	r, cm, rec := newTestReporter(t)
	// state=0（在线旧值悬挂场景）：state==2 守卫不会拦截，dial=false 驱动整条链
	cm.SetDeviceList([]config.DeviceCache{{DeviceID: "d1", IP: "10.0.0.1", State: 0}})
	rec.dialOK = false // 8000 端口关闭（主机活着）
	r.dial = rec.dialProbe

	// 第 1 次：单次失败不写离线（state 保持 0，不清理）
	r.Handle("d1", 1)
	waitDials(t, rec, 1)
	if got := cm.GetDevice("d1").State; got != 0 {
		t.Fatalf("单次 dial 失败不应写离线：state=%d", got)
	}
	if len(rec.invalidated) != 0 {
		t.Fatalf("单次 dial 失败不应清理截图缓存：%v", rec.invalidated)
	}

	// 第 2 次：连续失败达阈值 → 写离线 + 清理（容器清理经 containerStore 兜底 cm）
	r.Handle("d1", 1)
	waitDials(t, rec, 2)
	if got := cm.GetDevice("d1").State; got != 1 {
		t.Fatalf("连续 dial 失败达阈值应写离线：state=%d", got)
	}
	if len(rec.invalidated) == 0 {
		t.Fatalf("达阈值应清理截图缓存")
	}
}

// TestProbeDialFailCountClearedOnOnline 回归：dial 失败计数随在线上报清零，
// 恢复后单次失败重新从 0 计起（不携带历史计数误触发迟滞）。
func TestProbeDialFailCountClearedOnOnline(t *testing.T) {
	r, cm, rec := newTestReporter(t)
	cm.SetDeviceList([]config.DeviceCache{{DeviceID: "d1", IP: "10.0.0.1", State: 1}})
	rec.dialOK = false
	r.dial = rec.dialProbe

	r.Handle("d1", 1)
	waitDials(t, rec, 1) // 记 1 次 dial 失败（未达阈值不写离线）
	r.Handle("d1", 0)    // 设备恢复在线：清计数
	if got := r.dialFailCount("d1"); got != 0 {
		t.Fatalf("在线上报应清 dial 失败计数：count=%d", got)
	}

	// 重新失败：单次不写离线（state 已被 Handle(d1,0) 写为 0）
	r.Handle("d1", 1)
	waitDials(t, rec, 2)
	if got := cm.GetDevice("d1").State; got != 0 {
		t.Fatalf("计数清零后单次失败不应写离线：state=%d", got)
	}
}

// TestProbeDialFailCountNotPollutedByQuerySyncFail（2026-12 review fix 回归）：
// 计数分离场景——第 1 轮 querySync 不可达（recordProbeFail 记 count），第 2 轮
// dial 失败。修复前 dial 迟滞复用 count：残留 1 + 新 1 = 2，单次 dial 失败即误写
// 离线+清理；修复后两链独立，dial 需连续失败 2 次才走迟滞。
func TestProbeDialFailCountNotPollutedByQuerySyncFail(t *testing.T) {
	r, cm, rec := newTestReporter(t)
	cm.SetDeviceList([]config.DeviceCache{{DeviceID: "d1", IP: "10.0.0.1", State: 0}})
	rec.result = 2 // querySync 不可达（dial 通、HTTP 挂：端口开着但服务死）
	var dials atomic.Int32
	r.dial = func(string) bool { return dials.Add(1) == 1 } // 第 1 次 dial 通，之后失败

	// 第 1 轮：dial 通 → querySync 不可达 → recordProbeFail（count=1）+ 离线落定
	r.Handle("d1", 1)
	waitProbes(t, rec, 1)
	if got := cm.GetDevice("d1").State; got != 1 {
		t.Fatalf("querySync 不可达应写离线：state=%d", got)
	}
	if n := len(rec.invalidated); n != 1 {
		t.Fatalf("querySync 不可达应清理一次：%d", n)
	}

	// 第 2 轮：dial 失败。若 dialFailCount 被 count 污染（1+1=2）会在此误判离线。
	r.Handle("d1", 1)
	if !probeLoop(50, func() bool { return dials.Load() >= 2 }) {
		t.Fatalf("dial 次数不足：期望 2，实际 %d", dials.Load())
	}
	if got := r.dialFailCount("d1"); got != 1 {
		t.Fatalf("单次 dial 失败计数应为 1（不受 querySync 失败污染）：%d", got)
	}
	if n := len(rec.invalidated); n != 1 {
		t.Fatalf("单次 dial 失败不应再次触发清理（旧实现残留计数会误判）：%d", n)
	}
	if got := rec.probes(); got != 1 {
		t.Fatalf("dial 失败不应发 HTTP 复核：probes=%d", got)
	}

	// 第 3 轮：dial 再失败，连续 2 次达阈值 → 离线落定（清理第二次执行）
	r.Handle("d1", 1)
	if !probeLoop(50, func() bool { return dials.Load() >= 3 }) {
		t.Fatalf("dial 次数不足：期望 3，实际 %d", dials.Load())
	}
	if n := len(rec.invalidated); n != 2 {
		t.Fatalf("连续 dial 失败达阈值应再次触发清理：%d", n)
	}
}

// TestProbeDialCountNotPollutedByQuerySyncFail（2026-12 review fix 回归）：
// 「querySync 先失败 1 轮 → dial 再失败」无专门用例的场景——两条失败链计数
// 分离后，querySync 失败（count=1）不得污染 dial 迟滞计数，否则下一轮单次
// dial 失败即凑满阈值 2 误写离线（违背「短闪断不误标」）。
func TestProbeDialCountNotPollutedByQuerySyncFail(t *testing.T) {
	r, cm, rec := newTestReporter(t)
	// state=0（在线）：第 1 轮复核判死会写离线，第 2 轮 dial 失败不应再动它
	cm.SetDeviceList([]config.DeviceCache{{DeviceID: "d1", IP: "10.0.0.1", State: 0}})
	r.dial = rec.dialProbe

	// 第 1 轮：dial 通 + querySync 不可达 → count=1 + 写离线 + 清理；
	// recordProbeFail 应把 dialFailCount 归零（dial 链未参与本轮失败）
	rec.dialOK = true
	rec.result = 2
	r.Handle("d1", 1)
	waitProbes(t, rec, 1)
	if got := cm.GetDevice("d1").State; got != 1 {
		t.Fatalf("前置：querySync 不可达应写离线：state=%d", got)
	}
	if got := r.dialFailCount("d1"); got != 0 {
		t.Fatalf("querySync 失败后 dialFailCount 应为 0：got=%d", got)
	}
	if got := len(rec.invalidated); got != 1 {
		t.Fatalf("前置：querySync 判死应清理 1 次：got=%d", got)
	}

	// 第 2 轮：dial 失败（8000 关闭）。若 dial 计数被 querySync 失败污染
	// （复用 count=1），这次失败即凑满阈值 → 误清理（invalidated 翻倍）。
	rec.dialOK = false
	rec.result = 0
	r.Handle("d1", 1)
	waitDials(t, rec, 2)
	if got := r.dialFailCount("d1"); got != 1 {
		t.Fatalf("单次 dial 失败计数应独立从 0 起算为 1：got=%d", got)
	}
	if got := len(rec.invalidated); got != 1 {
		t.Fatalf("querySync 失败 1 轮 + 单次 dial 失败不应触发 dial 判死清理：%v", rec.invalidated)
	}
}

// waitDials 等待异步探测的 dial 次数落定（dial 失败路径不发 HTTP，不能用 probes）。
func waitDials(t *testing.T, rec *probeRecorder, want int) {
	t.Helper()
	deadline := probeLoop(50, func() bool { return rec.dials() >= want })
	if !deadline {
		t.Fatalf("dial 次数不足：期望 %d，实际 %d", want, rec.dials())
	}
}

// TestProbeBackoffSkipsWhileSkipUntil 新增（1a）：连续复核失败后退避，
// skipUntil 未到期时 Handle 的离线上报不再触发探测；在线上报清零记忆恢复探测。
func TestProbeBackoffSkipsWhileSkipUntil(t *testing.T) {
	r, cm, rec := newTestReporter(t)
	cm.SetDeviceList([]config.DeviceCache{{DeviceID: "d1", IP: "10.0.0.1", State: 1}})
	rec.result = 2 // 不可达

	r.Handle("d1", 1)
	waitProbes(t, rec, 1) // 第 1 次失败：不退避
	r.Handle("d1", 1)
	waitProbes(t, rec, 2) // 第 2 次失败：计退避（30s 起跳）
	for i := 0; i < 3; i++ {
		r.Handle("d1", 1) // 退避期内的重复上报：不再探测
	}
	if got := rec.probes(); got != 2 {
		t.Fatalf("退避期内不应继续探测：probes=%d（期望恒 2）", got)
	}
	// 设备恢复在线上报：清退避记忆，下一次离线上报重新探测
	r.Handle("d1", 0)
	r.Handle("d1", 1)
	waitProbes(t, rec, 3)
}

// TestProbeBackoffSkipUntilRecover 新增（1a）：skipUntil 到期后恢复探测
// （用小阶梯不可行——阶梯是常量；这里直接操纵记忆时间模拟到期）。
func TestProbeBackoffSkipUntilRecover(t *testing.T) {
	r, cm, rec := newTestReporter(t)
	cm.SetDeviceList([]config.DeviceCache{{DeviceID: "d1", IP: "10.0.0.1", State: 1}})
	rec.result = 2

	r.Handle("d1", 1)
	waitProbes(t, rec, 1)
	r.Handle("d1", 1)
	waitProbes(t, rec, 2)
	// 手动把 skipUntil 拨到过去 = 模拟退避到期
	r.wsProbeFailMu.Lock()
	st := r.wsProbeFail["d1"]
	st.skipUntil = time.Now().Add(-time.Second)
	r.wsProbeFail["d1"] = st
	r.wsProbeFailMu.Unlock()
	r.Handle("d1", 1)
	waitProbes(t, rec, 3)
}
