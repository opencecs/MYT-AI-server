package sdkapi

// 跨域消费口（接口注入，避免 sdkapi 反向依赖 mirror/iscsi/mytagent 域）。
// setup.go 装配时注入具体实现。

import (
	"time"

	"github.com/moyunteng/myt/internal/sdkapi"
	"github.com/moyunteng/myt/services/containerdomain"
	"github.com/moyunteng/myt/services/mirrorimg"
	"github.com/moyunteng/myt/services/sdkapi/file"
)

// MirrorLookup 镜像缓存查询（权威定义在 mirrorimg 包，别名便于本包书写）。
type MirrorLookup = mirrorimg.MirrorLookup

// IscsiOps iSCSI 无盘操作（iscsi 域提供，任务队列挂载/卸载用）。
type IscsiOps interface {
	MountIscsi(deviceIP, portal, iqn string, autoInit bool, localIP string) (*sdkapi.IscsiMountResult, error)
	UmountIscsi(deviceIP, portal, iqn string, force bool) (*sdkapi.IscsiUmountResult, error)
	GetIscsiStatus(deviceIP string) (*sdkapi.IscsiStorageStatus, error)
}

// MytAgentTokenSource 预留（public 模式魔云腾账号来源）；当前无读取点。
type MytAgentTokenSource interface{}

// ClientFactory 创建带密码的 SDK 客户端（iscsi/maintenance 等域消费，导出给 setup）。
type ClientFactory interface {
	NewClient(deviceIP string) *sdkapi.Client
	NewClientWithTimeout(deviceIP string, timeout time.Duration) *sdkapi.Client
	GetDevicePassword(deviceIP string) string
	GetDeviceIDByIP(deviceIP string) string
}

// v4 域消费口：V4Indexer / V4ClipboardEcho 类型定义见 v4support.go
//（与 v4ws 适配层共享同一份实例，setup 注入）。

var _ = containerdomain.OwnerShared

// NewMytosClientForAndroid / NewPublicMytosClientForAndroid：mytos 客户端工厂
// （权威实现在 mirrorimg 包；file 子包与根包 sdkapi 消费方共用别名）。
var (
	NewMytosClientForAndroid       = mirrorimg.NewMytosClientForAndroid
	NewPublicMytosClientForAndroid = mirrorimg.NewPublicMytosClientForAndroid
)

// FileService 权威实现在 file 子包（别名，setup 装配用）。
type FileService = file.FileService

// NewFileService 创建文件管理服务。
var NewFileService = file.NewFileService
