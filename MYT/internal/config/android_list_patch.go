package config

// AndroidStatsPatch 容器 stats 数值补丁（eventws.ContainerStatsItem 的 config 侧形态）。
type AndroidStatsPatch struct {
	ContainerID string
	Name        string // 非空且变化时同步更新容器名（改名兜底）
	Status      string // 非空且变化时同步纠偏状态（受 3s 实时补丁保护窗约束）
	CPUUsage    float64
	MemUsage    int64
	DiskUsage   int64
	// Tags nil = 本帧未带标签（不覆盖缓存）；非 nil（含空数组）= 权威覆盖。
	Tags []string
}

// PatchAndroidStatus 按容器 ID（或兼容容器名）补丁状态，并记录 WS 补丁时间供 REST 竞态防护。
func (m *Manager) PatchAndroidStatus(deviceID, containerID, status string) (hit, missingAddr bool) {
	m.mu.Lock()
	defer m.mu.Unlock()
	hit, missingAddr = m.androidState.patchStatus(m.androidListPtrLocked(), deviceID, containerID, status)
	if hit {
		m.androidListDirtyPtr().Store(true)
	}
	return hit, missingAddr
}

// PatchAndroidName 按容器 ID 原地更新名称（WS container/rename 事件用）。
func (m *Manager) PatchAndroidName(deviceID, containerID, newName string) bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	hit := m.androidState.patchName(m.androidListPtrLocked(), deviceID, containerID, newName)
	if hit {
		m.androidListDirtyPtr().Store(true)
	}
	return hit
}

// PatchAndroidStats 批量补丁容器 stats、标签与兜底状态/名称；仅影响展示的字段变化时通知前端与落盘。
// 瞬时 CPU/内存/磁盘占用变化高频且重启即过期，仅更新内存、不再每 5s 触发全量写盘。
func (m *Manager) PatchAndroidStats(deviceID string, stats []AndroidStatsPatch) (hit int, changed bool) {
	if len(stats) == 0 {
		return 0, false
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	hit, changed = m.androidState.patchStats(m.androidListPtrLocked(), deviceID, stats)
	if changed {
		m.androidListDirtyPtr().Store(true)
	}
	return hit, changed
}

func tagsEqual(a, b []string) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}

// PatchAndroidTags 客户端标签写入成功后的乐观回填。
func (m *Manager) PatchAndroidTags(deviceID string, names []string, tags []string) []string {
	m.mu.Lock()
	defer m.mu.Unlock()
	hit := patchTags(m.androidListPtrLocked(), deviceID, names, tags)
	if len(hit) > 0 {
		m.androidListDirtyPtr().Store(true)
	}
	return hit
}

// RemoveAndroidByContainer 按容器 ID 从缓存移除。
func (m *Manager) RemoveAndroidByContainer(deviceID, containerID string) bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	found := removeContainer(m.androidListPtrLocked(), deviceID, containerID)
	if found {
		m.androidListDirtyPtr().Store(true)
	}
	return found
}

// PatchAndroidProfile V4 配置成功后的乐观回填。
func (m *Manager) PatchAndroidProfile(deviceID, containerID string, profile *AndroidProfile) bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	hit := patchProfile(m.androidListPtrLocked(), deviceID, containerID, profile)
	if hit {
		m.androidListDirtyPtr().Store(true)
	}
	return hit
}
