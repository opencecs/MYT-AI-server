// Package containerdomain 容器三域数据（shared/host/maintenance）：同步维护
// 独立内存视图与统一写入口，owner 域截图服务挂靠于此。
package containerdomain

import (
	"time"

	"github.com/moyunteng/myt/internal/config"
	"github.com/wailsapp/wails/v3/pkg/application"
)

const (
	OwnerShared      = "shared"
	OwnerHost        = "host"
	OwnerMaintenance = "maintenance"
)

// ContainerMutationStore 供 main 包旧 wrapper 在测试无三域注入时回退到 shared。
type ContainerMutationStore interface {
	GetAndroidList() []config.AndroidInfo
	GetAndroidsByDevice(deviceID string) []config.AndroidInfo
	MergeAndroidList([]config.DeviceAndroidResult, time.Time)
	ReplaceAndroidListForDevice(string, []config.AndroidInfo)
	PatchAndroidStatus(string, string, string) (bool, bool)
	PatchAndroidName(string, string, string) bool
	PatchAndroidStats(string, []config.AndroidStatsPatch) (int, bool)
	PatchAndroidTags(string, []string, []string) []string
	RemoveAndroidByContainer(string, string) bool
	RemoveAndroidsByDevice(string) int
	PatchAndroidProfile(string, string, *config.AndroidProfile) bool
	CleanAndroidsByDevice(string)
	PruneAndroidsOutsideDeviceList() int
}

// ContainerDomains 容器单一事实源适配器：
// 收敛历史上的三域副本（shared/host/maintenance 三份内存存储 + 3 倍深拷贝 + 3 条全量广播）
// 为单一 config.Manager 存储与单条 androidlist:updated 广播，彻底消除 3 倍写放大与 IPC 膨胀。
type ContainerDomains struct {
	cm   *config.Manager
	app  *application.App
	emit func(event string, data any)
}

// NewContainerDomains 创建容器域适配器（直接以 cm 为唯一事实源）。
func NewContainerDomains(cm *config.Manager) *ContainerDomains {
	return &ContainerDomains{cm: cm}
}

// SetApp 注入 Wails 应用实例。
func (d *ContainerDomains) SetApp(app *application.App) { d.app = app }

// GetDeployMode 返回部署模式。
func (d *ContainerDomains) GetDeployMode() string { return d.cm.GetDeployMode() }

// GetDeviceList 返回设备列表快照。
func (d *ContainerDomains) GetDeviceList() []config.DeviceCache {
	return d.cm.GetDeviceList()
}

// GetOnlineDevices 返回在线设备。
func (d *ContainerDomains) GetOnlineDevices() []config.DeviceCache {
	return d.cm.GetOnlineDevices()
}

// GetDevice 按 deviceID 查设备。
func (d *ContainerDomains) GetDevice(deviceID string) *config.DeviceCache {
	return d.cm.GetDevice(deviceID)
}

// GetDeviceByIP 按 IP 查设备。
func (d *ContainerDomains) GetDeviceByIP(ip string) *config.DeviceCache {
	return d.cm.GetDeviceByIP(ip)
}

func isValidOwner(owner string) bool {
	return owner == OwnerHost || owner == OwnerMaintenance
}

func (d *ContainerDomains) ownerStore(owner string) (ScreenshotTargetSource, bool) {
	if !isValidOwner(owner) {
		return nil, false
	}
	return d.cm, true
}

// GetAndroidListForOwner 返回指定 owner 域容器列表（直读单一事实源，返回深拷贝）。
func (d *ContainerDomains) GetAndroidListForOwner(owner string) []config.AndroidInfo {
	if !isValidOwner(owner) {
		return nil
	}
	return d.cm.GetAndroidList()
}

// GetAndroidsByDeviceForOwner 返回指定 owner 域指定设备容器。
func (d *ContainerDomains) GetAndroidsByDeviceForOwner(owner, deviceID string) []config.AndroidInfo {
	if !isValidOwner(owner) {
		return nil
	}
	return d.cm.GetAndroidsByDevice(deviceID)
}

// GetRunningAndroidsForOwner 返回指定 owner 域运行中容器。
func (d *ContainerDomains) GetRunningAndroidsForOwner(owner string) []config.AndroidInfo {
	if !isValidOwner(owner) {
		return nil
	}
	return d.cm.GetRunningAndroids()
}

func (d *ContainerDomains) GetAndroidList() []config.AndroidInfo { return d.cm.GetAndroidList() }

// GetAndroidsByDevice 返回指定设备容器。
func (d *ContainerDomains) GetAndroidsByDevice(deviceID string) []config.AndroidInfo {
	return d.cm.GetAndroidsByDevice(deviceID)
}

// GetRunningAndroids 返回运行中容器。
func (d *ContainerDomains) GetRunningAndroids() []config.AndroidInfo {
	return d.cm.GetRunningAndroids()
}

// MergeAndroidList 合并一轮查询结果（输入浅防污染拷贝一次，仅写单一事实源）。
func (d *ContainerDomains) MergeAndroidList(results []config.DeviceAndroidResult, started time.Time) {
	d.cm.MergeAndroidList(config.CloneDeviceAndroidResults(results), started)
}

// ReplaceAndroidListForDevice 替换指定设备容器。
func (d *ContainerDomains) ReplaceAndroidListForDevice(deviceID string, androids []config.AndroidInfo) {
	d.cm.ReplaceAndroidListForDevice(deviceID, androids)
}

// PatchAndroidStatus 更新容器状态。
func (d *ContainerDomains) PatchAndroidStatus(deviceID, containerID, status string) (bool, bool) {
	return d.cm.PatchAndroidStatus(deviceID, containerID, status)
}

// PatchAndroidName 原地更新容器名称。
func (d *ContainerDomains) PatchAndroidName(deviceID, containerID, newName string) bool {
	return d.cm.PatchAndroidName(deviceID, containerID, newName)
}

// PatchAndroidStats 批量更新容器资源占用。
func (d *ContainerDomains) PatchAndroidStats(deviceID string, stats []config.AndroidStatsPatch) (int, bool) {
	return d.cm.PatchAndroidStats(deviceID, stats)
}

// PatchAndroidTags 更新容器标签。
func (d *ContainerDomains) PatchAndroidTags(deviceID string, names []string, tags []string) []string {
	return d.cm.PatchAndroidTags(deviceID, names, tags)
}

// RemoveAndroidByContainer 按 containerID 删除容器。
func (d *ContainerDomains) RemoveAndroidByContainer(deviceID, containerID string) bool {
	return d.cm.RemoveAndroidByContainer(deviceID, containerID)
}

// RemoveAndroidsByDevice 删除指定设备全部容器。
func (d *ContainerDomains) RemoveAndroidsByDevice(deviceID string) int {
	return d.cm.RemoveAndroidsByDevice(deviceID)
}

// PatchAndroidProfile 更新容器设备档案。
func (d *ContainerDomains) PatchAndroidProfile(deviceID, containerID string, profile *config.AndroidProfile) bool {
	return d.cm.PatchAndroidProfile(deviceID, containerID, profile)
}

// CleanAndroidsByDevice 清空指定设备容器。
func (d *ContainerDomains) CleanAndroidsByDevice(deviceID string) {
	d.cm.CleanAndroidsByDevice(deviceID)
}

// PruneAndroidsOutsideDeviceList 裁剪孤儿容器（模式切换）。
func (d *ContainerDomains) PruneAndroidsOutsideDeviceList() int {
	return d.cm.PruneAndroidsOutsideDeviceList()
}

// SetAndroidList 整体替换容器列表。
func (d *ContainerDomains) SetAndroidList(androids []config.AndroidInfo) {
	d.cm.SetAndroidList(androids)
}

// NotifyUpdated 统一容器变更通知出口：只发单条 androidlist:updated，消除 3 倍全量序列化与 IPC。
func (d *ContainerDomains) NotifyUpdated() {
	emit := d.emit
	if emit == nil {
		if d.app == nil || d.app.Event == nil {
			return
		}
		emit = func(event string, data any) { d.app.Event.Emit(event, data) }
	}
	emit("androidlist:updated", d.cm.GetAndroidList())
}

// SetEmitForTest 测试注入事件出口（绕过 application.App 依赖）。
func (d *ContainerDomains) SetEmitForTest(fn func(event string, data any)) { d.emit = fn }
