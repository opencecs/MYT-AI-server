package config

// CloneAndroidList 为三域 fan-out 提供独立输入，包含算法会读取/继承的引用字段。
func CloneAndroidList(list []AndroidInfo) []AndroidInfo {
	if list == nil {
		return nil
	}
	result := make([]AndroidInfo, len(list))
	for i, a := range list {
		result[i] = a
		if a.Tags != nil {
			result[i].Tags = append([]string{}, a.Tags...)
		}
		if a.PortBindings != nil {
			result[i].PortBindings = make(map[string][]PortBinding, len(a.PortBindings))
			for key, bindings := range a.PortBindings {
				if bindings != nil {
					result[i].PortBindings[key] = append([]PortBinding{}, bindings...)
				}
			}
		}
		result[i].Profile = CloneAndroidProfile(a.Profile)
	}
	return result
}

// CloneDeviceAndroidResults 深拷贝查询结果（防跨域共享引用）。
func CloneDeviceAndroidResults(results []DeviceAndroidResult) []DeviceAndroidResult {
	if results == nil {
		return nil
	}
	cloned := make([]DeviceAndroidResult, len(results))
	for i, r := range results {
		cloned[i] = DeviceAndroidResult{DeviceID: r.DeviceID, Androids: CloneAndroidList(r.Androids)}
	}
	return cloned
}

// CloneAndroidStats 深拷贝资源占用。
func CloneAndroidStats(stats []AndroidStatsPatch) []AndroidStatsPatch {
	if stats == nil {
		return nil
	}
	cloned := make([]AndroidStatsPatch, len(stats))
	for i, patch := range stats {
		cloned[i] = patch
		cloned[i].Tags = append([]string(nil), patch.Tags...)
	}
	return cloned
}

// CloneAndroidProfile 深拷贝设备档案。
func CloneAndroidProfile(profile *AndroidProfile) *AndroidProfile {
	if profile == nil {
		return nil
	}
	copy := *profile
	return &copy
}
