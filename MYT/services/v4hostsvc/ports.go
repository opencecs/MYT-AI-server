package v4hostsvc

// 跨域消费口与共享原语。
// scanGuard 复制自 v2 域 v2_service_guard.go（不与 v2 共享实例，见 v4_service.go 注释）。

import (
	"context"
	"sync"
	"time"

	"github.com/moyunteng/myt/services/containerdomain"
)

// scanGuard v2 扫描/状态刷新的互斥守卫（v4 域本地副本：同一时刻只允许一个
// 扫描/刷新批次；用户扫描抢占后台批次）。原 v2_service_guard.go 的精简版
// ——v4 只用 tryLock/cancelOwner/waitDone/unlock，busy/attachCancel 同款保留。
type scanGuard struct {
	mu     sync.Mutex
	owner  string
	cancel context.CancelFunc
	done   chan struct{}
}

func (g *scanGuard) tryLock(owner string) (ok bool, cur string) {
	g.mu.Lock()
	defer g.mu.Unlock()
	if g.owner != "" {
		return false, g.owner
	}
	g.owner = owner
	g.done = make(chan struct{})
	return true, ""
}

func (g *scanGuard) busy() bool {
	g.mu.Lock()
	defer g.mu.Unlock()
	return g.owner != ""
}

func (g *scanGuard) attachCancel(cancel context.CancelFunc) {
	g.mu.Lock()
	g.cancel = cancel
	g.mu.Unlock()
}

func (g *scanGuard) cancelOwner() {
	g.mu.Lock()
	if g.cancel != nil {
		g.cancel()
	}
	g.mu.Unlock()
}

func (g *scanGuard) waitDone(timeout time.Duration) {
	g.mu.Lock()
	done := g.done
	g.mu.Unlock()
	if done == nil {
		return
	}
	select {
	case <-done:
	case <-time.After(timeout):
	}
}

func (g *scanGuard) unlock() {
	g.mu.Lock()
	if g.cancel != nil {
		g.cancel()
	}
	g.owner = ""
	g.cancel = nil
	if g.done != nil {
		close(g.done)
		g.done = nil
	}
	g.mu.Unlock()
}

// 跨域消费口：容器域写入口（containerMutationStore 接口在 containerdomain 包）。
type ContainerStore = containerdomain.ContainerMutationStore

// ClipboardSink 剪贴板回灌落点（sdkapi 域提供：防回声 + 写系统剪贴板 + 推事件）。
// 原 v4ws_adapter 直接持有 *SdkApiServiceWrapper；改接口注入断依赖。
type ClipboardSink interface {
	OnV4ClipboardPush(hostIP, instanceKey, text string)
}

// ScreenshotInvalidator 实例状态变化 → 清该实例截图缓存 + 立即重抓（devicesvc 域）。
type ScreenshotInvalidator func(hostIP, containerID string)

var _ = context.Background
