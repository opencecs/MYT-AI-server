package devicesvc

// 跨域消费口（接口/函数注入，避免 devicesvc 反向依赖 sdkapi 等未迁域）。
// setup.go 装配时注入具体实现；单元测试用桩。

import (
	"time"

	"github.com/moyunteng/myt/internal/sdkapi"
)

// DeviceInfoSource 设备信息查询（sdkapi 域 GetDeviceInfo）+ 密码读写（ipmap）。
type DeviceInfoSource interface {
	GetDeviceInfo(deviceIP string) (*sdkapi.DeviceInfo, error)
	GetDevicePassword(ident string) string
	UpdateDevicePassword(deviceID, deviceIP, password string) error
	UpdateDevicePasswordForIP(deviceIP, password string) error
}

// EmitFn 事件推送函数（对齐 internal/v4host.Scanner.SetEmitter 惯例）。
type EmitFn func(event string, data any)

// refreshDeviceTotalTimeout 设备详情弹窗主动拉取的总超时（4）：抢槽+网络合计
// 兜底（旁路不抢槽，主要是网络；网络层自身 8s 超时，总控略长防抖动叠加）。
const refreshDeviceTotalTimeout = 12 * time.Second
