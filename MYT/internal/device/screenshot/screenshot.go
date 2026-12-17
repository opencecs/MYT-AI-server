// Package screenshot 设备/容器截图服务：轮询抓图、字节比对去重、版本号管理、
// HTTP 直出（/screenshots/{key}）与失效通知，V2/V3/V4 三种抓图后端。
package screenshot

import (
	"context"
	"fmt"
	"log"
	"net"
	"net/http"
	"sync"
	"sync/atomic"
	"time"

	"github.com/moyunteng/myt/internal/util"
)

const (
	// minPollInterval 后台轮询最小间隔（截图时间档位下限 1 秒）。
	minPollInterval = time.Second
	fetchTimeout         = 2000 * time.Millisecond
	minScreenshotWorkers = 32
	notifyFlushInterval  = 150 * time.Millisecond // 变化推送的最小合批间隔
	// maxOffscreenPreheatPerRound 每轮在视口目标之外最多顺带预热的屏外首图数。
	// 只抓「已勾选且缓存无图」的屏外云机首帧，有图后不再重复抓屏外，兼顾低负载与滑动秒出图。
	maxOffscreenPreheatPerRound = 16
)

// offlineRetryInterval 单个槽位连续失败达到 maxFailCount（offline）后的后台退避探测间隔。
// 避免单个死容器（TCP 黑洞 / 端口无响应）每 1s 拖满整个轮询周期（800ms 建连超时），
// 期间正常容器保持 20~50ms 秒级刷新；force=true（手动刷新）与 FetchSlotAsync（开机事件）均不受限制。
var offlineRetryInterval = 8 * time.Second

// IsDeviceID 判断标识符是 device_id 还是局域网 IP。
// device_id 可能以数字开头（如 "8l617..."），不能用首字符判断。
// 正确方式：不是合法 IP 的就是 device_id。
// 全仓唯一判定实现（containerdomain 的截图目标过滤等跨包消费方必须复用本函数，
// 不得再写 net.ParseIP 副本——两份规则漂移会让「过滤」与「取图」对同一标识符
// 得出不同形态结论）。
func IsDeviceID(s string) bool {
	if s == "" {
		return false
	}
	return net.ParseIP(s) == nil
}

// isDeviceID 包内惯用别名。
func isDeviceID(s string) bool { return IsDeviceID(s) }

// screenshotTransport 截图专用 Transport：每设备多端口并发，无连接上限
var screenshotTransport = &http.Transport{
	DialContext: (&net.Dialer{
		Timeout:   800 * time.Millisecond,
		KeepAlive: 30 * time.Second,
	}).DialContext,
	MaxIdleConns:        500,
	MaxIdleConnsPerHost: 20,
	IdleConnTimeout:     60 * time.Second,
}

var httpClient = &http.Client{
	Timeout:   0,
	Transport: screenshotTransport,
}

// ContainerTarget 截图轮询目标（定义见 screenshot_target.go）
//
// TargetFetcher 自定义抓图函数（定义见 screenshot_target.go）

// Service 截图后台轮询服务
type Service struct {
	mu           sync.RWMutex
	cache        map[string]*CacheItem
	stopCh       chan struct{}
	dispatching  int32 // atomic: 0=空闲, 1=正在轮询
	forceMu      sync.Mutex
	forcePending bool // 在途轮询期间收到强制刷新，结束后补跑一轮
	running      bool

	getContainers     func() []ContainerTarget
	onUpdated         func(changedKeys []string)
	onVersionsUpdated func(changed map[string]int64) // 增量版本号推送（前端免调全量 GetScreenshotVersions）
	selectedDeviceIDs map[string]bool                // legacy/shared 选择集
	ownerSelected     map[string]map[string]bool     // 按 owner（host/maintenance）独立选择集
	selectionSeq      uint64                         // 每次显式选择都递增，强制刷新据此补跑最新一轮
	clearSeq          uint64                         // 每次 ClearCache 递增，拦截清缓存前的在途旧帧
	deviceSeq         map[string]uint64              // 按设备前缀递增（InvalidateDevice），拦截设备失效前的在途旧帧
	slotSeq           map[string]uint64              // 按槽位 key 递增（InvalidateSlot），拦截槽位失效前的在途旧帧
	visibleKeys       map[string]bool                // legacy/shared 视口过滤集
	ownerVisible      map[string]map[string]bool     // 按 owner 独立视口过滤集
	lastDiagSig       string                         // [shot-diag] 每轮汇总去重（选择/目标集未变不重复打）
	intervalCh        chan time.Duration             // 轮询间隔热更新通道（SetPollIntervalSec 触发 ticker.Reset）

	// publicSnap 公网模式截图回调（注入后公网设备走网关透传截图，不注入则直连）
	publicSnap func(deviceID string, indexNum int) ([]byte, error)

	// targetFetcher 自定义抓图回调（V4 走 8088 截图接口）：目标带 InstanceID 时优先走它
	targetFetcher TargetFetcher

	// onceKeys/onceMu GetScreenshot 未命中同步抓图的 per-key 去重锁
	//（未命中并发同 key 只抓一次，其余等结果读缓存；见 screenshot_cache.go fetchSingleOnce）
	onceMu   sync.Mutex
	onceKeys map[string]*sync.Mutex

	// snapLevel 截图清晰度（9082 level：1低质/2中/3原始，默认 1）；
	// realtimePaused 实时截图暂停（true=dispatchPoll 直接空转，保留最后一帧；
	// 不用 Stop()——GetScreenshot 同步抓图与轮询生命周期仍需可用）。
	// 截图时间（轮询间隔秒数 1/2/3，0=关闭）由 realtimePaused + pollIntervalSec 组合表达：
	// sec=0 ⇔ realtimePaused=true（停后台轮询），sec>0 时按秒数定时。
	snapLevel       atomic.Int64
	realtimePaused  atomic.Bool
	pollIntervalSec atomic.Int64

	ctx    context.Context
	cancel context.CancelFunc
}

// NewService 创建截图服务。
func NewService() *Service {
	s := &Service{
		cache:         make(map[string]*CacheItem),
		stopCh:        make(chan struct{}),
		ownerSelected: make(map[string]map[string]bool),
		ownerVisible:  make(map[string]map[string]bool),
		deviceSeq:     make(map[string]uint64),
		slotSeq:       make(map[string]uint64),
		intervalCh:    make(chan time.Duration, 1),
		ctx:           context.Background(),
	}
	s.snapLevel.Store(1)
	s.pollIntervalSec.Store(2)
	return s
}

// SetSnapLevel 设置截图清晰度（9082 level：1低质/2中/3原始，越界裁剪）。
func (s *Service) SetSnapLevel(level int) {
	if level < 1 {
		level = 1
	}
	if level > 3 {
		level = 3
	}
	s.snapLevel.Store(int64(level))
}

// SetRealtimePaused 暂停/恢复实时截图轮询。
// 恢复（off=false）时调用 onResume（非 nil）补抓一轮——暂停期间画面停在最后一帧。
func (s *Service) SetRealtimePaused(off bool, onResume func()) {
	s.realtimePaused.Store(off)
	if !off && onResume != nil {
		onResume()
	}
}

// SetPollIntervalSec 设置截图时间（后台轮询间隔秒数：1/2/3，0=关闭）。
// sec=0 等价 SetRealtimePaused(true)（停后台轮询保留最后一帧）；sec>0 时热更新 ticker 间隔。
func (s *Service) SetPollIntervalSec(sec int, onResume func()) {
	if sec < 0 {
		sec = 0
	}
	if sec > 3 {
		sec = 3
	}
	s.pollIntervalSec.Store(int64(sec))
	// 通知 pollLoopOnce 热重置 ticker 间隔（丢弃未消费的旧值，确保最新间隔必达）
	nextDur := s.pollIntervalCur()
	select {
	case <-s.intervalCh:
	default:
	}
	select {
	case s.intervalCh <- nextDur:
	default:
	}
	s.SetRealtimePaused(sec == 0, onResume)
}

// pollIntervalCur 返回当前轮询间隔；0/关闭态返回 minPollInterval（空转兜底节奏）。
func (s *Service) pollIntervalCur() time.Duration {
	if sec := s.pollIntervalSec.Load(); sec >= 1 {
		return time.Duration(sec) * time.Second
	}
	return minPollInterval
}

// SetContainerGetter 注入截图目标集来源。
func (s *Service) SetContainerGetter(fn func() []ContainerTarget) {
	s.mu.Lock()
	s.getContainers = fn
	s.mu.Unlock()
}

// SetPublicSnap 注入公网模式截图回调（public 模式下空 IP 设备走网关透传截图）。
func (s *Service) SetPublicSnap(fn func(deviceID string, indexNum int) ([]byte, error)) {
	s.mu.Lock()
	s.publicSnap = fn
	s.mu.Unlock()
}

// SetTargetFetcher 注入自定义抓图回调（V4 走 8088 截图接口）。
// 仅对带 InstanceID 的目标生效，其余目标仍走 9082/公网网关。
func (s *Service) SetTargetFetcher(fn TargetFetcher) {
	s.mu.Lock()
	s.targetFetcher = fn
	s.mu.Unlock()
}

// getTargetFetcher 读取自定义抓图回调（持锁读，避免与注入并发竞态）
func (s *Service) getTargetFetcher() TargetFetcher {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.targetFetcher
}

// SetOnUpdated 注入截图更新回调（推前端变化 key 列表）。
func (s *Service) SetOnUpdated(fn func(changedKeys []string)) {
	s.mu.Lock()
	s.onUpdated = fn
	s.mu.Unlock()
}

// SetOnVersionsUpdated 注入截图增量版本号回调（{key: version}，前端直接更新 versionMap 免拉全量）。
func (s *Service) SetOnVersionsUpdated(fn func(changed map[string]int64)) {
	s.mu.Lock()
	s.onVersionsUpdated = fn
	s.mu.Unlock()
}

// SetSelectedDevices 设置前端勾选的设备ID列表，为空时不轮询任何设备
func (s *Service) SetSelectedDevices(deviceIDs []string) {
	s.mu.Lock()
	m := make(map[string]bool, len(deviceIDs))
	for _, id := range deviceIDs {
		m[id] = true
	}
	old := len(s.selectedDeviceIDs)
	s.selectedDeviceIDs = m
	s.selectionSeq++
	s.mu.Unlock()
	util.Debugf("[shot-diag] SetSelectedDevices svc=%p count=%d (was %d) ids=%v", s, len(deviceIDs), old, deviceIDs)
}

// SetOwnerSelectedDevices 设置指定 owner（host/maintenance）的勾选设备集合。
// 单实例按 owner 隔离选择范围，轮询时取所有活跃 owner 并集，避免多套截图服务重复抓图。
func (s *Service) SetOwnerSelectedDevices(owner string, deviceIDs []string) {
	s.mu.Lock()
	if s.ownerSelected == nil {
		s.ownerSelected = make(map[string]map[string]bool)
	}
	if len(deviceIDs) == 0 {
		delete(s.ownerSelected, owner)
	} else {
		m := make(map[string]bool, len(deviceIDs))
		for _, id := range deviceIDs {
			m[id] = true
		}
		s.ownerSelected[owner] = m
	}
	s.selectionSeq++
	s.mu.Unlock()
	util.Debugf("[shot-diag] SetOwnerSelectedDevices svc=%p owner=%s count=%d", s, owner, len(deviceIDs))
}

// SetOwnerVisibleKeys 设置指定 owner 的前端视口可见截图 key 集合。
// 若新滚入视口包含缓存里尚无图像的 key，立即触发一轮抓取（不等下一个定时 tick），减少滑动等待。
func (s *Service) SetOwnerVisibleKeys(owner string, keys []string) {
	needTrigger := false
	s.mu.Lock()
	if s.ownerVisible == nil {
		s.ownerVisible = make(map[string]map[string]bool)
	}
	prev := s.ownerVisible[owner]
	if len(keys) == 0 {
		delete(s.ownerVisible, owner)
	} else {
		m := make(map[string]bool, len(keys))
		for _, k := range keys {
			m[k] = true
			if !prev[k] && !s.cache[k].hasImage() {
				needTrigger = true
			}
		}
		s.ownerVisible[owner] = m
	}
	running := s.running
	s.mu.Unlock()
	if needTrigger && running && !s.realtimePaused.Load() {
		s.TriggerNow()
	}
}

// getContext 线程安全地返回当前抓图基础 context，未 Start() 时回落 context.Background() 防止 nil panic。
func (s *Service) getContext() context.Context {
	s.mu.RLock()
	ctx := s.ctx
	s.mu.RUnlock()
	if ctx == nil {
		return context.Background()
	}
	return ctx
}

// DeselectDevice 从 shared 与全部 owner 选择集中精准移除单台被删设备，
// 不影响用户同时勾选的其他设备。
// 采用 copy-on-write 替换新 map，保证 dispatchPollRun 释放读锁后遍历旧 map 绝不发生并发读写崩溃。
func (s *Service) DeselectDevice(deviceID string) {
	if deviceID == "" {
		return
	}
	s.mu.Lock()
	changed := false
	if s.selectedDeviceIDs[deviceID] {
		next := make(map[string]bool, len(s.selectedDeviceIDs)-1)
		for k, v := range s.selectedDeviceIDs {
			if k != deviceID {
				next[k] = v
			}
		}
		if len(next) == 0 {
			s.selectedDeviceIDs = nil
		} else {
			s.selectedDeviceIDs = next
		}
		changed = true
	}
	for owner, set := range s.ownerSelected {
		if set[deviceID] {
			if len(set) == 1 {
				delete(s.ownerSelected, owner)
			} else {
				next := make(map[string]bool, len(set)-1)
				for k, v := range set {
					if k != deviceID {
						next[k] = v
					}
				}
				s.ownerSelected[owner] = next
			}
			changed = true
		}
	}
	if changed {
		s.selectionSeq++
	}
	s.mu.Unlock()
}

// SetVisibleKeys 设置前端视口内（含预加载带）+ 保护集的截图 key 集合。
func (s *Service) SetVisibleKeys(keys []string) {
	s.mu.Lock()
	old := len(s.visibleKeys)
	if old != len(keys) {
		util.Debugf("[screenshot] visibleKeys svc=%p n=%d (was %d)", s, len(keys), old)
	}
	if len(keys) == 0 {
		s.visibleKeys = nil
	} else {
		m := make(map[string]bool, len(keys))
		for _, k := range keys {
			m[k] = true
		}
		s.visibleKeys = m
	}
	s.mu.Unlock()
}

// Start 启动轮询抓图。
func (s *Service) Start() {
	s.mu.Lock()
	if s.running {
		s.mu.Unlock()
		return
	}
	s.running = true
	s.stopCh = make(chan struct{})
	s.ctx, s.cancel = context.WithCancel(context.Background())
	s.mu.Unlock()

	util.Debugf("[shot-diag] Start pollLoop (running=%v)", s.running)
	util.Debugf("[screenshot] 服务启动，轮询间隔按设置（1~3s，0=关闭）")
	util.GoSafe(s.pollLoop)
}

// IsRunning 返回后台截图服务是否已启动。
func (s *Service) IsRunning() bool {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.running
}

// TriggerNow 立即触发一次截图轮询（非阻塞，普通轮：内容比对语义不变）
func (s *Service) TriggerNow() {
	util.GoSafe(func() { s.dispatchPoll(false) })
}

// FetchSlotAsync 生命周期事件驱动的单槽位异步抓图（用于 container/start、boot/completed、boot/ready、
// stats 翻 running 等）：
//  1. 绕过 realtimePaused（即使「截图时间=关闭」，云机开机就绪时仍主动抓一帧最新桌面）；
//  2. 不与主轮询抢 dispatching 锁，避免 12 台同时开机时被在途轮询静默丢弃；
//  3. 先清零该坑位开机排队期累积的 FailCount，防止被屏外预热跳过；
//  4. 仅针对当前已勾选设备生效，抓到新帧后直接走 onVersionsUpdated / onUpdated 推送前端。
func (s *Service) FetchSlotAsync(deviceIP string, indexNum int) {
	if deviceIP == "" || indexNum <= 0 {
		return
	}
	key := fmt.Sprintf("%s_%d", deviceIP, indexNum)
	s.mu.Lock()
	if item := s.cache[key]; item != nil && item.FailCount > 0 {
		item.FailCount = 0
		if item.Status == "offline" {
			item.Status = "error"
		}
	}
	running := s.running
	getFn := s.getContainers
	s.mu.Unlock()
	if !running || getFn == nil {
		return
	}
	util.GoSafe(func() {
		var matched *ContainerTarget
		for _, t := range getFn() {
			if t.DeviceIP == deviceIP && t.IndexNum == indexNum {
				tt := t
				matched = &tt
				break
			}
		}
		if matched == nil || !s.isDeviceSelected(matched.DeviceID) {
			return
		}
		oldVer, newVer, _ := s.fetchSingleForGeneration(*matched, key, false, 0)
		if oldVer != newVer && newVer > 0 {
			s.mu.RLock()
			onVers := s.onVersionsUpdated
			onUpd := s.onUpdated
			s.mu.RUnlock()
			if onVers != nil {
				onVers(map[string]int64{key: newVer})
			}
			if onUpd != nil {
				onUpd([]string{key})
			}
		}
	})
}

func (s *Service) isDeviceSelected(deviceID string) bool {
	if deviceID == "" {
		return false
	}
	s.mu.RLock()
	defer s.mu.RUnlock()
	if s.selectedDeviceIDs[deviceID] {
		return true
	}
	for _, set := range s.ownerSelected {
		if set[deviceID] {
			return true
		}
	}
	return false
}

// RefreshNow 同步执行一轮截图轮询。force 请求遇在途轮询时登记 pending，
// 等本轮释放后补跑一次；选择代际变化也补跑，最后一次选择不会被旧轮次吞掉。
func (s *Service) RefreshNow(force ...bool) {
	if len(force) > 0 && force[0] {
		for {
			s.forceMu.Lock()
			s.forcePending = true
			s.forceMu.Unlock()
			if s.dispatchPoll(true) {
				return
			}
			for atomic.LoadInt32(&s.dispatching) != 0 {
				time.Sleep(5 * time.Millisecond)
			}
		}
	}
	s.dispatchPoll(false)
}

// Stop 停止轮询。
func (s *Service) Stop() {
	s.mu.Lock()
	defer s.mu.Unlock()
	if !s.running {
		return
	}
	// [shot-diag] Stop 调用溯源：pollLoop 唯一正常退出路径是 stopCh 关闭，
	// 无日志时「加载中」排查无法区分「没抓图」与「轮询死了」。
	log.Printf("[shot-diag] Stop called: cacheKeys=%d", len(s.cache))
	s.cancel()
	close(s.stopCh)
	s.running = false
}

// pollLoop 带自恢复的外层循环：内层 pollLoopOnce panic（被 recover 捕获）后
// sleep 一小段再重建 ticker 继续轮询，避免单次 panic 让后台轮询协程静默退出、
// 整个截图系统无日志停摆。recover 后 sleep 防止持续性 panic 退化成 hot-loop；
// 正常退出（Stop）则不再重启。
func (s *Service) pollLoop() {
	for {
		panicked := true
		func() {
			defer func() {
				if r := recover(); r != nil {
					log.Printf("[PANIC] screenshot pollLoop recovered, restart: %v", r)
				} else {
					panicked = false
				}
			}()
			s.pollLoopOnce()
		}()
		if !panicked {
			return
		}
		time.Sleep(time.Second)
	}
}

func (s *Service) pollLoopOnce() {
	s.dispatchPoll(false)
	ticker := time.NewTicker(s.pollIntervalCur())
	defer ticker.Stop()
	for {
		select {
		case <-s.stopCh:
			return
		case d := <-s.intervalCh:
			if d > 0 {
				ticker.Reset(d)
			}
		case <-ticker.C:
			s.dispatchPoll(false)
		}
	}
}

// dispatchPoll 用 worker 池抓取截图，即时推送变化
// 非阻塞：上一轮未完成则跳过本轮。
// force=true：本轮所有抓到的图跳过字节比对、直接翻新版本号（刷新按钮语义：
// 「强制替换」——即使画面内容与缓存相同也要翻新版本强推前端，让用户看到
// 截图确实换成了刚抓的最新一帧）。
// force 同时绕过实时截图暂停检查（realtimePaused）：关闭实时只停后台轮询
// 与普通轮（tick/TriggerNow/RefreshNow 无参），刷新按钮的 force 抓取是用户
// 显式动作，不受开关限制——关实时后仍可手动抓一帧。
func (s *Service) dispatchPoll(force bool) bool {
	// 实时截图关闭：直接空转（不 Stop——GetScreenshot 同步抓图与轮询生命周期仍需可用）
	if !force && s.realtimePaused.Load() {
		return true
	}
	if !atomic.CompareAndSwapInt32(&s.dispatching, 0, 1) {
		return false
	}
	s.dispatchPollRun(force)
	return true
}

func (s *Service) dispatchPollRun(force bool) {
	s.mu.RLock()
	polledSeq := s.selectionSeq
	s.mu.RUnlock()
	defer func() {
		s.forceMu.Lock()
		atomic.StoreInt32(&s.dispatching, 0)
		pending := s.forcePending
		s.forcePending = false
		s.mu.RLock()
		changedSelection := s.selectionSeq != polledSeq
		s.mu.RUnlock()
		if pending || changedSelection {
			// 另一轮可能在置空闲后抢先启动；补跑接管失败时保留 pending，
			// 由在途轮结束时继续补跑，不能把强制刷新标记白白消费掉。
			if atomic.CompareAndSwapInt32(&s.dispatching, 0, 1) {
				s.forceMu.Unlock()
				s.dispatchPollRun(true)
				return
			}
			if pending {
				s.forcePending = true
			}
		}
		s.forceMu.Unlock()
	}()

	s.mu.RLock()
	getFn := s.getContainers
	var scopes []pollScope
	totalSelected := len(s.selectedDeviceIDs)
	totalVisible := len(s.visibleKeys)
	if len(s.selectedDeviceIDs) > 0 {
		scopes = append(scopes, pollScope{selected: s.selectedDeviceIDs, visible: s.visibleKeys})
	}
	for owner, sel := range s.ownerSelected {
		if len(sel) == 0 {
			continue
		}
		vis := s.ownerVisible[owner]
		totalSelected += len(sel)
		totalVisible += len(vis)
		scopes = append(scopes, pollScope{selected: sel, visible: vis})
	}
	s.mu.RUnlock()
	if getFn == nil {
		return
	}

	start := time.Now()
	allTargets := getFn()

	// 按各活跃作用域（shared + 各 owner）的勾选与视口过滤并集构造最终抓图目标：
	// 任一作用域需要该 target 即抓取，非空零交集自动退回该作用域勾选全集。
	var targets []ContainerTarget
	for _, sc := range scopes {
		var scTargets []ContainerTarget
		for _, t := range allTargets {
			if !sc.selected[t.DeviceID] {
				continue
			}
			if len(sc.visible) > 0 {
				key := fmt.Sprintf("%s_%d", t.DeviceIP, t.IndexNum)
				if !sc.visible[key] {
					continue
				}
			}
			scTargets = append(scTargets, t)
		}
		if len(scTargets) == 0 && len(allTargets) > 0 && len(sc.visible) > 0 {
			util.Debugf("[shot-diag] dispatchPoll svc=%p visibleKeys 与勾选目标零交集，退回勾选全集 (n=%d)", s, len(sc.visible))
			for _, t := range allTargets {
				if sc.selected[t.DeviceID] {
					scTargets = append(scTargets, t)
				}
			}
		}
		targets = append(targets, scTargets...)
	}
	diagSig := fmt.Sprintf("sel=%d all=%d vis=%d tgt=%d", totalSelected, len(allTargets), totalVisible, len(targets))
	if s.lastDiagSig != diagSig {
		s.lastDiagSig = diagSig
		util.Debugf("[shot-diag] dispatchPoll svc=%p %s", s, diagSig)
	}
	if len(targets) == 0 {
		return
	}

	seen := make(map[string]bool, len(targets)+maxOffscreenPreheatPerRound)
	var unique []ContainerTarget
	for _, t := range targets {
		key := fmt.Sprintf("%s_%d", t.DeviceIP, t.IndexNum)
		if !seen[key] {
			seen[key] = true
			unique = append(unique, t)
		}
	}

	// 屏外首图低速预热：仅在后台常规轮询（!force）且视口裁剪生效、缓存预算有余量（<56MiB）时，
	// 顺带给「已勾选但缓存尚无图像且未连续失败离线」的屏外云机抓 1 张首图（每轮最多 16 张）。
	// 强刷（force=true）100% 专注当前视口以最快速度返回；屏外抓到首图后不再重复抓，
	// 实时 1s 轮询仍只刷当前视口，既省 CPU 又避免往下滑满屏「加载中」。
	if !force {
		if preheat := s.collectOffscreenPreheat(scopes, allTargets, seen, maxOffscreenPreheatPerRound); len(preheat) > 0 {
			unique = append(unique, preheat...)
		}
		if offlineRetryInterval > 0 {
			now := time.Now()
			filtered := unique[:0]
			s.mu.RLock()
			for _, t := range unique {
				key := fmt.Sprintf("%s_%d", t.DeviceIP, t.IndexNum)
				if item := s.cache[key]; item != nil && item.FailCount >= maxFailCount && now.Sub(item.UpdatedAt) < offlineRetryInterval {
					continue
				}
				filtered = append(filtered, t)
			}
			s.mu.RUnlock()
			unique = filtered
			if len(unique) == 0 {
				s.cleanupStaleForGeneration(polledSeq)
				return
			}
		}
	}

	workers := util.ParallelWorkers("io")
	if workers < minScreenshotWorkers {
		workers = minScreenshotWorkers
	}

	type versionChange struct {
		key string
		ver int64
	}
	// worker 产出的变化 (key, version) 经此通道交给下面的合批推送协程
	changedCh := make(chan versionChange, len(unique))
	notifyDone := make(chan struct{})

	go func() {
		defer close(notifyDone)
		defer func() {
			if r := recover(); r != nil {
				log.Printf("[PANIC] screenshot notify goroutine recovered: %v", r)
			}
		}()
		var batchKeys []string
		var batchVers map[string]int64
		flush := func() {
			if len(batchKeys) == 0 {
				return
			}
			keys := batchKeys
			vers := batchVers
			batchKeys = nil
			batchVers = nil
			// 持读锁校验并通知：若等待合批期间切换选择，整批旧代际结果丢弃；
			// 读锁同时封住「校验后、通知前」发生新选择的窗口。
			s.mu.RLock()
			defer s.mu.RUnlock()
			if s.selectionSeq != polledSeq {
				return
			}
			if s.onVersionsUpdated != nil {
				s.onVersionsUpdated(vers)
			}
			if s.onUpdated != nil {
				s.onUpdated(keys)
			}
		}
		ticker := time.NewTicker(notifyFlushInterval)
		defer ticker.Stop()
		for {
			select {
			case ch, ok := <-changedCh:
				if !ok {
					flush()
					return
				}
				if batchVers == nil {
					batchVers = make(map[string]int64)
				}
				if _, dup := batchVers[ch.key]; !dup {
					batchKeys = append(batchKeys, ch.key)
				}
				batchVers[ch.key] = ch.ver
			case <-ticker.C:
				flush()
			}
		}
	}()

	taskCh := make(chan ContainerTarget, len(unique))
	for _, t := range unique {
		taskCh <- t
	}
	close(taskCh)

	var okCount, errCount, offlineCount int32
	var totalChanged int32
	var wg sync.WaitGroup
	for i := 0; i < workers && i < len(unique); i++ {
		wg.Add(1)
		go func() {
			defer func() {
				if r := recover(); r != nil {
					log.Printf("[PANIC] goroutine recovered: %v", r)
				}
			}()
			defer wg.Done()
			for t := range taskCh {
				key := fmt.Sprintf("%s_%d", t.DeviceIP, t.IndexNum)
				oldVer, changed, item := s.fetchSingleForGeneration(t, key, force, polledSeq)
				if oldVer != changed {
					// 发送前复核代际，避免结果入队后切换选择仍被合批协程取出。
					s.mu.RLock()
					current := s.selectionSeq == polledSeq
					s.mu.RUnlock()
					if !current {
						continue
					}
					atomic.AddInt32(&totalChanged, 1)
					changedCh <- versionChange{key: key, ver: changed}
				}
				if item == nil {
					continue
				}
				s.mu.RLock()
				if currentItem, ok := s.cache[key]; ok && currentItem == item {
					switch item.Status {
					case "ok":
						atomic.AddInt32(&okCount, 1)
					case "offline":
						atomic.AddInt32(&offlineCount, 1)
					default:
						atomic.AddInt32(&errCount, 1)
					}
				}
				s.mu.RUnlock()
			}
		}()
	}
	wg.Wait()
	close(changedCh)
	<-notifyDone

	util.Debugf("[shot-diag] poll svc=%p targets=%d ok=%d err=%d offline=%d changed=%d 耗时=%v",
		s, len(unique), okCount, errCount, offlineCount, totalChanged, time.Since(start))
	s.cleanupStaleForGeneration(polledSeq)
}

func (s *Service) getItemVersion(key string) int64 {
	s.mu.RLock()
	defer s.mu.RUnlock()
	if item, ok := s.cache[key]; ok {
		return item.Version
	}
	return 0
}

type pollScope struct {
	selected map[string]bool
	visible  map[string]bool
}

// collectOffscreenPreheat 挑选最多 limit 个「已勾选、不在本轮视口内、且缓存里尚无图」的屏外目标做首图预热。
func (s *Service) collectOffscreenPreheat(scopes []pollScope, allTargets []ContainerTarget, already map[string]bool, limit int) []ContainerTarget {
	if limit <= 0 || len(scopes) == 0 || len(allTargets) == 0 {
		return nil
	}
	// 仅当存在启用了视口过滤的 scope 时才需要屏外预热（未过滤时全集已在 targets 里）
	hasVisibleFilter := false
	for _, sc := range scopes {
		if len(sc.visible) > 0 {
			hasVisibleFilter = true
			break
		}
	}
	if !hasVisibleFilter {
		return nil
	}

	s.mu.RLock()
	defer s.mu.RUnlock()

	var totalBytes int64
	for _, item := range s.cache {
		totalBytes += int64(len(item.rawData) + len(item.DataURL))
	}
	if totalBytes >= preheatBudgetCap {
		return nil
	}

	out := make([]ContainerTarget, 0, limit)
	for _, sc := range scopes {
		if len(sc.visible) == 0 {
			continue
		}
		for _, t := range allTargets {
			if len(out) >= limit {
				return out
			}
			if !sc.selected[t.DeviceID] {
				continue
			}
			key := fmt.Sprintf("%s_%d", t.DeviceIP, t.IndexNum)
			if already[key] {
				continue
			}
			item := s.cache[key]
			// 已有缓存图（直接秒显）或已连续多次失败的跳过，不浪费预热名额
			if item.hasImage() || (item != nil && item.FailCount >= maxFailCount) {
				continue
			}
			already[key] = true
			out = append(out, t)
		}
	}
	return out
}

// fetchSingle + truncatePreview 已拆分到 screenshot_fetch.go
