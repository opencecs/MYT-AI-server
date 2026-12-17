package main

import "testing"

// tebox_orientation_test.go — tebox 方向判定用例。
// 语义：宽>高=横屏流（QEMU GPU 预旋转，V3 形态侧躺存储）→ Rotated=true 走
// 旋转管线；宽<高=竖屏流 → false；宽==高 → 保持当前（正方形无方向语义，
// 翻转会在重复启停横竖流时抖动）。

func TestTeboxOrientationFor(t *testing.T) {
	cases := []struct {
		name        string
		w, h        int32
		current     bool
		wantRotated bool
		wantChanged bool
	}{
		// 竖屏流（tebox 常规 720x1600）：保持 false。当前已是 false → 无变化。
		{"portrait-stays-false", 720, 1600, false, false, false},
		// 当前异常为 true 时纠正到 false。
		{"portrait-corrects-true", 720, 1600, true, false, true},
		// 横屏流（预旋转 1600x720）→ true。
		{"landscape-to-true", 1600, 720, false, true, true},
		// 横屏流且已旋转 → 保持 true 无变化（分辨率小变化不重翻）。
		{"landscape-stays-true", 1280, 720, true, true, false},
		// 正方形：保持当前状态（false）。
		{"square-keeps-false", 1000, 1000, false, false, false},
		// 正方形：保持当前状态（true）。
		{"square-keeps-true", 1000, 1000, true, true, false},
		// 其他常见分辨率：1080x1920 竖 / 1920x1080 横。
		{"fhd-portrait", 1080, 1920, false, false, false},
		{"fhd-landscape", 1920, 1080, false, true, true},
	}
	for _, tc := range cases {
		gotRotated, gotChanged := teboxOrientationFor(tc.w, tc.h, tc.current)
		if gotRotated != tc.wantRotated || gotChanged != tc.wantChanged {
			t.Errorf("%s: teboxOrientationFor(%d,%d,cur=%v) = (%v,%v), want (%v,%v)",
				tc.name, tc.w, tc.h, tc.current, gotRotated, gotChanged,
				tc.wantRotated, tc.wantChanged)
		}
	}
}

// App.ApplyTeboxOrientation 仅 tebox 模式生效；RTSP 模式（方向由 -landscape
// 参数决定）调用无副作用。nonGUI App 构造方式参照 tebox_source_test.go。
func TestApplyTeboxOrientationModeGating(t *testing.T) {
	a := NewApp()
	// RTSP 模式：不翻转，Rotated 保持初始 false。
	a.Rotated.Store(true)
	if a.ApplyTeboxOrientation(1600, 720) {
		t.Error("non-tebox mode should not apply orientation")
	}
	if !a.Rotated.Load() {
		t.Error("non-tebox mode Rotated should be untouched")
	}

	// tebox 模式：横屏流翻转 true，竖屏流回 false，同分辨率幂等。
	a.CastMode = CastModeTebox
	a.Rotated.Store(false)
	if !a.ApplyTeboxOrientation(1600, 720) {
		t.Error("tebox landscape should flip to rotated=true")
	}
	if !a.Rotated.Load() {
		t.Error("Rotated should be true after landscape frame")
	}
	if a.ApplyTeboxOrientation(1600, 720) {
		t.Error("same resolution should be idempotent (no re-flip)")
	}
	if !a.ApplyTeboxOrientation(720, 1600) {
		t.Error("tebox portrait frame should flip back to rotated=false")
	}
	if a.Rotated.Load() {
		t.Error("Rotated should be false after portrait frame")
	}
	// 非法尺寸（解码过渡帧 0x0）忽略。
	if a.ApplyTeboxOrientation(0, 0) {
		t.Error("zero-size frame should be ignored")
	}
}

// ─── 元数据（codec=48）路径用例 ───
// 语义：q90/q270 → Rotated=true；q0 → false；q180 → 保持当前 + 告警；
// 元数据一旦出现（teboxRotMeta 置位）分辨率兜底永久失效。

func TestSetTeboxRotation(t *testing.T) {
	a := NewApp()
	a.CastMode = CastModeTebox
	a.Rotated.Store(false)

	// q1(90°) → true。
	a.SetTeboxRotation(1)
	if !a.Rotated.Load() {
		t.Error("q1 should set rotated=true")
	}
	// q3(270°) 同为横屏显示，保持 true。
	a.SetTeboxRotation(3)
	if !a.Rotated.Load() {
		t.Error("q3 should keep rotated=true")
	}
	// q0 → false。
	a.SetTeboxRotation(0)
	if a.Rotated.Load() {
		t.Error("q0 should set rotated=false")
	}
	// q2(180°) 保持当前态（布尔管线无法正确显示 180°）。
	a.SetTeboxRotation(2)
	if a.Rotated.Load() {
		t.Error("q2 should keep current rotated=false")
	}
	// q2 后 q1 恢复正常跟随。
	a.SetTeboxRotation(1)
	if !a.Rotated.Load() {
		t.Error("q1 after q2 should set rotated=true")
	}
}

// 元数据一旦出现即接管：同分辨率下宽高比兜底不再生效（新形态流分辨率恒竖屏，
// guest 转横屏时分辨率不变、只有元数据变；若分辨率变化是旧形态干扰，也不允许
// 兜底覆盖元数据结论）。
func TestTeboxMetaTakesPrecedence(t *testing.T) {
	a := NewApp()
	a.CastMode = CastModeTebox
	a.Rotated.Store(false)

	a.SetTeboxRotation(0) // 元数据：竖屏 → false，且置位接管
	if a.Rotated.Load() {
		t.Fatal("q0 should keep rotated=false")
	}
	// 横屏分辨率帧到达：元数据形态下被忽略（未翻转）。
	if a.ApplyTeboxOrientation(1600, 720) {
		t.Error("aspect fallback must be disabled after rotation meta")
	}
	if a.Rotated.Load() {
		t.Error("rotated must stay false (meta wins)")
	}
}

// 非 tebox 模式忽略元数据（RTSP 模式方向由 -landscape 决定）。
func TestSetTeboxRotationModeGating(t *testing.T) {
	a := NewApp()
	a.Rotated.Store(false)
	a.SetTeboxRotation(1)
	if a.Rotated.Load() {
		t.Error("non-tebox mode must ignore rotation meta")
	}
	if a.teboxRotMeta.Load() {
		t.Error("non-tebox mode must not set teboxRotMeta")
	}
}

// ─── 用户强制旋转（userOverride）用例 ───
// 语义：tebox 下 ToggleRotate 驱动三态覆盖（无覆盖→强制反方向→解除回自动）；
// 覆盖生效中自动信号（元数据/宽高比）只记录不落地。

// tebox 模式按钮循环：无覆盖（竖显示）→ 强横 → （再点）解除回自动（竖）。
func TestTeboxToggleRotateOverrideCycle(t *testing.T) {
	a := NewApp()
	a.CastMode = CastModeTebox
	a.Rotated.Store(false)

	// 无覆盖：竖显示 → 点按钮强制横。
	a.ToggleRotate()
	if a.teboxUserRotOverride.Load() != teboxRotOverrideLandscape {
		t.Fatalf("click1: want override landscape, got %d", a.teboxUserRotOverride.Load())
	}
	if !a.Rotated.Load() {
		t.Error("click1: Rotated should be true (forced landscape)")
	}

	// 再点：解除覆盖回到自动方向（尚无自动信号 → 回到当前显示方向，仍横）。
	a.ToggleRotate()
	if a.teboxUserRotOverride.Load() != teboxRotOverrideNone {
		t.Fatalf("click2: want override none, got %d", a.teboxUserRotOverride.Load())
	}
	if !a.Rotated.Load() {
		t.Error("click2: no auto signal, should restore current display direction (landscape)")
	}
}

// 元数据形态（codec=48）：覆盖强横时竖帧转正（rotPortrait=true）；覆盖生效中
// 元数据更新不改变显示方向；解除覆盖恢复元数据自动结论。
func TestTeboxOverrideWithMeta(t *testing.T) {
	a := NewApp()
	a.CastMode = CastModeTebox
	a.Rotated.Store(false)

	// 元数据：guest 竖屏（q0）→ 自动竖显示。
	a.SetTeboxRotation(0)
	if a.Rotated.Load() {
		t.Fatal("q0 should be portrait display")
	}

	// 点按钮：强制横（元数据形态竖帧转正 rotPortrait=true）。
	a.ToggleRotate()
	if !a.Rotated.Load() {
		t.Error("override should force landscape display")
	}
	if !a.teboxPortrait.Load() {
		t.Error("meta-form forced landscape should set rotPortrait=true")
	}

	// 覆盖生效中 guest 转横（q1）：自动信号不落地，显示保持强制横（不重复翻转）。
	a.SetTeboxRotation(1)
	if a.teboxAutoRotated.Load() != true || a.teboxAutoPortrait.Load() != true {
		t.Error("auto signal should be recorded while override active")
	}

	// 解除覆盖：恢复自动结论（q1 → 横显示 + rotPortrait=true）。
	a.ToggleRotate()
	if a.teboxUserRotOverride.Load() != teboxRotOverrideNone {
		t.Fatal("override should be cleared when target matches auto direction")
	}
	if !a.Rotated.Load() || !a.teboxPortrait.Load() {
		t.Error("after clear, display should follow auto meta (landscape + portrait)")
	}
}

// 覆盖与自动方向不同时再点：覆盖翻转而不是解除（点一下换方向，再点才回自动）。
func TestTeboxOverrideFlip(t *testing.T) {
	a := NewApp()
	a.CastMode = CastModeTebox
	a.Rotated.Store(false)
	a.SetTeboxRotation(1) // 自动：横显示（rotPortrait=true）

	a.ToggleRotate() // 强制竖
	if a.Rotated.Load() {
		t.Fatal("click1 should force portrait")
	}
	if a.teboxUserRotOverride.Load() != teboxRotOverridePortrait {
		t.Fatalf("click1: want portrait override, got %d", a.teboxUserRotOverride.Load())
	}
	a.ToggleRotate() // 自动方向是横 → 翻转回强横（解除即回到同样方向，故直接解除也可；
	// 此实现选择：解除条件=覆盖方向==自动方向，此处覆盖竖≠自动横 → 翻转为强横）
	if a.teboxUserRotOverride.Load() != teboxRotOverrideLandscape {
		t.Fatalf("click2: want landscape override, got %d", a.teboxUserRotOverride.Load())
	}
	if !a.Rotated.Load() {
		t.Error("click2 should display landscape again")
	}
	a.ToggleRotate() // 覆盖横==自动横 → 解除回自动
	if a.teboxUserRotOverride.Load() != teboxRotOverrideNone {
		t.Fatal("click3 should clear override")
	}
	if !a.Rotated.Load() {
		t.Error("click3 should stay landscape (auto)")
	}
}

// 宽高比兜底形态：覆盖生效中分辨率变化不落地；解除覆盖恢复兜底结论。
func TestTeboxOverrideWithAspectFallback(t *testing.T) {
	a := NewApp()
	a.CastMode = CastModeTebox
	a.Rotated.Store(false)

	if !a.ApplyTeboxOrientation(720, 1600) && a.Rotated.Load() {
		t.Fatal("portrait stream should keep rotated=false")
	}
	// 2026-11-12 修复：强横统一 rotPortrait=true（RotMode 2 竖帧转正/横帧直通），
	// 不再赌流形态——旧实现旧形态下 portrait=false，mode 1 要求横帧才转，
	// 竖屏帧被守卫挡住 → 「强制旋转没转」（本次修复的根因）。
	a.ToggleRotate() // 强制横（竖帧转正模式）
	if !a.Rotated.Load() || !a.teboxPortrait.Load() {
		t.Fatal("forced landscape should be rotated=true portrait=true (RotMode 2)")
	}
	// 覆盖生效中流转横屏分辨率：不落地（显示保持强制态）。
	if a.ApplyTeboxOrientation(1600, 720) {
		t.Error("auto signal must not apply while override active")
	}
	a.ToggleRotate() // 解除：自动记录=横 → 恢复 rotated=true
	if !a.Rotated.Load() || a.teboxPortrait.Load() {
		t.Error("after clear, aspect fallback conclusion should restore")
	}
}

// RTSP 模式 ToggleRotate 语义不变：直接翻转 Rotated，不设置覆盖。
func TestToggleRotateRTSPUnchanged(t *testing.T) {
	a := NewApp()
	a.Rotated.Store(false)
	a.ToggleRotate()
	if !a.Rotated.Load() {
		t.Error("RTSP toggle should flip Rotated to true")
	}
	if a.teboxUserRotOverride.Load() != teboxRotOverrideNone {
		t.Error("RTSP path must not touch tebox override")
	}
	a.ToggleRotate()
	if a.Rotated.Load() {
		t.Error("RTSP toggle should flip Rotated back to false")
	}
}
