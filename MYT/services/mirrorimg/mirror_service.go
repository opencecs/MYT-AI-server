// Package mirrorimg 镜像域 Wails 服务层：镜像源/本地镜像/固件/上传与
// mytos 客户端工厂分派。
package mirrorimg

import (
	"log"

	"github.com/moyunteng/myt/internal/config"
	"github.com/moyunteng/myt/internal/mirror"
	"github.com/moyunteng/myt/internal/util"
)

type MirrorServiceWrapper struct {
	service       *mirror.Service
	configManager *config.Manager
}

// NewMirrorServiceWrapper 创建镜像源 wrapper。
func NewMirrorServiceWrapper(s *mirror.Service, cm *config.Manager) *MirrorServiceWrapper {
	return &MirrorServiceWrapper{service: s, configManager: cm}
}

// SetTokenGetter 注入登录 token 提供者（V1 镜像接口分类字段依赖）
func (s *MirrorServiceWrapper) SetTokenGetter(fn func() (string, error)) {
	s.service.SetTokenGetter(fn)
}

// LoadCache 从 mirror_cache.json 加载镜像缓存到内存，启动时调用
func (s *MirrorServiceWrapper) LoadCache() {
	cache := s.configManager.GetMirrorCache()
	if len(cache) > 0 {
		s.service.SetCache(cache)
		log.Printf("加载镜像缓存: %d 条", len(cache))
	}
}

// FetchMirrors 实时拉取镜像源列表。
func (s *MirrorServiceWrapper) FetchMirrors() ([]util.MirrorItem, error) {
	result, err := s.service.FetchMirrors()
	if err == nil {
		s.configManager.SetMirrorCache(result)
	}
	return result, err
}

// GetCachedMirrors 返回缓存镜像列表。
func (s *MirrorServiceWrapper) GetCachedMirrors() []util.MirrorItem {
	return s.service.GetCachedMirrors()
}

// GetCachedContainerMirrors 返回缓存中的容器类型镜像
func (s *MirrorServiceWrapper) GetCachedContainerMirrors() []util.MirrorItem {
	return s.service.GetCachedContainerMirrors()
}

// GetCachedEmulatorMirrors 返回缓存中的模拟器专用镜像（sys_ver=="5"）
func (s *MirrorServiceWrapper) GetCachedEmulatorMirrors() []util.MirrorItem {
	return s.service.GetCachedEmulatorMirrors()
}

// StartAutoRefresh 启动周期刷新。
func (s *MirrorServiceWrapper) StartAutoRefresh() {
	s.service.SetOnRefresh(func(items []util.MirrorItem) {
		s.configManager.SetMirrorCache(items)
	})
	s.service.StartAutoRefresh()
}

// StopAutoRefresh 停止周期刷新。
func (s *MirrorServiceWrapper) StopAutoRefresh() {
	s.service.StopAutoRefresh()
}
