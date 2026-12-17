package main

import (
	"encoding/binary"
	"fmt"
	"net"
	"strings"
	"sync"
	"time"
)

const ctrlVersion = "LGCtrlV01"

const ctrlQueueCap = 128

// ControlChannel manages UDP/TCP control connection to remote device.
type ControlChannel struct {
	mu      sync.Mutex
	useTCP  bool
	conn    net.Conn
	udpConn *net.UDPConn
	// primaryAddr is resolved address for primary target (WriteTo).
	primaryAddr *net.UDPAddr
	targets     []net.Addr
	primary     string
	slaves      *slaveFanout

	// 保序发送队列（替代固定 channel）：
	// 1. 队尾连续 MsgMouseMotion 自动合并为最新坐标（消除高刷鼠标/群控拖尾延迟）；
	// 2. 满队列时只驱逐最老的 MsgMouseMotion，确保 MOUSEKEY/KEYCMD/KEYBOARD 等关键离散事件绝不被挤丢，
	//    且严格维持 Down -> Move -> Up 的 FIFO 因果顺序。
	qMu       sync.Mutex
	qCond     *sync.Cond
	q         [][]byte
	qClosed   bool
	done      chan struct{}
	closeOnce sync.Once // prevents double-close panic on done

	wg sync.WaitGroup // tracks sendLoop and tcpReadLoop goroutines

	// OnDisconnect is called when the TCP connection is lost.
	OnDisconnect func()
}

// NewControlChannel creates a new control channel.
func NewControlChannel(useTCP bool) *ControlChannel {
	c := &ControlChannel{
		useTCP: useTCP,
		q:      make([][]byte, 0, ctrlQueueCap),
		done:   make(chan struct{}),
		slaves: newSlaveFanout(nil),
	}
	c.qCond = sync.NewCond(&c.qMu)
	return c
}

// Connect establishes the control connection.
func (c *ControlChannel) Connect(host string, port int) error {
	c.mu.Lock()
	defer c.mu.Unlock()

	addr := net.JoinHostPort(host, fmt.Sprintf("%d", port))
	c.primary = addr

	proto := "UDP"
	if c.useTCP {
		proto = "TCP"
	}
	logf("[ctrl] connecting to %s (%s)...\n", addr, proto)

	if c.useTCP {
		conn, err := net.DialTimeout("tcp", addr, 5*time.Second)
		if err != nil {
			return fmt.Errorf("ctrl tcp connect: %w", err)
		}
		// TCP_NODELAY: 禁用 Nagle 算法，小包（鼠标/键盘事件）立即发送，降低延迟
		if tc, ok := conn.(*net.TCPConn); ok {
			tc.SetNoDelay(true)
		}
		c.conn = conn

		// TCP handshake: [length_byte]["LGCtrlV01\0"]
		id := []byte(ctrlVersion)
		handshake := make([]byte, 0, 2+len(id))
		handshake = append(handshake, byte(1+len(id)+1)) // length
		handshake = append(handshake, id...)
		handshake = append(handshake, 0) // null terminator
		if _, err := conn.Write(handshake); err != nil {
			conn.Close()
			return fmt.Errorf("ctrl tcp handshake: %w", err)
		}
		logf("[ctrl] TCP connected and handshake sent\n")
	} else {
		udpAddr, err := net.ResolveUDPAddr("udp", addr)
		if err != nil {
			return fmt.Errorf("ctrl resolve udp: %w", err)
		}
		// Use unconnected UDP socket so WriteTo works for batch targets.
		// DialUDP creates a connected socket; on Windows, WriteTo on a
		// connected UDP socket always returns an error.
		conn, err := net.ListenUDP("udp", nil)
		if err != nil {
			return fmt.Errorf("ctrl udp listen: %w", err)
		}
		c.udpConn = conn
		c.primaryAddr = udpAddr
		logf("[ctrl] UDP socket ready to %s\n", addr)
	}

	// Add primary target
	if c.useTCP && c.conn != nil {
		c.targets = []net.Addr{c.conn.RemoteAddr()}
	} else if c.primaryAddr != nil {
		c.targets = []net.Addr{c.primaryAddr}
	}

	c.wg.Add(1)
	go c.sendLoop()

	// For TCP, start a read loop to detect disconnection.
	// The device doesn't send data on the control channel, so any read
	// activity means the connection is still alive. If the remote closes
	// the socket, the read will return EOF or an error.
	if c.useTCP && c.conn != nil {
		c.wg.Add(1)
		go c.tcpReadLoop(c.conn)
	}

	return nil
}

// SetTargetList parses "ip:port#ip:port" and adds extra targets (UDP only).
func (c *ControlChannel) SetTargetList(list string) {
	c.mu.Lock()
	defer c.mu.Unlock()

	// Keep primary target
	var primary []net.Addr
	if len(c.targets) > 0 {
		primary = []net.Addr{c.targets[0]}
	}
	c.targets = primary

	logf("[ctrl] SetTargetList: list=%q, primary=%s, useTCP=%v, existing targets=%d\n", list, c.primary, c.useTCP, len(c.targets))

	for _, item := range strings.Split(list, "#") {
		item = strings.TrimSpace(item)
		if item == "" {
			continue
		}
		if item == c.primary {
			logf("[ctrl] SetTargetList: skipping self (matches primary): %s\n", item)
			continue
		}
		addr, err := net.ResolveUDPAddr("udp", item)
		if err != nil {
			logf("[ctrl] batch target resolve failed: %s: %v\n", item, err)
			continue
		}
		c.targets = append(c.targets, addr)
		logf("[ctrl] batch target added: %s (resolved to %s)\n", item, addr)
	}
	logf("[ctrl] target list: %d targets total\n", len(c.targets))
	for i, t := range c.targets {
		logf("[ctrl]   target[%d]: %s (%T)\n", i, t, t)
	}
	if len(c.targets) > 1 {
		c.slaves.SetTargets(c.targets[1:])
	} else {
		c.slaves.SetTargets(nil)
	}
}

func isCtrlMouseMotion(msg []byte) bool {
	return len(msg) >= 3 && msg[2] == MsgMouseMotion
}

// Send enqueues a message for sending with coalescing for high-frequency mouse motion
// and drop-protection for critical discrete events (mouse down/up, keys, commands).
func (c *ControlChannel) Send(msg []byte) {
	if len(msg) == 0 {
		return
	}
	c.qMu.Lock()
	if c.qClosed {
		c.qMu.Unlock()
		returnPooledMsg(msg)
		return
	}
	isMotion := isCtrlMouseMotion(msg)
	// 队尾同样是 MouseMotion 时直接用最新坐标覆盖，减少积压并保持 FIFO 顺序
	if isMotion && len(c.q) > 0 && isCtrlMouseMotion(c.q[len(c.q)-1]) {
		old := c.q[len(c.q)-1]
		c.q[len(c.q)-1] = msg
		c.qMu.Unlock()
		returnPooledMsg(old)
		return
	}
	if len(c.q) >= ctrlQueueCap {
		if isMotion {
			// 队列满时新来的移动包直接丢弃，不挤占关键事件
			c.qMu.Unlock()
			returnPooledMsg(msg)
			return
		}
		// 关键离散事件：优先驱逐队内最老的一条 MouseMotion 腾位
		evicted := -1
		for i, item := range c.q {
			if isCtrlMouseMotion(item) {
				evicted = i
				break
			}
		}
		if evicted >= 0 {
			old := c.q[evicted]
			copy(c.q[evicted:], c.q[evicted+1:])
			c.q[len(c.q)-1] = msg
			c.qMu.Unlock()
			returnPooledMsg(old)
			return
		}
		// 极端情况：队列全部被关键事件占满，丢弃最老 1 条保最新（如 MOUSEUP）
		old := c.q[0]
		copy(c.q, c.q[1:])
		c.q[len(c.q)-1] = msg
		c.qMu.Unlock()
		returnPooledMsg(old)
		return
	}
	c.q = append(c.q, msg)
	c.qCond.Signal()
	c.qMu.Unlock()
}

// TargetCount 返回当前扇出目标数量（含主控自身目标）。
// 群控主控窗口 > 1；单台投屏 = 1；未连接 = 0。
func (c *ControlChannel) TargetCount() int {
	c.mu.Lock()
	defer c.mu.Unlock()
	return len(c.targets)
}

// Close shuts down the control channel.
func (c *ControlChannel) Close() {
	c.closeOnce.Do(func() {
		close(c.done)
		c.qMu.Lock()
		c.qClosed = true
		c.qCond.Broadcast()
		c.qMu.Unlock()
	})

	// Wait for goroutines to exit before closing connections
	// (ensures no goroutine is using conn/udpConn after Close returns)
	c.wg.Wait()
	if c.slaves != nil {
		c.slaves.Close()
	}

	c.mu.Lock()
	defer c.mu.Unlock()
	if c.conn != nil {
		c.conn.Close()
	}
	if c.udpConn != nil {
		c.udpConn.Close()
	}
}

func (c *ControlChannel) sendLoop() {
	defer c.wg.Done()
	for {
		c.qMu.Lock()
		for len(c.q) == 0 && !c.qClosed {
			c.qCond.Wait()
		}
		if c.qClosed {
			pending := c.q
			c.q = nil
			c.qMu.Unlock()
			for _, msg := range pending {
				returnPooledMsg(msg)
			}
			return
		}
		msg := c.q[0]
		copy(c.q, c.q[1:])
		c.q[len(c.q)-1] = nil
		c.q = c.q[:len(c.q)-1]
		c.qMu.Unlock()

		c.sendMsg(msg)
	}
}

// tcpReadLoop monitors the TCP connection for disconnection.
// The device normally doesn't send data on the control channel,
// so any read error (including EOF) indicates the connection is lost.
func (c *ControlChannel) tcpReadLoop(conn net.Conn) {
	defer c.wg.Done()
	buf := make([]byte, 1024)
	for {
		select {
		case <-c.done:
			return
		default:
		}
		if conn == nil {
			return
		}
		// Set a read deadline so we can check the done channel periodically
		conn.SetReadDeadline(time.Now().Add(5 * time.Second))
		_, err := conn.Read(buf)
		if err != nil {
			if netErr, ok := err.(net.Error); ok && netErr.Timeout() {
				continue // deadline expired, check done channel
			}
			// Connection lost (EOF, reset, etc.)
			select {
			case <-c.done:
				return // intentional close
			default:
			}
			logf("[ctrl] tcp connection lost: %v\n", err)
			if c.OnDisconnect != nil {
				c.OnDisconnect()
			}
			return
		}
	}
}

func (c *ControlChannel) sendMsg(msg []byte) {
	// For TCP, only send the wire-length bytes — pooled buffers may be larger
	// (e.g. BuildKeyCmd uses pool20 but wire length is 12). Sending the full
	// buffer would inject padding bytes into the TCP stream, corrupting the
	// next message's framing.
	wireLen := int(binary.BigEndian.Uint16(msg[0:]))
	if wireLen <= 0 || wireLen > len(msg) {
		wireLen = len(msg)
	}
	wireBuf := msg[:wireLen]

	if !c.useTCP {
		// 主控 0ms 同步直发；被控走异步微错峰扇出（避免 12 台同帧撞死 Mali GPU）。
		c.mu.Lock()
		udpConn := c.udpConn
		primaryAddr := c.primaryAddr
		hasSlaves := len(c.targets) > 1
		c.mu.Unlock()

		if udpConn != nil && primaryAddr != nil {
			udpConn.SetWriteDeadline(time.Now().Add(5 * time.Millisecond))
			if _, err := udpConn.WriteTo(wireBuf, primaryAddr); err != nil {
				if netErr, ok := err.(net.Error); !ok || !netErr.Timeout() {
					logf("[ctrl] udp write error: %v\n", err)
				}
			}
			udpConn.SetWriteDeadline(time.Time{})
		}
		if hasSlaves && c.slaves != nil {
			c.slaves.Enqueue(wireBuf)
		}
	} else {
		// TCP 主控 0ms 直发；被控走异步微错峰纯 UDP 扇出。
		c.mu.Lock()
		conn := c.conn
		hasSlaves := len(c.targets) > 1
		c.mu.Unlock()

		if conn != nil {
			if _, err := conn.Write(wireBuf); err != nil {
				logf("[ctrl] tcp write error: %v\n", err)
			}
		}
		if hasSlaves && c.slaves != nil {
			c.slaves.Enqueue(wireBuf)
		}
	}

	// Return pooled buffers after sending (conn.Write copies data, safe to return)
	returnPooledMsg(msg)
}

// returnPooledMsg returns a message buffer to the appropriate pool based on length.
func returnPooledMsg(msg []byte) {
	switch len(msg) {
	case 20:
		pool20.Put(&msg)
	case 32:
		pool32.Put(&msg)
	case 66:
		pool66.Put(&msg)
	}
}
