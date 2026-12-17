package paymentauth

// 跨域消费口（接口注入，避免 paymentauth 反向依赖 discover/app 域）。
// setup.go 装配时注入具体实现。

import (
	"github.com/moyunteng/myt/internal/clientreport"
)

// BindStatusPoller 绑定状态轮询（discover 域提供，同 discover.BindStatusSource 的对偶）。
type BindStatusPoller interface {
	StartBindStatusPoll()
	StopBindStatusPoll()
}

// DeployModeSetter 退出登录时切回 local 模式（app 域提供）。
type DeployModeSetter interface {
	SetDeployMode(mode string) error
}

var _ = clientreport.Reporter{}
