package androidlist

import (
	"time"

	"github.com/moyunteng/myt/internal/config"
)

// ContainerStore 隔离「设备发现/在线状态」与「容器写入」：
// 旧实现直接用 config.Manager；main 包的三域实现同步写 shared 与两个 UI owner。
type ContainerStore interface {
	GetDeployMode() string
	GetDeviceList() []config.DeviceCache
	GetOnlineDevices() []config.DeviceCache
	GetDevice(deviceID string) *config.DeviceCache
	GetAndroidList() []config.AndroidInfo
	GetAndroidsByDevice(deviceID string) []config.AndroidInfo
	MergeAndroidList(results []config.DeviceAndroidResult, queryStartedAt time.Time)
	ReplaceAndroidListForDevice(deviceID string, androids []config.AndroidInfo)
	PatchAndroidStatus(deviceID, containerID, status string) (hit, missingAddr bool)
	PatchAndroidName(deviceID, containerID, newName string) bool
	PatchAndroidStats(deviceID string, stats []config.AndroidStatsPatch) (hit int, changed bool)
	RemoveAndroidByContainer(deviceID, containerID string) bool
}
