//go:build windows

package main

import (
	"fmt"
	"math"
	"strings"
)

// sideui_panel_keymap.go — 键盘映射原生侧边栏面板（重设计版）：
//   - 顶部状态卡：启用总开关（F9）+ 运行态提示开关 + 提示透明度滑杆（20%~100%）；
//   - 方案区 + 一键套用热门游戏模板（和平精英/吃鸡、王者荣耀/MOBA）；
//   - 编辑态：2×3 核心游戏键位添加区 + 选中键位属性检查器（含鼠标右键/侧键快绑、灵敏度、施法模式）
//     + 触手可及的「完成并保存 / 取消」栏 + 完整键位清单。

func (s *NativeSidebar) kmSetStatus(text string, isErr bool) {
	s.kmStatusText = text
	if text == "" {
		s.kmStatusKind = 0
		procKillTimer.Call(uintptr(s.hwnd), timerSideKmStatus)
	} else {
		if isErr {
			s.kmStatusKind = -1
		} else {
			s.kmStatusKind = 1
		}
		procSetTimer.Call(uintptr(s.hwnd), timerSideKmStatus, 3000, 0)
	}
	s.Invalidate()
}

func (s *NativeSidebar) kmDisarmDel() {
	procKillTimer.Call(uintptr(s.hwnd), timerSideKmDelArm)
	s.kmDelArmed = false
}

func (s *NativeSidebar) kmActivePreset() *presetMeta {
	for i := range s.kmPayload.Presets {
		if s.kmPayload.Presets[i].ID == s.kmPayload.Active {
			return &s.kmPayload.Presets[i]
		}
	}
	return nil
}

func (s *NativeSidebar) kmCurrentProfile() *KeymapProfile {
	if s.kmPayload.Editing && s.kmPayload.Work != nil {
		return s.kmPayload.Work
	}
	return s.kmPayload.Profile
}

func (s *NativeSidebar) kmSelectedEntry() *KeymapEntry {
	prof := s.kmCurrentProfile()
	if prof == nil || s.kmPayload.SelID == "" {
		return nil
	}
	for i := range prof.Entries {
		if prof.Entries[i].ID == s.kmPayload.SelID {
			return &prof.Entries[i]
		}
	}
	return nil
}

func (s *NativeSidebar) kmStartRename() {
	if s.kmRenaming || s.edKmRename == nil {
		return
	}
	cur := ""
	if s.kmPayload.Work != nil && s.kmPayload.Work.Name != "" {
		cur = s.kmPayload.Work.Name
	} else if p := s.kmActivePreset(); p != nil {
		cur = p.Name
	}
	if cur == "" && s.kmPayload.Active == "" {
		return
	}
	s.kmRenaming = true
	s.edKmRename.SetText(cur)
	s.Invalidate()
	if s.hwnd != 0 {
		procUpdateWindow.Call(uintptr(s.hwnd))
	}
	s.edKmRename.Focus()
	s.edKmRename.SelectAll()
}

func (s *NativeSidebar) kmCommitRename(submit bool) {
	if !s.kmRenaming {
		return
	}
	s.kmRenaming = false
	name := ""
	if s.edKmRename != nil {
		name = strings.TrimSpace(s.edKmRename.Text())
		s.edKmRename.Hide()
	}
	if submit && name != "" {
		id := s.kmPayload.Active
		if s.kmPayload.Work != nil && s.kmPayload.Work.ID != "" {
			id = s.kmPayload.Work.ID
		}
		if id != "" && s.ui.app.Keymap != nil {
			s.ui.app.Keymap.renamePreset(id, name)
			s.ui.KeymapWorkRenamed(id, name)
			s.ui.EvalKeymapUI()
			return
		}
		if s.kmPayload.Work != nil {
			s.kmPayload.Work.Name = name
		}
	}
	s.Invalidate()
}

func (s *NativeSidebar) paintPanelKeymap(ctx *sideCtx, st appState, x, y, w int32, placeEdit func(*sideEdit, sideRect)) int32 {
	km := s.kmPayload
	editing := km.Editing

	y = ctx.DrawSectionTitle("键盘映射", x, y, w)

	// 1) 状态与显示设置卡：总开关(F9) + 运行态提示 + 提示透明度
	proName := "未选择方案"
	proMeta := "F9 快捷开关 · 支持 5 指多点触控"
	if prof := s.kmCurrentProfile(); prof != nil {
		proName = prof.Name
		if proName == "" {
			proName = "未命名方案"
		}
		enTxt := "已停用"
		if st.KmEnabled {
			enTxt = "已启用"
		}
		proMeta = fmt.Sprintf("%d 个键位 · %s · F9 开关", len(prof.Entries), enTxt)
	} else if p := s.kmActivePreset(); p != nil {
		proName = p.Name
		if proName == "" {
			proName = "未命名方案"
		}
		enTxt := "已停用"
		if st.KmEnabled {
			enTxt = "已启用"
		}
		proMeta = fmt.Sprintf("0 个键位 · %s · F9 开关", enTxt)
	}

	const row1H = int32(46)
	const row2H = int32(40)
	const row3H = int32(34)
	cardH := row1H + row2H
	if s.kmHints {
		cardH += row3H
	}
	ctx.DrawCard(sideRect{X: x, Y: y, W: w, H: cardH})

	// Row 1: 方案名 + 状态 + 启用开关
	if s.kmRenaming {
		rnR := sideRect{X: x + 9, Y: y + 5, W: w - 54, H: 22}
		ctx.DrawEditFrame(rnR, true)
		placeEdit(s.edKmRename, rnR)
	} else {
		ctx.c.DrawText(proName, float32(x+10), float32(y+7), float32(w-56), 16, 12, true, false, colText1, gdipStringAlignNear, gdipStringAlignCenter, true)
	}
	ctx.c.DrawText(proMeta, float32(x+10), float32(y+25), float32(w-56), 14, 10, false, false, colText3, gdipStringAlignNear, gdipStringAlignCenter, true)
	ctx.DrawToggle("km:enable", st.KmEnabled, x+w-40, y+14, func() {
		if s.ui.app.Keymap != nil {
			s.ui.app.Keymap.setEnabled(!st.KmEnabled)
		}
		s.ui.syncStateToPanel()
		s.ui.EvalKeymapUI()
	})
	ctx.c.DrawLine(float32(x+1), float32(y+row1H)-0.5, float32(x+w-1), float32(y+row1H)-0.5, 1, colLine)

	// Row 2: 运行时显示按键提示
	r2y := y + row1H
	ctx.c.DrawText("游戏内按键提示", float32(x+10), float32(r2y+5), float32(w-56), 15, 11, true, false, colText1, gdipStringAlignNear, gdipStringAlignCenter, true)
	ctx.c.DrawText("半透明悬浮标记，点击穿透不挡操作", float32(x+10), float32(r2y+21), float32(w-56), 13, 9.5, false, false, colText3, gdipStringAlignNear, gdipStringAlignCenter, true)
	ctx.DrawToggle("km:hints", s.kmHints, x+w-40, r2y+11, func() {
		s.kmHints = !s.kmHints
		s.ui.KeymapHintsToggle(s.kmHints)
		s.Invalidate()
	})

	// Row 3: 提示透明度滑杆（仅在开启按键提示时展开）
	if s.kmHints {
		r3y := r2y + row2H
		ctx.c.DrawLine(float32(x+10), float32(r3y)-0.5, float32(x+w-10), float32(r3y)-0.5, 1, colLine)
		op := s.kmOpacity
		if op < 20 || op > 100 {
			op = 75
		}
		ctx.c.DrawText("提示透明度", float32(x+10), float32(r3y), 64, float32(row3H), 10.5, false, false, colText3, gdipStringAlignNear, gdipStringAlignCenter, true)
		ctx.DrawSlider("km:slider:opacity", 20, 100, op, sideRect{X: x + 76, Y: r3y + 6, W: w - 116, H: 22}, func(val int, _ bool) {
			s.kmOpacity = val
			s.ui.KeymapSetOpacity(val)
			s.Invalidate()
		})
		ctx.c.DrawText(fmt.Sprintf("%d%%", op), float32(x+w-38), float32(r3y), 30, float32(row3H), 10, false, true, colText2, gdipStringAlignFar, gdipStringAlignCenter, true)
	}
	y += cardH + 10

	// 2) 方案管理区
	y = ctx.DrawSectionTitle("键位方案", x, y, w)

	ddCard := sideRect{X: x, Y: y, W: w, H: 34}
	ctx.DrawCard(ddCard)
	ddR := sideRect{X: x + 4, Y: y + 3, W: w - 8, H: 28}
	s.kmPresetAnchor = ddR
	opts := make([]sideOption, 0, len(km.Presets)+1)
	if len(km.Presets) == 0 {
		opts = append(opts, sideOption{Value: "", Label: "暂无方案 — 可点下方游戏模板一键生成", Disabled: true})
	} else {
		for _, pr := range km.Presets {
			nm := pr.Name
			if nm == "" {
				nm = "(未命名)"
			}
			opts = append(opts, sideOption{Value: pr.ID, Label: nm})
		}
	}
	curName := "暂无方案 — 可选下方游戏模板"
	if p := s.kmActivePreset(); p != nil {
		curName = p.Name
		if curName == "" {
			curName = "(未命名)"
		}
	} else if len(km.Presets) > 0 {
		curName = km.Presets[0].Name
	}
	ctx.DrawDropdownTrigger("dd:km_preset", curName, "暂无方案 — 可选下方游戏模板", ddR, s.popup != nil && s.popup.IsOpen("km_preset"), editing || len(km.Presets) == 0, true, func() {
		if editing {
			s.kmSetStatus("请先完成或取消编辑", true)
			return
		}
		if s.popup.IsOpen("km_preset") {
			s.popup.Hide()
			return
		}
		s.popup.Show("km_preset", s.clientToScreenRect(s.kmPresetAnchor), opts, km.Active, func(opt sideOption) {
			if opt.Value != "" && s.ui.app.Keymap != nil {
				s.ui.app.Keymap.selectPreset(opt.Value)
				s.ui.EvalKeymapUI()
				s.ui.syncKeymapOverlayVis()
			}
		}, func() { s.Invalidate() })
	})
	y += 34 + 6

	// 一行 4 个按钮：新建 | 重命名 | 删除 | 导入/导出
	const bGap = int32(5)
	const bH = int32(24)
	w1 := (w - bGap*3) * 20 / 100
	w2 := (w - bGap*3) * 25 / 100
	w3 := (w - bGap*3) * 22 / 100
	w4 := w - bGap*3 - w1 - w2 - w3
	bx := x
	ctx.DrawButton("km:new", "新建", sideRect{X: bx, Y: y, W: w1, H: bH}, btnOutline, false, 10, func() {
		if editing {
			s.kmSetStatus("请先完成或取消编辑", true)
			return
		}
		if s.ui.app.Keymap != nil {
			s.kmPendingRename = true
			s.ui.app.Keymap.createPreset("")
			s.ui.EvalKeymapUI()
		}
	})
	bx += w1 + bGap
	ctx.DrawButton("km:rename", "重命名", sideRect{X: bx, Y: y, W: w2, H: bH}, btnOutline, km.Active == "", 10, func() {
		s.kmStartRename()
	})
	bx += w2 + bGap
	delLbl := "删除"
	delVar := btnOutline
	if s.kmDelArmed {
		delLbl = "确认删除"
		delVar = btnDangerOutline
	}
	ctx.DrawButton("km:del", delLbl, sideRect{X: bx, Y: y, W: w3, H: bH}, delVar, km.Active == "", 10, func() {
		if editing {
			s.kmSetStatus("请先完成或取消编辑", true)
			return
		}
		if km.Active == "" {
			s.kmSetStatus("先在上方选择要删除的方案", true)
			return
		}
		if !s.kmDelArmed {
			s.kmDelArmed = true
			name := ""
			if p := s.kmActivePreset(); p != nil {
				name = p.Name
			}
			s.kmSetStatus("再点一次确认删除「"+name+"」", true)
			procSetTimer.Call(uintptr(s.hwnd), timerSideKmDelArm, 3000, 0)
			return
		}
		s.kmDisarmDel()
		if s.ui.app.Keymap != nil {
			id := km.Active
			s.ui.app.Keymap.deletePreset(id)
			s.ui.KeymapPresetDeleted(id)
			s.ui.EvalKeymapUI()
		}
	})
	bx += w3 + bGap
	ioLbl := "导入/导出"
	if s.kmIOOpen {
		ioLbl = "收起"
	}
	ctx.DrawButton("km:iotoggle", ioLbl, sideRect{X: bx, Y: y, W: w4, H: bH}, btnOutline, false, 10, func() {
		s.kmIOOpen = !s.kmIOOpen
		s.Invalidate()
	})
	y += bH + 4

	if s.kmStatusText != "" {
		y = ctx.DrawStatusMsg(s.kmStatusText, s.kmStatusKind, x, y, w)
	}

	// 导入/导出折叠区
	if s.kmIOOpen {
		y += 3
		taR := sideRect{X: x, Y: y, W: w, H: 66}
		ctx.DrawEditFrame(taR, s.edKmImport != nil && s.edKmImport.focused)
		placeEdit(s.edKmImport, taR)
		y += 66 + 5
		halfW := (w - 6) / 2
		ctx.DrawButton("km:import", "导入", sideRect{X: x, Y: y, W: halfW, H: 24}, btnOutline, false, 10, func() {
			if editing {
				s.kmSetStatus("请先完成或取消编辑", true)
				return
			}
			data := ""
			if s.edKmImport != nil {
				data = strings.TrimSpace(s.edKmImport.Text())
			}
			if data == "" {
				s.kmSetStatus("先粘贴方案 JSON 再导入", true)
				return
			}
			if s.ui.app.Keymap != nil {
				if s.ui.app.Keymap.importFromJSON([]byte(data)) {
					s.edKmImport.SetText("")
					s.kmIOOpen = false
					s.ui.EvalKeymapUI()
					s.kmSetStatus("已导入方案", false)
				} else {
					s.kmSetStatus("导入失败，请检查 JSON 格式", true)
				}
			}
		})
		ctx.DrawButton("km:export", "导出当前方案", sideRect{X: x + halfW + 6, Y: y, W: w - halfW - 6, H: 24}, btnOutline, false, 10, func() {
			if editing {
				s.kmSetStatus("请先完成或取消编辑", true)
				return
			}
			if km.Active == "" {
				s.kmSetStatus("先选择要导出的方案", true)
				return
			}
			if s.ui.app.Keymap != nil {
				if p := s.ui.app.Keymap.exportCurrent(); p != "" {
					s.ui.KeymapExported(p)
					s.kmSetStatus("方案已导出", false)
				}
			}
		})
		y += 28
	}

	// 3) 非编辑态：内置热门游戏一键模板 + 「编辑键位」主按钮 + 操作说明卡
	if !editing {
		y += 6
		y = ctx.DrawSectionTitle("热门游戏一键模板", x, y, w)
		tGap := int32(6)
		tw := (w - tGap) / 2
		th := int32(46)
		for i, tpl := range kmBuiltinTemplates {
			tx := x + int32(i)*(tw+tGap)
			tr := sideRect{X: tx, Y: y, W: tw, H: th}
			tid := "km:tpl:" + tpl.Key
			bg := colSurface
			bdr := colLine
			iconName := "km_aim"
			iconCol := colBadgeAimFg
			iconBg := colBadgeAimBg
			if tpl.Key == "moba" {
				iconName = "km_skill"
				iconCol = colBadgeSkillFg
				iconBg = colBadgeSkillBg
			}
			if ctx.isHover(tid) {
				bg = colSurfaceHi
				bdr = colAccent
			}
			ctx.c.FillRoundRect(float32(tr.X), float32(tr.Y), float32(tr.W), float32(tr.H), 9, bg)
			ctx.c.StrokeRoundRect(float32(tr.X)+0.5, float32(tr.Y)+0.5, float32(tr.W)-1, float32(tr.H)-1, 9, 1, bdr, false)
			ctx.c.FillRoundRect(float32(tr.X+7), float32(tr.Y+10), 26, 26, 7, iconBg)
			drawRailIcon(ctx.c, iconName, float32(tr.X+20), float32(tr.Y+23), 14, iconCol)
			ctx.c.DrawText(tpl.Short, float32(tr.X+38), float32(tr.Y+8), float32(tw-43), 15, 11, true, false, colText1, gdipStringAlignNear, gdipStringAlignCenter, true)
			ctx.c.DrawText("一键生成", float32(tr.X+38), float32(tr.Y+24), float32(tw-43), 13, 9.5, false, false, colText3, gdipStringAlignNear, gdipStringAlignCenter, true)
			key := tpl.Key
			name := tpl.Name
			ctx.addHit(sideHit{ID: tid, Rect: tr, Tooltip: tpl.Desc, Hand: true, OnClick: func() {
				if s.ui.app.Keymap != nil {
					s.ui.app.Keymap.applyBuiltinTemplate(key)
					s.ui.EvalKeymapUI()
					s.ui.syncKeymapOverlayVis()
					s.kmSetStatus("已套用「"+name+"」，可点编辑微调或按 F9 启用", false)
				}
			}})
		}
		y += th + 10

		ctx.DrawButton("km:enteredit", "编辑键位布局", sideRect{X: x, Y: y, W: w, H: 30}, btnPrimary, false, 11.5, func() {
			s.ui.KeymapSetEditing(true)
		})
		y += 38

		// 精简玩法贴士卡
		tipH := int32(58)
		ctx.DrawCard(sideRect{X: x, Y: y, W: w, H: tipH})
		ctx.c.DrawText("操作提示", float32(x+10), float32(y+6), float32(w-20), 14, 10.5, true, false, colText2, gdipStringAlignNear, gdipStringAlignCenter, true)
		ctx.c.DrawText("吃鸡：按 ~ 锁定/解锁鼠标视角，左键开火、右键开镜", float32(x+10), float32(y+22), float32(w-20), 14, 9.5, false, false, colText3, gdipStringAlignNear, gdipStringAlignCenter, true)
		ctx.c.DrawText("王者：按 Q/E/R/F 跟随鼠标方向施法，右键取消施法", float32(x+10), float32(y+38), float32(w-20), 14, 9.5, false, false, colText3, gdipStringAlignNear, gdipStringAlignCenter, true)
		return y + tipH + 8
	}

	// 4) 编辑态：顶部保存栏 + 2×3 键位组件盘 + 选中属性卡 + 键位清单（先操作后清单，17 键方案无需翻到底找保存）
	y += 6
	barH := int32(62)
	barR := sideRect{X: x, Y: y, W: w, H: barH}
	ctx.DrawCard(barR)
	ctx.c.FillRoundRect(float32(x), float32(y+1), 3, float32(barH-2), 1.5, colAccent)
	ctx.c.FillCircle(float32(x+13), float32(y+15), 3.5, colAccent)
	ctx.c.DrawText("编辑中 — 点画面空白处放键，拖动调位", float32(x+22), float32(y+6), float32(w-28), 18, 10.2, false, false, colText2, gdipStringAlignNear, gdipStringAlignCenter, true)

	availBtnW := w - 26
	btnW1 := availBtnW * 68 / 100
	btnW2 := availBtnW - btnW1
	ctx.DrawButton("km:done", "完成并保存", sideRect{X: x + 10, Y: y + 29, W: btnW1, H: 25}, btnPrimary, false, 11, func() {
		s.ui.KeymapSetEditing(false)
	})
	ctx.DrawButton("km:cancel", "取消", sideRect{X: x + 16 + btnW1, Y: y + 29, W: btnW2, H: 25}, btnOutline, false, 10, func() {
		s.ui.KeymapCancelEdit()
	})
	y += barH + 10

	// 5) 2×3 核心键位添加块 + 紧凑系统键条
	y = ctx.DrawSectionTitle("添加按键组件", x, y, w)
	tiles := []struct {
		typ, icon, name, desc string
		bg, fg                uint32
	}{
		{kmTypeTap, "km_tap", "点击", "跳蹲 · 按钮", colBadgeTapBg, colBadgeTapFg},
		{kmTypeDpad, "km_dpad", "摇杆", "WASD 移动", colBadgeDpadBg, colBadgeDpadFg},
		{kmTypeAim, "km_aim", "准星视角", "吃鸡锁鼠", colBadgeAimBg, colBadgeAimFg},
		{kmTypeFire, "km_fire", "左键开火", "吃鸡射击", colBadgeFireBg, colBadgeFireFg},
		{kmTypeSkill, "km_skill", "智能施法", "王者指向", colBadgeSkillBg, colBadgeSkillFg},
		{kmTypeSwipe, "km_swipe", "滑动", "定向拖动", colBadgeSwipeBg, colBadgeSwipeFg},
	}
	tileGap := int32(6)
	tw := (w - tileGap) / 2
	th := int32(42)
	for i, t := range tiles {
		col := int32(i % 2)
		row := int32(i / 2)
		tx := x + col*(tw+tileGap)
		ty := y + row*(th+tileGap)
		tr := sideRect{X: tx, Y: ty, W: tw, H: th}
		tid := "km:add:" + t.typ
		bg := colSurface
		bdr := colLine
		if ctx.isHover(tid) {
			bg = colSurfaceHi
			bdr = colAccent
		}
		ctx.c.FillRoundRect(float32(tr.X), float32(tr.Y), float32(tr.W), float32(tr.H), 9, bg)
		ctx.c.StrokeRoundRect(float32(tr.X)+0.5, float32(tr.Y)+0.5, float32(tr.W)-1, float32(tr.H)-1, 9, 1, bdr, false)
		ctx.c.FillRoundRect(float32(tr.X+7), float32(tr.Y+8), 26, 26, 7, t.bg)
		drawRailIcon(ctx.c, t.icon, float32(tr.X+20), float32(tr.Y+21), 14, t.fg)
		ctx.c.DrawText(t.name, float32(tr.X+39), float32(tr.Y+7), float32(tw-44), 15, 11, true, false, colText1, gdipStringAlignNear, gdipStringAlignCenter, true)
		ctx.c.DrawText(t.desc, float32(tr.X+39), float32(tr.Y+22), float32(tw-44), 13, 9.5, false, false, colText3, gdipStringAlignNear, gdipStringAlignCenter, true)
		typ := t.typ
		ctx.addHit(sideHit{ID: tid, Rect: tr, Hand: true, OnClick: func() {
			s.ui.KeymapAddEntry(typ)
		}})
	}
	y += th*3 + tileGap*2 + 6

	// 紧凑系统键添加条
	sysR := sideRect{X: x, Y: y, W: w, H: 28}
	ctx.DrawButton("km:add:android", "+ 添加 Android 系统键（返回 / 主页 / 音量）", sysR, btnOutline, false, 10, func() {
		s.ui.KeymapAddEntry(kmTypeAndroid)
	})
	y += 34

	// 6) 选中条目属性区
	if sel := s.kmSelectedEntry(); sel != nil {
		y = s.paintKeymapProps(ctx, sel, x, y, w)
	}

	// 7) 已有键位清单
	prof := s.kmCurrentProfile()
	count := 0
	if prof != nil {
		count = len(prof.Entries)
	}
	y += 4
	y = ctx.DrawSectionTitle(fmt.Sprintf("已配置键位 · %d", count), x, y, w)
	if prof == nil || len(prof.Entries) == 0 {
		ctx.DrawCard(sideRect{X: x, Y: y, W: w, H: 36})
		ctx.c.DrawText("暂无键位，点上方组件或直接点击画面添加", float32(x+6), float32(y), float32(w-12), 36, 10, false, false, colText3, gdipStringAlignCenter, gdipStringAlignCenter, true)
		y += 42
	} else {
		y = s.paintKeymapList(ctx, prof, x, y, w)
	}
	return y + 6
}

func (s *NativeSidebar) paintKeymapList(ctx *sideCtx, prof *KeymapProfile, x, y, w int32) int32 {
	const rowH = int32(34)
	totalH := int32(len(prof.Entries)) * rowH
	ctx.DrawCard(sideRect{X: x, Y: y, W: w, H: totalH})

	for i := range prof.Entries {
		en := prof.Entries[i]
		ry := y + int32(i)*rowH
		if i > 0 {
			ctx.c.DrawLine(float32(x+1), float32(ry), float32(x+w-1), float32(ry), 1, colLine)
		}
		sel := en.ID == s.kmPayload.SelID
		itemID := "km:item:" + en.ID
		if sel || ctx.isHover(itemID) {
			ctx.c.FillRect(float32(x+1), float32(ry+1), float32(w-2), float32(rowH-2), colSurfaceHi)
		}
		if sel {
			ctx.c.FillRoundRect(float32(x+1), float32(ry+6), 2.5, float32(rowH-12), 1.5, colAccent)
		}

		bg, fg := kmBadgeColors(en.Type)
		lbl := kmTypeLabel(en.Type)
		badgeW := int32(34)
		ctx.c.FillRoundRect(float32(x+9), float32(ry+9), float32(badgeW), 16, 8, bg)
		ctx.c.DrawText(lbl, float32(x+9), float32(ry+9), float32(badgeW), 16, 9, true, false, fg, gdipStringAlignCenter, gdipStringAlignCenter, true)

		kx := x + 9 + badgeW + 6
		ky := ry + 7
		maxKX := x + w - 28
		switch en.Type {
		case kmTypeDpad:
			for slot := 0; slot < 4; slot++ {
				k := ""
				if slot < len(en.Keys) && en.Keys[slot] != "" {
					k = keyDisplayName(en.Keys[slot])
				}
				kw := ctx.DrawKeycap(k, k == "", kx, ky)
				kx += kw + 3
				if kx >= maxKX {
					break
				}
			}
		case kmTypeFire:
			ctx.DrawKeycap("左键", false, kx, ky)
		default:
			k := ""
			if len(en.Keys) > 0 && en.Keys[0] != "" {
				k = keyDisplayName(en.Keys[0])
			}
			kw := ctx.DrawKeycap(k, k == "", kx, ky)
			kx += kw + 4
			if en.Type == kmTypeAndroid && kx < maxKX {
				ctx.c.DrawText("→ "+kmAndroidActionLabel(en.Android), float32(kx), float32(ry), float32(maxKX-kx), float32(rowH), 10, false, false, colText2, gdipStringAlignNear, gdipStringAlignCenter, true)
			} else if en.Type == kmTypeAim && kx < maxKX {
				ctx.c.DrawText(fmt.Sprintf("灵敏度 %.1fx", kmEffectiveSens(en.Sens)), float32(kx), float32(ry), float32(maxKX-kx), float32(rowH), 9.5, false, false, colText3, gdipStringAlignNear, gdipStringAlignCenter, true)
			}
		}

		id := en.ID
		ctx.addHit(sideHit{ID: itemID, Rect: sideRect{X: x, Y: ry, W: w - 26, H: rowH}, Hand: true, OnClick: func() {
			s.ui.KeymapSelect(id)
		}})

		delR := sideRect{X: x + w - 24, Y: ry + 6, W: 20, H: 22}
		delID := "km:delitem:" + id
		delFg := colText3
		if ctx.isHover(delID) {
			ctx.c.FillRoundRect(float32(delR.X), float32(delR.Y), float32(delR.W), float32(delR.H), 4, colErrTint)
			delFg = colErr
		}
		ctx.c.DrawText("×", float32(delR.X), float32(delR.Y), float32(delR.W), float32(delR.H), 12, true, false, delFg, gdipStringAlignCenter, gdipStringAlignCenter, true)
		ctx.addHit(sideHit{ID: delID, Rect: delR, Tooltip: "删除", Hand: true, OnClick: func() {
			s.ui.KeymapDeleteEntry(id)
		}})
	}
	return y + totalH + 7
}

func kmEffectiveSens(v float64) float64 {
	if v <= 0 {
		return 1.0
	}
	return v
}

func (s *NativeSidebar) paintKeymapProps(ctx *sideCtx, en *KeymapEntry, x, y, w int32) int32 {
	y = ctx.DrawSectionTitle("属性 · "+kmTypeLabel(en.Type), x, y, w)

	// 估算卡片高度
	cardH := int32(110)
	switch en.Type {
	case kmTypeDpad:
		cardH = 192
	case kmTypeTap:
		cardH = 166
	case kmTypeAim:
		cardH = 168
	case kmTypeFire:
		cardH = 88
	case kmTypeSkill:
		cardH = 212
	case kmTypeSwipe:
		cardH = 148
	case kmTypeAndroid:
		cardH = 140
	}
	ctx.DrawCard(sideRect{X: x, Y: y, W: w, H: cardH})

	ix := x + 10
	iw := w - 20
	iy := y + 9
	entryID := en.ID

	// 1) 按键绑定区（fire 无需键盘按键）
	if en.Type == kmTypeFire {
		ctx.c.DrawText("视角锁定时，点击鼠标左键将自动触发此处", float32(ix), float32(iy), float32(iw), 32, 10.5, false, false, colText2, gdipStringAlignNear, gdipStringAlignCenter, false)
		iy += 36
	} else {
		if en.Type == kmTypeDpad {
			ctx.c.DrawText("方向键绑定（点槽位后按键）", float32(ix), float32(iy), float32(iw), 14, 10, false, false, colText3, gdipStringAlignNear, gdipStringAlignCenter, true)
			iy += 18
			dirs := [4]string{"上", "左", "下", "右"}
			gap := int32(5)
			sw := (iw - gap*3) / 4
			sh := int32(44)
			for i := 0; i < 4; i++ {
				sx := ix + int32(i)*(sw+gap)
				sr := sideRect{X: sx, Y: iy, W: sw, H: sh}
				sid := fmt.Sprintf("km:slot:%d", i)
				capturing := s.kmCapturing && s.kmCaptureSlot == i
				bdr := colLineHi
				bg := uint32(0)
				if capturing {
					bdr = colAccent
					bg = colAccentTint
				} else if ctx.isHover(sid) {
					bdr = colAccent
					bg = colSurfaceHi
				}
				if bg != 0 {
					ctx.c.FillRoundRect(float32(sr.X), float32(sr.Y), float32(sr.W), float32(sr.H), 8, bg)
				}
				ctx.c.StrokeRoundRect(float32(sr.X)+0.5, float32(sr.Y)+0.5, float32(sr.W)-1, float32(sr.H)-1, 8, 1, bdr, !capturing)
				k := ""
				if i < len(en.Keys) && en.Keys[i] != "" {
					k = keyDisplayName(en.Keys[i])
				}
				kw := int32(24)
				if len(k) > 2 {
					kw = sw - 6
				}
				kx := sr.X + (sr.W-kw)/2
				ctx.DrawKeycap(k, k == "", kx, sr.Y+6)
				ctx.c.DrawText(dirs[i], float32(sr.X), float32(sr.Y+29), float32(sr.W), 12, 9, false, false, colText3, gdipStringAlignCenter, gdipStringAlignCenter, true)
				slotIdx := i
				ctx.addHit(sideHit{ID: sid, Rect: sr, Hand: true, OnClick: func() {
					s.kmCapturing = true
					s.kmCaptureSlot = slotIdx
					procSetFocus.Call(uintptr(s.hwnd))
					s.Invalidate()
				}})
			}
			iy += sh + 8
		} else {
			lbl := "绑定按键"
			if en.Type == kmTypeAim {
				lbl = "锁定/解锁视角热键"
			}
			ctx.c.DrawText(lbl, float32(ix), float32(iy), float32(iw), 14, 10, false, false, colText3, gdipStringAlignNear, gdipStringAlignCenter, true)
			iy += 18
		}

		// 捕获框
		capR := sideRect{X: ix, Y: iy, W: iw, H: 28}
		capturing := s.kmCapturing
		curKey := ""
		if en.Type != kmTypeDpad && len(en.Keys) > 0 && en.Keys[0] != "" {
			curKey = keyDisplayName(en.Keys[0])
		}
		bdr := colLineHi
		fg := colText3
		txt := "点击后按键盘任意键绑定"
		dashed := true
		if capturing {
			bdr = colAccent
			fg = colAccent
			txt = "等待按键…（Esc 取消）"
			dashed = false
		} else if curKey != "" {
			bdr = colAccent
			fg = colAccent
			txt = curKey
			dashed = false
		} else if ctx.isHover("km:capture") {
			bdr = colAccent
		}
		ctx.c.FillRoundRect(float32(capR.X), float32(capR.Y), float32(capR.W), float32(capR.H), 8, colBgPanel)
		ctx.c.StrokeRoundRect(float32(capR.X)+0.5, float32(capR.Y)+0.5, float32(capR.W)-1, float32(capR.H)-1, 8, 1, bdr, dashed)
		ctx.c.DrawText(txt, float32(capR.X+6), float32(capR.Y), float32(capR.W-12), float32(capR.H), 11, false, true, fg, gdipStringAlignCenter, gdipStringAlignCenter, true)
		ctx.addHit(sideHit{ID: "km:capture", Rect: capR, Hand: true, OnClick: func() {
			if en.Type != kmTypeDpad {
				s.kmCaptureSlot = -1
			}
			s.kmCapturing = true
			procSetFocus.Call(uintptr(s.hwnd))
			s.Invalidate()
		}})
		iy += 33

		// 鼠标键快绑胶囊（吃鸡右键开镜/侧键切枪/中键切视角 1 键直绑）
		if en.Type == kmTypeTap || en.Type == kmTypeAim || en.Type == kmTypeSkill {
			mKeys := []struct{ code, label string }{
				{kmMouseRight, "右键"},
				{kmMouseMiddle, "中键"},
				{kmMouseX1, "侧键1"},
				{kmMouseX2, "侧键2"},
			}
			const mgap = int32(4)
			mw := (iw - mgap*3) / 4
			for i, mk := range mKeys {
				mr := sideRect{X: ix + int32(i)*(mw+mgap), Y: iy, W: mw, H: 22}
				mid := "km:mbind:" + mk.code
				active := len(en.Keys) > 0 && en.Keys[0] == mk.code
				mbg := colSurface
				mbdr := colLine
				mfg := colText2
				if active {
					mbg = colAccentTint
					mbdr = colAccent
					mfg = colAccent
				} else if ctx.isHover(mid) {
					mbg = colSurfaceHi
					mbdr = colAccent
				}
				ctx.c.FillRoundRect(float32(mr.X), float32(mr.Y), float32(mr.W), float32(mr.H), 6, mbg)
				ctx.c.StrokeRoundRect(float32(mr.X)+0.5, float32(mr.Y)+0.5, float32(mr.W)-1, float32(mr.H)-1, 6, 1, mbdr, false)
				ctx.c.DrawText(mk.label, float32(mr.X), float32(mr.Y), float32(mr.W), float32(mr.H), 9.5, active, false, mfg, gdipStringAlignCenter, gdipStringAlignCenter, true)
				code := mk.code
				ctx.addHit(sideHit{ID: mid, Rect: mr, Hand: true, OnClick: func() {
					s.kmCapturing = false
					s.kmCaptureSlot = -1
					s.ui.KeymapBindCode(code, -1)
				}})
			}
			iy += 28
		}
	}

	// 2) 类型专属参数行
	const propRowH = int32(32)
	const rcW = int32(124)
	switch en.Type {
	case kmTypeTap:
		ctx.c.DrawText("触发方式", float32(ix), float32(iy), float32(iw-rcW-6), float32(propRowH), 10.5, false, false, colText3, gdipStringAlignNear, gdipStringAlignCenter, true)
		mode := en.TapMode
		if mode != "click" {
			mode = "hold"
		}
		ctx.DrawSegmented("km:tapmode", []segItem{
			{Value: "hold", Label: "按住"},
			{Value: "click", Label: "点按"},
		}, mode, sideRect{X: ix + iw - rcW, Y: iy + 3, W: rcW, H: 26}, func(val string) {
			s.ui.KeymapSetProp(entryID, "tapmode", val)
		})
		iy += propRowH

	case kmTypeAim:
		curSens := int(math.Round(kmEffectiveSens(en.Sens) * 100))
		ctx.c.DrawText("视角灵敏度", float32(ix), float32(iy), float32(iw-rcW-6), float32(propRowH), 10.5, false, false, colText3, gdipStringAlignNear, gdipStringAlignCenter, true)
		ctx.DrawSlider("km:slider:sens", 20, 300, curSens, sideRect{X: ix + iw - rcW, Y: iy + 5, W: rcW - 34, H: 22}, func(val int, _ bool) {
			en.Sens = float64(val) / 100.0
			s.ui.KeymapSetProp(entryID, "sens", fmt.Sprintf("%d", val))
			s.Invalidate()
		})
		ctx.c.DrawText(fmt.Sprintf("%.1fx", float64(curSens)/100.0), float32(ix+iw-32), float32(iy), 32, float32(propRowH), 10, false, true, colText2, gdipStringAlignFar, gdipStringAlignCenter, true)
		iy += propRowH

	case kmTypeSkill:
		ctx.c.DrawText("施法方式", float32(ix), float32(iy), float32(iw-rcW-6), float32(propRowH), 10.5, false, false, colText3, gdipStringAlignNear, gdipStringAlignCenter, true)
		sm := en.SkillMode
		if sm != "instant" {
			sm = "aim"
		}
		ctx.DrawSegmented("km:skillmode", []segItem{
			{Value: "aim", Label: "指向松开"},
			{Value: "instant", Label: "瞬发"},
		}, sm, sideRect{X: ix + iw - rcW, Y: iy + 3, W: rcW, H: 26}, func(val string) {
			s.ui.KeymapSetProp(entryID, "skillmode", val)
		})
		iy += propRowH

		curR := int(math.Round(en.R / 10.0))
		if curR < 30 {
			curR = 115
		}
		ctx.c.DrawText("轮盘半径", float32(ix), float32(iy), float32(iw-rcW-6), float32(propRowH), 10.5, false, false, colText3, gdipStringAlignNear, gdipStringAlignCenter, true)
		ctx.DrawSlider("km:slider:r", 30, 300, curR, sideRect{X: ix + iw - rcW, Y: iy + 5, W: rcW - 32, H: 22}, func(val int, _ bool) {
			en.R = float64(val * 10)
			s.ui.KeymapSetProp(entryID, "r", fmt.Sprintf("%d", val))
			s.Invalidate()
		})
		ctx.c.DrawText(fmt.Sprintf("%d", curR), float32(ix+iw-30), float32(iy), 30, float32(propRowH), 10, false, true, colText2, gdipStringAlignFar, gdipStringAlignCenter, true)
		iy += propRowH

	case kmTypeAndroid:
		ctx.c.DrawText("系统动作", float32(ix), float32(iy), float32(iw-rcW-6), float32(propRowH), 10.5, false, false, colText3, gdipStringAlignNear, gdipStringAlignCenter, true)
		ar := sideRect{X: ix + iw - rcW, Y: iy + 3, W: rcW, H: 26}
		s.kmAndroidAnchor = ar
		ctx.DrawDropdownTrigger("dd:km_android", kmAndroidActionLabel(en.Android), "返回", ar, s.popup != nil && s.popup.IsOpen("km_android"), false, false, func() {
			if s.popup.IsOpen("km_android") {
				s.popup.Hide()
				return
			}
			s.popup.Show("km_android", s.clientToScreenRect(s.kmAndroidAnchor), sideAndroidActionOptions, en.Android, func(opt sideOption) {
				s.ui.KeymapSetProp(entryID, "android", opt.Value)
			}, func() { s.Invalidate() })
		})
		iy += propRowH

	case kmTypeDpad:
		curR := int(math.Round(en.R / 10.0))
		if curR < 30 {
			curR = 115
		}
		ctx.c.DrawText("摇杆半径", float32(ix), float32(iy), float32(iw-rcW-6), float32(propRowH), 10.5, false, false, colText3, gdipStringAlignNear, gdipStringAlignCenter, true)
		ctx.DrawSlider("km:slider:r", 30, 300, curR, sideRect{X: ix + iw - rcW, Y: iy + 5, W: rcW - 32, H: 22}, func(val int, _ bool) {
			en.R = float64(val * 10)
			s.ui.KeymapSetProp(entryID, "r", fmt.Sprintf("%d", val))
			s.Invalidate()
		})
		ctx.c.DrawText(fmt.Sprintf("%d", curR), float32(ix+iw-30), float32(iy), 30, float32(propRowH), 10, false, true, colText2, gdipStringAlignFar, gdipStringAlignCenter, true)
		iy += propRowH
	}

	// 3) 通用横排行：按键大小（60% ~ 300%）
	sc := en.Scale
	if sc <= 0 {
		sc = 1
	}
	curSize := int(math.Round(sc * 100))
	ctx.c.DrawText("按键大小", float32(ix), float32(iy), float32(iw-rcW-6), float32(propRowH), 10.5, false, false, colText3, gdipStringAlignNear, gdipStringAlignCenter, true)
	ctx.DrawSlider("km:slider:size", 60, 300, curSize, sideRect{X: ix + iw - rcW, Y: iy + 5, W: rcW - 34, H: 22}, func(val int, _ bool) {
		en.Scale = float64(val) / 100.0
		s.ui.KeymapSetProp(entryID, "size", fmt.Sprintf("%d", val))
		s.Invalidate()
	})
	ctx.c.DrawText(fmt.Sprintf("%d%%", curSize), float32(ix+iw-32), float32(iy), 32, float32(propRowH), 10, false, true, colText2, gdipStringAlignFar, gdipStringAlignCenter, true)
	iy += propRowH

	if en.Type == kmTypeSwipe {
		ctx.c.DrawText("按下停在起点，松开滑向终点；拖动两个手柄调轨迹", float32(ix), float32(iy+2), float32(iw), 24, 9.5, false, false, colText3, gdipStringAlignNear, gdipStringAlignNear, false)
	} else if en.Type == kmTypeSkill {
		ctx.c.DrawText("按住期间移动鼠标瞄准方向，点鼠标右键取消施法", float32(ix), float32(iy+2), float32(iw), 20, 9.5, false, false, colText3, gdipStringAlignNear, gdipStringAlignNear, true)
	}

	return y + cardH + 6
}

func kmBadgeColors(typ string) (bg, fg uint32) {
	switch typ {
	case kmTypeTap:
		return colBadgeTapBg, colBadgeTapFg
	case kmTypeDpad:
		return colBadgeDpadBg, colBadgeDpadFg
	case kmTypeAim:
		return colBadgeAimBg, colBadgeAimFg
	case kmTypeFire:
		return colBadgeFireBg, colBadgeFireFg
	case kmTypeSkill:
		return colBadgeSkillBg, colBadgeSkillFg
	case kmTypeSwipe:
		return colBadgeSwipeBg, colBadgeSwipeFg
	case kmTypeAndroid:
		return colBadgeAndroidBg, colBadgeAndroidFg
	default:
		return colSurfaceHi, colText2
	}
}
