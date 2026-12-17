package discover

// 跨域消费口（接口/函数注入，避免 discover 反向依赖 sdkapi/payment/devicesvc 域）。
// setup.go 装配时注入具体实现；单元测试用桩。

import (
	"context"
	"time"

	"github.com/moyunteng/myt/internal/cloudapi"
	"github.com/moyunteng/myt/internal/account/payment"
	"github.com/moyunteng/myt/internal/v4host"
	"github.com/moyunteng/myt/services/containerdomain"
	"github.com/moyunteng/myt/services/devicesvc"
)

// CloudAccess public 模式网关访问（sdkapi 域提供）。
type CloudAccess interface {
	EnsureCloudLogin() error
	CloudClient() *cloudapi.Client
	GetDevicePassword(deviceID string) string
}

// DeviceRemarkClient 设备备注 SDK 读写客户端（internal/sdkapi.Client 满足该接口）。
type DeviceRemarkClient interface {
	GetDeviceRemark() (string, error)
	SetDeviceRemark(remark string) (string, error)
}

// RemarkClientFactory 按设备目标（local=IP，public=deviceID）构造备注 SDK 客户端。
type RemarkClientFactory func(target string, timeout time.Duration) DeviceRemarkClient

// BindStatusSource 绑定状态查询（payment 域提供）。
type BindStatusSource interface {
	IsLoggedIn() bool
	GetDeviceBindStatus(deviceIDs []string) ([]payment.DeviceBindInfo, error)
}

// ScreenshotInvalidator 设备删除时同步清截图缓存（devicesvc 域提供）。
type ScreenshotInvalidator func(ipPrefix string, deselect bool) []string

// v4Scanner/v4Prober 类型别名（setup 注入 V4ServiceWrapper 的方法值）。
type (
	V4Scanner func(ctx context.Context, commitValid func() bool) error
	V4Prober  func(ctx context.Context, ips []string) ([]v4host.Info, []string)
)

var (
	_ containerdomain.ContainerMutationStore // 引用校验
	_ devicesvc.EmitFn
)
