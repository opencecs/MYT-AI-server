package main

// keymap_engine.go — 键盘映射引擎核心：多指触控调度、FPS 准星锁鼠、MOBA 智能施法与预设管理。
//
// 拦截点在系统快捷键(Ctrl+C/X/V)之后、funcKey/原始键透传之前；
// 支持 5 指并发触控（touchMux），吃鸡可边 WASD 移动边转视角边开火跳蹲，
// 王者可边 WASD 走位边鼠标指向放技能并右键取消施法。

import (
	"math"
	"sync"
)

// kmToggleCode / kmToggleVK — 启用/禁用映射的全局快捷键 F9。
const (
	kmToggleCode = "F9"
	kmToggleVK   = 0x78
	kmRuneScale  = 10000 // 万分比坐标基数
)

// dpadRun 单个虚拟摇杆的运行态。
type dpadRun struct {
	down         bool
	lastX, lastY float64 // 最近触点(源像素)
}

// aimRun FPS 准星视角的运行态（锁定鼠标后由移动增量驱动虚拟滑动触点）。
type aimRun struct {
	locked     bool
	down       bool
	curX, curY float64 // 当前虚拟手指坐标（源像素）
}

// skillRun MOBA 指向施法的运行态。
type skillRun struct {
	entry     KeymapEntry
	down      bool
	canceled  bool
	lastX     uint16
	lastY     uint16
}

// KeymapEngine 键位映射引擎(每窗口一个)。
type KeymapEngine struct {
	mu     sync.Mutex
	dpadMu sync.Mutex // 摇杆手势串行化(方向变化按序执行)
	app    *App
	store  *keymapStore
	touch  *touchMux
	loaded bool

	binding DeviceBinding
	profile *KeymapProfile

	pressed      map[string]bool // 按下的已映射键(JS code / Mouse*)
	suppVK       map[int]bool    // 已消费 VK(吞 WM_CHAR)
	dpadRun      map[string]*dpadRun
	activeSkills map[string]*skillRun // 正在按住瞄准中的 MOBA 技能（key = entry.ID）

	tapGen          map[string]uint64 // click 短点定时抬起代际，防重按/releaseAll 误抬
	swipeGen        map[string]uint64 // swipe 滑动插值代际，防重按/releaseAll 乱序
	skillInstantGen map[string]uint64 // instant 瞬发技能代际

	aim                 aimRun
	fireDown            bool
	rightCancelConsumed bool    // 右键按下已被 MOBA 取消施法消费，对应松开必须成对消费（防先松技能再松右键误发 KeyBack）
	mousePctX           float64 // 最近鼠标在画面上的万分比 X（供 MOBA 指向施法使用）
	mousePctY           float64 // 最近鼠标在画面上的万分比 Y

	// OnToggle 由 UI 层注入：F9/开关切换后回调。
	OnToggle func(enabled bool)
	// OnAimLock 由 UI 层注入：FPS 准星锁鼠切换时回调（控制 ClipCursor/隐藏光标/HUD）。
	OnAimLock func(locked bool)
	// OnVisualChange 由 UI 层注入：按键按下/抬起导致运行态键帽高亮变化时回调。
	OnVisualChange func()
}

// NewKeymapEngine 构造引擎。
func NewKeymapEngine(app *App) *KeymapEngine {
	return &KeymapEngine{
		app:             app,
		store:           &keymapStore{},
		touch:           newTouchMux(app),
		pressed:         map[string]bool{},
		suppVK:          map[int]bool{},
		dpadRun:         map[string]*dpadRun{},
		activeSkills:    map[string]*skillRun{},
		tapGen:          map[string]uint64{},
		swipeGen:        map[string]uint64{},
		skillInstantGen: map[string]uint64{},
		mousePctX:       5000,
		mousePctY:       5000,
	}
}

// newKeymapEngineWithStore 注入 store 的构造(测试用:临时目录,不碰真实配置)。
func newKeymapEngineWithStore(app *App, store *keymapStore) *KeymapEngine {
	e := NewKeymapEngine(app)
	e.store = store
	return e
}

// ensureLoaded 惰性加载设备绑定与激活预设(仅一次,后续热刷新走 Reload)。
// 开关状态不跨会话记忆:每次启动默认关闭——presetId/hints/opacity 照常记忆。
// ⚠️ 调用方必须已持 e.mu。
func (e *KeymapEngine) ensureLoaded() {
	if e.loaded {
		return
	}
	e.Reload()
	if e.binding.Enabled {
		e.binding.Enabled = false
		e.store.saveBindingLocked(e.binding)
	}
}

// Reload 从磁盘重载绑定与预设(UI 变更后调用)。
func (e *KeymapEngine) Reload() {
	e.binding = e.store.loadBinding()
	if e.binding.PresetID != "" {
		e.profile = e.store.loadPreset(e.binding.PresetID)
	} else {
		e.profile = nil
	}
	e.loaded = true
	logf("[keymap] loaded: preset=%q enabled=%v entries=%d\n",
		e.binding.PresetID, e.binding.Enabled, len(e.entries()))
}

// HandleVK Win32 入口:VK → JS code 后统一处理。
func (e *KeymapEngine) HandleVK(vk int, pressed bool, mods int) bool {
	return e.HandleCode(vkToJSCodeName(vk), pressed, mods)
}

// HandleCode 统一按键处理(JS KeyboardEvent.code 风格)。
// 返回 true = 事件已消费(不再透传给设备键盘)。
func (e *KeymapEngine) HandleCode(code string, pressed bool, mods int) bool {
	if code == "" {
		return false
	}
	e.mu.Lock()
	e.ensureLoaded()

	// 保护系统组合键：Ctrl+字母（Ctrl+C/X/V 等）和 Alt+非Alt 键直通，
	// 但允许单独按 Shift/Ctrl/Alt 本身，也允许按住 Shift 时同时操作 WASD/技能。
	isModSelf := code == "ShiftLeft" || code == "ShiftRight" ||
		code == "ControlLeft" || code == "ControlRight" ||
		code == "AltLeft" || code == "AltRight"
	if pressed && !isModSelf && (mods&(ModCtrl|ModAlt) != 0) {
		e.mu.Unlock()
		return false
	}
	if !pressed && !e.pressed[code] && code != kmToggleCode {
		e.mu.Unlock()
		return false
	}

	// F9 全局开关(存在任意预设时接管;否则保持原透传行为)
	if code == kmToggleCode && pressed {
		if len(e.store.listPresetsLocked()) > 0 {
			e.binding.Enabled = !e.binding.Enabled
			e.store.saveBindingLocked(e.binding)
			enabled := e.binding.Enabled
			e.mu.Unlock()
			if !enabled {
				e.releaseAll()
			}
			logf("[keymap] F9 toggle -> %v\n", enabled)
			e.fireToggle(enabled)
			return true
		}
		e.mu.Unlock()
		return false
	}

	if !e.binding.Enabled || len(e.entries()) == 0 {
		e.mu.Unlock()
		return false
	}

	// Esc 在 FPS 锁鼠态优先解锁鼠标，不误退出游戏或卡住指针
	if pressed && code == "Escape" && e.aim.locked {
		e.mu.Unlock()
		e.SetAimLock(false)
		return true
	}

	// 命中查找：dpad 匹配四键之一，其余匹配 Keys[0]
	var hit *KeymapEntry
	entries := e.entries()
	for i := range entries {
		if entryHasCode(&entries[i], code) {
			hit = &entries[i]
			break
		}
	}
	if hit == nil {
		e.mu.Unlock()
		return false
	}

	// 自动重复过滤：已按下时再次 keydown 直接吞掉
	if pressed {
		if e.pressed[code] {
			e.mu.Unlock()
			return true
		}
		e.pressed[code] = true
		if vk := jsCodeToVK(code); vk != 0 {
			e.suppVK[vk] = true
		}
	} else {
		delete(e.pressed, code)
		if vk := jsCodeToVK(code); vk != 0 {
			delete(e.suppVK, vk)
		}
	}
	entry := *hit
	hintsOn := e.binding.Enabled && e.binding.HintsOn()
	e.mu.Unlock()

	if hintsOn {
		e.fireVisualChange()
	}

	// 准星视角开关：按下沿切换锁定/解锁状态
	if entry.Type == kmTypeAim {
		if pressed {
			e.SetAimLock(!e.AimLocked())
		}
		return true
	}

	// 摇杆走串行通道(防双键竞态)，其余同步触发按下/抬起（仅含延迟收尾动画内部起 goroutine，杜绝按下/松开乱序卡指）
	switch entry.Type {
	case kmTypeDpad:
		e.dpadStep(entry, pressed)
	case kmTypeSkill:
		e.skillStep(entry, pressed)
	default:
		e.runGesture(entry, pressed)
	}
	return true
}

// HandleMouseButton 处理视频区鼠标按键（FPS 左键开火、右键取消施法、自定义鼠标键映射）。
// 返回 true = 已由键位映射消费，调用方不再走默认点击/返回。
func (e *KeymapEngine) HandleMouseButton(mouseCode string, pressed bool) bool {
	if mouseCode == "" {
		return false
	}
	e.mu.Lock()
	e.ensureLoaded()
	if !e.binding.Enabled || len(e.entries()) == 0 {
		e.mu.Unlock()
		return false
	}

	// 1) 右键取消正在按住瞄准中的 MOBA 技能（王者荣耀核心手感）
	if mouseCode == kmMouseRight {
		if pressed && len(e.activeSkills) > 0 {
			skills := make([]*skillRun, 0, len(e.activeSkills))
			for _, sk := range e.activeSkills {
				if sk.down && !sk.canceled {
					skills = append(skills, sk)
				}
			}
			e.rightCancelConsumed = true
			e.mu.Unlock()
			for _, sk := range skills {
				e.cancelSkill(sk)
			}
			return true
		}
		if !pressed && (e.rightCancelConsumed || len(e.activeSkills) > 0) {
			e.rightCancelConsumed = false
			e.mu.Unlock()
			return true
		}
	}

	// 2) FPS 视角锁定时：左键优先触发「左键开火」条目
	if mouseCode == kmMouseLeft && (e.aim.locked || (!pressed && e.fireDown)) {
		if fireEntry := e.findEntryByTypeLocked(kmTypeFire); fireEntry != nil {
			en := *fireEntry
			e.fireDown = pressed
			if pressed {
				e.pressed[kmMouseLeft] = true
			} else {
				delete(e.pressed, kmMouseLeft)
			}
			hintsOn := e.binding.HintsOn()
			e.mu.Unlock()
			if hintsOn {
				e.fireVisualChange()
			}
			e.gestureFire(en, pressed)
			return true
		}
	}

	// 3) 显式绑定到鼠标按键的条目（如吃鸡右键开镜、侧键趴下/打药）
	var hit *KeymapEntry
	entries := e.entries()
	for i := range entries {
		if entryHasCode(&entries[i], mouseCode) {
			hit = &entries[i]
			break
		}
	}
	if hit == nil {
		// 视角锁定时，未绑定左键/右键也不透传给普通点按或 Android 返回，防止误退游戏
		locked := e.aim.locked
		e.mu.Unlock()
		return locked
	}
	if pressed {
		e.pressed[mouseCode] = true
	} else {
		delete(e.pressed, mouseCode)
	}
	en := *hit
	hintsOn := e.binding.HintsOn()
	e.mu.Unlock()

	if hintsOn {
		e.fireVisualChange()
	}
	switch en.Type {
	case kmTypeAim:
		if pressed {
			e.SetAimLock(!e.AimLocked())
		}
	case kmTypeSkill:
		e.skillStep(en, pressed)
	default:
		e.runGesture(en, pressed)
	}
	return true
}

// HandleMouseHoverPct 记录鼠标在视频源上的万分比坐标，并在按住 MOBA 技能时实时更新指向。
func (e *KeymapEngine) HandleMouseHoverPct(pctX, pctY float64) {
	clampPct(&pctX)
	clampPct(&pctY)
	e.mu.Lock()
	e.mousePctX, e.mousePctY = pctX, pctY
	if !e.binding.Enabled || len(e.activeSkills) == 0 {
		e.mu.Unlock()
		return
	}
	skills := make([]*skillRun, 0, len(e.activeSkills))
	for _, sk := range e.activeSkills {
		if sk.down && !sk.canceled {
			skills = append(skills, sk)
		}
	}
	e.mu.Unlock()
	for _, sk := range skills {
		e.updateSkillAim(sk, pctX, pctY)
	}
}

// HandleAimDelta FPS 准星锁鼠时的鼠标移动增量（客户端像素 dx, dy → 虚拟滑动手指）。
func (e *KeymapEngine) HandleAimDelta(dx, dy int32) {
	if dx == 0 && dy == 0 {
		return
	}
	w, h, ok := e.srcSize()
	if !ok {
		return
	}
	e.mu.Lock()
	if !e.binding.Enabled || !e.aim.locked {
		e.mu.Unlock()
		return
	}
	aimEntry := e.findEntryByTypeLocked(kmTypeAim)
	if aimEntry == nil {
		e.mu.Unlock()
		return
	}
	sens := aimEntry.Sens
	if sens <= 0 {
		sens = 1.0
	}
	anchorX := float64(pxOf(aimEntry.X, w))
	anchorY := float64(pxOf(aimEntry.Y, h))
	sw, sh := uint16(w), uint16(h)

	// 换算增量：基于源短边归一化（1.0 灵敏度下移动 1px ≈ 1.4 源像素，手感接近主流模拟器）
	gain := sens * 1.4
	if !e.aim.down {
		e.aim.down = true
		e.aim.curX = anchorX
		e.aim.curY = anchorY
		e.touch.Down("aim", uint16(anchorX), uint16(anchorY), sw, sh)
	}

	nx := e.aim.curX + float64(dx)*gain
	ny := e.aim.curY + float64(dy)*gain

	// 边界防撞：快贴近屏幕边缘或偏离锚点过远时无缝抬指回中，支持 360° 无限转视角
	marginX := float64(w) * 0.12
	marginY := float64(h) * 0.12
	maxSpanX := float64(w) * 0.34
	maxSpanY := float64(h) * 0.34
	needRecenter := nx < marginX || nx > float64(w)-marginX ||
		ny < marginY || ny > float64(h)-marginY ||
		math.Abs(nx-anchorX) > maxSpanX || math.Abs(ny-anchorY) > maxSpanY

	if needRecenter {
		e.touch.Up("aim", sw, sh)
		e.touch.Down("aim", uint16(anchorX), uint16(anchorY), sw, sh)
		// 回中后再把本次增量补上，保证连续转身不卡顿
		tx := clampFloat(anchorX+float64(dx)*gain, marginX, float64(w)-marginX)
		ty := clampFloat(anchorY+float64(dy)*gain, marginY, float64(h)-marginY)
		e.aim.curX, e.aim.curY = tx, ty
		e.touch.Move("aim", uint16(tx), uint16(ty), sw, sh)
		e.mu.Unlock()
		return
	}

	e.aim.curX, e.aim.curY = nx, ny
	e.touch.Move("aim", uint16(nx), uint16(ny), sw, sh)
	e.mu.Unlock()
}

// SetAimLock 切换 FPS 准星锁鼠态（安全幂等；解锁时立即抬起准星和开火触点）。
func (e *KeymapEngine) SetAimLock(locked bool) {
	w, h, _ := e.srcSize()
	sw, sh := uint16(w), uint16(h)

	e.mu.Lock()
	e.ensureLoaded()
	if locked {
		if !e.binding.Enabled || e.findEntryByTypeLocked(kmTypeAim) == nil {
			e.mu.Unlock()
			return
		}
	}
	if e.aim.locked == locked {
		e.mu.Unlock()
		return
	}
	e.aim.locked = locked
	if !locked {
		wasAimDown := e.aim.down
		wasFireDown := e.fireDown
		e.aim.down = false
		e.fireDown = false
		delete(e.pressed, kmMouseLeft)
		if wasAimDown {
			e.touch.Up("aim", sw, sh)
		}
		if wasFireDown {
			e.touch.Up("fire", sw, sh)
		}
	}
	e.mu.Unlock()

	if e.OnAimLock != nil {
		e.OnAimLock(locked)
	}
	e.fireVisualChange()
}

// AimLocked 当前是否处于 FPS 准星锁鼠态。
func (e *KeymapEngine) AimLocked() bool {
	e.mu.Lock()
	defer e.mu.Unlock()
	return e.aim.locked
}

// AimToggleKeyLabel 当前方案的准星锁定键展示名（用于 HUD 提示）。
func (e *KeymapEngine) AimToggleKeyLabel() string {
	e.mu.Lock()
	defer e.mu.Unlock()
	if en := e.findEntryByTypeLocked(kmTypeAim); en != nil && len(en.Keys) > 0 && en.Keys[0] != "" {
		return keyDisplayName(en.Keys[0])
	}
	return "~"
}

// RouteRawMouseTouch 当已有键位触点按下（如 WASD）时，把普通鼠标触摸也并入 touchMux，
// 避免鼠标点一下画面把正在按住的 WASD 摇杆打断。返回 true 表示已由多指合成器处理。
func (e *KeymapEngine) RouteRawMouseTouch(kind string, x, y, sw, sh uint16) bool {
	if e.touch == nil || !e.touch.useMultiTouch() {
		return false
	}
	switch kind {
	case "down":
		if e.touch.ActiveCount() == 0 {
			return false
		}
		e.touch.Down("mouse", x, y, sw, sh)
		return true
	case "move":
		if !e.touch.Has("mouse") {
			return false
		}
		e.touch.Move("mouse", x, y, sw, sh)
		return true
	case "up":
		if !e.touch.Has("mouse") {
			return false
		}
		e.touch.Up("mouse", sw, sh)
		return true
	}
	return false
}

// PressedCodesSnapshot 返回当前已按下键码快照（覆盖层绘制按键高亮用）。
func (e *KeymapEngine) PressedCodesSnapshot() map[string]bool {
	e.mu.Lock()
	defer e.mu.Unlock()
	if len(e.pressed) == 0 {
		return nil
	}
	cp := make(map[string]bool, len(e.pressed))
	for k, v := range e.pressed {
		if v {
			cp[k] = true
		}
	}
	return cp
}

// findEntryByTypeLocked 按类型查找首个条目（调用方须持 e.mu）。
func (e *KeymapEngine) findEntryByTypeLocked(typ string) *KeymapEntry {
	entries := e.entries()
	for i := range entries {
		if entries[i].Type == typ {
			return &entries[i]
		}
	}
	return nil
}

// fireToggle 触发 UI 回调。
func (e *KeymapEngine) fireToggle(enabled bool) {
	if e.OnToggle != nil {
		e.OnToggle(enabled)
	}
}

func (e *KeymapEngine) fireVisualChange() {
	if e.OnVisualChange != nil {
		e.OnVisualChange()
	}
}

// entries 返回当前条目切片(调用方须持锁)。
func (e *KeymapEngine) entries() []KeymapEntry {
	if e.profile == nil {
		return nil
	}
	return e.profile.Entries
}

// srcSize 当前视频源尺寸。
func (e *KeymapEngine) srcSize() (int32, int32, bool) {
	scaler := e.app.activeScaler()
	if scaler == nil {
		return 0, 0, false
	}
	w, h := scaler.SourceSize()
	if w <= 0 || h <= 0 {
		return 0, 0, false
	}
	return w, h, true
}

// SuppressChar 该字符对应按键是否被映射消费(吞 WM_CHAR 防输入框重复出字)。
func (e *KeymapEngine) SuppressChar(ch rune) bool {
	code := charToJSCode(ch)
	if code == "" {
		return false
	}
	e.mu.Lock()
	defer e.mu.Unlock()
	return e.pressed[code]
}

// charToJSCode 字符 → JS code(字母/数字/空格/常用符号)。
func charToJSCode(ch rune) string {
	switch {
	case ch >= 'A' && ch <= 'Z':
		return "Key" + string(ch)
	case ch >= 'a' && ch <= 'z':
		return "Key" + string(ch-32)
	case ch >= '0' && ch <= '9':
		return "Digit" + string(ch)
	case ch == ' ':
		return "Space"
	case ch == '`' || ch == '~':
		return "Backquote"
	}
	return ""
}

// ─── 引擎级 UI/存储操作(供 dispatchMessage 与覆盖层调用) ────────────────────

// keymapUIState 侧边栏键位面板所需状态。
type keymapUIState struct {
	Enabled bool           `json:"enabled"`
	Hints   bool           `json:"hints"`
	Opacity int            `json:"opacity"`
	Active  string         `json:"activeId"`
	Presets []presetMeta   `json:"presets"`
	Profile *KeymapProfile `json:"profile"`
}

// uiState 组装当前状态(可直接 JSON)。
func (e *KeymapEngine) uiState() keymapUIState {
	e.mu.Lock()
	defer e.mu.Unlock()
	e.ensureLoaded()
	return keymapUIState{
		Enabled: e.binding.Enabled,
		Hints:   e.binding.HintsOn(),
		Opacity: e.binding.HintOpacity(),
		Active:  e.binding.PresetID,
		Presets: e.store.listPresetsLocked(),
		Profile: e.profile,
	}
}

// uiHintsLocked 运行态按键提醒开关(覆盖层绘制线程用)。
func (e *KeymapEngine) uiHintsLocked() bool {
	e.mu.Lock()
	defer e.mu.Unlock()
	e.ensureLoaded()
	return e.binding.Enabled && e.binding.HintsOn()
}

// uiOpacityLocked 运行态键位提醒不透明度(20~100)。
func (e *KeymapEngine) uiOpacityLocked() int {
	e.mu.Lock()
	defer e.mu.Unlock()
	e.ensureLoaded()
	return e.binding.HintOpacity()
}

// setHints 开关运行态按键提醒(侧边栏)。
func (e *KeymapEngine) setHints(on bool) {
	e.mu.Lock()
	e.ensureLoaded()
	v := on
	e.binding.Hints = &v
	e.store.saveBindingLocked(e.binding)
	e.mu.Unlock()
}

// setOpacity 调整运行态键位提醒透明度(20~100)。
func (e *KeymapEngine) setOpacity(pct int) {
	if pct < 20 {
		pct = 20
	}
	if pct > 100 {
		pct = 100
	}
	e.mu.Lock()
	e.ensureLoaded()
	e.binding.Opacity = pct
	e.store.saveBindingLocked(e.binding)
	e.mu.Unlock()
}

// setEnabled 开关映射(侧边栏开关)。
func (e *KeymapEngine) setEnabled(on bool) {
	e.mu.Lock()
	e.ensureLoaded()
	e.binding.Enabled = on
	e.store.saveBindingLocked(e.binding)
	e.mu.Unlock()
	if !on {
		e.releaseAll()
	}
	e.fireToggle(on)
}

// selectPreset 切换激活预设(热生效,先抬起旧触点防粘滞)。
func (e *KeymapEngine) selectPreset(id string) {
	e.releaseAll()
	e.mu.Lock()
	e.ensureLoaded()
	e.binding.PresetID = id
	e.store.saveBindingLocked(e.binding)
	e.mu.Unlock()
	e.Reload()
}

// deletePreset 删除预设;若删的是激活预设则解绑并抬起其触点(防粘滞)。
func (e *KeymapEngine) deletePreset(id string) {
	e.mu.Lock()
	e.ensureLoaded()
	wasActive := e.binding.PresetID == id
	if wasActive {
		e.binding.PresetID = ""
		e.profile = nil
		e.store.saveBindingLocked(e.binding)
	}
	e.mu.Unlock()
	if wasActive {
		e.releaseAll()
	}
	e.store.deletePreset(id)
	e.Reload()
}

// createPreset 新建空预设并激活;名称为空用「新方案」,重名自动追加序号。
func (e *KeymapEngine) createPreset(name string) *KeymapProfile {
	if name == "" {
		name = "新方案"
	}
	name = e.store.uniqueName(name)
	p := &KeymapProfile{ID: newKeymapID(), Name: name}
	e.store.savePreset(p)
	e.selectPreset(p.ID)
	return p
}

// applyBuiltinTemplate 一键套用内置热门游戏模板（和平精英/王者荣耀），创建并激活。
func (e *KeymapEngine) applyBuiltinTemplate(key string) *KeymapProfile {
	p := buildBuiltinProfile(key)
	if p == nil {
		return nil
	}
	p.ID = newKeymapID()
	p.Name = e.store.uniqueName(p.Name)
	e.store.savePreset(p)
	e.selectPreset(p.ID)
	return e.store.loadPreset(p.ID)
}

// renamePreset 重命名预设。
func (e *KeymapEngine) renamePreset(id, name string) {
	if id == "" || name == "" {
		return
	}
	e.mu.Lock()
	e.ensureLoaded()
	p := e.store.loadPresetLocked(id)
	e.mu.Unlock()
	if p == nil {
		return
	}
	p.Name = name
	e.store.savePreset(p)
	e.Reload()
}

// saveProfile 保存预设内容(编辑器「完成」);未激活任何预设时自动激活。
func (e *KeymapEngine) saveProfile(p *KeymapProfile) {
	if p.ID == "" {
		p.ID = newKeymapID()
	}
	if p.Name == "" {
		p.Name = "未命名方案"
	}
	e.store.savePreset(p)
	e.mu.Lock()
	e.ensureLoaded()
	if e.binding.PresetID == "" {
		e.binding.PresetID = p.ID
		e.store.saveBindingLocked(e.binding)
	}
	e.mu.Unlock()
	e.Reload()
}

// releaseAllPublic 连接断开时抬起全部触点(防粘滞)。
func (e *KeymapEngine) releaseAllPublic() { e.releaseAll() }

// exportCurrent 导出当前激活预设为可分享 JSON 文件,返回路径(空=无可导出)。
func (e *KeymapEngine) exportCurrent() string {
	e.mu.Lock()
	e.ensureLoaded()
	id := e.binding.PresetID
	e.mu.Unlock()
	if id == "" {
		return ""
	}
	return e.store.exportPreset(id)
}

// importFromJSON 从 JSON 文本导入为新预设并激活(保留内嵌方案名,重名加序号)。
func (e *KeymapEngine) importFromJSON(data []byte) bool {
	if p := e.store.importPreset(data, ""); p != nil {
		e.selectPreset(p.ID)
		return true
	}
	return false
}

// SnapshotBinding 读取当前开关与条目数(stateJSON 用)。
func (e *KeymapEngine) SnapshotBinding(enabled *bool, entries *int) {
	e.mu.Lock()
	defer e.mu.Unlock()
	e.ensureLoaded()
	*enabled = e.binding.Enabled
	*entries = len(e.entries())
}

// activeProfileCopy 返回当前激活预设的深拷贝(编辑器工作副本)。
func (e *KeymapEngine) activeProfileCopy() *KeymapProfile {
	e.mu.Lock()
	defer e.mu.Unlock()
	e.ensureLoaded()
	if e.profile == nil {
		return nil
	}
	cp := *e.profile
	cp.Entries = make([]KeymapEntry, len(e.profile.Entries))
	for i, en := range e.profile.Entries {
		en.Keys = append([]string(nil), en.Keys...)
		cp.Entries[i] = en
	}
	return &cp
}

func clampFloat(v, lo, hi float64) float64 {
	if v < lo {
		return lo
	}
	if v > hi {
		return hi
	}
	return v
}
