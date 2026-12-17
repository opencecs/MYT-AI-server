package screencastsvc

// screencast_settings.go — 投屏设置项与辅助查询（从 screencast_service.go 拆出）。

import (
	"fmt"
	"github.com/moyunteng/myt/internal/config"
	"github.com/moyunteng/myt/internal/screencast"
	"log"
)

// SetNoSidebar 设置投屏侧边栏开关（关闭后新开的投屏窗口不启动 WebView2，省 ~80MB/窗口）
func (s *ScreencastServiceWrapper) SetNoSidebar(enabled bool) error {
	return s.cm.SetNoSidebar(enabled)
}

// GetGpuAccel 获取投屏 GPU 硬件加速开关状态
func (s *ScreencastServiceWrapper) GetGpuAccel() bool {
	return s.cm.GetGpuAccel()
}

// SetGpuAccel 设置投屏 GPU 硬件加速开关（关闭后新开投屏走 CPU 软解，兼容性更好但 CPU 占用高）
func (s *ScreencastServiceWrapper) SetGpuAccel(enabled bool) error {
	return s.cm.SetGpuAccel(enabled)
}

// GetSingleCastScale 获取单台投屏窗口大小（倍率，1.0=原生布局，前端滑条 50%~100%）
func (s *ScreencastServiceWrapper) GetSingleCastScale() float64 {
	return s.cm.GetSingleCastScale()
}

// SetSingleCastScale 设置单台投屏窗口大小并持久化（下次单台投屏生效）
func (s *ScreencastServiceWrapper) SetSingleCastScale(scale float64) error {
	return s.cm.SetSingleCastScale(scale)
}

// resolveSlotDeviceIP 把前端传的设备标识规范化为真实主机 IP。
// v2 模式前端 getDeviceId 传序列号（device_id），本地模式传 IP；投屏全链路
// （running 索引/SlotRef/窗口管理）都以 IP 为键，入口必须先解析，否则
// v2 下「未找到容器/未开机」恒现。
func (s *ScreencastServiceWrapper) resolveSlotDeviceIP(deviceIP string) string {
	if dev := s.cm.GetDevice(deviceIP); dev != nil && dev.IP != "" {
		return dev.IP
	}
	if dev := s.cm.GetDeviceByIP(deviceIP); dev != nil && dev.IP != "" {
		return dev.IP
	}
	return deviceIP
}

// normalizeItems 规范化批量条目的 DeviceIP（批量投屏/矩阵入口共用）
func (s *ScreencastServiceWrapper) normalizeItems(items []BatchProjectionItem) []BatchProjectionItem {
	out := make([]BatchProjectionItem, len(items))
	for i, it := range items {
		it.DeviceIP = s.resolveSlotDeviceIP(it.DeviceIP)
		out[i] = it
	}
	return out
}

// findRunningAndroid 从运行列表中查找安卓实例。
// GetRunningAndroids 只取一次快照（单次 O(n)），避免循环内每轮重取造成 O(n²)
// 及两次快照内容不一致的风险。
func (s *ScreencastServiceWrapper) findRunningAndroid(ref screencast.SlotRef) *config.AndroidInfo {
	androids := s.cm.GetRunningAndroids()
	for i := range androids {
		a := androids[i]
		if a.IP == ref.DeviceIP && a.IndexNum == ref.IndexNum {
			return &a
		}
	}
	return nil
}

// buildRunningAndroidIndex 一次性构建运行安卓索引 map，避免批量查询时重复遍历
func (s *ScreencastServiceWrapper) buildRunningAndroidIndex() map[string]config.AndroidInfo {
	idx := make(map[string]config.AndroidInfo)
	for _, a := range s.cm.GetRunningAndroids() {
		key := fmt.Sprintf("%s_%d", a.IP, a.IndexNum)
		idx[key] = a
	}
	return idx
}

// existsInAllList 检查安卓是否存在于全部列表中（未开机）
func (s *ScreencastServiceWrapper) existsInAllList(ref screencast.SlotRef) bool {
	for i := range s.cm.GetAndroidList() {
		a := s.cm.GetAndroidList()[i]
		if a.IP == ref.DeviceIP && a.IndexNum == ref.IndexNum {
			return true
		}
	}
	return false
}

// checkAccessibilityOnce 首次投屏时检查辅助功能权限，未授权则提示并打开设置
func (s *ScreencastServiceWrapper) checkAccessibilityOnce() {
	s.accessibilityMu.Lock()
	if s.accessibilityChecked {
		s.accessibilityMu.Unlock()
		return
	}
	s.accessibilityChecked = true
	s.accessibilityMu.Unlock()

	if !screencast.CheckAccessibilityPermission() {
		log.Printf("[screencast] 辅助功能权限未授权，投屏窗口标题更新将不可用")
		screencast.OpenAccessibilitySettings()
	}
}

// orientationToLandscape 将前端 orientation 字符串转为 Landscape bool
func orientationToLandscape(orientation string) bool {
	return orientation == "landscape"
}
