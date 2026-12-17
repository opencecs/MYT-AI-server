package adbterm

import (
	"errors"
	"fmt"
	"strings"
	"sync"
	"sync/atomic"
)

// Manager 管理多个 ADB 终端会话（V2 云机容器交互式终端）。
// 会话 ID 由本包生成，前端按 ID 写入输入 / 同步窗口大小 / 关闭。
type Manager struct {
	mu       sync.Mutex
	sessions map[string]*Session
	addr     map[string]string // sessionID → Open 时的 addr（host:port，按主机关闭用）
	seq      atomic.Uint64

	onData func(sessionID string, stream byte, data []byte)
	onExit func(sessionID string, code int)
}

// NewManager 创建会话管理器；onData/onExit 由上层转发到前端（Wails 事件）。
func NewManager(onData func(sessionID string, stream byte, data []byte),
	onExit func(sessionID string, code int)) *Manager {
	return &Manager{
		sessions: make(map[string]*Session),
		addr:     make(map[string]string),
		onData:   onData,
		onExit:   onExit,
	}
}

// Open 建立会话并返回会话 ID
func (m *Manager) Open(addr string, cols, rows int) (string, error) {
	sessionID := fmt.Sprintf("v2t%d", m.seq.Add(1))
	sess, err := DialShell(addr, cols, rows,
		func(stream byte, data []byte) {
			if m.onData != nil {
				m.onData(sessionID, stream, data)
			}
		},
		func(code int) {
			m.remove(sessionID)
			if m.onExit != nil {
				m.onExit(sessionID, code)
			}
		})
	if err != nil {
		return "", err
	}
	m.mu.Lock()
	m.sessions[sessionID] = sess
	m.addr[sessionID] = addr
	m.mu.Unlock()
	return sessionID, nil
}

// CloseByHost 关闭指定主机（addr 的 host 部分，如 "192.168.1.10"）的所有会话。
// 主机离线时由 v2Svc.onHostOffline 调用（终端挂在死主机上只会等超时报错，
// 主动关闭让前端会话立即收到退出，P2-7）。主机无在途会话静默返回 0。
func (m *Manager) CloseByHost(hostIP string) int {
	m.mu.Lock()
	targets := make([]*Session, 0, len(m.sessions))
	for id, a := range m.addr {
		if hostOfAddr(a) == hostIP {
			targets = append(targets, m.sessions[id])
			delete(m.sessions, id)
			delete(m.addr, id)
		}
	}
	m.mu.Unlock()
	for _, s := range targets {
		_ = s.Close()
	}
	return len(targets)
}

// hostOfAddr 取 "host:port" 的 host 部分（IPv4/主机名无括号，LastIndex 即可）。
func hostOfAddr(addr string) string {
	if i := strings.LastIndex(addr, ":"); i > 0 {
		return addr[:i]
	}
	return addr
}

// Write 发送输入数据到指定会话
func (m *Manager) Write(sessionID string, data []byte) error {
	sess := m.get(sessionID)
	if sess == nil {
		return errors.New("终端会话不存在或已关闭")
	}
	return sess.Write(data)
}

// Resize 同步指定会话的窗口大小
func (m *Manager) Resize(sessionID string, cols, rows int) error {
	sess := m.get(sessionID)
	if sess == nil {
		return errors.New("终端会话不存在或已关闭")
	}
	return sess.Resize(cols, rows)
}

// Close 关闭指定会话
func (m *Manager) Close(sessionID string) error {
	m.mu.Lock()
	sess := m.sessions[sessionID]
	delete(m.sessions, sessionID)
	m.mu.Unlock()
	if sess == nil {
		return nil
	}
	return sess.Close()
}

// CloseAll 关闭全部会话（应用退出 / 模式切换清理）
func (m *Manager) CloseAll() {
	m.mu.Lock()
	all := make([]*Session, 0, len(m.sessions))
	for _, s := range m.sessions {
		all = append(all, s)
	}
	m.sessions = make(map[string]*Session)
	m.mu.Unlock()
	for _, s := range all {
		_ = s.Close()
	}
}

func (m *Manager) get(sessionID string) *Session {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.sessions[sessionID]
}

func (m *Manager) remove(sessionID string) {
	m.mu.Lock()
	delete(m.sessions, sessionID)
	delete(m.addr, sessionID)
	m.mu.Unlock()
}
