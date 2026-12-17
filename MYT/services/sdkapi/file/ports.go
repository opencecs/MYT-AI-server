package file

// 跨域消费口（避免 file 子包反向依赖父包 sdkapi）。

import (
	"time"

	mytsdkapi "github.com/moyunteng/myt/internal/sdkapi"
)

// ClientFactory SDK 客户端工厂 + 设备密码/公网 token（父包 *SdkApiServiceWrapper 满足）。
// 接口复制自父包 ports.go（Go 不允许子包引用父包导出别名构成环时的直接复用）。
type ClientFactory interface {
	NewClient(deviceIP string) *mytsdkapi.Client
	NewClientWithTimeout(deviceIP string, timeout time.Duration) *mytsdkapi.Client
	GetDevicePassword(deviceIP string) string
	GetDeviceIDByIP(deviceIP string) string
	GetPublicToken() (string, error)
}
