package screenshot

import (
	"encoding/base64"
	"fmt"
	"log"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/moyunteng/myt/internal/util"
)

const (
	cacheExpire = 60 * time.Second // 未选中设备残留条目的清理阈值
	// cacheSelectedExpire 选中设备期间有图条目的保留时长（15 分钟）：
	// 配合 64MiB LRU 容量硬上限使用——屏外旧帧可在预算内长期保留，上下回滑秒出图不再退回「加载中」。
	cacheSelectedExpire = 15 * time.Minute
	// maxCacheBytes 截图内存缓存总字节硬上限（64MiB）：多设备高频切换勾选时防止
	// Go 堆内存无限膨胀；超限时优先淘汰非当前视口且最久未更新的条目。
	maxCacheBytes = 64 << 20
	// preheatBudgetCap 屏外首图预热的内存警戒线（56MiB < maxCacheBytes），留 8MiB 迟滞带防预热-淘汰抖动。
	preheatBudgetCap = 56 << 20
	// maxFailCount 连续失败达到该次数后条目 Status 标为 "offline"，
	// 后台普通轮询按 offlineRetryInterval 低频退避探测，避免死容器每秒拖满建连超时；
	// 手动刷新（force=true）与事件触发（FetchSlotAsync）绕过退避立即重试。
	maxFailCount = 6
	// failEntryExpire 无图失败条目（DataURL==""）的清理阈值：条目无图像数据
	// （体积 ~100B），失败时 UpdatedAt 每秒刷新不会过期；这个阈值只影响
	// 「目标消失后残留的无图条目」，给 1h 减少无谓的删除/重建 churn。
	failEntryExpire = time.Hour
	// syncFetchTimeout GetScreenshot 缓存未命中时同步抓图的总时限（MCP 单张请求，
	// 正常几百 ms；3s 覆盖 9082 的 fetchTimeout=2s 与公网网关透传，取保守值）
	syncFetchTimeout = 3 * time.Second
)

// CacheItem 单个容器的截图缓存
type CacheItem struct {
	// DataURL 仅保留给单测手动注入或兼容构造；正常抓图路径不再预编码常驻内存，
	// 需要 dataURL 时通过 EncodedDataURL() 基于 rawData 按需临时编码（省 57% 内存与 GC）。
	DataURL     string
	rawData     []byte // 原始 JPEG 字节，用于 HTTP 二进制通道直出与字节比较
	contentType string // 图片 MIME（HTTP 通道 Content-Type 用，storeImage 写入）
	srcHash     uint64 // 压缩前原始抓图字节的 FNV-64a 哈希（静止画面跳过重编码用）
	srcLen      int    // 压缩前原始抓图字节长度
	Version     int64
	Status      string // "ok" | "error" | "offline"（offline = 连续多次失败，仅状态标签）
	FailCount   int
	UpdatedAt   time.Time
}

func (c *CacheItem) hasImage() bool {
	return c != nil && (len(c.rawData) > 0 || c.DataURL != "")
}

// EncodedDataURL 返回 dataURL（优先兼容手动注入的 DataURL，否则基于 rawData 按需 base64 编码）。
func (c *CacheItem) EncodedDataURL() string {
	if c == nil {
		return ""
	}
	if c.DataURL != "" {
		return c.DataURL
	}
	if len(c.rawData) == 0 {
		return ""
	}
	ct := c.contentType
	if ct == "" {
		ct = "image/jpeg"
	}
	return "data:" + ct + ";base64," + base64.StdEncoding.EncodeToString(c.rawData)
}

// slotEpoch 记录抓图发起时刻的失效代际快照：
// 任意一级在抓图期间递增（ClearCache / InvalidateDevice / InvalidateSlot），
// 说明该次抓图已过期，持锁写回时必须丢弃，防止在途旧帧覆盖失效操作。
type slotEpoch struct {
	clear uint64
	dev   uint64
	slot  uint64
}

func (s *Service) captureEpoch(deviceIP, key string) slotEpoch {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return slotEpoch{
		clear: s.clearSeq,
		dev:   s.deviceSeq[deviceIP],
		slot:  s.slotSeq[key],
	}
}

func (s *Service) epochMatchLocked(deviceIP, key string, ep slotEpoch) bool {
	return s.clearSeq == ep.clear && s.deviceSeq[deviceIP] == ep.dev && s.slotSeq[key] == ep.slot
}

// InvalidateSlot 清除指定坑位的截图缓存（操作后立即调用，避免显示过期截图）。
// 同步递增该槽位的失效代际，阻断已经在途的旧抓图写回缓存。
func (s *Service) InvalidateSlot(deviceIP string, indexNum int) {
	key := fmt.Sprintf("%s_%d", deviceIP, indexNum)
	s.mu.Lock()
	if s.slotSeq == nil {
		s.slotSeq = make(map[string]uint64)
	}
	s.slotSeq[key]++
	delete(s.cache, key)
	s.mu.Unlock()
}

// InvalidateDevice 清除指定设备的全部截图缓存（设备离线时调用，与 InvalidateSlot 同族）。
// key 格式为 "deviceIP_indexNum"，前缀带 "_" 避免设备 IP 前缀误匹配
// （192.0.2.2_ 不会命中 192.0.2.20_1）。public 模式设备传 device_id——
// 其容器列表与截图 key 的前缀同为 device_id（sdkapi_service_droid.go ListAndroids）。
// 返回被清除的 key 列表（供调用方推 screenshot:invalidated 让前端同步清图，
// 否则前端 versionMap 残留旧版本号 → poll 判未变 → 旧图保留）。
func (s *Service) InvalidateDevice(ipPrefix string) []string {
	if ipPrefix == "" {
		return nil
	}
	prefix := ipPrefix + "_"
	s.mu.Lock()
	if s.deviceSeq == nil {
		s.deviceSeq = make(map[string]uint64)
	}
	s.deviceSeq[ipPrefix]++
	var removed []string
	for key := range s.cache {
		if strings.HasPrefix(key, prefix) {
			delete(s.cache, key)
			removed = append(removed, key)
		}
	}
	s.mu.Unlock()
	return removed
}

// GetScreenshotVersions 返回所有缓存截图的版本号（极轻量，前端轮询用）
func (s *Service) GetScreenshotVersions() map[string]int64 {
	s.mu.RLock()
	defer s.mu.RUnlock()

	util.Debugf("[shot-diag] GetScreenshotVersions svc=%p keys=%d", s, len(s.cache))
	result := make(map[string]int64, len(s.cache))
	for key, item := range s.cache {
		result[key] = item.Version
	}
	return result
}

// GetScreenshots 返回指定 key 的截图数据（兼容旧通道与按需拉取，按需临时 base64 编码）
func (s *Service) GetScreenshots(keys []string) map[string]string {
	type rawSnap struct {
		key  string
		item *CacheItem
	}
	s.mu.RLock()
	snaps := make([]rawSnap, 0, len(keys))
	for _, key := range keys {
		if item, ok := s.cache[key]; ok && item.hasImage() {
			snaps = append(snaps, rawSnap{key: key, item: item})
		}
	}
	s.mu.RUnlock()

	result := make(map[string]string, len(snaps))
	for _, sn := range snaps {
		if dataURL := sn.item.EncodedDataURL(); dataURL != "" {
			result[sn.key] = dataURL
		}
	}
	return result
}

// GetScreenshot 返回单个截图（兼容旧接口 / MCP get_screenshot）。
func (s *Service) GetScreenshot(deviceIP string, indexNum int) (string, error) {
	key := fmt.Sprintf("%s_%d", deviceIP, indexNum)
	s.mu.RLock()
	item := s.cache[key]
	s.mu.RUnlock()
	if item.hasImage() {
		return item.EncodedDataURL(), nil
	}

	if data, err := s.fetchSingleOnce(deviceIP, indexNum, key); err == nil {
		return data, nil
	}
	return "", nil
}

// fetchSingleOnce 缓存未命中时的单目标同步抓取。
//
// 与后台轮询共用 fetchSingle 三条抓图通道（公网网关 / V4 8088 / 直连 9082）；
// 目标从 getContainers 取（含校验：容器存在且 running，否则报「容器不存在」）。
// 单张 snap 正常几百 ms，超时给 3s（fetchSingle 内部 9082 路径为 2s、V4 为 15s，
// 取最长通道的保守下限）。并发未命中同一 key 时用 per-key mutex 去重，等待方
// 直接读缓存（先到者已写入）。
func (s *Service) fetchSingleOnce(deviceIP string, indexNum int, key string) (string, error) {
	// per-key 去重：多个 MCP 调用同 key 同时未命中时只抓一次，其余等结果后读缓存。
	s.onceMu.Lock()
	if s.onceKeys == nil {
		s.onceKeys = make(map[string]*sync.Mutex)
	}
	km, ok := s.onceKeys[key]
	if !ok {
		km = &sync.Mutex{}
		s.onceKeys[key] = km
	}
	s.onceMu.Unlock()

	km.Lock()
	defer func() {
		s.onceMu.Lock()
		delete(s.onceKeys, key)
		s.onceMu.Unlock()
		km.Unlock()
	}()

	// double-check：等锁期间可能已被别的调用方抓到
	s.mu.RLock()
	existing := s.cache[key]
	s.mu.RUnlock()
	if existing.hasImage() {
		return existing.EncodedDataURL(), nil
	}

	// 从目标源找匹配容器：校验存在且 running（后台轮询同样只抓 running）
	s.mu.RLock()
	getFn := s.getContainers
	s.mu.RUnlock()
	if getFn == nil {
		return "", fmt.Errorf("截图目标源未就绪")
	}
	var target *ContainerTarget
	for _, t := range getFn() {
		if t.DeviceIP == deviceIP && t.IndexNum == indexNum {
			tt := t
			target = &tt
			break
		}
	}
	if target == nil {
		return "", fmt.Errorf("容器不存在或未运行: key=%s（请先确认设备 IP 与坑位号，可用 list_androids 查询）", key)
	}

	done := make(chan struct{})
	var onceErr error
	util.GoSafe(func() {
		defer func() {
			if r := recover(); r != nil {
				log.Printf("[PANIC] screenshot fetchSingleOnce recovered: %v", r)
				onceErr = fmt.Errorf("抓图协程 panic: %v", r)
			}
			close(done)
		}()
		s.fetchSingle(*target, key, false)
	})
	select {
	case <-done:
	case <-time.After(syncFetchTimeout):
		onceErr = fmt.Errorf("同步抓图超时(%v): key=%s", syncFetchTimeout, key)
	}

	s.mu.RLock()
	fetched := s.cache[key]
	s.mu.RUnlock()
	if fetched.hasImage() {
		return fetched.EncodedDataURL(), nil
	}
	if onceErr != nil {
		return "", onceErr
	}
	return "", fmt.Errorf("抓图失败: key=%s（设备可能离线或容器未运行）", key)
}

// ClearCache 清除所有截图缓存
func (s *Service) ClearCache() {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.clearSeq++
	s.cache = make(map[string]*CacheItem)
}

// updateError 更新错误状态，不清空旧截图数据
func (s *Service) updateError(key, status string) {
	s.updateErrorWithReasonForGeneration("", key, status, "", 0, nil)
}

func (s *Service) updateErrorForGeneration(deviceIP, key, status string, generation uint64, ep *slotEpoch) {
	s.updateErrorWithReasonForGeneration(deviceIP, key, status, "", generation, ep)
}

// updateErrorWithReason 同 updateError，额外记录失败原因（V4 抓图的 503/429/超时等）。
// 原因只在连续失败次数 <= 3 时打印，避免 1s 一轮的失败刷屏。
//
// 版本号语义：失败**不翻新 Version**——版本号只在成功抓图（storeImage）时前进。
// 此前失败也写 Version=now，前端 poll 发现「版本变了但 GetScreenshots 无数据」
// → 清图闪断；v2 主机 mytsdk 忙时间歇失败时表现为截图成片丢失，用户需手动刷新。
// 现在有旧图的条目版本号静止，前端 poll 判「未变」→ 旧图天然保留（ScreenshotView.tsx
// 的 poll 对版本未变的 key 不做任何写入，已核实）。从未成功过的条目（无 DataURL、
// Version 恒 0）：前端 versionRef 无记录，poll 仍会每轮判 changed → GetScreenshots
// 拉空 → 卡片标 loading，与旧行为等价，无图可清。
//
// 无退避（2026-11 简化，用户决策）：截图目标集已按「设备在线（config.State==0）」
// 过滤，离线设备根本不进目标集——条目级失败退避失去了存在意义，在线目标每秒重试。
// "offline" 仅保留为连续失败 ≥6 次的状态标签（统计/日志用），不再影响轮询。
func (s *Service) updateErrorWithReasonForGeneration(deviceIP, key, status, reason string, generation uint64, ep *slotEpoch) {
	s.mu.Lock()
	defer s.mu.Unlock()
	// 失败/离线状态同样属于本轮结果；旧代际或已失效槽位不得覆盖新状态。
	if generation != 0 && s.selectionSeq != generation {
		return
	}
	if ep != nil && !s.epochMatchLocked(deviceIP, key, *ep) {
		return
	}

	existing := s.cache[key]
	failCount := 1
	if existing != nil {
		failCount = existing.FailCount + 1
	}
	if reason != "" && failCount <= 3 {
		log.Printf("[screenshot] %s key=%s（连续失败 %d 次）", reason, key, failCount)
	}

	finalStatus := status
	if failCount >= maxFailCount {
		finalStatus = "offline"
		if existing != nil && existing.Status != "offline" {
			log.Printf("[screenshot] ★ 截图离线: key=%s (连续%d次失败)", key, failCount)
		}
	}

	if failCount <= 3 || failCount == maxFailCount || failCount%10 == 0 {
		log.Printf("[screenshot] updateError key=%s status=%s failCount=%d finalStatus=%s versionUnchanged=true", key, status, failCount, finalStatus)
	}

	if existing != nil {
		existing.FailCount = failCount
		existing.Status = finalStatus
		// 不翻新 Version（见函数注释）：旧图保留，前端无感
		existing.UpdatedAt = time.Now()
	} else {
		// 首次失败建条目：Version 零值（0）——没有图就没有版本，前端按无图处理
		s.cache[key] = &CacheItem{
			Status:    finalStatus,
			FailCount: failCount,
			UpdatedAt: time.Now(),
		}
	}
}

func (s *Service) cleanupStaleForGeneration(generation uint64) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.selectionSeq != generation {
		return
	}

	now := time.Now()
	// 选中设备非空时延长有图缓存保留至 15 分钟（由下方 64MiB LRU 兜底封顶），
	// 避免用户看上半页几分钟后滑下去发现缓存已过期、整屏闪「加载中」。
	threshold := cacheExpire
	if len(s.selectedDeviceIDs) > 0 || len(s.ownerSelected) > 0 {
		threshold = cacheSelectedExpire
	}

	deleted := 0
	for key, item := range s.cache {
		expire := threshold
		if !item.hasImage() && item.Version == 0 {
			expire = failEntryExpire
		}
		if now.Sub(item.UpdatedAt) > expire {
			util.Debugf("[screenshot] cleanupStale 删除缓存: key=%s status=%s age=%v threshold=%v",
				key, item.Status, now.Sub(item.UpdatedAt).Round(time.Second), expire)
			delete(s.cache, key)
			deleted++
		}
	}
	if deleted > 0 {
		log.Printf("[screenshot] cleanupStale 共删除 %d 条缓存（剩余 %d 条）", deleted, len(s.cache))
	}
	s.evictCacheOverBudgetLocked(maxCacheBytes)
}

// evictCacheOverBudgetLocked 当截图缓存总字节超过 budget 时，优先淘汰非当前视口且
// 最久未更新的带图条目，将内存收敛到 budget 以内（防止多设备切换导致 OOM）。
func (s *Service) evictCacheOverBudgetLocked(budget int64) {
	if budget <= 0 {
		return
	}
	var total int64
	for _, item := range s.cache {
		total += int64(len(item.rawData) + len(item.DataURL))
	}
	if total <= budget {
		return
	}

	isVisible := func(key string) bool {
		if s.visibleKeys[key] {
			return true
		}
		for _, m := range s.ownerVisible {
			if m[key] {
				return true
			}
		}
		return false
	}

	type cand struct {
		key     string
		size    int64
		updated time.Time
		visible bool
	}
	cands := make([]cand, 0, len(s.cache))
	for key, item := range s.cache {
		sz := int64(len(item.rawData) + len(item.DataURL))
		if sz == 0 {
			continue
		}
		cands = append(cands, cand{
			key:     key,
			size:    sz,
			updated: item.UpdatedAt,
			visible: isVisible(key),
		})
	}
	// 非视口条目优先淘汰；同类按 UpdatedAt 从旧到新淘汰
	sort.Slice(cands, func(i, j int) bool {
		if cands[i].visible != cands[j].visible {
			return !cands[i].visible
		}
		return cands[i].updated.Before(cands[j].updated)
	})

	evicted := 0
	for _, c := range cands {
		if total <= budget {
			break
		}
		delete(s.cache, c.key)
		total -= c.size
		evicted++
	}
	if evicted > 0 {
		log.Printf("[screenshot] cache budget eviction: evicted=%d remainingKeys=%d remainingBytes=%d", evicted, len(s.cache), total)
	}
}
