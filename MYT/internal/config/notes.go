package config

// --- 设备备注 device_notes.json ---

func (m *Manager) deviceNotesPath() string {
	return m.ConfigDir() + "/device_notes.json"
}

// GetDeviceNote 读取设备备注。
func (m *Manager) GetDeviceNote(deviceID string) string {
	m.mu.RLock()
	defer m.mu.RUnlock()
	return m.deviceNotes[deviceID]
}

// SetDeviceNote 写入设备备注并落档。
func (m *Manager) SetDeviceNote(deviceID, note string) {
	m.mu.Lock()
	defer m.mu.Unlock()

	if note == "" {
		delete(m.deviceNotes, deviceID)
	} else {
		m.deviceNotes[deviceID] = note
	}
	m.deviceNotesDirty.Store(true)
}

// GetAllDeviceNotes 返回全部设备备注。
func (m *Manager) GetAllDeviceNotes() map[string]string {
	m.mu.RLock()
	defer m.mu.RUnlock()
	return m.getDeviceNotesLocked()
}

func (m *Manager) getDeviceNotesLocked() map[string]string {
	result := make(map[string]string, len(m.deviceNotes))
	for k, v := range m.deviceNotes {
		result[k] = v
	}
	return result
}

// --- 设备 SDK 备注缓存 sdk_device_remarks.json ---

func (m *Manager) sdkDeviceRemarksPath() string {
	return m.ConfigDir() + "/sdk_device_remarks.json"
}

// GetSDKDeviceRemark 读取缓存的设备 SDK 备注。
func (m *Manager) GetSDKDeviceRemark(deviceID string) string {
	m.mu.RLock()
	defer m.mu.RUnlock()
	return m.sdkDeviceRemarks[deviceID]
}

// SetSDKDeviceRemark 更新缓存的设备 SDK 备注并标记异步落档；返回是否有实际变化。
func (m *Manager) SetSDKDeviceRemark(deviceID, remark string) bool {
	m.mu.Lock()
	defer m.mu.Unlock()

	if m.sdkDeviceRemarks == nil {
		m.sdkDeviceRemarks = make(map[string]string)
	}
	prev, existed := m.sdkDeviceRemarks[deviceID]
	if remark == "" {
		if !existed {
			return false
		}
		delete(m.sdkDeviceRemarks, deviceID)
	} else {
		if existed && prev == remark {
			return false
		}
		m.sdkDeviceRemarks[deviceID] = remark
	}
	m.sdkDeviceRemarksDirty.Store(true)
	return true
}

// GetAllSDKDeviceRemarks 返回全部缓存的设备 SDK 备注快照。
func (m *Manager) GetAllSDKDeviceRemarks() map[string]string {
	m.mu.RLock()
	defer m.mu.RUnlock()
	return m.getSDKDeviceRemarksLocked()
}

func (m *Manager) getSDKDeviceRemarksLocked() map[string]string {
	result := make(map[string]string, len(m.sdkDeviceRemarks))
	for k, v := range m.sdkDeviceRemarks {
		result[k] = v
	}
	return result
}

// --- 安卓备注 android_notes.json ---

func (m *Manager) androidNotesPath() string {
	return m.ConfigDir() + "/android_notes.json"
}

// GetAndroidNote 读取容器备注。
func (m *Manager) GetAndroidNote(androidID string) string {
	m.mu.RLock()
	defer m.mu.RUnlock()
	return m.androidNotes[androidID]
}

// SetAndroidNote 写入容器备注并落档。
func (m *Manager) SetAndroidNote(androidID, note string) {
	m.mu.Lock()
	defer m.mu.Unlock()

	if note == "" {
		delete(m.androidNotes, androidID)
	} else {
		m.androidNotes[androidID] = note
	}
	m.androidNotesDirty.Store(true)
}

// GetAllAndroidNotes 返回全部容器备注。
func (m *Manager) GetAllAndroidNotes() map[string]string {
	m.mu.RLock()
	defer m.mu.RUnlock()
	return m.getAndroidNotesLocked()
}

func (m *Manager) getAndroidNotesLocked() map[string]string {
	result := make(map[string]string, len(m.androidNotes))
	for k, v := range m.androidNotes {
		result[k] = v
	}
	return result
}

// CleanOrphanNotes 清理不存在的安卓实例备注
func (m *Manager) CleanOrphanNotes(validIDs []string) {
	m.mu.Lock()
	defer m.mu.Unlock()

	validSet := make(map[string]bool, len(validIDs))
	for _, id := range validIDs {
		validSet[id] = true
	}
	changed := false
	for id := range m.androidNotes {
		if !validSet[id] {
			delete(m.androidNotes, id)
			changed = true
		}
	}
	if changed {
		m.androidNotesDirty.Store(true)
	}
}
