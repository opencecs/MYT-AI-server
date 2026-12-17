package main

import (
	"encoding/binary"
	"math"
	"sync"
	"testing"
	"time"
)

type recordingSink struct {
	mu   sync.Mutex
	msgs [][]byte
}

func (s *recordingSink) Send(msg []byte) {
	cp := append([]byte(nil), msg...)
	s.mu.Lock()
	s.msgs = append(s.msgs, cp)
	s.mu.Unlock()
}
func (s *recordingSink) Close() {}

func (s *recordingSink) snapshot() [][]byte {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := make([][]byte, len(s.msgs))
	copy(out, s.msgs)
	return out
}

func TestTouchMuxMultiFingerWireProtocol(t *testing.T) {
	app := &App{}
	sink := &recordingSink{}
	var cs controlSink = sink
	app.Ctrl.Store(&cs)

	mux := newTouchMux(app)
	// 手指 0（WASD）按下
	mux.Down("dpad:1", 200, 600, 1280, 720)
	// 手指 1（左键开火）同时按下
	mux.Down("fire", 1080, 520, 1280, 720)
	// 手指 0 移动
	mux.Move("dpad:1", 240, 560, 1280, 720)
	// 手指 1 抬起（仍有 1 指在场）
	mux.Up("fire", 1280, 720)
	// 最后一根手指抬起（points 必须为 0）
	mux.Up("dpad:1", 1280, 720)

	msgs := sink.snapshot()
	if len(msgs) != 5 {
		t.Fatalf("got %d msgs, want 5", len(msgs))
	}

	// 验证每条 MsgPointsClick 的 points / nid / action / coords
	type wantPkt struct {
		points uint16
		nid    uint8
		action uint8
		x0, y0 uint16
		x1, y1 uint16
	}
	wants := []wantPkt{
		{1, 0, ActionPointerDown, 200, 600, 0, 0},
		{2, 1, ActionPointerDown, 200, 600, 1080, 520},
		{2, 0, ActionMove, 240, 560, 1080, 520},
		{2, 1, ActionPointerUp, 240, 560, 1080, 520},
		{0, 0, ActionPointerUp, 0, 0, 0, 0},
	}
	for i, w := range wants {
		m := msgs[i]
		if len(m) != 32 || m[2] != MsgPointsClick {
			t.Fatalf("pkt[%d]: len=%d type=%d", i, len(m), m[2])
		}
		pts := binary.BigEndian.Uint16(m[4:6])
		x0 := binary.BigEndian.Uint16(m[6:8])
		x1 := binary.BigEndian.Uint16(m[8:10])
		y0 := binary.BigEndian.Uint16(m[16:18])
		y1 := binary.BigEndian.Uint16(m[18:20])
		nid := m[26]
		act := m[27]
		if pts != w.points || nid != w.nid || act != w.action || x0 != w.x0 || y0 != w.y0 || x1 != w.x1 || y1 != w.y1 {
			t.Fatalf("pkt[%d] = {pts:%d nid:%d act:%d (%d,%d) (%d,%d)}, want %+v",
				i, pts, nid, act, x0, y0, x1, y1, w)
		}
	}
	if mux.ActiveCount() != 0 {
		t.Fatalf("ActiveCount = %d, want 0", mux.ActiveCount())
	}
}

// TestTouchMuxOutOfOrderLiftSatisfiesAndroid15Verifier 模拟 Android 15 InputVerifier：
// 验证乱序抬指（例如先抬 WASD slot 0 再抬开火 slot 1，或 3 指中先抬中间指）时，
// 每一包 lgctrl 生成的 pointerIds={0..N-1} 均严格匹配当前在场触点集合，绝不残留卡死。
func TestTouchMuxOutOfOrderLiftSatisfiesAndroid15Verifier(t *testing.T) {
	app := &App{}
	sink := &recordingSink{}
	var cs controlSink = sink
	app.Ctrl.Store(&cs)

	mux := newTouchMux(app)
	// 场景 1：WASD(0) + Aim(1) + Fire(2)，先抬 WASD(0)，再移动 Fire，再抬 Aim，最后抬 Fire
	mux.Down("dpad:1", 200, 600, 1280, 720)
	mux.Down("aim", 700, 360, 1280, 720)
	mux.Down("fire", 1080, 520, 1280, 720)
	mux.Up("dpad:1", 1280, 720) // 非末尾槽位抬起 → LIFO 回退再续按
	mux.Move("fire", 1090, 530, 1280, 720)
	mux.Up("aim", 1280, 720) // 再次抬起槽位 0
	mux.Up("fire", 1280, 720)

	// 严格模拟 lgctrl.apk + Android 15 InputVerifier 状态机
	touching := map[uint8]bool{}
	for i, m := range sink.snapshot() {
		if len(m) != 32 || m[2] != MsgPointsClick {
			t.Fatalf("pkt[%d] unexpected format", i)
		}
		pts := int(binary.BigEndian.Uint16(m[4:6]))
		nid := m[26]
		act := m[27]

		switch act {
		case ActionPointerDown:
			if pts == 1 {
				if len(touching) != 0 || nid != 0 {
					t.Fatalf("pkt[%d] ACTION_DOWN invalid: touching=%v nid=%d", i, touching, nid)
				}
				touching[0] = true
			} else {
				// 必须已有 {0..pts-2} 且 nid == pts-1
				if len(touching) != pts-1 || int(nid) != pts-1 {
					t.Fatalf("pkt[%d] POINTER_DOWN(%d) invalid: pts=%d touching=%v", i, nid, pts, touching)
				}
				for k := uint8(0); int(k) < pts-1; k++ {
					if !touching[k] {
						t.Fatalf("pkt[%d] POINTER_DOWN missing existing id=%d in %v", i, k, touching)
					}
				}
				touching[nid] = true
			}
		case ActionMove:
			if len(touching) != pts {
				t.Fatalf("pkt[%d] MOVE pointer count mismatch: pts=%d touching=%v", i, pts, touching)
			}
			for k := uint8(0); int(k) < pts; k++ {
				if !touching[k] {
					t.Fatalf("pkt[%d] MOVE missing id=%d in %v", i, k, touching)
				}
			}
		case ActionPointerUp:
			if pts == 0 {
				if len(touching) != 1 || !touching[0] {
					t.Fatalf("pkt[%d] ACTION_UP invalid: touching=%v (expected {0})", i, touching)
				}
				delete(touching, 0)
			} else {
				if len(touching) != pts || !touching[nid] {
					t.Fatalf("pkt[%d] POINTER_UP(%d) invalid: pts=%d touching=%v", i, nid, pts, touching)
				}
				for k := uint8(0); int(k) < pts; k++ {
					if !touching[k] {
						t.Fatalf("pkt[%d] POINTER_UP missing id=%d in %v", i, k, touching)
					}
				}
				delete(touching, nid)
			}
		default:
			t.Fatalf("pkt[%d] unknown action=%d", i, act)
		}
	}
	if len(touching) != 0 {
		t.Fatalf("leftover touching pointers after all lifts: %v", touching)
	}
}

func TestBuiltinGameTemplatesRoundTrip(t *testing.T) {
	store := &keymapStore{baseDir: t.TempDir()}
	eng := newKeymapEngineWithStore(&App{}, store)

	for _, tpl := range kmBuiltinTemplates {
		raw := buildBuiltinProfile(tpl.Key)
		if raw == nil || len(raw.Entries) == 0 {
			t.Fatalf("template %q built empty", tpl.Key)
		}
		saved := eng.applyBuiltinTemplate(tpl.Key)
		if saved == nil {
			t.Fatalf("applyBuiltinTemplate(%q) returned nil", tpl.Key)
		}
		if len(saved.Entries) != len(raw.Entries) {
			t.Fatalf("template %q lost entries after validate/save: got %d, want %d",
				tpl.Key, len(saved.Entries), len(raw.Entries))
		}
	}
}

func TestSkillAimCoordsDirectionAndClamp(t *testing.T) {
	en := KeymapEntry{
		Type: kmTypeSkill,
		X:    8000,
		Y:    8000,
		R:    1000, // 10% of min(1280,720)=72px
	}
	// 鼠标在正右方远处 → 目标应向正右偏移约 72px
	tx, ty := skillAimCoords(en, 9500, 5000, 1280, 720)
	cx, cy := pxOf(en.X, 1280), pxOf(en.Y, 720)
	if math.Abs(float64(int(tx)-int(cx))-72) > 2 || math.Abs(float64(int(ty)-int(cy))) > 2 {
		t.Fatalf("right aim = (%d,%d) from (%d,%d), want ~(+72,0)", tx, ty, cx, cy)
	}
	// 鼠标在正中心 → 落回技能中心
	tx0, ty0 := skillAimCoords(en, 5000, 5000, 1280, 720)
	if tx0 != cx || ty0 != cy {
		t.Fatalf("center aim = (%d,%d), want (%d,%d)", tx0, ty0, cx, cy)
	}
}

func TestKeymapOpacityAndAimLockEscapeSafety(t *testing.T) {
	store := &keymapStore{baseDir: t.TempDir()}
	eng := newKeymapEngineWithStore(&App{}, store)

	// 透明度默认 75，越界裁剪 20~100
	if got := eng.uiState().Opacity; got != 75 {
		t.Fatalf("default opacity = %d, want 75", got)
	}
	eng.setOpacity(5)
	if got := eng.uiOpacityLocked(); got != 20 {
		t.Fatalf("clamped low opacity = %d, want 20", got)
	}
	eng.setOpacity(95)
	if got := eng.uiOpacityLocked(); got != 95 {
		t.Fatalf("opacity = %d, want 95", got)
	}

	// 套用吃鸡模板并启用 → 按 ~ 锁定视角 → 按 Esc 必须安全解锁
	eng.applyBuiltinTemplate("pubg")
	eng.setEnabled(true)

	var lockEvents []bool
	eng.OnAimLock = func(locked bool) { lockEvents = append(lockEvents, locked) }

	if !eng.HandleCode("Backquote", true, 0) {
		t.Fatal("Backquote should toggle FPS aim lock")
	}
	eng.HandleCode("Backquote", false, 0)
	if !eng.AimLocked() {
		t.Fatal("expected AimLocked=true after Backquote")
	}
	if !eng.HandleCode("Escape", true, 0) {
		t.Fatal("Escape should be consumed to unlock FPS aim")
	}
	if eng.AimLocked() {
		t.Fatal("expected AimLocked=false after Escape")
	}
	if len(lockEvents) != 2 || !lockEvents[0] || lockEvents[1] {
		t.Fatalf("lockEvents = %v, want [true false]", lockEvents)
	}
}

// verifyAndroid15TouchInvariants 严格模拟 lgctrl.apk + Android 15 InputVerifier 状态机，
// 校验所有 MsgPointsClick 线协议包全程满足连续槽位 {0..N-1} 不变量，且最终无残留触点。
func verifyAndroid15TouchInvariants(t *testing.T, msgs [][]byte) {
	t.Helper()
	touching := map[uint8]bool{}
	for i, m := range msgs {
		if len(m) != 32 || m[2] != MsgPointsClick {
			continue
		}
		pts := int(binary.BigEndian.Uint16(m[4:6]))
		nid := m[26]
		act := m[27]

		switch act {
		case ActionPointerDown:
			if pts == 1 {
				if len(touching) != 0 || nid != 0 {
					t.Fatalf("pkt[%d] ACTION_DOWN invalid: touching=%v nid=%d", i, touching, nid)
				}
				touching[0] = true
			} else {
				if len(touching) != pts-1 || int(nid) != pts-1 {
					t.Fatalf("pkt[%d] POINTER_DOWN(%d) invalid: pts=%d touching=%v", i, nid, pts, touching)
				}
				for k := uint8(0); int(k) < pts-1; k++ {
					if !touching[k] {
						t.Fatalf("pkt[%d] POINTER_DOWN missing id=%d in %v", i, k, touching)
					}
				}
				touching[nid] = true
			}
		case ActionMove:
			if len(touching) != pts {
				t.Fatalf("pkt[%d] MOVE pointer count mismatch: pts=%d touching=%v", i, pts, touching)
			}
			for k := uint8(0); int(k) < pts; k++ {
				if !touching[k] {
					t.Fatalf("pkt[%d] MOVE missing id=%d in %v", i, k, touching)
				}
			}
		case ActionPointerUp:
			if pts == 0 {
				if len(touching) != 1 || !touching[0] {
					t.Fatalf("pkt[%d] ACTION_UP invalid: touching=%v (expected {0})", i, touching)
				}
				delete(touching, 0)
			} else {
				if len(touching) != pts || !touching[nid] {
					t.Fatalf("pkt[%d] POINTER_UP(%d) invalid: pts=%d touching=%v", i, nid, pts, touching)
				}
				for k := uint8(0); int(k) < pts; k++ {
					if !touching[k] {
						t.Fatalf("pkt[%d] POINTER_UP missing id=%d in %v", i, k, touching)
					}
				}
				delete(touching, nid)
			}
		default:
			t.Fatalf("pkt[%d] unknown action=%d", i, act)
		}
	}
	if len(touching) != 0 {
		t.Fatalf("leftover touching pointers: %v", touching)
	}
}

func newTestKeymapApp(t *testing.T) (*App, *recordingSink, *KeymapEngine) {
	t.Helper()
	app := &App{}
	sink := &recordingSink{}
	var cs controlSink = sink
	app.Ctrl.Store(&cs)
	ren := &Renderer{}
	ren.srcW.Store(1280)
	ren.srcH.Store(720)
	app.Renderer.Store(ren)
	store := &keymapStore{baseDir: t.TempDir()}
	eng := newKeymapEngineWithStore(app, store)
	return app, sink, eng
}

// TestTouchMuxConcurrentStressAndroid15Invariants 并发压测 touchMux：
// 多协程并发 Down/Move/Up/ReleaseAll，验证发送严格保序、全程满足 Android 15 连续槽位不变量且最终归 0。
func TestTouchMuxConcurrentStressAndroid15Invariants(t *testing.T) {
	app := &App{}
	sink := &recordingSink{}
	var cs controlSink = sink
	app.Ctrl.Store(&cs)
	mux := newTouchMux(app)

	ids := []string{"dpad:1", "skill:1", "skill:2", "tap:1", "swipe:1", "fire"}
	var wg sync.WaitGroup
	for g, id := range ids {
		wg.Add(1)
		go func(seed int, tid string) {
			defer wg.Done()
			for i := 0; i < 80; i++ {
				x := uint16(100 + ((seed*73 + i*17) % 1000))
				y := uint16(100 + ((seed*41 + i*29) % 500))
				mux.Down(tid, x, y, 1280, 720)
				mux.Move(tid, x+10, y+5, 1280, 720)
				mux.Up(tid, 1280, 720)
			}
		}(g, id)
	}
	wg.Add(1)
	go func() {
		defer wg.Done()
		for i := 0; i < 15; i++ {
			time.Sleep(time.Millisecond)
			mux.ReleaseAll()
		}
	}()
	wg.Wait()
	mux.ReleaseAll()

	if got := mux.ActiveCount(); got != 0 {
		t.Fatalf("ActiveCount after concurrent stress = %d, want 0", got)
	}
	msgs := sink.snapshot()
	if len(msgs) == 0 {
		t.Fatal("expected non-empty MsgPointsClick traffic")
	}
	verifyAndroid15TouchInvariants(t, msgs)
}

// TestKeymapRapidTapSkillSwipeNoStuckFinger 快速点按与并发释放压测：
// 验证 skill(aim)/tap(hold)/tap(click)/swipe 在 0ms 快速按下松开及并发 releaseAll 下不卡指，
// ActiveCount 最终归 0 且全程满足 Android 15 连续槽位不变量。
func TestKeymapRapidTapSkillSwipeNoStuckFinger(t *testing.T) {
	_, sink, eng := newTestKeymapApp(t)
	prof := &KeymapProfile{
		ID:   "stress",
		Name: "Stress",
		Entries: []KeymapEntry{
			{ID: "sk1", Type: kmTypeSkill, Keys: []string{"KeyQ"}, X: 7500, Y: 7500, R: 1100, SkillMode: "aim"},
			{ID: "sk2", Type: kmTypeSkill, Keys: []string{"KeyE"}, X: 8200, Y: 6800, R: 1100, SkillMode: "instant"},
			{ID: "tp1", Type: kmTypeTap, Keys: []string{"KeyF"}, X: 6500, Y: 6000, TapMode: "hold"},
			{ID: "tp2", Type: kmTypeTap, Keys: []string{"Space"}, X: 8800, Y: 7000, TapMode: "click"},
			{ID: "sw1", Type: kmTypeSwipe, Keys: []string{"KeyR"}, X: 4000, Y: 5000, X2: 6000, Y2: 5000},
		},
	}
	eng.saveProfile(prof)
	eng.setEnabled(true)

	// 1) 零间隔高频快速点按：旧代码 skillStep 异步 Down 与 runGesture 并发启动会必现永久卡指
	for i := 0; i < 100; i++ {
		for _, code := range []string{"KeyQ", "KeyF", "KeyR"} {
			eng.HandleCode(code, true, 0)
			eng.HandleCode(code, false, 0)
		}
	}
	// 等待 swipe 收尾（3*10ms）与 skill aim 延迟（12ms）
	time.Sleep(80 * time.Millisecond)
	if got := eng.touch.ActiveCount(); got != 0 {
		t.Fatalf("ActiveCount after rapid tap/skill/swipe = %d, want 0", got)
	}

	// 2) 多键并发点按 + click/instant + 并发 releaseAll
	var wg sync.WaitGroup
	for _, code := range []string{"KeyQ", "KeyE", "KeyF", "Space", "KeyR"} {
		wg.Add(1)
		go func(c string) {
			defer wg.Done()
			for i := 0; i < 40; i++ {
				eng.HandleCode(c, true, 0)
				eng.HandleCode(c, false, 0)
			}
		}(code)
	}
	wg.Add(1)
	go func() {
		defer wg.Done()
		for i := 0; i < 10; i++ {
			time.Sleep(2 * time.Millisecond)
			eng.releaseAllPublic()
		}
	}()
	wg.Wait()
	time.Sleep(80 * time.Millisecond)
	eng.releaseAllPublic()

	if got := eng.touch.ActiveCount(); got != 0 {
		t.Fatalf("ActiveCount after concurrent keymap stress = %d, want 0", got)
	}
	verifyAndroid15TouchInvariants(t, sink.snapshot())
}

// TestMOBARightCancelSkillNoSpuriousKeyBack 验证 MOBA 右键取消施法成对消费：
// 即使先松技能键再松右键，右键抬起仍返回 true（不误发 Android KeyBack）；
// 正常右键点击及 releaseAll 后右键抬起则不被误吞。
func TestMOBARightCancelSkillNoSpuriousKeyBack(t *testing.T) {
	_, sink, eng := newTestKeymapApp(t)
	prof := &KeymapProfile{
		ID:   "moba",
		Name: "MOBA",
		Entries: []KeymapEntry{
			{ID: "sk1", Type: kmTypeSkill, Keys: []string{"KeyQ"}, X: 7500, Y: 7500, R: 1100, SkillMode: "aim", CancelX: 8900, CancelY: 1600},
		},
	}
	eng.saveProfile(prof)
	eng.setEnabled(true)

	// 场景 1：按 Q → 按右键取消 → 先松 Q → 再松右键（必须仍返回 true，绝不误发 KeyBack）
	if !eng.HandleCode("KeyQ", true, 0) {
		t.Fatal("KeyQ down should be consumed")
	}
	if !eng.HandleMouseButton(kmMouseRight, true) {
		t.Fatal("MouseRight down during active skill should be consumed to cancel")
	}
	if !eng.HandleCode("KeyQ", false, 0) {
		t.Fatal("KeyQ up should be consumed")
	}
	if !eng.HandleMouseButton(kmMouseRight, false) {
		t.Fatal("MouseRight up after releasing skill first MUST still be consumed to avoid spurious KeyBack")
	}

	// 后续普通右键（无活跃技能且已重置 rightCancelConsumed）应返回 false，放行默认 KeyBack
	if eng.HandleMouseButton(kmMouseRight, true) {
		t.Fatal("normal MouseRight down with no active skill should not be consumed")
	}
	if eng.HandleMouseButton(kmMouseRight, false) {
		t.Fatal("normal MouseRight up with no active skill should not be consumed")
	}

	// 场景 2：按 Q → 按右键取消 → releaseAll（如失焦）→ 松右键应已清理状态返回 false
	eng.HandleCode("KeyQ", true, 0)
	if !eng.HandleMouseButton(kmMouseRight, true) {
		t.Fatal("MouseRight down should be consumed")
	}
	eng.releaseAllPublic()
	if eng.HandleMouseButton(kmMouseRight, false) {
		t.Fatal("MouseRight up after releaseAll should not remain consumed")
	}

	time.Sleep(50 * time.Millisecond)
	if got := eng.touch.ActiveCount(); got != 0 {
		t.Fatalf("ActiveCount after MOBA cancel = %d, want 0", got)
	}
	verifyAndroid15TouchInvariants(t, sink.snapshot())
}
