package main

// keymap_presets.go — 内置热门游戏一键键位模板（和平精英/吃鸡、王者荣耀/MOBA）。
// 全部坐标采用横屏 16:9 标准万分比布局，用户一键套用后可直接在画面上微调位置。

// kmBuiltinTemplate 内置模板描述。
type kmBuiltinTemplate struct {
	Key   string
	Name  string
	Short string
	Desc  string
}

var kmBuiltinTemplates = []kmBuiltinTemplate{
	{Key: "pubg", Name: "和平精英 · 吃鸡", Short: "吃鸡 / FPS", Desc: "WASD + 准星锁鼠 + 左键开火"},
	{Key: "moba", Name: "王者荣耀 · MOBA", Short: "王者 / MOBA", Desc: "WASD + 指向施法 + 右键取消"},
}

// buildBuiltinProfile 根据模板 key 构造完整键位方案（每次生成新 ID，方便多次创建与独立微调）。
func buildBuiltinProfile(key string) *KeymapProfile {
	switch key {
	case "pubg":
		return &KeymapProfile{
			Version: 1,
			Name:    "和平精英 · 吃鸡",
			Entries: []KeymapEntry{
				// 左下 WASD 移动摇杆
				{ID: "pubg_dpad", Type: kmTypeDpad, Keys: []string{"KeyW", "KeyA", "KeyS", "KeyD"}, X: 1650, Y: 7450, R: 1200, Scale: 1.0},
				// 准星视角控制（~ 键切换锁定/解锁鼠标）
				{ID: "pubg_aim", Type: kmTypeAim, Keys: []string{"Backquote"}, X: 6200, Y: 4400, Sens: 1.0, Scale: 1.0},
				// 左键开火（视角锁定时左键自动触发）
				{ID: "pubg_fire", Type: kmTypeFire, X: 8450, Y: 7350, Scale: 1.0},
				// 右键开镜
				{ID: "pubg_scope", Type: kmTypeTap, Keys: []string{kmMouseRight}, X: 9420, Y: 5350, TapMode: "click", Scale: 1.0},
				// 跳跃 / 蹲 / 趴
				{ID: "pubg_jump", Type: kmTypeTap, Keys: []string{"Space"}, X: 9450, Y: 6850, TapMode: "click", Scale: 1.0},
				{ID: "pubg_crouch", Type: kmTypeTap, Keys: []string{"KeyC"}, X: 8800, Y: 8850, TapMode: "click", Scale: 1.0},
				{ID: "pubg_prone", Type: kmTypeTap, Keys: []string{"KeyZ"}, X: 9520, Y: 8850, TapMode: "click", Scale: 1.0},
				// 换弹 / 拾取 / 背包 / 地图
				{ID: "pubg_reload", Type: kmTypeTap, Keys: []string{"KeyR"}, X: 7750, Y: 8850, TapMode: "click", Scale: 1.0},
				{ID: "pubg_pickup", Type: kmTypeTap, Keys: []string{"KeyF"}, X: 6950, Y: 3850, TapMode: "click", Scale: 1.0},
				{ID: "pubg_bag", Type: kmTypeTap, Keys: []string{"Tab"}, X: 1100, Y: 8950, TapMode: "click", Scale: 0.95},
				{ID: "pubg_map", Type: kmTypeTap, Keys: []string{"KeyM"}, X: 8950, Y: 1450, TapMode: "click", Scale: 0.95},
				// 左右探头
				{ID: "pubg_leanl", Type: kmTypeTap, Keys: []string{"KeyQ"}, X: 1400, Y: 4850, TapMode: "hold", Scale: 0.95},
				{ID: "pubg_leang", Type: kmTypeTap, Keys: []string{"KeyE"}, X: 2150, Y: 4850, TapMode: "hold", Scale: 0.95},
				// 1/2/3 切枪 + 4 药品 + 5 投掷物
				{ID: "pubg_w1", Type: kmTypeTap, Keys: []string{"Digit1"}, X: 4450, Y: 8750, TapMode: "click", Scale: 0.9},
				{ID: "pubg_w2", Type: kmTypeTap, Keys: []string{"Digit2"}, X: 5550, Y: 8750, TapMode: "click", Scale: 0.9},
				{ID: "pubg_med", Type: kmTypeTap, Keys: []string{"Digit4"}, X: 3350, Y: 8850, TapMode: "click", Scale: 0.9},
				{ID: "pubg_grenade", Type: kmTypeTap, Keys: []string{"Digit5"}, X: 6550, Y: 8850, TapMode: "click", Scale: 0.9},
			},
		}
	case "moba":
		return &KeymapProfile{
			Version: 1,
			Name:    "王者荣耀 · MOBA",
			Entries: []KeymapEntry{
				// 左下 WASD 移动摇杆
				{ID: "moba_dpad", Type: kmTypeDpad, Keys: []string{"KeyW", "KeyA", "KeyS", "KeyD"}, X: 1550, Y: 7750, R: 1150, Scale: 1.0},
				// 一/二/三技能（左手按键 + 右手鼠标指向施法，右键取消）
				{ID: "moba_s1", Type: kmTypeSkill, Keys: []string{"KeyQ"}, X: 7450, Y: 8450, R: 1150, SkillMode: "aim", CancelX: 8950, CancelY: 1650, Scale: 1.0},
				{ID: "moba_s2", Type: kmTypeSkill, Keys: []string{"KeyE"}, X: 8100, Y: 6600, R: 1150, SkillMode: "aim", CancelX: 8950, CancelY: 1650, Scale: 1.0},
				{ID: "moba_s3", Type: kmTypeSkill, Keys: []string{"KeyR"}, X: 9120, Y: 5350, R: 1150, SkillMode: "aim", CancelX: 8950, CancelY: 1650, Scale: 1.0},
				// 普攻（Space）
				{ID: "moba_atk", Type: kmTypeTap, Keys: []string{"Space"}, X: 9100, Y: 8300, TapMode: "hold", Scale: 1.05},
				// 召唤师技能（F 指向）
				{ID: "moba_sum", Type: kmTypeSkill, Keys: []string{"KeyF"}, X: 6450, Y: 8750, R: 950, SkillMode: "aim", CancelX: 8950, CancelY: 1650, Scale: 0.95},
				// 恢复 / 回城 / 商店
				{ID: "moba_heal", Type: kmTypeTap, Keys: []string{"KeyG"}, X: 5650, Y: 8750, TapMode: "click", Scale: 0.9},
				{ID: "moba_recall", Type: kmTypeTap, Keys: []string{"KeyB"}, X: 4950, Y: 8750, TapMode: "click", Scale: 0.9},
				{ID: "moba_shop", Type: kmTypeTap, Keys: []string{"KeyP"}, X: 9400, Y: 3750, TapMode: "click", Scale: 0.9},
				// 技能加点 1/2/3
				{ID: "moba_up1", Type: kmTypeTap, Keys: []string{"Digit1"}, X: 6950, Y: 7450, TapMode: "click", Scale: 0.8},
				{ID: "moba_up2", Type: kmTypeTap, Keys: []string{"Digit2"}, X: 7600, Y: 5750, TapMode: "click", Scale: 0.8},
				{ID: "moba_up3", Type: kmTypeTap, Keys: []string{"Digit3"}, X: 8600, Y: 4550, TapMode: "click", Scale: 0.8},
			},
		}
	default:
		return nil
	}
}
