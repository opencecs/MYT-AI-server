package containerdomain

import "github.com/moyunteng/myt/internal/config"

// 各域 wrapper 的 shared 回退实现（单元测试未装配三域时保持原行为）。
// ContainerStore/NotifyContainers 由 setup 装配时注入统一实现；
// 测试里直接注入 *ContainerDomains 或 *config.Manager 亦可。

// SharedFallback 未注入 ContainerDomains 时回退 shared 配置管理器。
type SharedFallback struct {
	CM   *config.Manager
	Emit func(event string, data any)
}

// Store 返回底层容器存储（跨包只读访问）。
func (f SharedFallback) Store() ContainerMutationStore {
	if f.CM == nil {
		return nil
	}
	return f.CM
}

// Notify 推送三域容器变更事件。
func (f SharedFallback) Notify() {
	if domains := f.domainsOrNull(); domains != nil {
		domains.NotifyUpdated()
		return
	}
	if f.CM != nil && f.Emit != nil {
		f.Emit("androidlist:updated", f.CM.GetAndroidList())
	}
}

var _ ContainerMutationStore = (*config.Manager)(nil)

func (f SharedFallback) domainsOrNull() *ContainerDomains {
	if d, ok := f.Store().(*ContainerDomains); ok {
		return d
	}
	return nil
}
