package main

import (
	"net"
	"sync"
	"time"
)

const (
	// slaveStaggerStep 被控设备相邻两台之间的默认错峰步长。
	// 11 台被控时依次延迟 18ms..198ms，让主控先独享首帧 GPU，
	// 并把 12 台同帧的 CPU layout + Mali GPU 渲染峰值拆散。
	slaveStaggerStep = 18 * time.Millisecond

	// slaveStaggerMaxSpread 无论被控数量多少，最大错峰跨度不超过 220ms，
	// 避免几十台群控时尾部延迟过大。
	slaveStaggerMaxSpread = 220 * time.Millisecond

	// slaveStaggerMinStep 被控很多时的最小步长。
	slaveStaggerMinStep = 2 * time.Millisecond

	// slaveEventQueueCap 共享事件队列上限（仅存 1 份 payload，所有被控共用）。
	slaveEventQueueCap = 256
)

type staggerEvent struct {
	data       []byte
	enqueuedAt time.Time
}

type staggerTarget struct {
	addr   net.Addr
	delay  time.Duration
	cursor int
}

type staggerWriteItem struct {
	data []byte
	addr net.Addr
}

// slaveFanout 负责群控被控设备的异步微错峰 UDP 扇出：
//   - 主控由 ControlChannel 0ms 同步直发，绝不等待被控；
//   - 被控共用 1 份不可变事件队列 + 单后台分发协程 + 独立 UDP socket（不与主控争抢 deadline）；
//   - 每台被控有固定偏移 delay_k，因此单台内部严格维持 Down -> Move -> Up 的 FIFO 顺序与原始手势时长。
type slaveFanout struct {
	step      time.Duration
	maxSpread time.Duration
	writeFn   func(data []byte, addr net.Addr) error // 测试可注入；nil 时用独立 UDP socket

	mu       sync.Mutex
	udpConn  *net.UDPConn
	targets  []staggerTarget
	events   []staggerEvent
	started  bool
	closed   bool
	notifyCh chan struct{}
	stopCh   chan struct{}
	wg       sync.WaitGroup
}

func newSlaveFanout(writeFn func(data []byte, addr net.Addr) error) *slaveFanout {
	return &slaveFanout{
		step:      slaveStaggerStep,
		maxSpread: slaveStaggerMaxSpread,
		writeFn:   writeFn,
		notifyCh:  make(chan struct{}, 1),
		stopCh:    make(chan struct{}),
	}
}

func (f *slaveFanout) calcStep(n int) time.Duration {
	if n <= 0 {
		return 0
	}
	step := f.step
	if f.maxSpread > 0 && time.Duration(n)*step > f.maxSpread {
		step = f.maxSpread / time.Duration(n)
		if step < slaveStaggerMinStep {
			step = slaveStaggerMinStep
		}
	}
	return step
}

// SetTargets 更新被控目标列表（不含主控）。目标为空时仅清空队列、不建 socket/协程。
func (f *slaveFanout) SetTargets(addrs []net.Addr) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.closed {
		return
	}

	f.events = nil
	if len(addrs) == 0 {
		f.targets = nil
		return
	}

	step := f.calcStep(len(addrs))
	targets := make([]staggerTarget, len(addrs))
	for i, a := range addrs {
		targets[i] = staggerTarget{
			addr:  a,
			delay: time.Duration(i+1) * step,
		}
	}
	f.targets = targets

	if f.writeFn == nil && f.udpConn == nil {
		conn, err := net.ListenUDP("udp", nil)
		if err != nil {
			logf("[ctrl] slaveFanout udp listen failed: %v\n", err)
			return
		}
		f.udpConn = conn
	}
	if !f.started {
		f.started = true
		f.wg.Add(1)
		go f.runLoop()
	}
	f.signalLocked()
	logf("[ctrl] slaveFanout armed: %d slaves, step=%v, maxDelay=%v\n",
		len(targets), step, targets[len(targets)-1].delay)
}

// Enqueue 异步投递一条线协议报文给所有被控（立刻拷贝，调用方可安全归还池化 buffer）。
func (f *slaveFanout) Enqueue(wireBuf []byte) {
	if len(wireBuf) == 0 {
		return
	}
	f.mu.Lock()
	if f.closed || len(f.targets) == 0 {
		f.mu.Unlock()
		return
	}

	f.pruneLocked()
	isMotion := isCtrlMouseMotion(wireBuf)
	if len(f.events) >= slaveEventQueueCap {
		if isMotion {
			f.mu.Unlock()
			return
		}
		f.evictOneLocked()
	}

	cp := make([]byte, len(wireBuf))
	copy(cp, wireBuf)
	f.events = append(f.events, staggerEvent{
		data:       cp,
		enqueuedAt: time.Now(),
	})
	f.signalLocked()
	f.mu.Unlock()
}

// Close 停止后台分发协程并关闭独立 UDP socket。
func (f *slaveFanout) Close() {
	f.mu.Lock()
	if f.closed {
		f.mu.Unlock()
		return
	}
	f.closed = true
	f.targets = nil
	f.events = nil
	close(f.stopCh)
	f.mu.Unlock()

	f.wg.Wait()

	f.mu.Lock()
	if f.udpConn != nil {
		_ = f.udpConn.Close()
		f.udpConn = nil
	}
	f.mu.Unlock()
}

func (f *slaveFanout) signalLocked() {
	select {
	case f.notifyCh <- struct{}{}:
	default:
	}
}

// pruneLocked 裁掉已被全部被控消费完的事件前缀，保持队列内存有界。
func (f *slaveFanout) pruneLocked() {
	if len(f.events) == 0 || len(f.targets) == 0 {
		return
	}
	minCur := f.targets[0].cursor
	for i := 1; i < len(f.targets); i++ {
		if f.targets[i].cursor < minCur {
			minCur = f.targets[i].cursor
		}
	}
	if minCur <= 0 {
		return
	}
	if minCur >= len(f.events) {
		f.events = f.events[:0]
	} else {
		remaining := len(f.events) - minCur
		copy(f.events, f.events[minCur:])
		for i := remaining; i < len(f.events); i++ {
			f.events[i] = staggerEvent{}
		}
		f.events = f.events[:remaining]
	}
	for i := range f.targets {
		f.targets[i].cursor -= minCur
		if f.targets[i].cursor < 0 {
			f.targets[i].cursor = 0
		}
	}
}

// evictOneLocked 队列满且新入队为关键离散事件时，优先驱逐最老的 MouseMotion，保护 Down/Up/Key。
func (f *slaveFanout) evictOneLocked() {
	if len(f.events) == 0 {
		return
	}
	idx := 0
	for i, ev := range f.events {
		if isCtrlMouseMotion(ev.data) {
			idx = i
			break
		}
	}
	copy(f.events[idx:], f.events[idx+1:])
	f.events[len(f.events)-1] = staggerEvent{}
	f.events = f.events[:len(f.events)-1]
	for i := range f.targets {
		if f.targets[i].cursor > idx {
			f.targets[i].cursor--
		}
	}
}

func (f *slaveFanout) runLoop() {
	defer f.wg.Done()
	var timer *time.Timer
	defer func() {
		if timer != nil {
			timer.Stop()
		}
	}()

	for {
		due, nextWake := f.collectDue(time.Now())
		for _, item := range due {
			f.writeOne(item.data, item.addr)
		}

		if nextWake.IsZero() {
			select {
			case <-f.notifyCh:
			case <-f.stopCh:
				return
			}
			continue
		}

		wait := time.Until(nextWake)
		if wait <= 0 {
			continue
		}
		if timer == nil {
			timer = time.NewTimer(wait)
		} else {
			if !timer.Stop() {
				select {
				case <-timer.C:
				default:
				}
			}
			timer.Reset(wait)
		}
		select {
		case <-timer.C:
		case <-f.notifyCh:
		case <-f.stopCh:
			return
		}
	}
}

func (f *slaveFanout) collectDue(now time.Time) ([]staggerWriteItem, time.Time) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.closed || len(f.targets) == 0 || len(f.events) == 0 {
		return nil, time.Time{}
	}

	var batch []staggerWriteItem
	var nextWake time.Time

	for i := range f.targets {
		t := &f.targets[i]
		for t.cursor < len(f.events) {
			ev := f.events[t.cursor]
			dueAt := ev.enqueuedAt.Add(t.delay)
			if dueAt.After(now) {
				if nextWake.IsZero() || dueAt.Before(nextWake) {
					nextWake = dueAt
				}
				break
			}
			// 若连续两条都是已到期的 MouseMotion，跳过旧中间点，只发最新坐标，防拖尾积压
			if isCtrlMouseMotion(ev.data) && t.cursor+1 < len(f.events) {
				nextEv := f.events[t.cursor+1]
				if isCtrlMouseMotion(nextEv.data) && !nextEv.enqueuedAt.Add(t.delay).After(now) {
					t.cursor++
					continue
				}
			}
			batch = append(batch, staggerWriteItem{data: ev.data, addr: t.addr})
			t.cursor++
		}
	}

	f.pruneLocked()
	return batch, nextWake
}

func (f *slaveFanout) writeOne(data []byte, addr net.Addr) {
	if f.writeFn != nil {
		_ = f.writeFn(data, addr)
		return
	}
	f.mu.Lock()
	conn := f.udpConn
	f.mu.Unlock()
	if conn == nil {
		return
	}
	_ = conn.SetWriteDeadline(time.Now().Add(5 * time.Millisecond))
	if _, err := conn.WriteTo(data, addr); err != nil {
		if netErr, ok := err.(net.Error); !ok || !netErr.Timeout() {
			logf("[ctrl] slave udp write error (%s): %v\n", addr, err)
		}
	}
	_ = conn.SetWriteDeadline(time.Time{})
}
