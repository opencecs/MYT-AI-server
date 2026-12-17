package main

// keymap_gesture.go — 键位映射手势实现：多指点按、左键开火、定向滑动、虚拟摇杆、
// MOBA 智能指向施法（含右键取消）、Android 系统键。
//
// 全部经由 touchMux（5 指多点触控合成器）发送，吃鸡/王者并发操作互不打断。

import (
	"math"
	"time"
)

// gestureTap 点击：hold=按住跟随（长按开镜/探头/普攻），click=按下即自动短点（跳跃/换弹/UI）。
// 同步完成 Down/Up（持 e.mu 与 touchMux 状态一致），仅 click 延时抬起放 goroutine，杜绝按下/松开乱序卡指。
func (e *KeymapEngine) gestureTap(en KeymapEntry, pressed bool) {
	w, h, ok := e.srcSize()
	if !ok {
		return
	}
	x, y := en.pixels(w, h)
	sw, sh := uint16(w), uint16(h)
	tid := "tap:" + en.ID
	if pressed {
		e.mu.Lock()
		if en.TapMode != "click" && len(en.Keys) > 0 && en.Keys[0] != "" && !e.pressed[en.Keys[0]] {
			e.mu.Unlock()
			return
		}
		e.tapGen[en.ID]++
		gen := e.tapGen[en.ID]
		e.touch.Down(tid, x, y, sw, sh)
		e.mu.Unlock()
		if en.TapMode == "click" {
			go func() {
				time.Sleep(24 * time.Millisecond)
				e.mu.Lock()
				if e.tapGen[en.ID] == gen {
					e.touch.Up(tid, sw, sh)
				}
				e.mu.Unlock()
			}()
		}
		return
	}
	if en.TapMode == "hold" {
		e.mu.Lock()
		if len(en.Keys) > 0 && en.Keys[0] != "" && e.pressed[en.Keys[0]] {
			e.mu.Unlock()
			return
		}
		e.touch.Up(tid, sw, sh)
		e.mu.Unlock()
	}
}

// gestureFire FPS 左键开火（视角锁定时左键按下持续按住开火键，松开抬起）。
func (e *KeymapEngine) gestureFire(en KeymapEntry, pressed bool) {
	w, h, ok := e.srcSize()
	if !ok {
		return
	}
	x, y := en.pixels(w, h)
	sw, sh := uint16(w), uint16(h)
	e.mu.Lock()
	if pressed {
		if e.fireDown {
			e.touch.Down("fire", x, y, sw, sh)
		}
	} else {
		if !e.fireDown {
			e.touch.Up("fire", sw, sh)
		}
	}
	e.mu.Unlock()
}

// gestureSwipe 定向滑动：按下同步 down@A，松开时异步 3 步插值滑到 B 再抬起（按 swipeGen 防重按/releaseAll 乱序）。
func (e *KeymapEngine) gestureSwipe(en KeymapEntry, pressed bool) {
	w, h, ok := e.srcSize()
	if !ok {
		return
	}
	ax, ay := pxOf(en.X, w), pxOf(en.Y, h)
	bx, by := pxOf(en.X2, w), pxOf(en.Y2, h)
	sw, sh := uint16(w), uint16(h)
	tid := "swipe:" + en.ID
	if pressed {
		e.mu.Lock()
		if len(en.Keys) > 0 && en.Keys[0] != "" && !e.pressed[en.Keys[0]] {
			e.mu.Unlock()
			return
		}
		e.swipeGen[en.ID]++
		e.touch.Down(tid, ax, ay, sw, sh)
		e.mu.Unlock()
		return
	}
	e.mu.Lock()
	if len(en.Keys) > 0 && en.Keys[0] != "" && e.pressed[en.Keys[0]] {
		e.mu.Unlock()
		return
	}
	gen := e.swipeGen[en.ID]
	e.mu.Unlock()
	go func() {
		for i := 1; i <= 3; i++ {
			mx := uint16(int32(ax) + (int32(bx)-int32(ax))*int32(i)/3)
			my := uint16(int32(ay) + (int32(by)-int32(ay))*int32(i)/3)
			e.mu.Lock()
			if e.swipeGen[en.ID] != gen || !e.touch.Has(tid) {
				e.mu.Unlock()
				return
			}
			e.touch.Move(tid, mx, my, sw, sh)
			e.mu.Unlock()
			time.Sleep(10 * time.Millisecond)
		}
		e.mu.Lock()
		if e.swipeGen[en.ID] == gen {
			e.touch.Up(tid, sw, sh)
		}
		e.mu.Unlock()
	}()
}

// skillAimCoords 根据当前鼠标在画面上的万分比坐标，计算技能轮盘上的目标触点（源像素）。
// 基准：屏幕中心 (5000, 5000) 为英雄位置，鼠标相对中心的方向/距离按比例映射到技能轮盘半径 en.R。
func skillAimCoords(en KeymapEntry, mousePctX, mousePctY float64, w, h int32) (uint16, uint16) {
	cx := float64(pxOf(en.X, w))
	cy := float64(pxOf(en.Y, h))
	rPx := en.R / kmRuneScale * float64(min32(w, h))
	if rPx < 20 {
		rPx = 80
	}
	// 鼠标相对屏幕中心的偏移（归一化到 [-1, 1]，约半屏的 65% 即达满施法半径，避免鼠标要甩到最边缘）
	dx := (mousePctX - 5000.0) / 3200.0
	dy := (mousePctY - 5000.0) / 3200.0
	mag := math.Hypot(dx, dy)
	if mag > 1.0 {
		dx /= mag
		dy /= mag
	}
	tx := clampFloat(cx+dx*rPx, 0, float64(w-1))
	ty := clampFloat(cy+dy*rPx, 0, float64(h-1))
	return uint16(tx), uint16(ty)
}

// skillStep MOBA 智能指向施法状态机：
//   - instant（瞬发指向）：按下即按住技能键 → 滑向鼠标方向 → 立即抬起释放；
//   - aim（指向松开，默认）：按下按住并实时跟随鼠标方向拖动技能轮盘，松开即朝该方向释放；
//     按住期间点右键自动拖到取消区取消施法（见 cancelSkill）。
func (e *KeymapEngine) skillStep(en KeymapEntry, pressed bool) {
	w, h, ok := e.srcSize()
	if !ok {
		return
	}
	sw, sh := uint16(w), uint16(h)
	tid := "skill:" + en.ID

	if en.SkillMode == "instant" {
		if !pressed {
			return
		}
		ax, ay := pxOf(en.X, w), pxOf(en.Y, h)
		e.mu.Lock()
		mx, my := e.mousePctX, e.mousePctY
		tx, ty := skillAimCoords(en, mx, my, w, h)
		e.skillInstantGen[en.ID]++
		gen := e.skillInstantGen[en.ID]
		e.touch.Down(tid, ax, ay, sw, sh)
		e.mu.Unlock()
		go func() {
			time.Sleep(14 * time.Millisecond)
			e.mu.Lock()
			if e.skillInstantGen[en.ID] != gen {
				e.mu.Unlock()
				return
			}
			e.touch.Move(tid, tx, ty, sw, sh)
			e.mu.Unlock()
			time.Sleep(14 * time.Millisecond)
			e.mu.Lock()
			if e.skillInstantGen[en.ID] == gen {
				e.touch.Up(tid, sw, sh)
			}
			e.mu.Unlock()
		}()
		return
	}

	if pressed {
		ax, ay := pxOf(en.X, w), pxOf(en.Y, h)
		e.mu.Lock()
		if len(en.Keys) > 0 && en.Keys[0] != "" && !e.pressed[en.Keys[0]] {
			e.mu.Unlock()
			return
		}
		mx, my := e.mousePctX, e.mousePctY
		tx, ty := skillAimCoords(en, mx, my, w, h)
		sk := &skillRun{entry: en, down: true, lastX: tx, lastY: ty}
		e.activeSkills[en.ID] = sk
		// 同步持锁执行 Down，杜绝快速点按时异步 Down 晚于同步 Up 导致永久卡指
		e.touch.Down(tid, ax, ay, sw, sh)
		e.mu.Unlock()

		go func() {
			time.Sleep(12 * time.Millisecond)
			e.mu.Lock()
			if e.activeSkills[en.ID] == sk && sk.down && !sk.canceled {
				e.touch.Move(tid, sk.lastX, sk.lastY, sw, sh)
			}
			e.mu.Unlock()
		}()
		return
	}

	// 松开技能键：若未被右键取消则同步抬指释放
	e.mu.Lock()
	if len(en.Keys) > 0 && en.Keys[0] != "" && e.pressed[en.Keys[0]] {
		e.mu.Unlock()
		return
	}
	sk := e.activeSkills[en.ID]
	delete(e.activeSkills, en.ID)
	if sk != nil {
		wasDown := sk.down && !sk.canceled
		sk.down = false
		if wasDown {
			e.touch.Up(tid, sw, sh)
		}
	}
	e.mu.Unlock()
}

// updateSkillAim 鼠标移动时实时更新正在按住的技能轮盘方向。
func (e *KeymapEngine) updateSkillAim(sk *skillRun, pctX, pctY float64) {
	w, h, ok := e.srcSize()
	if !ok {
		return
	}
	tx, ty := skillAimCoords(sk.entry, pctX, pctY, w, h)
	e.mu.Lock()
	if !sk.down || sk.canceled || e.activeSkills[sk.entry.ID] != sk {
		e.mu.Unlock()
		return
	}
	sk.lastX, sk.lastY = tx, ty
	tid := "skill:" + sk.entry.ID
	e.touch.Move(tid, tx, ty, uint16(w), uint16(h))
	e.mu.Unlock()
}

// cancelSkill 右键取消施法：把当前技能触点滑至取消施法区再抬起。
func (e *KeymapEngine) cancelSkill(sk *skillRun) {
	w, h, ok := e.srcSize()
	if !ok {
		return
	}
	e.mu.Lock()
	if !sk.down || sk.canceled {
		e.mu.Unlock()
		return
	}
	sk.canceled = true
	sk.down = false
	en := sk.entry
	sx, sy := sk.lastX, sk.lastY
	e.mu.Unlock()

	cx := pxOf(en.CancelX, w)
	cy := pxOf(en.CancelY, h)
	if en.CancelX <= 0 {
		cx = pxOf(8800, w)
	}
	if en.CancelY <= 0 {
		cy = pxOf(1500, h)
	}
	sw, sh := uint16(w), uint16(h)
	tid := "skill:" + en.ID
	go func() {
		for i := 1; i <= 2; i++ {
			mx := uint16(int32(sx) + (int32(cx)-int32(sx))*int32(i)/2)
			my := uint16(int32(sy) + (int32(cy)-int32(sy))*int32(i)/2)
			e.mu.Lock()
			if cur := e.activeSkills[en.ID]; (cur != nil && cur != sk) || !e.touch.Has(tid) {
				e.mu.Unlock()
				return
			}
			e.touch.Move(tid, mx, my, sw, sh)
			e.mu.Unlock()
			time.Sleep(10 * time.Millisecond)
		}
		e.mu.Lock()
		if cur := e.activeSkills[en.ID]; cur == nil || cur == sk {
			e.touch.Up(tid, sw, sh)
		}
		e.mu.Unlock()
	}()
}

// dpadStep 虚拟摇杆状态机(dpadMu 串行化,防双键竞态):
//   - 首键按下：先在圆心按下再迅速滑向目标方向（兼容严格要求从轮盘中心起滑的吃鸡/王者摇杆！）
//   - 方向变化(W→WD)：2 步插值滑向新方向(8ms/步)
//   - 全部松开：抬起摇杆触点
func (e *KeymapEngine) dpadStep(en KeymapEntry, pressed bool) {
	e.dpadMu.Lock()
	defer e.dpadMu.Unlock()

	w, h, ok := e.srcSize()
	if !ok {
		return
	}
	rPx := en.R / kmRuneScale * float64(min32(w, h))
	cx, cy := float64(pxOf(en.X, w)), float64(pxOf(en.Y, h))
	tid := "dpad:" + en.ID

	sw, sh := uint16(w), uint16(h)
	e.mu.Lock()
	run := e.dpadRun[en.ID]
	if run == nil {
		run = &dpadRun{}
		e.dpadRun[en.ID] = run
	}
	dirX, dirY, any := e.dpadDirLocked(&en)
	if !any {
		if run.down {
			run.down = false
			e.touch.Up(tid, sw, sh)
		}
		e.mu.Unlock()
		return
	}

	// 目标点 = 圆心 + 归一化方向 × 半径(斜向自动 45°,业界八方向摇杆语义)
	length := math.Hypot(float64(dirX), float64(dirY))
	var tx, ty float64
	if length == 0 {
		// 对向键同按(A+D/W+S)相互抵消 → 触点回圆心(中立,保持按下)
		tx, ty = cx, cy
	} else {
		tx = clampFloat(cx+float64(dirX)/length*rPx, 0, float64(w-1))
		ty = clampFloat(cy+float64(dirY)/length*rPx, 0, float64(h-1))
	}

	if !run.down {
		run.down = true
		run.lastX, run.lastY = tx, ty
		// 先落圆心再推至边缘，确保吃鸡/王者浮动摇杆都能 100% 瞬间响应方向
		e.touch.Down(tid, uint16(cx), uint16(cy), sw, sh)
		e.mu.Unlock()
		if tx != cx || ty != cy {
			time.Sleep(6 * time.Millisecond)
			e.mu.Lock()
			if run.down {
				e.touch.Move(tid, uint16(tx), uint16(ty), sw, sh)
			}
			e.mu.Unlock()
		}
		return
	}
	// 方向变化：2 步插值滑向新方向
	lx, ly := run.lastX, run.lastY
	e.mu.Unlock()
	for i := 1; i <= 2; i++ {
		mx := uint16(lx + (tx-lx)*float64(i)/2)
		my := uint16(ly + (ty-ly)*float64(i)/2)
		e.mu.Lock()
		if !run.down {
			e.mu.Unlock()
			return
		}
		e.touch.Move(tid, mx, my, sw, sh)
		run.lastX, run.lastY = float64(mx), float64(my)
		e.mu.Unlock()
		time.Sleep(8 * time.Millisecond)
	}
	e.mu.Lock()
	if run.down {
		run.lastX, run.lastY = tx, ty
	}
	e.mu.Unlock()
}

// dpadDirLocked 当前按下的方向向量(±1 组合;调用方须持 e.mu)。
// Keys 固定顺序 [上,左,下,右]。
func (e *KeymapEngine) dpadDirLocked(en *KeymapEntry) (int, int, bool) {
	if en.Type != kmTypeDpad {
		return 0, 0, false
	}
	var dx, dy int
	any := false
	for idx, code := range en.Keys {
		if !e.pressed[code] {
			continue
		}
		any = true
		switch idx {
		case 0:
			dy -= 1 // 上
		case 1:
			dx -= 1 // 左
		case 2:
			dy += 1 // 下
		case 3:
			dx += 1 // 右
		}
	}
	return dx, dy, any
}

// gestureAndroid 系统键:按下时发 Android 系统键命令。
func (e *KeymapEngine) gestureAndroid(en KeymapEntry) {
	var para uint32
	switch en.Android {
	case "back":
		para = KeyBack
	case "home":
		para = KeyHome
	case "recent":
		para = KeyRecent
	case "volup":
		para = KeyVolUp
	case "voldown":
		para = KeyVolDown
	default:
		return
	}
	e.app.SendCmd(CmdAndroidKey, para)
}

// runGesture 手势分发。
func (e *KeymapEngine) runGesture(en KeymapEntry, pressed bool) {
	switch en.Type {
	case kmTypeTap:
		e.gestureTap(en, pressed)
	case kmTypeSwipe:
		e.gestureSwipe(en, pressed)
	case kmTypeAndroid:
		if pressed {
			e.gestureAndroid(en)
		}
	}
}

// releaseAll 抬起全部活动触点并解锁 FPS 准星(断连/切预设/关映射/失焦防粘滞)。
func (e *KeymapEngine) releaseAll() {
	e.mu.Lock()
	wasLocked := e.aim.locked
	for _, r := range e.dpadRun {
		r.down = false
	}
	for id, sk := range e.activeSkills {
		sk.down = false
		delete(e.activeSkills, id)
	}
	for id := range e.tapGen {
		e.tapGen[id]++
	}
	for id := range e.swipeGen {
		e.swipeGen[id]++
	}
	for id := range e.skillInstantGen {
		e.skillInstantGen[id]++
	}
	e.aim.locked = false
	e.aim.down = false
	e.fireDown = false
	e.rightCancelConsumed = false
	clear(e.pressed)
	clear(e.suppVK)
	if e.touch != nil {
		e.touch.ReleaseAll()
	}
	e.mu.Unlock()

	if wasLocked && e.OnAimLock != nil {
		e.OnAimLock(false)
	}
	e.fireVisualChange()
}

// ─── 工具函数 ────────────────────────────────────────────────────────────────

// entryHasCode 条目是否绑定某键(dpad 匹配四键,fire 无键盘键,其余匹配首键)。
func entryHasCode(en *KeymapEntry, code string) bool {
	if len(en.Keys) == 0 {
		return false
	}
	if en.Type == kmTypeDpad {
		for _, k := range en.Keys {
			if k == code {
				return true
			}
		}
		return false
	}
	return en.Keys[0] == code
}

// pixels 万分比坐标 → 源像素。
func (en *KeymapEntry) pixels(w, h int32) (uint16, uint16) {
	return pxOf(en.X, w), pxOf(en.Y, h)
}

// pxOf 万分比 → 源像素(带边界钳制)。
func pxOf(pct float64, size int32) uint16 {
	v := int32(pct / kmRuneScale * float64(size))
	if v < 0 {
		v = 0
	}
	if v > size-1 {
		v = size - 1
	}
	return uint16(v)
}

// jsCodeToVK JS code → Win32 VK(吞 WM_CHAR 用)。
func jsCodeToVK(code string) int {
	for vk, c := range vkToJSCode {
		if c == code {
			return vk
		}
	}
	return 0
}

func min32(a, b int32) int32 {
	if a < b {
		return a
	}
	return b
}
