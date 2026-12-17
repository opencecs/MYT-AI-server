// androidlist 的事件推送集成：实现 eventws.Handlers 接口，把 WS 事件落到本地缓存。
//
// 数据流：eventws 消费 goroutine（串行） → ApplyXxx → config 补丁/Merge → 通知前端。
// 与 REST 刷新（选择/手动）共用 MergeAndroidList 与 onUpdated 通知链，前端零改动。
//
// 通知节流：一次开机序列连发 4-6 帧（create/stop/die/start + boot×4），逐帧 emit 会打前端——
// notifySoon 用 1s 合并窗口，窗口内多帧只 emit 一次。事件携带全量列表（前端按引用
// 稳定合并，未变化条目不重渲染），300 台规模下 100ms 窗口实测仍可达 10 条/s
// （stats 20s 周期错峰 + lifecycle 事件），1s 窗口把它压到 1-2 条/s；
// 前端状态秒级收敛（容器状态本身秒级变化，感知无差异）。
package androidlist

import (
	"encoding/json"
	"log"
	"time"

	"github.com/moyunteng/myt/internal/config"
	"github.com/moyunteng/myt/internal/eventws"
	"github.com/moyunteng/myt/internal/util"
)

// notifyDebounce 事件通知合并窗口
const notifyDebounce = time.Second

// OnHello hello 帧：记录设备 SDK 版本（身份字段现阶段只记日志，二期 devicedetail 接入）。
func (s *Service) OnHello(deviceID, host string, h *eventws.HelloFrame) {
	if h == nil || h.SDKVersion == "" {
		return
	}
	util.Debugf("[androidlist] 设备 %s WS 建连：sdkVersion=%s proto=%d", deviceID, h.SDKVersion, h.Proto)
}

// OnSnapshot snapshot 帧：整体覆盖该设备的容器列表（与 REST 查询同构转换）。
//
// 模式复查：合并前确认设备仍在当前模式设备列表中——切模式后 eventws 旧连接
// 的在途 snapshot 帧（resync 停连接与帧到达存在毫秒级竞态）会经 MergeAndroidList
// 把旧模式容器数据回灌进刚清空/已切换的列表（MergeAndroidList 不校验设备归属，
// app_service.go 切换注释所述污染路径的兜底）。有连接的设备必在 Sync 时的列表中，
// 正常路径此检查恒通过；代价仅一次内存 map 查找，snapshot 频率低（建连时一帧）。
func (s *Service) OnSnapshot(deviceID, host string, snap *eventws.SnapshotFrame) {
	if snap == nil {
		return
	}
	mode := s.configManager.GetDeployMode()
	ip := hostWithoutPort(host)
	// 模式与通道形态双重守卫：local↔public 同一设备 deviceID 相同，
	// public 连接的 host == deviceID，local 连接的 host 为局域网 IP:8000；不匹配即跨模式残余帧。
	if (mode == "public" && ip != deviceID) || (mode == "local" && ip == deviceID) || (mode != "local" && mode != "public") {
		log.Printf("[androidlist] 设备 %s snapshot 通道(%s)与当前模式(%s)不匹配，丢弃残余帧", deviceID, ip, mode)
		return
	}
	if s.configManager.GetDevice(deviceID) == nil {
		log.Printf("[androidlist] 设备 %s 不在当前模式设备列表，丢弃 snapshot 帧（模式切换残余）", deviceID)
		return
	}
	list := make([]config.AndroidInfo, 0, len(snap.Data.List))
	for _, item := range snap.Data.List {
		list = append(list, snapshotItemToCache(item, deviceID, ip))
	}
	s.configManager.MergeAndroidList([]config.DeviceAndroidResult{
		{DeviceID: deviceID, Androids: list},
	}, time.Time{}) // WS snapshot：设备端权威数据，无条件覆盖（无「REST 旧快照回退」问题）
	s.recordSuccess(deviceID)
	log.Printf("[androidlist] 设备 %s snapshot：seq=%d count=%d", deviceID, snap.Seq, len(list))
	s.notifySoon()
}

// OnContainerEvent container lifecycle 事件：补丁状态 + 截图联动。
// containerId 在缓存 → 补丁；不在 → 该设备拉一次全量（事件 data 是列表项子集，拉全量补齐）。
func (s *Service) OnContainerEvent(deviceID, host string, ev *eventws.EventFrame, data eventws.ContainerEventData) {
	if ev == nil || data.ContainerID == "" {
		return
	}
	mode := s.configManager.GetDeployMode()
	ip := hostWithoutPort(host)
	if (mode == "public" && ip != deviceID) || (mode == "local" && ip == deviceID) || (mode != "local" && mode != "public") {
		return
	}

	// 截图联动前置：先查容器的 IP/坑位号（destroy 会删缓存条目，必须先查）。
	var shotIP string
	var shotIdx int
	var shotFound bool
	switch ev.Action {
	case "start", "stop", "die", "destroy":
		shotIP, shotIdx, shotFound = s.findContainerSlot(deviceID, data.ContainerID)
	}
	// 状态转换后的截图处理：stop/die/destroy 仅清旧图不立即重抓；start 清旧图并触发单槽位抓图。
	fire := func() {
		if shotFound {
			s.fireScreenshotEvent(shotIP, shotIdx, true, ev.Action == "start")
		}
	}

	switch ev.Action {
	case "destroy":
		if s.configManager.RemoveAndroidByContainer(deviceID, data.ContainerID) {
			log.Printf("[androidlist] 设备 %s 容器销毁：%s", deviceID, data.Name)
			s.notifySoon()
			fire()
		}
		return
	case "rename":
		if data.Name != "" && s.configManager.PatchAndroidName(deviceID, data.ContainerID, data.Name) {
			log.Printf("[androidlist] 设备 %s 容器改名：%s → %s", deviceID, data.ContainerID, data.Name)
			s.notifySoon()
		}
		return
	case "oom":
		// 状态不变（running），告警标记——本期记日志
		log.Printf("[androidlist] ⚠ 设备 %s 容器 OOM：%s(%s)", deviceID, data.Name, data.ContainerID)
		return
	case "crashloop":
		// 单机 system_server 持续崩溃被 SDK 降权隔离告警
		log.Printf("[androidlist] ⚠ 设备 %s 容器崩溃死循环已被 SDK 临时降权：%s(%s)", deviceID, data.Name, data.ContainerID)
		return
	}

	status := eventws.ContainerActionToStatus(ev.Action)
	if status == "" {
		return // 未知 action：前向兼容忽略
	}
	if data.Status != "" {
		status = data.Status // 事件 data 自带状态优先（服务端权威）
	}
	if hit, missingAddr := s.configManager.PatchAndroidStatus(deviceID, data.ContainerID, status); hit {
		log.Printf("[androidlist] 设备 %s 容器状态 %s→%s：%s", deviceID, ev.Action, status, data.Name)
		s.notifySoon()
		// 条目缺可达地址（新建容器入缓存时 ContainerIP/PortBindings 尚未回填）：
		// 触发一次全量补拉回填地址，否则截图目标集永远选不中该容器（一直加载中）。
		// 补拉后地址已有，后续事件不再缺地址，不循环。host 是 ip:port，须去端口。
		if missingAddr {
			util.Debugf("[androidlist] 设备 %s 容器 %s 条目缺地址，补拉全量回填", deviceID, data.ContainerID)
			s.queryDeviceAsyncNoBackoff(deviceID, host)
		}
		fire()
		return
	}
	// 不在缓存（外部创建/快照滞后）→ 拉一次全量补齐（1s 截图轮询随后自动跟上）
	// 新容器事件比离线探测更重要：这次补拉失败不能计入离线退避——设备只是
	// 暂时超时，退避 30s 会让「新建容器」的后续事件全部无查询兜底（老 SDK
	// 无 WS 快照、WS 断开期间，新容器在手动刷新前一直不出现在列表）。
	if s.configManager.GetDevice(deviceID) == nil {
		return
	}
	util.Debugf("[androidlist] 设备 %s 收到未知容器事件（%s %s），拉全量补齐", deviceID, ev.Action, data.ContainerID)
	s.queryDeviceAsyncNoBackoff(deviceID, host)
}

// findContainerSlot 按容器 ID（兼容容器名）查找其设备 IP 与坑位号。
func (s *Service) findContainerSlot(deviceID, containerID string) (ip string, indexNum int, found bool) {
	for _, a := range s.configManager.GetAndroidsByDevice(deviceID) {
		if a.ID == containerID || (a.Name != "" && a.Name == containerID) {
			return a.IP, a.IndexNum, true
		}
	}
	return "", 0, false
}

// fireScreenshotEvent 触发截图联动：invalidate=true 清坑位缓存；triggerFetch=true 立即单槽位抓图。
func (s *Service) fireScreenshotEvent(deviceIP string, indexNum int, invalidate bool, triggerFetch bool) {
	s.mu.Lock()
	fn := s.onScreenshotEvent
	s.mu.Unlock()
	if fn != nil {
		fn(deviceIP, indexNum, invalidate, triggerFetch)
	}
}

// OnBootEvent boot 事件：开机过程状态映射（queued/booting→starting，completed/ready/timeout→running 等）。
// 开机就绪（completed/ready/timeout）时主动触发单槽位抓图（不清旧图，绕过定时轮询开关），
// 解决关闭定时截图或开机期 9082 连败后停在旧画面/加载中需手动刷新的问题。
func (s *Service) OnBootEvent(deviceID string, ev *eventws.EventFrame, data eventws.BootEventData, uiStatus string) {
	if data.ContainerID == "" {
		return
	}
	// boot 是 lifecycle 事件之后的过程补丁（地址缺失补拉由 lifecycle 路径负责），这里只打状态
	if hit, _ := s.configManager.PatchAndroidStatus(deviceID, data.ContainerID, uiStatus); hit {
		log.Printf("[androidlist] 设备 %s 开机进度 %s→%s", deviceID, ev.Action, uiStatus)
		s.notifySoon()
		if ev != nil && (ev.Action == "completed" || ev.Action == "ready" || ev.Action == "timeout") {
			if ip, idx, ok := s.findContainerSlot(deviceID, data.ContainerID); ok {
				s.fireScreenshotEvent(ip, idx, false, true)
			}
		}
	}
}

// OnStatsEvent container/stats 事件：批量补丁容器数值 + 标签 + 兜底权威状态/名称。
// 5s 周期自带一次状态纠偏：若某容器因漏掉 boot/lifecycle 事件卡在 starting/stopped，
// 收到权威 status=running 后自动翻回 running 并触发单槽位抓图。
func (s *Service) OnStatsEvent(deviceID string, ev *eventws.EventFrame, stats []eventws.ContainerStatsItem) {
	if len(stats) == 0 {
		return
	}
	// 记录补丁前处于非 running 态的容器，用于检测 stats 兜底翻为 running 时补抓桌面图
	prevNonRunning := make(map[string]config.AndroidInfo)
	for _, a := range s.configManager.GetAndroidsByDevice(deviceID) {
		if a.Status != "running" {
			prevNonRunning[a.ID] = a
		}
	}
	patches := make([]config.AndroidStatsPatch, 0, len(stats))
	for _, st := range stats {
		patches = append(patches, config.AndroidStatsPatch{
			ContainerID: st.ContainerID,
			Name:        st.Name,
			Status:      st.Status,
			CPUUsage:    st.CPUUsage,
			MemUsage:    st.MemUsage,
			DiskUsage:   st.DiskUsage,
			Tags:        st.Tags,
		})
	}
	if hit, changed := s.configManager.PatchAndroidStats(deviceID, patches); hit > 0 && changed {
		s.notifySoon()
		if len(prevNonRunning) > 0 {
			for _, a := range s.configManager.GetAndroidsByDevice(deviceID) {
				if _, wasNotRunning := prevNonRunning[a.ID]; wasNotRunning && a.Status == "running" {
					s.fireScreenshotEvent(a.IP, a.IndexNum, false, true)
				}
			}
		}
	}
}

// OnSystemStats system/stats 事件（设备级指标）：androidlist 不消费，由 devicedetail 处理。
func (s *Service) OnSystemStats(deviceID string, ev *eventws.EventFrame, raw json.RawMessage) {}

// OnTagsChangedEvent system/tagsChanged 事件：设备端标签写操作成功后的秒级推送
// （data=变更后的本机标签名扁平全集，跨容器去重、不含容器归属）。
//
// 落库策略（结构核实结论，设备端 wsevents.HelloIdentity.Tags / tagsChanged 载荷均为
// DistinctTagNames 扁平字典）：扁平全集无法按容器覆盖缓存 Tags（会破坏容器归属），
// 容器级标签的权威源仍是 snapshot（逐容器 tags）与 container/stats 周期推送。
// 因此本事件只作「字典变化信号」：触发该设备一次异步全量刷新，让新标签随
// /android 快照秒级落库（快照自带每容器 tags），不再等 20s stats 周期。
// 刷新本身幂等（MergeAndroidList 权威覆盖），高频写标签最坏多拉几次快照，可接受。
func (s *Service) OnTagsChangedEvent(deviceID string, ev *eventws.EventFrame, tags []string) {
	// 设备须在当前模式列表中（与 OnSnapshot 的模式复查同理：切模式后旧连接残余帧不回灌）
	if s.configManager.GetDevice(deviceID) == nil {
		return
	}
	log.Printf("[androidlist] 设备 %s 标签字典变化：%d 个标签，触发全量刷新", deviceID, len(tags))
	s.queryDeviceAsync(deviceID, s.deviceQueryHost(deviceID))
}

// deviceQueryHost 标签字典变化触发的全量刷新用的设备地址：优先查设备表取真实 IP
// （local 即使 0 容器也能取到真实 IP；public 设备 IP 恒为空串，QueryDevice 走网关透传）。
func (s *Service) deviceQueryHost(deviceID string) string {
	if dev := s.configManager.GetDevice(deviceID); dev != nil {
		return dev.IP
	}
	for _, a := range s.configManager.GetAndroidsByDevice(deviceID) {
		if a.IP != "" {
			return a.IP
		}
	}
	return ""
}

// snapshotItemToCache eventws.SnapshotItem → config.AndroidInfo
// （与 REST 查询的 sdkapi.androidInfo → config.AndroidInfo 转换同构，androidlist.go:225-234）。
func snapshotItemToCache(item eventws.SnapshotItem, deviceID, ip string) config.AndroidInfo {
	var portBindings map[string][]config.PortBinding
	if len(item.PortBindings) > 0 {
		portBindings = make(map[string][]config.PortBinding, len(item.PortBindings))
		for k, v := range item.PortBindings {
			bindings := make([]config.PortBinding, 0, len(v))
			for _, b := range v {
				bindings = append(bindings, config.PortBinding{HostIP: b.HostIP, HostPort: b.HostPort})
			}
			portBindings[k] = bindings
		}
	}
	return config.AndroidInfo{
		ID: item.ID, Name: item.Name, Status: item.Status,
		Image: item.Image, IndexNum: item.IndexNum,
		DeviceID: deviceID, IP: ip,
		NetworkName: item.NetworkName, PortBindings: portBindings,
		ContainerIP: item.IPAddress, ModelPath: item.ModelPath,
		CPUUsage: item.CPUUsage, MemUsage: item.MemUsage, MemLimit: item.MemLimit, DiskUsage: item.DiskUsage,
		Tags: item.Tags, AndroidType: item.AndroidType,
	}
}

// queryDeviceAsync 异步拉一次单设备全量（未知容器事件补齐用）。
func (s *Service) queryDeviceAsync(deviceID, host string) {
	ip := hostWithoutPort(host)
	s.mu.Lock()
	ctx := s.ctx
	s.mu.Unlock()
	if ctx == nil {
		return
	}
	go func() {
		defer func() {
			if r := recover(); r != nil {
				log.Printf("[PANIC] goroutine recovered: %v", r)
			}
		}()
		s.QueryDevice(deviceID, ip)
	}()
}

// queryDeviceAsyncNoBackoff 未知容器事件的补拉变体：失败不记退避、且豁免已有退避。
//
// 新容器事件比离线探测更重要——设备可能只是暂时超时，若这次补拉计入退避
// （或沿用上一轮轮询残留的 30s 退避），老 SDK（无 WS 快照）/WS 断开期间
// 新建容器在手动刷新前一直无法出现在列表。实现：查询前清该设备退避记录，
// 保证 QueryDevice 一定真发 HTTP（local 本地路径本身不查也不写 failMap，
// 这里只需处理 refreshFiltered 残留的记录）。
func (s *Service) queryDeviceAsyncNoBackoff(deviceID, host string) {
	s.mu.Lock()
	ctx := s.ctx
	s.mu.Unlock()
	if ctx == nil {
		return
	}
	ip := hostWithoutPort(host)
	s.recordSuccess(deviceID)
	go func() {
		defer func() {
			if r := recover(); r != nil {
				log.Printf("[PANIC] goroutine recovered: %v", r)
			}
		}()
		s.QueryDevice(deviceID, ip)
	}()
}

// notifySoon 事件通知节流：1s 合并窗口内多次调用只触发一次 onUpdated（见 notifyDebounce）。
func (s *Service) notifySoon() {
	s.notifyMu.Lock()
	defer s.notifyMu.Unlock()
	if s.notifyTimer != nil {
		return // 已有待触发的通知
	}
	s.notifyTimer = time.AfterFunc(notifyDebounce, func() {
		s.notifyMu.Lock()
		s.notifyTimer = nil
		s.mu.Lock()
		updateFn := s.onUpdated
		s.mu.Unlock()
		s.notifyMu.Unlock()
		if updateFn != nil {
			updateFn()
		}
	})
}

// hostWithoutPort 去除 host 中的端口（eventws 回调给的是 ip:port 拨号形态）。
func hostWithoutPort(host string) string {
	for i := len(host) - 1; i >= 0; i-- {
		if host[i] == ':' {
			return host[:i]
		}
	}
	return host
}

// compile-time 接口实现断言
var _ eventws.Handlers = (*Service)(nil)
