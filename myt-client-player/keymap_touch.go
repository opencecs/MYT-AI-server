package main

// keymap_touch.go — 5 指多点触控合成器（touchMux，严格满足 Android 15 InputVerifier 连续槽位不变量）。
//
// 协议约束（192.0.2.202 Android 15 lgctrl.apk 实测确认）：
//   - 设备端 lgctrl.apk 收到 MsgPointsClick(points=N) 时，始终按连续 pointerId={0..N-1} 构造 MotionEvent；
//   - 若直接抬起非末尾槽位（例如 2 指在场时先抬起 slot 0），Android 端残留 touching={1}，
//     后续 points=1/0 的 {0} 事件会被 Android 15 InputVerifier 拒收，导致该容器触控永久卡死。
//
// 解决方案（LIFO 连续不变量）：
//   - 抬起末尾槽位（idx == N-1，占绝大多数场景）：直接发单包 POINTER_UP(N-1)（N=1 时 points=0）。
//   - 抬起中间槽位（idx < N-1）：按严格 LIFO 从 N-1 逐个抬到 idx，再将 idx+1..N-1 的存活触点
//     顺次重新按下到连续槽位 idx..N-2。每一步发出的 pointerIds 集合都与 Android 端完全一致，
//     绝不出现空洞或残留卡死。

import "sync"

const kmMaxTouchSlots = 5

type touchSlot struct {
	id   string
	x, y uint16
}

// touchMux 管理所有键位映射发起的并发虚拟触点。
// 锁序：sendMu（外层，串行化状态变更与线协议发包，严防并发 emitAll 乱序破坏 Android 15 InputVerifier 不变量）
//
//	-> mu（内层，保护 slots/lastSW/lastSH；只读方法 ActiveCount/Has 仅取 mu）。
type touchMux struct {
	sendMu sync.Mutex
	mu     sync.Mutex
	app    *App
	slots  []touchSlot // 严格对应 Android 连续 pointerId 0..len(slots)-1，长度 <= 5
	lastSW uint16
	lastSH uint16
}

func newTouchMux(app *App) *touchMux {
	return &touchMux{app: app}
}

func (m *touchMux) useMultiTouch() bool {
	if m.app == nil {
		return true
	}
	return m.app.CastMode != CastModeTebox
}

func (m *touchMux) findLocked(id string) int {
	for i := range m.slots {
		if m.slots[i].id == id {
			return i
		}
	}
	return -1
}

func (m *touchMux) packCoordsLocked() ([5]uint16, [5]uint16) {
	var xs, ys [5]uint16
	for i := 0; i < len(m.slots) && i < kmMaxTouchSlots; i++ {
		xs[i] = m.slots[i].x
		ys[i] = m.slots[i].y
	}
	return xs, ys
}

func (m *touchMux) emitAll(msgs [][]byte) {
	if m.app == nil {
		return
	}
	for _, msg := range msgs {
		m.app.OnMouseEvent(msg)
	}
}

// Down 按下指定 ID 的虚拟触点；若该 ID 已存在则改为 Move 更新坐标。
func (m *touchMux) Down(id string, x, y, sw, sh uint16) {
	if m == nil || id == "" || sw == 0 || sh == 0 {
		return
	}
	m.sendMu.Lock()
	defer m.sendMu.Unlock()

	m.mu.Lock()
	m.lastSW, m.lastSH = sw, sh
	idx := m.findLocked(id)
	if idx >= 0 {
		m.slots[idx].x, m.slots[idx].y = x, y
		if !m.useMultiTouch() {
			m.mu.Unlock()
			m.emitAll([][]byte{BuildMouseMotion(1, 0, x, y, 0, 0, sw, sh)})
			return
		}
		xs, ys := m.packCoordsLocked()
		n := len(m.slots)
		m.mu.Unlock()
		m.emitAll([][]byte{BuildPointsClickEx(n, xs, ys, uint8(idx), ActionMove, sw, sh)})
		return
	}

	var msgs [][]byte
	if len(m.slots) >= kmMaxTouchSlots {
		// 超过 5 指时淘汰最早的非摇杆触点（走 LIFO 安全移除，保持连续槽位）
		evict := 0
		for i := range m.slots {
			if len(m.slots[i].id) < 5 || m.slots[i].id[:5] != "dpad:" {
				evict = i
				break
			}
		}
		msgs = append(msgs, m.removeAtLocked(evict, sw, sh)...)
	}

	m.slots = append(m.slots, touchSlot{id: id, x: x, y: y})
	nid := len(m.slots) - 1
	if !m.useMultiTouch() {
		msgs = append(msgs, BuildMouseKey(true, MouseLeft, x, y, sw, sh))
	} else {
		xs, ys := m.packCoordsLocked()
		msgs = append(msgs, BuildPointsClickEx(len(m.slots), xs, ys, uint8(nid), ActionPointerDown, sw, sh))
	}
	m.mu.Unlock()
	m.emitAll(msgs)
}

// Move 移动指定 ID 的虚拟触点（未按下时静默忽略）。
func (m *touchMux) Move(id string, x, y, sw, sh uint16) {
	if m == nil || id == "" || sw == 0 || sh == 0 {
		return
	}
	m.sendMu.Lock()
	defer m.sendMu.Unlock()

	m.mu.Lock()
	idx := m.findLocked(id)
	if idx < 0 {
		m.mu.Unlock()
		return
	}
	if m.slots[idx].x == x && m.slots[idx].y == y {
		m.mu.Unlock()
		return
	}
	m.lastSW, m.lastSH = sw, sh
	m.slots[idx].x, m.slots[idx].y = x, y
	if !m.useMultiTouch() {
		m.mu.Unlock()
		m.emitAll([][]byte{BuildMouseMotion(1, 0, x, y, 0, 0, sw, sh)})
		return
	}
	xs, ys := m.packCoordsLocked()
	n := len(m.slots)
	m.mu.Unlock()
	m.emitAll([][]byte{BuildPointsClickEx(n, xs, ys, uint8(idx), ActionMove, sw, sh)})
}

// Up 抬起指定 ID 的虚拟触点（严格维护连续 pointerId 不变量）。
func (m *touchMux) Up(id string, sw, sh uint16) {
	if m == nil || id == "" {
		return
	}
	m.sendMu.Lock()
	defer m.sendMu.Unlock()

	m.mu.Lock()
	idx := m.findLocked(id)
	if idx < 0 {
		m.mu.Unlock()
		return
	}
	if sw == 0 || sh == 0 {
		sw, sh = m.lastSW, m.lastSH
	}
	msgs := m.removeAtLocked(idx, sw, sh)
	m.mu.Unlock()
	m.emitAll(msgs)
}

// popLastLocked 严格弹出末尾触点（调用方须持 m.mu）。
func (m *touchMux) popLastLocked(sw, sh uint16) []byte {
	n := len(m.slots)
	if n == 0 {
		return nil
	}
	last := m.slots[n-1]
	if !m.useMultiTouch() {
		m.slots = m.slots[:n-1]
		if sw == 0 || sh == 0 {
			return nil
		}
		return BuildMouseKey(false, MouseLeft, last.x, last.y, sw, sh)
	}
	var msg []byte
	if sw > 0 && sh > 0 {
		if n == 1 {
			var zeros [5]uint16
			msg = BuildPointsClickEx(0, zeros, zeros, 0, ActionPointerUp, sw, sh)
		} else {
			xs, ys := m.packCoordsLocked()
			msg = BuildPointsClickEx(n, xs, ys, uint8(n-1), ActionPointerUp, sw, sh)
		}
	}
	m.slots = m.slots[:n-1]
	return msg
}

// removeAtLocked 移除下标 idx 的触点，并返回严格满足连续 {0..N-1} 不变量的线协议包序列。
func (m *touchMux) removeAtLocked(idx int, sw, sh uint16) [][]byte {
	n := len(m.slots)
	if idx < 0 || idx >= n {
		return nil
	}
	if !m.useMultiTouch() {
		old := m.slots[idx]
		m.slots = append(m.slots[:idx], m.slots[idx+1:]...)
		if sw == 0 || sh == 0 {
			return nil
		}
		return [][]byte{BuildMouseKey(false, MouseLeft, old.x, old.y, sw, sh)}
	}

	// 快速路径：抬起末尾触点（无需重排，零影响其他手指）
	if idx == n-1 {
		if msg := m.popLastLocked(sw, sh); msg != nil {
			return [][]byte{msg}
		}
		return nil
	}

	// 非末尾触点抬起：LIFO 从末尾逐个抬到 idx，再将存活触点按连续槽位 idx..N-2 重新按下
	survivors := make([]touchSlot, len(m.slots[idx+1:]))
	copy(survivors, m.slots[idx+1:])

	var msgs [][]byte
	for len(m.slots) > idx {
		if msg := m.popLastLocked(sw, sh); msg != nil {
			msgs = append(msgs, msg)
		}
	}
	for _, s := range survivors {
		m.slots = append(m.slots, s)
		nid := len(m.slots) - 1
		if sw > 0 && sh > 0 {
			xs, ys := m.packCoordsLocked()
			msgs = append(msgs, BuildPointsClickEx(len(m.slots), xs, ys, uint8(nid), ActionPointerDown, sw, sh))
		}
	}
	return msgs
}

// ReleaseAll 按 LIFO 顺序抬起所有活动触点（切预设/关映射/断连防粘滞）。
func (m *touchMux) ReleaseAll() {
	if m == nil {
		return
	}
	m.sendMu.Lock()
	defer m.sendMu.Unlock()

	m.mu.Lock()
	var msgs [][]byte
	for len(m.slots) > 0 {
		if msg := m.popLastLocked(m.lastSW, m.lastSH); msg != nil {
			msgs = append(msgs, msg)
		}
	}
	m.mu.Unlock()
	m.emitAll(msgs)
}

// ActiveCount 返回当前并发触点数。
func (m *touchMux) ActiveCount() int {
	if m == nil {
		return 0
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	return len(m.slots)
}

// Has 返回指定触点 ID 是否处于按下状态。
func (m *touchMux) Has(id string) bool {
	if m == nil {
		return false
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.findLocked(id) >= 0
}
