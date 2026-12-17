package mirrorimg

// 跨域消费口（接口注入，避免 mirrorimg 反向依赖 sdkapi 域）。
// setup.go 装配时注入具体实现。

// PublicTokenSource public 模式网关 token 获取（sdkapi 域 GetPublicToken）。
type PublicTokenSource interface {
	GetPublicToken() (string, error)
}
