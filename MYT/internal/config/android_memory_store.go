package config

import (
	"sync"
	"time"
)

// AndroidMemoryStore 是单个 UI owner 的纯内存容器缓存。
// 与 Manager 共用 android_list_state.go 的算法，但不按部署模式分桶、不落盘。
type AndroidMemoryStore struct {
	mu    sync.RWMutex
	list  []AndroidInfo
	state androidListState
}

// NewAndroidMemoryStore 创建空容器内存存储。
func NewAndroidMemoryStore() *AndroidMemoryStore {
	return &AndroidMemoryStore{state: newAndroidListState()}
}

// GetAndroidList 返回全部容器快照（克隆，防外部改写内部状态）。
func (s *AndroidMemoryStore) GetAndroidList() []AndroidInfo {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return CloneAndroidList(s.list)
}

// GetAndroidsByDevice 返回指定设备的容器快照。
func (s *AndroidMemoryStore) GetAndroidsByDevice(deviceID string) []AndroidInfo {
	s.mu.RLock()
	defer s.mu.RUnlock()
	var result []AndroidInfo
	for _, a := range s.list {
		if a.DeviceID == deviceID {
			result = append(result, a)
		}
	}
	return CloneAndroidList(result)
}

// GetRunningAndroids 返回运行中容器（宽口径：含 starting/restarting）。
func (s *AndroidMemoryStore) GetRunningAndroids() []AndroidInfo {
	s.mu.RLock()
	defer s.mu.RUnlock()
	var result []AndroidInfo
	for _, a := range s.list {
		if isRunnableStatus(a.Status) && androidHasAddress(a) {
			result = append(result, a)
		}
	}
	return CloneAndroidList(result)
}

// ReplaceAll 整体替换容器列表。
func (s *AndroidMemoryStore) ReplaceAll(androids []AndroidInfo) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.list = CloneAndroidList(androids)
}

// MergeAndroidList 合并一轮查询结果（queryStartedAt 防晚到旧结果覆盖新状态）。
func (s *AndroidMemoryStore) MergeAndroidList(results []DeviceAndroidResult, queryStartedAt time.Time) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.state.merge(&s.list, results, queryStartedAt)
}

// ReplaceAndroidListForDevice 用 REST 全量结果替换指定设备容器。
func (s *AndroidMemoryStore) ReplaceAndroidListForDevice(deviceID string, androids []AndroidInfo) {
	s.mu.Lock()
	defer s.mu.Unlock()
	replaceDevice(&s.list, deviceID, androids)
}

// PatchAndroidStatus 更新容器状态，返回 (是否命中, 是否变化)。
func (s *AndroidMemoryStore) PatchAndroidStatus(deviceID, containerID, status string) (bool, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.state.patchStatus(&s.list, deviceID, containerID, status)
}

// PatchAndroidName 原地更新容器名称。
func (s *AndroidMemoryStore) PatchAndroidName(deviceID, containerID, newName string) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.state.patchName(&s.list, deviceID, containerID, newName)
}

// PatchAndroidStats 批量更新容器资源占用、标签与兜底状态/名称，返回命中数与是否有可见变化。
func (s *AndroidMemoryStore) PatchAndroidStats(deviceID string, stats []AndroidStatsPatch) (int, bool) {
	if len(stats) == 0 {
		return 0, false
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.state.patchStats(&s.list, deviceID, stats)
}

// PatchAndroidTags 更新容器标签，返回命中容器名。
func (s *AndroidMemoryStore) PatchAndroidTags(deviceID string, names []string, tags []string) []string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return patchTags(&s.list, deviceID, names, tags)
}

// RemoveAndroidByContainer 按 containerID 删除容器，返回是否删除。
func (s *AndroidMemoryStore) RemoveAndroidByContainer(deviceID, containerID string) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return removeContainer(&s.list, deviceID, containerID)
}

// RemoveAndroidsByDevice 删除指定设备全部容器，返回删除数。
func (s *AndroidMemoryStore) RemoveAndroidsByDevice(deviceID string) int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return removeDevice(&s.list, deviceID)
}

// PatchAndroidProfile 更新容器设备档案，返回是否命中。
func (s *AndroidMemoryStore) PatchAndroidProfile(deviceID, containerID string, profile *AndroidProfile) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return patchProfile(&s.list, deviceID, containerID, profile)
}

// PruneAndroidsOutsideDeviceList 裁剪不属于当前设备列表的容器（模式切换清理）。
func (s *AndroidMemoryStore) PruneAndroidsOutsideDeviceList(devices []DeviceCache) int {
	known := make(map[string]struct{}, len(devices))
	for _, d := range devices {
		known[d.DeviceID] = struct{}{}
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	kept := make([]AndroidInfo, 0, len(s.list))
	for _, a := range s.list {
		if _, ok := known[a.DeviceID]; ok {
			kept = append(kept, a)
		}
	}
	removed := len(s.list) - len(kept)
	if removed > 0 {
		s.list = kept
	}
	return removed
}
