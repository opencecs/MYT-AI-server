package mytagent

import (
	"fmt"
	"log"
	"sync"

	"github.com/moyunteng/myt/internal/agent"
	"github.com/wailsapp/wails/v3/pkg/application"
)

// AgentServiceWrapper Agent 维护（卸载/状态查询）的 Wails Service
type AgentServiceWrapper struct {
	app *application.App

	installMu    sync.Mutex
	installingIP map[string]bool
}

// NewAgentServiceWrapper 创建旧 Hermes Agent 卸载服务。
func NewAgentServiceWrapper() *AgentServiceWrapper {
	return &AgentServiceWrapper{installingIP: make(map[string]bool)}
}

// SetApp 注入 Wails 应用实例（进度事件）。
func (s *AgentServiceWrapper) SetApp(app *application.App) { s.app = app }

func (s *AgentServiceWrapper) emitProgress(progress agent.InstallProgress) {
	if s.app != nil {
		s.app.Event.Emit("agent:install-progress", progress)
	}
}

func (s *AgentServiceWrapper) progressCallback(deviceIP string) agent.ProgressCallback {
	return func(p agent.InstallProgress) { p.DeviceIP = deviceIP; s.emitProgress(p) }
}

func (s *AgentServiceWrapper) tryLockInstall(deviceIP string) bool {
	s.installMu.Lock()
	defer s.installMu.Unlock()
	if s.installingIP[deviceIP] {
		return false
	}
	s.installingIP[deviceIP] = true
	return true
}

func (s *AgentServiceWrapper) unlockInstall(deviceIP string) {
	s.installMu.Lock()
	delete(s.installingIP, deviceIP)
	s.installMu.Unlock()
}

// emitFailure 推送失败终态进度：整体 Done/Success=false + Error，步骤占位
// （与 uninstall 步骤数一致，前端步骤列表渲染不塌）。
func (s *AgentServiceWrapper) emitFailure(deviceIP, msg string, cb agent.ProgressCallback) {
	p := agent.NewFailedProgress("uninstall", msg)
	p.DeviceIP = deviceIP
	if cb != nil {
		cb(p)
		return
	}
	s.emitProgress(p)
}

// ---------- 状态查询 ----------

// GetAgentStatus 查询设备旧 Agent 安装状态。
func (s *AgentServiceWrapper) GetAgentStatus(deviceIP string) (*agent.AgentStatus, error) {
	return agent.GetAgentStatus(deviceIP)
}

// ---------- 卸载 ----------

// UninstallAgent 批量卸载设备旧 Agent（进度经事件推送）。
func (s *AgentServiceWrapper) UninstallAgent(deviceIP string) error {
	if !s.tryLockInstall(deviceIP) {
		return fmt.Errorf("设备 %s 正在卸载中，请勿重复操作", deviceIP)
	}
	go func() {
		defer s.unlockInstall(deviceIP)
		cb := s.progressCallback(deviceIP)
		result, err := agent.Uninstall(deviceIP, cb)
		// 失败终态必须推给前端（progressCallback 即 agent:install-progress 事件
		// 通道）：只 log 会话状态会停留在进行中、误显示成功。
		if err != nil {
			log.Printf("[agent] 卸载失败: %v", err)
			s.emitFailure(deviceIP, err.Error(), cb)
			return
		}
		if !result.Success {
			log.Printf("[agent] 卸载失败: %s", result.Message)
			s.emitFailure(deviceIP, result.Message, cb)
		}
	}()
	return nil
}
