package config

// --- 设备状态/字段更新 ---

// UpdateDeviceState 更新设备在线状态。
func (m *Manager) UpdateDeviceState(deviceID string, state int) {
	m.mu.Lock()
	defer m.mu.Unlock()

	list := m.deviceListPtrLocked()
	for i, d := range *list {
		if d.DeviceID == deviceID {
			if d.State != state {
				(*list)[i].State = state
				m.deviceListDirtyPtr().Store(true)
			}
			return
		}
	}
}

// GetDeviceState 获取设备当前在线状态 (0=在线, 1=离线)，不存在返回 -1
func (m *Manager) GetDeviceState(deviceID string) int {
	m.mu.RLock()
	defer m.mu.RUnlock()

	list := m.deviceListPtrLocked()
	for _, d := range *list {
		if d.DeviceID == deviceID {
			return d.State
		}
	}
	return -1
}

// UpdateDeviceIP 更新设备 IP。
func (m *Manager) UpdateDeviceIP(deviceID, ip string) {
	m.mu.Lock()
	defer m.mu.Unlock()

	list := m.deviceListPtrLocked()
	for i, d := range *list {
		if d.DeviceID == deviceID {
			if d.IP != ip {
				(*list)[i].IP = ip
				m.deviceListDirtyPtr().Store(true)
			}
			return
		}
	}
}

// UpdateDeviceFields 更新设备字段（心跳结果），标记脏
func (m *Manager) UpdateDeviceFields(deviceID, ip, deviceType, deviceName, version string, state int) {
	m.updateDeviceFields(deviceID, ip, deviceType, deviceName, version, state)
}

// UpdateDeviceFieldsChecked 同 UpdateDeviceFields，返回是否发生了变化
// （心跳链路用：变化才计入 changed 触发事件广播）。
func (m *Manager) UpdateDeviceFieldsChecked(deviceID, ip, deviceType, deviceName, version string, state int) bool {
	return m.updateDeviceFields(deviceID, ip, deviceType, deviceName, version, state)
}

func (m *Manager) updateDeviceFields(deviceID, ip, deviceType, deviceName, version string, state int) bool {
	m.mu.Lock()
	defer m.mu.Unlock()

	list := m.deviceListPtrLocked()
	for i, d := range *list {
		if d.DeviceID == deviceID {
			changed := false
			if ip != "" && d.IP != ip {
				(*list)[i].IP = ip
				changed = true
			}
			if deviceType != "" && d.DeviceType != deviceType {
				(*list)[i].DeviceType = deviceType
				changed = true
			}
			if deviceName != "" && d.DeviceName != deviceName {
				(*list)[i].DeviceName = deviceName
				changed = true
			}
			if version != "" && d.Version != version {
				(*list)[i].Version = version
				changed = true
			}
			if d.State != state {
				(*list)[i].State = state
				changed = true
			}
			if changed {
				m.deviceListDirtyPtr().Store(true)
			}
			return changed
		}
	}
	return false
}

// RemoveDevice 从设备列表删除并清空关联数据（容器/笔记等）。
func (m *Manager) RemoveDevice(deviceID string) {
	m.mu.Lock()
	defer m.mu.Unlock()

	list := m.deviceListPtrLocked()
	for i, d := range *list {
		if d.DeviceID == deviceID {
			*list = append((*list)[:i], (*list)[i+1:]...)
			m.deviceListDirtyPtr().Store(true)
			// 删到空是用户的显式意图，放行本次空列表落档——否则落档防呆
			// （config.go flushDirty）会把这次删除挡下，磁盘留着旧列表，
			// 重启后设备"复活"。
			if len(*list) == 0 {
				m.allowEmptyFlush.Store(true)
			}
			break
		}
	}
	// 设备已删除，其坑位标签不再有归属：一并清理，避免 config 无界增长
	m.removeDeviceSlotTagsLocked(deviceID)
	// L1：WS 补丁时间戳一并清理——设备删除后该条目永远不会再命中
	//（PatchAndroidStatus 需缓存中有该设备容器），残留即泄漏（删设备场景反复
	// 添加/删除时按设备数累积）。
	delete(m.androidState.lastPatchAt, deviceID)
	// mergeWarnAt 同理：去抖时间戳随设备删除一并清理，避免残留泄漏
	delete(m.androidState.mergeWarnAt, deviceID)
	// 空结果防抖计数同理：设备删除后重新查询从 0 计起
	delete(m.androidState.emptyStreak, deviceID)
}

// UpdateDeviceOrder 设置设备勾选序（order>0 = 已勾选）。
func (m *Manager) UpdateDeviceOrder(deviceID string, order int) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.applyDeviceOrdersLocked(map[string]int{deviceID: order})
}

// UpdateDeviceOrders 一次锁内批量写入多台设备的 order。
// 「全选/全不选」必须原子：逐台 UpdateDeviceOrder 会让并发的 devicelist:updated
// 快照读到"写了一半"的中间态，前端按 order 回灌勾选时就把没写到的那批挤掉。
func (m *Manager) UpdateDeviceOrders(orders map[string]int) {
	if len(orders) == 0 {
		return
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	m.applyDeviceOrdersLocked(orders)
}

// applyDeviceOrdersLocked 批量落 order 的唯一实现，调用方须持有 m.mu 写锁。
func (m *Manager) applyDeviceOrdersLocked(orders map[string]int) {
	list := m.deviceListPtrLocked()
	for i, d := range *list {
		if order, ok := orders[d.DeviceID]; ok && d.Order != order {
			(*list)[i].Order = order
			m.deviceListDirtyPtr().Store(true)
		}
	}
}

// DeviceStatsPatch 设备动态指标增量载荷（devicestats:updated 专用）：
// 仅携带发生变化的设备 ID 与磁盘/内存四字段，替代全量 DeviceCache 列表广播。
type DeviceStatsPatch struct {
	DeviceID  string `json:"device_id"`
	DiskUsed  int64  `json:"disk_used"`
	DiskTotal int64  `json:"disk_total"`
	MemUsed   int64  `json:"mem_used"`
	MemTotal  int64  `json:"mem_total"`
}

// GetDeviceStatsPatches 按设备 ID 批量提取动态指标增量快照。
func (m *Manager) GetDeviceStatsPatches(deviceIDs []string) []DeviceStatsPatch {
	if len(deviceIDs) == 0 {
		return nil
	}
	need := make(map[string]struct{}, len(deviceIDs))
	for _, id := range deviceIDs {
		need[id] = struct{}{}
	}
	m.mu.RLock()
	defer m.mu.RUnlock()

	list := m.deviceListPtrLocked()
	out := make([]DeviceStatsPatch, 0, len(need))
	for _, d := range *list {
		if _, ok := need[d.DeviceID]; ok {
			out = append(out, DeviceStatsPatch{
				DeviceID:  d.DeviceID,
				DiskUsed:  d.DiskUsed,
				DiskTotal: d.DiskTotal,
				MemUsed:   d.MemUsed,
				MemTotal:  d.MemTotal,
			})
		}
	}
	return out
}

// UpdateDeviceDisk 更新设备磁盘占用（仅内存更新：高频动态指标不触发每 5s 全量写盘）。
func (m *Manager) UpdateDeviceDisk(deviceID string, used, total int64) {
	m.mu.Lock()
	defer m.mu.Unlock()

	list := m.deviceListPtrLocked()
	for i, d := range *list {
		if d.DeviceID == deviceID {
			if d.DiskUsed != used || d.DiskTotal != total {
				(*list)[i].DiskUsed = used
				(*list)[i].DiskTotal = total
			}
			return
		}
	}
}

// UpdateDeviceMem 更新设备内存占用（仅内存更新：高频动态指标不触发每 5s 全量写盘）。
func (m *Manager) UpdateDeviceMem(deviceID string, used, total int64) {
	m.mu.Lock()
	defer m.mu.Unlock()

	list := m.deviceListPtrLocked()
	for i, d := range *list {
		if d.DeviceID == deviceID {
			if d.MemUsed != used || d.MemTotal != total {
				(*list)[i].MemUsed = used
				(*list)[i].MemTotal = total
			}
			return
		}
	}
}

// UpdateDeviceSuperSdkReady 更新 v2 设备超级 SDK 就绪状态（81 探测/容器刷新时维护）。
// 防抖规则统一收口在此：**新值 false 且现值 true → 不覆盖**（「探测超时不降级
// 已就绪状态」——81 探测失败不区分「未安装」与「不可达」，单次超时/网络抖动
// 不得把已装设备翻成「需安装」误导用户重装；true→false 目前无合法来源，全仓
// 无卸载超级 SDK 路径，显式卸载落地时须新增专用写入方法绕过本防抖）。
// 新值 true 无条件写（false→true 快速恢复）；首次写入（新设备无记录）照常落，
// 未装设备仍能提示「需安装」。
// deviceID 不命中（空 ID 旧数据）静默返回；值未变不写避免反复标脏落档。
func (m *Manager) UpdateDeviceSuperSdkReady(deviceID string, ready bool) {
	m.updateDeviceSuperSdkReady(deviceID, ready, false)
}

// UpdateDeviceSuperSdkReadyChecked 同 UpdateDeviceSuperSdkReady，返回是否发生了
// 状态变化（扫描路径用：变化才计入 listChanged 触发事件广播）。
func (m *Manager) UpdateDeviceSuperSdkReadyChecked(deviceID string, ready bool) bool {
	return m.updateDeviceSuperSdkReady(deviceID, ready, false)
}

// SetDeviceSuperSdkReady 权威写入 v2 设备超级 SDK 就绪状态（绕过 false 不降级防抖）。
// 仅在 2375 确证 myt_sdk 容器缺失/停止/缺端口段，或安装任务终态时调用——
// 解决容器被删或残缺后 SuperSdkReady 永远卡在 true 无法重新安装的问题。
func (m *Manager) SetDeviceSuperSdkReady(deviceID string, ready bool) bool {
	return m.updateDeviceSuperSdkReady(deviceID, ready, true)
}

func (m *Manager) updateDeviceSuperSdkReady(deviceID string, ready bool, force bool) bool {
	m.mu.Lock()
	defer m.mu.Unlock()

	list := m.deviceListPtrLocked()
	for i, d := range *list {
		if d.DeviceID == deviceID {
			// 非权威探测的防抖：网络瞬时失败不降级已就绪状态
			if !force && !ready && d.SuperSdkReady {
				return false
			}
			if d.SuperSdkReady != ready {
				(*list)[i].SuperSdkReady = ready
				m.deviceListDirtyPtr().Store(true)
				return true
			}
			return false
		}
	}
	return false
}

// UpdateDeviceSdkUnreachable 更新 local 设备的 SDK/WS 不可达警示（2026-12）。
// 仅 local 复核链（device_state_reporter）维护：true=复核连续失败但主机活着
// （dial 通，state 尚未翻离线）；false=复核成功（HTTP 可达即恢复，清除警示）。
// v2 模式不写（前端用 super_sdk_ready）；deviceID 不命中静默返回；值未变不写
// 避免反复标脏落档。
func (m *Manager) UpdateDeviceSdkUnreachable(deviceID string, unreachable bool) {
	m.updateDeviceSdkUnreachable(deviceID, unreachable)
}

// UpdateDeviceSdkUnreachableChecked 同 UpdateDeviceSdkUnreachable，返回是否发生
// 了状态变化（reporter 用：变化才补推列表事件，前端感叹号翻转的通道）。
func (m *Manager) UpdateDeviceSdkUnreachableChecked(deviceID string, unreachable bool) bool {
	return m.updateDeviceSdkUnreachable(deviceID, unreachable)
}

func (m *Manager) updateDeviceSdkUnreachable(deviceID string, unreachable bool) bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	list := m.deviceListPtrLocked()
	for i, d := range *list {
		if d.DeviceID == deviceID {
			if d.SdkUnreachable == unreachable {
				return false
			}
			(*list)[i].SdkUnreachable = unreachable
			m.deviceListDirtyPtr().Store(true)
			return true
		}
	}
	return false
}

// UpdateBindStatus 更新设备绑定状态
func (m *Manager) UpdateBindStatus(deviceID string, status int) {
	m.mu.Lock()
	defer m.mu.Unlock()

	list := m.deviceListPtrLocked()
	for i, d := range *list {
		if d.DeviceID == deviceID {
			if d.BindStatus != status {
				(*list)[i].BindStatus = status
				m.deviceListDirtyPtr().Store(true)
			}
			return
		}
	}
}

// SetDeviceType 更新指定设备的型号，返回是否有变化（用于公网异步补全型号）。
func (m *Manager) SetDeviceType(deviceID, deviceType string) bool {
	if deviceType == "" {
		return false
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	list := m.deviceListPtrLocked()
	for i, d := range *list {
		if d.DeviceID == deviceID && d.DeviceType != deviceType {
			(*list)[i].DeviceType = deviceType
			m.deviceListDirtyPtr().Store(true)
			return true
		}
	}
	return false
}
