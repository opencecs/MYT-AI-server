package discover

import (
	"log"

	"github.com/moyunteng/myt/internal/config"
	"github.com/moyunteng/myt/services/containerdomain"
)

// --- 设备列表与笔记操作 ---

// GetDeviceList 返回设备列表。
func (s *DiscoverServiceWrapper) GetDeviceList() []config.DeviceCache {
	return s.configManager.GetDeviceList()
}

// DeleteDevice 删除单台设备并清三域数据。
func (s *DiscoverServiceWrapper) DeleteDevice(deviceID string) {
	s.removeDeviceData(deviceID)
	s.configManager.DeleteDeviceDetail(deviceID)
	s.configManager.RemoveDeviceFromAllGroups(deviceID) // 分组关联是共享内存态，RemoveDevice 不清（缺口 4）
	s.forgetDeviceRemark(deviceID)
	if s.eventwsDisconnect != nil {
		s.eventwsDisconnect(deviceID) // 断开该设备的 WS 连接
	}
	if s.onDeviceForgotten != nil {
		s.onDeviceForgotten(deviceID) // 清理 devicedetail 等的进程内状态标记（L2）
	}
	log.Printf("[discover] 设备已删除: %s", deviceID)
	if s.app != nil && s.app.Event != nil {
		s.app.Event.Emit("devicelist:updated", s.configManager.GetDeviceList())
		s.notifyContainers()
		s.app.Event.Emit("pendinglist:updated", s.configManager.GetPendingDevices())
	}
}

// removeDeviceData 清设备与三域容器/截图；截图标识必须在设备移除前解析。
func (s *DiscoverServiceWrapper) removeDeviceData(deviceID string) {
	var prefixes []string
	if s.screenshotInvalidate != nil {
		prefixes = append(prefixes, deviceID)
		if dev := s.configManager.GetDevice(deviceID); dev != nil && dev.IP != "" && dev.IP != deviceID {
			prefixes = append(prefixes, dev.IP)
		}
	}
	s.configManager.RemoveDevice(deviceID)
	s.configManager.RemovePendingDevice(deviceID)
	s.containerStore().CleanAndroidsByDevice(deviceID)
	for _, prefix := range prefixes {
		s.screenshotInvalidate(prefix, true)
	}
}

// ToggleDeviceOrder 切换设备置顶/取消置顶。
func (s *DiscoverServiceWrapper) ToggleDeviceOrder(deviceID string, order int) {
	s.configManager.UpdateDeviceOrder(deviceID, order)
}

// SetDevicesOrder 批量设置设备勾选状态（勾选/取消各一批），一次锁内原子落 order，
// 返回写完后的权威设备列表供前端收敛（理由同 SelectAllDevices：order 是勾选的
// 唯一事实源，逐台 ToggleDeviceOrder 会有几十次 IPC + 中间态快照回灌挤掉勾选）。
// 勾选时只给当前 order==0 的设备分配新 order——已勾选设备保持原次序不动，
// 与 SelectAllDevices「补空不重排」的口径一致。
func (s *DiscoverServiceWrapper) SetDevicesOrder(deviceIDs []string, selected bool) []config.DeviceCache {
	ids := make(map[string]struct{}, len(deviceIDs))
	for _, id := range deviceIDs {
		ids[id] = struct{}{}
	}
	orders := make(map[string]int, len(deviceIDs))
	maxOrder := 0
	for _, d := range s.configManager.GetDeviceList() {
		if d.Order > maxOrder {
			maxOrder = d.Order
		}
		_, inBatch := ids[d.DeviceID]
		if selected && inBatch && d.Order == 0 {
			maxOrder++
			orders[d.DeviceID] = maxOrder
		}
		if !selected && inBatch && d.Order > 0 {
			orders[d.DeviceID] = 0
		}
	}
	s.configManager.UpdateDeviceOrders(orders)
	return s.configManager.GetDeviceList()
}

// SelectAllDevices 勾选全部设备（含离线与待认证），返回勾选后的权威列表。
//
// 不按 State 过滤：order 是「勾选」的唯一事实源，单选取舍从不看在线状态
// （2026-09-05 决策：离线设备勾选合法，批量执行时对不可达设备按台失败回报）。
// 旧实现 SelectAllOnline 只给 State==0 的设备写 order，与前端「全选=全部」冲突，
// 于是离线/401（待认证）设备被心跳回灌按 order 收窄 → 表现为"选上又自动取消"。
// 返回权威列表供前端收敛，替代"乐观改写 + 等事件纠偏"。
func (s *DiscoverServiceWrapper) SelectAllDevices() []config.DeviceCache {
	devices := s.configManager.GetDeviceList()
	maxOrder := 0
	for _, d := range devices {
		if d.Order > maxOrder {
			maxOrder = d.Order
		}
	}
	orders := make(map[string]int, len(devices))
	for _, d := range devices {
		if d.Order == 0 {
			maxOrder++
			orders[d.DeviceID] = maxOrder
		}
	}
	s.configManager.UpdateDeviceOrders(orders)
	return s.configManager.GetDeviceList()
}

// DeselectAll 取消全部设备勾选，返回取消后的权威列表（理由同 SelectAllDevices）。
func (s *DiscoverServiceWrapper) DeselectAll() []config.DeviceCache {
	devices := s.configManager.GetDeviceList()
	orders := make(map[string]int, len(devices))
	for _, d := range devices {
		if d.Order > 0 {
			orders[d.DeviceID] = 0
		}
	}
	s.configManager.UpdateDeviceOrders(orders)
	return s.configManager.GetDeviceList()
}

// GetDeviceNote 读取设备备注（客户端本地优先，未设置时回退展示设备 SDK 备注）。
func (s *DiscoverServiceWrapper) GetDeviceNote(deviceID string) string {
	return s.effectiveDeviceNote(deviceID)
}

// SetDeviceNote 设置设备备注（local/public 写设备 SDK，成功同时清理旧本地备注避免遮挡；
// 老 SDK 返回 404 或 v2/v4 模式回退写本地）。
func (s *DiscoverServiceWrapper) SetDeviceNote(deviceID, note string) error {
	return s.setDeviceNoteWithSDK(deviceID, note)
}

// GetAllDeviceNotes 返回全部设备备注（客户端本地备注优先，其次展示设备 SDK 备注）。
func (s *DiscoverServiceWrapper) GetAllDeviceNotes() map[string]string {
	return s.allEffectiveDeviceNotes()
}

// GetAndroidNote 读取容器备注。
func (s *DiscoverServiceWrapper) GetAndroidNote(androidID string) string {
	return s.configManager.GetAndroidNote(androidID)
}

// SetAndroidNote 写入容器备注。
// 备注变更后同步刷新投屏窗口标题（Go 侧统一处理，不依赖前端调用——
// 前端各入口传的标识不一致时标题会静默不更新）。
func (s *DiscoverServiceWrapper) SetAndroidNote(androidID, note string) {
	s.configManager.SetAndroidNote(androidID, note)
	log.Printf("[discover] 安卓备注已更新: %s", androidID)
	if s.onAndroidNoteChanged != nil {
		s.onAndroidNoteChanged(androidID)
	}
	if s.app != nil && s.app.Event != nil {
		s.app.Event.Emit("androidnote:updated", map[string]any{"androidID": androidID, "note": note})
	}
}

// SetOnAndroidNoteChanged 注入容器备注变更回调（setup 装配投屏标题同步）。
func (s *DiscoverServiceWrapper) SetOnAndroidNoteChanged(fn func(androidID string)) {
	s.onAndroidNoteChanged = fn
}

// GetAllAndroidNotes 返回全部容器备注。
func (s *DiscoverServiceWrapper) GetAllAndroidNotes() map[string]string {
	return s.configManager.GetAllAndroidNotes()
}

// GetAndroidList 返回容器列表。
func (s *DiscoverServiceWrapper) GetAndroidList() []config.AndroidInfo {
	return s.configManager.GetAndroidList()
}

// GetRunningAndroids 返回运行中容器。
func (s *DiscoverServiceWrapper) GetRunningAndroids() []config.AndroidInfo {
	return s.configManager.GetRunningAndroids()
}

// GetSlotExpiry 返回设备坑位到期信息。
func (s *DiscoverServiceWrapper) GetSlotExpiry() map[string][]config.SlotExpiry {
	return s.configManager.GetSlotExpiry()
}

// containerStore/notifyContainers：容器域访问兜底（生产注入 *ContainerDomains，
// 测试未装配时回退 shared config.Manager）。
func (s *DiscoverServiceWrapper) containerStore() containerdomain.ContainerMutationStore {
	if s.containers != nil {
		return s.containers
	}
	return s.configManager
}
func (s *DiscoverServiceWrapper) notifyContainers() {
	if domains, ok := s.containers.(*containerdomain.ContainerDomains); ok {
		domains.NotifyUpdated()
		return
	}
	if s.app != nil && s.app.Event != nil {
		s.app.Event.Emit("androidlist:updated", s.configManager.GetAndroidList())
	}
}
