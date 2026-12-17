package adbterm

import (
	"errors"
	"fmt"
	"net"
	"strings"
	"sync"
	"time"
)

// dialTimeout ADB 建连超时（局域网直连，实测毫秒级）
const dialTimeout = 8 * time.Second

// shellDestinations OPEN 目标候选（按优先级尝试，全部在 ADB 通道内协商）：
//  1. shell,v2,pty  —— v2 协议 + PTY（stdout/stderr 分离、退出码、窗口大小）
//  2. shell,v2,raw  —— v2 协议无 PTY（老 adbd 不接受 pty 关键字时）
//  3. shell:       —— 原生 raw PTY（无退出码，仅输出）
var shellDestinations = []string{"shell,v2,pty:", "shell,v2,raw:", "shell:"}

// Session 一个 ADB shell 会话（交互式 PTY）
type Session struct {
	conn     net.Conn
	localID  uint32
	remoteID uint32
	v2       bool // 是否 shell_v2 协议（决定 WRTE 载荷是否带 5 字节消息头）
	onData   func(stream byte, data []byte)
	onExit   func(code int)

	writeMu   sync.Mutex
	connMu    sync.Mutex // conn 级互斥：writePacket 调用点全走它，保证单帧原子性
	closeOnce sync.Once
	exitOnce  sync.Once
	closed    chan struct{}

	// maxPeerPayload 设备端 CNXN 宣告的最大包载荷；未收到/异常时保守取 4096
	maxPeerPayload uint32
}

// DialShell 连接 adb 端口并打开交互式 shell。
// onData：stream = shStdout(1) / shStderr(2)；onExit：shell 退出码。
func DialShell(addr string, cols, rows int, onData func(stream byte, data []byte), onExit func(code int)) (*Session, error) {
	conn, err := net.DialTimeout("tcp", addr, dialTimeout)
	if err != nil {
		return nil, fmt.Errorf("连接 ADB 端口失败（%s）: %w", addr, err)
	}
	s := &Session{
		conn:   conn,
		onData: onData,
		onExit: onExit,
		closed: make(chan struct{}),
	}
	if err := s.handshake(); err != nil {
		conn.Close()
		return nil, err
	}
	// OPEN 成功后立即发初始窗口大小：设备端 pty 默认 80 列做行编辑，
	// 不同步会让 xterm 按浮窗宽度解析 → 折行/重绘错位。
	// Resize 自带 v2 判断，OPEN 回退到 raw/shell 模式时自动跳过。
	_ = s.Resize(cols, rows)
	go s.readLoop()
	return s, nil
}

// handshake 完成 CNXN 协商 + OPEN shell 并等待 OKAY
func (s *Session) handshake() error {
	if err := writePacket(s.conn, cmdCNXN, adbVersion, maxPayload,
		cnxnPayload("shell_v2,cmd,stat,ls_v2")); err != nil {
		return fmt.Errorf("ADB 握手失败: %w", err)
	}
	// 等 CNXN：AUTH 表示设备要求签名认证（容器 adbd 实测无需认证）
	s.conn.SetReadDeadline(time.Now().Add(dialTimeout))
	for {
		p, err := readPacket(s.conn)
		if err != nil {
			return fmt.Errorf("ADB 握手无响应: %w", err)
		}
		if p.cmd == cmdAUTH {
			return errors.New("设备要求 ADB 认证（该容器未开放免认证 adb）")
		}
		if p.cmd == cmdCNXN {
			// 记录设备端宣告的最大包载荷（异常值回退保守默认）
			if p.arg1 > 0 && p.arg1 <= maxPayload {
				s.maxPeerPayload = p.arg1
			}
			break
		}
	}

	// 逐个候选目标尝试 OPEN，直到设备回 OKAY
	var lastErr error
	for _, dest := range shellDestinations {
		s.localID = 1
		payload := append([]byte(dest), 0)
		if err := writePacket(s.conn, cmdOPEN, s.localID, 0, payload); err != nil {
			return fmt.Errorf("ADB 打开 shell 失败: %w", err)
		}
		s.conn.SetReadDeadline(time.Now().Add(dialTimeout))
		opened := false
		for {
			p, err := readPacket(s.conn)
			if err != nil {
				lastErr = fmt.Errorf("ADB 打开 shell 无响应: %w", err)
				break
			}
			if p.cmd == cmdOKAY {
				s.remoteID = p.arg0
				s.v2 = strings.Contains(dest, "v2")
				opened = true
				break
			}
			if p.cmd == cmdCLSE {
				lastErr = fmt.Errorf("设备拒绝 shell 目标 %q", strings.TrimSuffix(dest, ":"))
				break
			}
		}
		if opened {
			s.conn.SetReadDeadline(time.Time{}) // 清除握手期读超时（交互会话常驻）
			return nil
		}
	}
	if lastErr == nil {
		lastErr = errors.New("ADB 打开 shell 失败")
	}
	return lastErr
}

// writePacketLocked 在 connMu 保护下发送一帧（conn 写原子性保障）。
// writeMu 只管业务写顺序（分片/Resize 不可交错），connMu 只管 conn 写原子；
// 两者分开，ACK 等小帧不会被大 payload 写阻塞排队。
func (s *Session) writePacketLocked(cmd, arg0, arg1 uint32, data []byte) error {
	s.connMu.Lock()
	defer s.connMu.Unlock()
	return writePacket(s.conn, cmd, arg0, arg1, data)
}

// sendAck 回流控 ACK：只抢 connMu，不碰 writeMu——readLoop 永不因 Write
// 持锁而阻塞在锁上，消除「Write 等写锁 / ACK 抢写锁」的死锁环
func (s *Session) sendAck(ackID, peerID uint32) {
	_ = s.writePacketLocked(cmdOKAY, ackID, peerID, nil)
}

// readLoop 持续读包：输出回调 / 退出回调 / 流控 ACK
func (s *Session) readLoop() {
	defer s.finish(0)
	for {
		p, err := readPacket(s.conn)
		if err != nil {
			return
		}
		switch p.cmd {
		case cmdWRTE:
			// 流控：arg1 非 0 表示对端期待 ACK（不抢 writeMu，见 sendAck）
			if p.arg1 != 0 {
				s.sendAck(p.arg1, p.arg0)
			}
			if !s.v2 {
				if len(p.data) > 0 {
					s.onData(shStdout, p.data)
				}
				continue
			}
			// 一个 WRTE 可打包多条 shell_v2 消息（设备会把回显/输出合并发送），
			// 必须循环解析——只取第一条会丢掉换行与后续输出（表现为「不换行」）
			s.handleShellPayload(p.data)
		case cmdCLSE:
			s.finish(0)
			return
		}
	}
}

// handleShellPayload 解析一个 WRTE 载荷中的全部 shell_v2 消息
func (s *Session) handleShellPayload(data []byte) {
	for len(data) >= 5 {
		stream, payload, ok := parseShellMessage(data)
		if !ok {
			return
		}
		switch stream {
		case shStdout, shStderr:
			if len(payload) > 0 {
				s.onData(stream, payload)
			}
		case shExit:
			code := 0
			if len(payload) > 0 {
				code = int(payload[0])
			}
			s.finish(code)
		}
		data = data[5+len(payload):]
	}
}

// writeMaxPayload 单次 WRTE 允许的载荷上限：本地与设备端宣告值取小，
// 再扣除 shell_v2 消息头（5 字节）；原始 shell 模式无消息头，全额可用。
// 设备端未协商（0）时保守取 4096。
func (s *Session) writeMaxPayload() int {
	limit := s.maxPeerPayload
	if limit <= shellHeaderLen || limit > maxPayload {
		limit = defaultMaxPeerPayload
	}
	if s.v2 {
		return int(limit) - shellHeaderLen
	}
	return int(limit)
}

// Write 发送标准输入（xterm 的按键数据）。
// 超过单包上限时分片循环发送：每片独立 shellMessage+WRTE，全程持 writeMu
// 保证分片顺序（不等待对端 OKAY，与原有单帧写入语义一致——原实现 WRTE 后
// 即返回，流控 ACK 由 readLoop 异步回）。
func (s *Session) Write(data []byte) error {
	if len(data) == 0 {
		return nil
	}
	s.writeMu.Lock()
	defer s.writeMu.Unlock()
	select {
	case <-s.closed:
		return errors.New("会话已关闭")
	default:
	}
	chunkSize := s.writeMaxPayload()
	for len(data) > 0 {
		chunk := data
		if len(chunk) > chunkSize {
			chunk = chunk[:chunkSize]
		}
		payload := chunk
		if s.v2 {
			payload = shellMessage(shStdin, chunk)
		}
		if err := s.writePacketLocked(cmdWRTE, s.localID, s.remoteID, payload); err != nil {
			return err
		}
		data = data[len(chunk):]
	}
	return nil
}

// Resize 同步 PTY 窗口大小（仅 v2 协议支持，raw 模式忽略）
func (s *Session) Resize(cols, rows int) error {
	if !s.v2 || cols <= 0 || rows <= 0 {
		return nil
	}
	s.writeMu.Lock()
	defer s.writeMu.Unlock()
	select {
	case <-s.closed:
		return nil
	default:
	}
	return s.writePacketLocked(cmdWRTE, s.localID, s.remoteID,
		shellMessage(shWindowSize, windowSize(rows, cols)))
}

// Close 关闭会话（通知设备不再输入并断开连接）
func (s *Session) Close() error {
	s.closeOnce.Do(func() {
		s.writeMu.Lock()
		if s.v2 {
			_ = s.writePacketLocked(cmdWRTE, s.localID, s.remoteID, shellMessage(shCloseStdin, nil))
		}
		_ = s.writePacketLocked(cmdCLSE, s.localID, s.remoteID, nil)
		s.writeMu.Unlock()
		close(s.closed)
		_ = s.conn.Close()
	})
	return nil
}

// finish 结束会话（退出回调只触发一次）
func (s *Session) finish(code int) {
	s.exitOnce.Do(func() {
		if s.onExit != nil {
			s.onExit(code)
		}
	})
}
