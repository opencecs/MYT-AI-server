package config

import (
	"log"
	"time"
)

// androidListState 是容器合并算法的内存元数据。调用方负责锁与 dirty/落盘，
// 因此持久化 Manager 和纯内存 AndroidMemoryStore 可以共用同一套算法。
type androidListState struct {
	lastPatchAt map[string]time.Time
	mergeWarnAt map[string]time.Time
	emptyStreak map[string]int
}

func newAndroidListState() androidListState {
	return androidListState{
		lastPatchAt: make(map[string]time.Time),
		mergeWarnAt: make(map[string]time.Time),
		emptyStreak: make(map[string]int),
	}
}

func (s *androidListState) merge(list *[]AndroidInfo, results []DeviceAndroidResult, queryStartedAt time.Time) {
	updated := make(map[string]bool, len(results))
	for _, r := range results {
		if r.DeviceID != "" {
			updated[r.DeviceID] = true
		}
	}
	acceptEmpty := func(deviceID string) bool {
		if queryStartedAt.IsZero() {
			return true
		}
		s.emptyStreak[deviceID]++
		streak := s.emptyStreak[deviceID]
		if streak >= 2 {
			log.Printf("[MergeAndroidList] 设备 %s 连续 %d 次空结果，接受清空", deviceID, streak)
			return true
		}
		log.Printf("[MergeAndroidList] 设备 %s 空结果（连续第 %d 次），保留旧缓存待下轮验证", deviceID, streak)
		return false
	}
	merged := make([]AndroidInfo, 0)
	oldByDevice := make(map[string][]AndroidInfo)
	for _, a := range *list {
		if updated[a.DeviceID] {
			oldByDevice[a.DeviceID] = append(oldByDevice[a.DeviceID], a)
		} else {
			merged = append(merged, a)
		}
	}
	for _, r := range results {
		if !updated[r.DeviceID] {
			continue
		}
		if !queryStartedAt.IsZero() && s.lastPatchAt[r.DeviceID].After(queryStartedAt) {
			now := time.Now()
			if now.Sub(s.mergeWarnAt[r.DeviceID]) >= mergeWarnDebounce {
				s.mergeWarnAt[r.DeviceID] = now
				log.Printf("[MergeAndroidList] 设备 %s 在查询发起后被 WS 补丁过，跳过整体替换（防旧快照回退）", r.DeviceID)
			}
			merged = append(merged, oldByDevice[r.DeviceID]...)
			continue
		}
		if len(r.Androids) == 0 {
			if !acceptEmpty(r.DeviceID) {
				merged = append(merged, oldByDevice[r.DeviceID]...)
				continue
			}
			delete(s.emptyStreak, r.DeviceID)
		} else {
			delete(s.emptyStreak, r.DeviceID)
			oldByID := make(map[string]AndroidInfo, len(oldByDevice[r.DeviceID]))
			for _, old := range oldByDevice[r.DeviceID] {
				oldByID[old.ID] = old
			}
			for i := range r.Androids {
				current := &r.Androids[i]
				old, ok := oldByID[current.ID]
				if !ok || !androidHasAddress(old) {
					continue
				}
				// 仅当新结果确实缺失某项地址字段且旧缓存有值时才按字段回填，
				// 并仅在真实回填时打印日志（修复此前条件反转导致完全缺地址时不继承、正常结果误刷屏的 Bug）。
				inherited := false
				if current.IP == "" && old.IP != "" {
					current.IP = old.IP
					inherited = true
				}
				if len(current.PortBindings) == 0 && len(old.PortBindings) > 0 {
					current.PortBindings = old.PortBindings
					inherited = true
				}
				if current.ContainerIP == "" && old.ContainerIP != "" {
					current.ContainerIP = old.ContainerIP
					inherited = true
				}
				if inherited {
					log.Printf("[MergeAndroidList] 设备 %s 容器 %s 查询结果缺地址，继承旧缓存地址", r.DeviceID, current.ID)
				}
			}
		}
		merged = append(merged, CloneAndroidList(r.Androids)...)
	}
	*list = merged
}

func replaceDevice(list *[]AndroidInfo, deviceID string, androids []AndroidInfo) {
	if deviceID == "" {
		return
	}
	kept := make([]AndroidInfo, 0, len(*list)+len(androids))
	for _, a := range *list {
		if a.DeviceID != deviceID {
			kept = append(kept, a)
		}
	}
	*list = append(kept, CloneAndroidList(androids)...)
}

// statsStatusGuardWindow 实时 container/boot 补丁后的保护窗：
// 刚收到实时生命周期补丁的 3 秒内，container/stats 周期帧不回写 Status，
// 防止并发采样的旧 stats 帧把刚到的实时状态短暂翻回；3 秒后无新事件时正常用 stats.Status 权威纠偏。
const statsStatusGuardWindow = 3 * time.Second

func (s *androidListState) patchStatus(list *[]AndroidInfo, deviceID, containerID, status string) (hit, missingAddr bool) {
	for i := range *list {
		a := &(*list)[i]
		// 兼容按 64 位容器 ID 或容器名匹配：老版本 SDK 的 boot 事件可能携带容器名（req.Name）
		if a.DeviceID == deviceID && (a.ID == containerID || (a.Name != "" && a.Name == containerID)) {
			a.Status = status
			missingAddr = !androidHasAddress(*a)
			hit = true
		}
	}
	if hit {
		s.lastPatchAt[deviceID] = time.Now()
	}
	return hit, missingAddr
}

func (s *androidListState) patchName(list *[]AndroidInfo, deviceID, containerID, newName string) bool {
	if newName == "" {
		return false
	}
	hit := false
	for i := range *list {
		a := &(*list)[i]
		if a.DeviceID == deviceID && (a.ID == containerID || (a.Name != "" && a.Name == containerID)) {
			if a.Name != newName {
				a.Name = newName
				hit = true
			}
		}
	}
	if hit {
		s.lastPatchAt[deviceID] = time.Now()
	}
	return hit
}

func (s *androidListState) patchStats(list *[]AndroidInfo, deviceID string, stats []AndroidStatsPatch) (hit int, changed bool) {
	byID := make(map[string]AndroidStatsPatch, len(stats))
	for _, patch := range stats {
		byID[patch.ContainerID] = patch
	}
	allowStatusSync := s.lastPatchAt[deviceID].IsZero() || time.Since(s.lastPatchAt[deviceID]) >= statsStatusGuardWindow
	for i := range *list {
		a := &(*list)[i]
		if a.DeviceID != deviceID {
			continue
		}
		patch, ok := byID[a.ID]
		if !ok {
			continue
		}
		a.CPUUsage, a.MemUsage, a.DiskUsage = patch.CPUUsage, patch.MemUsage, patch.DiskUsage
		if patch.Tags != nil && !tagsEqual(a.Tags, patch.Tags) {
			a.Tags = append([]string{}, patch.Tags...)
			changed = true
		}
		if patch.Name != "" && a.Name != patch.Name {
			a.Name = patch.Name
			changed = true
		}
		if allowStatusSync && patch.Status != "" && a.Status != patch.Status {
			a.Status = patch.Status
			changed = true
		}
		hit++
	}
	return hit, changed
}

func patchTags(list *[]AndroidInfo, deviceID string, names []string, tags []string) []string {
	if len(names) == 0 {
		return nil
	}
	nameSet := make(map[string]bool, len(names))
	for _, name := range names {
		nameSet[name] = true
	}
	hit := make([]string, 0, len(names))
	for i := range *list {
		a := &(*list)[i]
		if a.DeviceID == deviceID && nameSet[a.Name] {
			a.Tags = normalizeTags(tags)
			hit = append(hit, a.Name)
		}
	}
	return hit
}

func removeContainer(list *[]AndroidInfo, deviceID, containerID string) bool {
	found := false
	filtered := make([]AndroidInfo, 0, len(*list))
	for _, a := range *list {
		if a.DeviceID == deviceID && a.ID == containerID {
			found = true
			continue
		}
		filtered = append(filtered, a)
	}
	if found {
		*list = filtered
	}
	return found
}

func removeDevice(list *[]AndroidInfo, deviceID string) int {
	kept := make([]AndroidInfo, 0, len(*list))
	for _, a := range *list {
		if a.DeviceID != deviceID {
			kept = append(kept, a)
		}
	}
	removed := len(*list) - len(kept)
	if removed > 0 {
		*list = kept
	}
	return removed
}

func patchProfile(list *[]AndroidInfo, deviceID, containerID string, profile *AndroidProfile) bool {
	if profile == nil {
		return false
	}
	hit := false
	for i := range *list {
		a := &(*list)[i]
		if a.DeviceID == deviceID && a.ID == containerID {
			a.Profile = CloneAndroidProfile(profile)
			hit = true
		}
	}
	return hit
}
