//go:build windows

package main

import (
	"fmt"
	"strings"
	"time"
)

// sideui_panels.go — 展开面板公共外壳 + 前 7 个面板的 1:1 原生绘制与交互。
// 严格对齐 ui/side_body.html + ui/side.css + ui/side.js + ui/side_api.js：
// 清晰度、IP 定位、接收短信、添加联系人、文件上传、批量控制、音视频推流。

func (s *NativeSidebar) wireEditCallbacks() {
	if s.edIP != nil {
		s.edIP.onEnter = func() { s.submitIPLoc() }
	}
	if s.edLang != nil {
		s.edLang.onFocus = func(focused bool) {
			if focused {
				s.edLang.SetText("")
				s.openLangDropdown("")
			} else {
				if s.popup == nil || !s.popup.IsOpen("ip_lang") {
					s.edLang.SetText(findSideLangLabel(s.ipLangVal))
				}
			}
		}
		s.edLang.onChange = func(text string) {
			if s.edLang.focused {
				s.openLangDropdown(text)
			}
		}
		s.edLang.onEsc = func() {
			if s.popup != nil && s.popup.IsOpen("ip_lang") {
				s.popup.Hide()
			}
			s.edLang.SetText(findSideLangLabel(s.ipLangVal))
			if s.ui.hSdlArea != 0 {
				procSetFocus.Call(uintptr(s.ui.hSdlArea))
			}
		}
	}
	if s.edContactPh != nil {
		s.edContactPh.onEnter = func() { s.submitContact() }
	}
	if s.edUploadDir != nil {
		s.edUploadDir.onChange = func(text string) {
			norm, errMsg := validateUploadDirInput(text)
			s.uploadDirErr = errMsg
			if errMsg == "" {
				setUploadTargetDir(s.ui.app, norm)
			}
			s.Invalidate()
		}
	}
	if s.edKmRename != nil {
		s.edKmRename.onEnter = func() { s.kmCommitRename(true) }
		s.edKmRename.onEsc = func() { s.kmCommitRename(false) }
		s.edKmRename.onFocus = func(focused bool) {
			if !focused && s.kmRenaming {
				s.kmCommitRename(true)
			}
		}
	}
}

func (s *NativeSidebar) tabTitle(tab string) string {
	switch tab {
	case "clarity":
		return "清晰度"
	case "iploc":
		return "IP 定位"
	case "sms":
		return "接收短信"
	case "contact":
		return "添加联系人"
	case "upload":
		return "文件上传"
	case "ctrl":
		return "批量控制"
	case "cam":
		return "音视频推流"
	case "keymap":
		return "键盘映射"
	default:
		return ""
	}
}

// paintActivePanel 绘制右侧面板区域（严格对齐 .panel-head + 圆角卡片 .conn-bar + .content）。
func (s *NativeSidebar) paintActivePanel(c *gdipCanvas, area sideRect) {
	c.FillRect(float32(area.X), float32(area.Y), float32(area.W), float32(area.H), colBgPanel)

	// 1) 顶部标题栏 (.panel-head: padding:10px 12px 6px, 无下分割线, 关闭按钮 hover 浅红底红 ×)
	headerCtx := &sideCtx{c: c, hoverID: s.hoverID, pressID: s.pressID, hits: &s.hits, clip: area}
	c.DrawText(s.tabTitle(s.activeTab), float32(area.X+12), float32(area.Y+6), float32(area.W-46), float32(sidePanelHeaderH-8), 12.5, true, false, colText1, gdipStringAlignNear, gdipStringAlignCenter, true)
	closeRect := sideRect{X: area.X + area.W - 38, Y: area.Y + 6, W: 26, H: 26}
	closeFg := colText3
	if headerCtx.isHover("panel:close") {
		c.FillRoundRect(float32(closeRect.X), float32(closeRect.Y), float32(closeRect.W), float32(closeRect.H), 8, colErrTint)
		closeFg = colErr
	}
	drawRailIcon(c, "close", float32(closeRect.X+13), float32(closeRect.Y+13), 12, closeFg)
	headerCtx.addHit(sideHit{ID: "panel:close", Rect: closeRect, Tooltip: "收起面板", Hand: true, OnClick: func() { s.collapsePanel() }})

	// 2) 设备连接条 (.conn-bar: margin:0 12px 8px; padding:7px 10px; surface + 1px line + radius 8px)
	s.mu.Lock()
	st := s.state
	s.mu.Unlock()

	connRect := sideRect{
		X: area.X + 12,
		Y: area.Y + sidePanelHeaderH,
		W: area.W - 24,
		H: sideConnBarH,
	}
	c.FillRoundRect(float32(connRect.X), float32(connRect.Y), float32(connRect.W), float32(connRect.H), 8, colSurface)
	c.StrokeRoundRect(float32(connRect.X)+0.5, float32(connRect.Y)+0.5, float32(connRect.W)-1, float32(connRect.H)-1, 8, 1, colLine, false)

	connected := st.ConnState == ""
	dotCX := float32(connRect.X + 14)
	dotCY := float32(connRect.Y) + float32(connRect.H)/2
	if connected {
		// .conn-bar.connected .dot: box-shadow: 0 0 0 3px rgba(46,170,74,.14)
		c.FillCircle(dotCX, dotCY, 6.5, 0x242EAA4A)
		c.FillCircle(dotCX, dotCY, 3.5, colOk)
	} else {
		c.FillCircle(dotCX, dotCY, 3.5, colText3)
	}

	addrTxt := st.DeviceAddr
	if addrTxt == "" {
		addrTxt = "--"
	}
	stateTxt := ""
	if st.ConnState != "" && st.ConnState != "idle" {
		stateTxt = st.ConnState
	}
	stateW := float32(0)
	if stateTxt != "" {
		mw, _ := c.MeasureText(stateTxt, 90, 10, false, false, true)
		stateW = mw + 8
		stateCol := colText3
		if connected {
			stateCol = colOk
		}
		c.DrawText(stateTxt, float32(connRect.X+connRect.W)-stateW-8, float32(connRect.Y), stateW, float32(connRect.H), 10, false, false, stateCol, gdipStringAlignFar, gdipStringAlignCenter, true)
	}
	addrW := float32(connRect.W-34) - stateW
	if addrW < 20 {
		addrW = 20
	}
	c.DrawText(addrTxt, float32(connRect.X+25), float32(connRect.Y), addrW, float32(connRect.H), 11.5, true, true, colText1, gdipStringAlignNear, gdipStringAlignCenter, true)

	// 3) 可滚动内容主体 (.content: padding:0 12px 12px)
	bodyY := connRect.Y + connRect.H + 8
	body := sideRect{
		X: area.X,
		Y: bodyY,
		W: area.W,
		H: area.H - (bodyY - area.Y),
	}
	if body.H <= 0 {
		s.hideAllEdits()
		return
	}

	c.SetClip(body.X, body.Y, body.W, body.H)
	ctx := &sideCtx{c: c, hoverID: s.hoverID, pressID: s.pressID, hits: &s.hits, clip: body}

	usedEdits := map[*sideEdit]bool{}
	placeEdit := func(ed *sideEdit, r sideRect) {
		if ed == nil {
			return
		}
		usedEdits[ed] = true
		ed.Place(r, body)
		if !ed.focused && ed.Text() == "" && ed.placeholder != "" {
			vAlign := gdipStringAlignCenter
			ty := float32(r.Y)
			th := float32(r.H)
			if ed.multiline {
				vAlign = gdipStringAlignNear
				ty = float32(r.Y + 6)
				th = float32(r.H - 10)
			}
			c.DrawText(ed.placeholder, float32(r.X+9), ty, float32(r.W-18), th, 11.5, false, false, colText3, gdipStringAlignNear, vAlign, !ed.multiline)
		}
		// 经 ctx.addHit 按 body 视口裁剪：滚出可见区时自动丢弃，不拦截标题栏/底栏点击
		targetEd := ed
		targetR := r
		targetClip := body
		ctx.addHit(sideHit{
			ID:   fmt.Sprintf("edit:%d", ed.id),
			Rect: targetR,
			OnClick: func() {
				targetEd.focused = true
				targetEd.Place(targetR, targetClip)
				targetEd.Focus()
			},
		})
	}

	const padX = int32(12)
	cx := body.X + padX
	cw := body.W - padX*2
	startY := body.Y + 4 - s.panelScrollY
	endY := startY

	switch s.activeTab {
	case "clarity":
		endY = s.paintPanelClarity(ctx, st, cx, startY, cw)
	case "iploc":
		endY = s.paintPanelIPLoc(ctx, cx, startY, cw, placeEdit)
	case "sms":
		endY = s.paintPanelSMS(ctx, cx, startY, cw, placeEdit)
	case "contact":
		endY = s.paintPanelContact(ctx, cx, startY, cw, placeEdit)
	case "upload":
		endY = s.paintPanelUpload(ctx, cx, startY, cw, placeEdit)
	case "ctrl":
		endY = s.paintPanelCtrl(ctx, st, cx, startY, cw)
	case "cam":
		endY = s.paintPanelCam(ctx, st, cx, startY, cw)
	case "keymap":
		endY = s.paintPanelKeymap(ctx, st, cx, startY, cw, placeEdit)
	}

	for _, ed := range s.allEdits {
		if !usedEdits[ed] {
			ed.Hide()
		}
	}

	s.panelContentH = (endY - startY) + 16
	if maxS := s.panelContentH - body.H; maxS > 0 && s.panelScrollY > maxS {
		s.panelScrollY = maxS
	}
	c.ResetClip()

	ctx.DrawScrollbar(body, s.panelContentH, s.panelScrollY)
}

// ─── 面板 1：清晰度（严格对齐 #tab-clarity：1=高清 2=标清 3=流畅 4=原画）────────

func (s *NativeSidebar) paintPanelClarity(ctx *sideCtx, st appState, x, y, w int32) int32 {
	y = ctx.DrawSectionTitle("画质", x, y, w)
	items := []segItem{
		{Value: "1", Label: "高清"},
		{Value: "2", Label: "标清"},
		{Value: "3", Label: "流畅"},
		{Value: "4", Label: "原画"},
	}
	cur := fmt.Sprintf("%d", st.Clarity)
	ctx.DrawOptGrid("clarity", items, cur, sideRect{X: x, Y: y, W: w, H: 28}, func(val string) {
		var lv int
		fmt.Sscanf(val, "%d", &lv)
		if lv >= 1 && lv <= 4 {
			s.ui.app.SetClarity(lv)
			s.ui.syncStateToPanel()
		}
	})
	y += 28 + 9
	ctx.c.DrawText("清晰度即时生效;高画质对带宽要求更高,批量投屏建议标清。", float32(x), float32(y), float32(w), 36, 10, false, false, colText3, gdipStringAlignNear, gdipStringAlignNear, false)
	return y + 36
}

// ─── 面板 2：IP 定位（严格对齐 #tab-iploc：横排先语言后定位 IP）───────────────

func (s *NativeSidebar) paintPanelIPLoc(ctx *sideCtx, x, y, w int32, placeEdit func(*sideEdit, sideRect)) int32 {
	y = ctx.DrawSectionTitle("IP 定位", x, y, w)

	// 行 1：语言（横排 + 底分割线）
	langR := ctx.DrawFieldRowLabel("语言", x, y, w, 36, true)
	s.ipLangAnchor = langR
	ctx.DrawEditFrame(langR, (s.edLang != nil && s.edLang.focused) || (s.popup != nil && s.popup.IsOpen("ip_lang")))
	placeEdit(s.edLang, langR)
	y += 36

	// 行 2：定位 IP（横排 + 底分割线）
	ipR := ctx.DrawFieldRowLabel("定位 IP", x, y, w, 36, true)
	ctx.DrawEditFrame(ipR, s.edIP != nil && s.edIP.focused)
	placeEdit(s.edIP, ipR)
	y += 36 + 6

	// 按钮：设置
	btnLabel := "设置"
	if s.ipBusy {
		btnLabel = "设置中..."
	}
	ctx.DrawButton("iploc:submit", btnLabel, sideRect{X: x, Y: y, W: w, H: 28}, btnPrimary, s.ipBusy, 11.5, func() {
		s.submitIPLoc()
	})
	y += 32

	y = ctx.DrawStatusMsg(s.ipStatusText, s.ipStatusKind, x, y, w)

	if s.ipLastSummary != "" {
		valR := ctx.DrawFieldRowLabel("上次设置", x, y, w, 36, false)
		ctx.c.FillRoundRect(float32(valR.X), float32(valR.Y), float32(valR.W), float32(valR.H), 8, colSurface)
		ctx.c.DrawText(s.ipLastSummary, float32(valR.X+8), float32(valR.Y), float32(valR.W-16), float32(valR.H), 11, false, true, colText2, gdipStringAlignNear, gdipStringAlignCenter, true)
		y += 36
	}
	return y
}

func (s *NativeSidebar) openLangDropdown(query string) {
	if s.popup == nil {
		return
	}
	matched := filterSideLangs(query)
	opts := make([]sideOption, 0, len(matched))
	for _, l := range matched {
		opts = append(opts, sideOption{Value: l.Code, Label: l.Label()})
	}
	anchor := s.clientToScreenRect(s.ipLangAnchor)
	if s.popup.IsOpen("ip_lang") {
		s.popup.UpdateOptions(anchor, opts, s.ipLangVal)
		return
	}
	s.popup.Show("ip_lang", anchor, opts, s.ipLangVal, func(opt sideOption) {
		s.ipLangVal = opt.Value
		if s.edLang != nil {
			s.edLang.SetText(findSideLangLabel(opt.Value))
		}
		if s.ui.hSdlArea != 0 {
			procSetFocus.Call(uintptr(s.ui.hSdlArea))
		}
		s.Invalidate()
	}, func() {
		if s.edLang != nil && !s.edLang.focused {
			s.edLang.SetText(findSideLangLabel(s.ipLangVal))
		}
		s.Invalidate()
	})
}

func (s *NativeSidebar) submitIPLoc() {
	if s.ipBusy {
		return
	}
	ip := ""
	if s.edIP != nil {
		ip = strings.TrimSpace(s.edIP.Text())
	}
	lang := s.ipLangVal
	if ip != "" && !isValidIPv4(ip) {
		s.ipStatusText = "IP 格式不正确"
		s.ipStatusKind = -1
		s.Invalidate()
		return
	}
	if ip == "" && lang == "" {
		s.ipStatusText = "请输入 IP 或选择语言"
		s.ipStatusKind = -1
		s.Invalidate()
		return
	}
	s.ipBusy = true
	s.ipStatusText = "设置中..."
	s.ipStatusKind = 0
	s.Invalidate()
	go s.ui.SetIPLocation(ip, lang)
}

// ─── 面板 3：接收短信（严格对齐 #tab-sms）────────────────────────────────────

func (s *NativeSidebar) paintPanelSMS(ctx *sideCtx, x, y, w int32, placeEdit func(*sideEdit, sideRect)) int32 {
	y = ctx.DrawSectionTitle("接收短信", x, y, w)

	// 行 1：号码（横排 + 底分割线）
	numR := ctx.DrawFieldRowLabel("号码", x, y, w, 36, true)
	ctx.DrawEditFrame(numR, s.edSmsNum != nil && s.edSmsNum.focused)
	placeEdit(s.edSmsNum, numR)
	y += 36 + 6

	// 行 2：短信内容（块级）
	y = ctx.DrawFieldLabel("短信内容", x, y, w)
	bodyR := sideRect{X: x, Y: y, W: w, H: 66}
	ctx.DrawEditFrame(bodyR, s.edSmsBody != nil && s.edSmsBody.focused)
	placeEdit(s.edSmsBody, bodyR)
	y += 66 + 8

	lbl := "发送短信"
	if s.smsBusy {
		lbl = "发送中..."
	}
	ctx.DrawButton("sms:submit", lbl, sideRect{X: x, Y: y, W: w, H: 28}, btnPrimary, s.smsBusy, 11.5, func() {
		s.submitSMS()
	})
	y += 32
	return ctx.DrawStatusMsg(s.smsStatusText, s.smsStatusKind, x, y, w)
}

func (s *NativeSidebar) submitSMS() {
	if s.smsBusy {
		return
	}
	num, body := "", ""
	if s.edSmsNum != nil {
		num = strings.TrimSpace(s.edSmsNum.Text())
	}
	if s.edSmsBody != nil {
		body = strings.TrimSpace(s.edSmsBody.Text())
	}
	if num == "" || body == "" {
		return
	}
	s.smsBusy = true
	s.smsStatusText = "发送中..."
	s.smsStatusKind = 0
	s.Invalidate()
	go s.ui.SendSMS(num, body)
}

// ─── 面板 4：添加联系人（严格对齐 #tab-contact）───────────────────────────────

func (s *NativeSidebar) paintPanelContact(ctx *sideCtx, x, y, w int32, placeEdit func(*sideEdit, sideRect)) int32 {
	y = ctx.DrawSectionTitle("添加联系人", x, y, w)

	nmR := ctx.DrawFieldRowLabel("姓名", x, y, w, 36, true)
	ctx.DrawEditFrame(nmR, s.edContactNm != nil && s.edContactNm.focused)
	placeEdit(s.edContactNm, nmR)
	y += 36

	phR := ctx.DrawFieldRowLabel("电话", x, y, w, 36, true)
	ctx.DrawEditFrame(phR, s.edContactPh != nil && s.edContactPh.focused)
	placeEdit(s.edContactPh, phR)
	y += 36 + 6

	lbl := "添加"
	if s.contactBusy {
		lbl = "添加中..."
	}
	ctx.DrawButton("contact:submit", lbl, sideRect{X: x, Y: y, W: w, H: 28}, btnPrimary, s.contactBusy, 11.5, func() {
		s.submitContact()
	})
	y += 32
	return ctx.DrawStatusMsg(s.contactStatusText, s.contactStatusKind, x, y, w)
}

func (s *NativeSidebar) submitContact() {
	if s.contactBusy {
		return
	}
	name, phone := "", ""
	if s.edContactNm != nil {
		name = strings.TrimSpace(s.edContactNm.Text())
	}
	if s.edContactPh != nil {
		phone = strings.TrimSpace(s.edContactPh.Text())
	}
	if name == "" || phone == "" {
		return
	}
	s.contactBusy = true
	s.contactStatusText = "添加中..."
	s.contactStatusKind = 0
	s.Invalidate()
	go s.ui.AddContact(name, phone)
}

// ─── 面板 5：文件上传（严格对齐 #tab-upload）──────────────────────────────────

func (s *NativeSidebar) paintPanelUpload(ctx *sideCtx, x, y, w int32, placeEdit func(*sideEdit, sideRect)) int32 {
	y = ctx.DrawSectionTitle("文件上传", x, y, w)

	curDir := ""
	if s.edUploadDir != nil {
		curDir = strings.TrimSpace(s.edUploadDir.Text())
	}
	hint1 := "上传路径 /sdcard/upload，APK 自动安装"
	hint2 := "上传路径: /sdcard/upload"
	if curDir != "" {
		hint1 = "上传后移动到 " + curDir + "，APK 自动安装"
		hint2 = "上传路径: " + curDir
	}

	// 虚线拖放区（原版无大图标，简洁两行居中）
	dzR := sideRect{X: x, Y: y, W: w, H: 66}
	ctx.DrawDropzone("upload:pick", "点击选择或拖拽文件上传", hint1, dzR, func() {
		if s.edUploadDir != nil {
			norm, errMsg := validateUploadDirInput(s.edUploadDir.Text())
			s.uploadDirErr = errMsg
			if errMsg != "" {
				s.Invalidate()
				return
			}
			setUploadTargetDir(s.ui.app, norm)
		}
		apkAutoGrant.Store(s.uploadAutoGrant)
		go s.ui.UploadFile()
	})
	y += 66 + 6

	// 自动授予运行时权限复选框（已选非 .apk 文件时置灰禁用）
	agDisabled := s.upload.File != "" && !isAPKFileName(s.upload.File)
	ctx.DrawCheckbox("upload:autogrant", "安装后自动授予运行时权限（仅 .apk）", s.uploadAutoGrant, agDisabled, sideRect{X: x, Y: y, W: w, H: 22}, func() {
		s.uploadAutoGrant = !s.uploadAutoGrant
		apkAutoGrant.Store(s.uploadAutoGrant)
		s.Invalidate()
	})
	y += 22 + 4

	// 目标目录横排行（左 60px 标签 + 右 [输入框] [选择]）
	ctrlR := ctx.DrawFieldRowLabel("目标目录", x, y, w, 36, false)
	const pickBtnW = int32(42)
	const pickGap = int32(5)
	dirR := sideRect{X: ctrlR.X, Y: ctrlR.Y, W: ctrlR.W - pickBtnW - pickGap, H: ctrlR.H}
	s.uploadDirAnchor = ctrlR
	ctx.DrawEditFrame(dirR, s.edUploadDir != nil && s.edUploadDir.focused)
	placeEdit(s.edUploadDir, dirR)

	pickLabel := "选择"
	if s.uploadDirsLoad {
		pickLabel = "..."
	}
	ctx.DrawButton("dd:upload_dir", pickLabel, sideRect{X: ctrlR.X + ctrlR.W - pickBtnW, Y: ctrlR.Y + 2, W: pickBtnW, H: ctrlR.H - 4}, btnOutline, false, 10, func() {
		s.toggleUploadDirPopup()
	})
	y += 36

	// 状态文字 + 5px 细进度条（无大卡片）
	if s.uploadDirErr != "" {
		y = ctx.DrawStatusMsg(s.uploadDirErr, -1, x, y, w)
	} else if s.upload.Active {
		det := s.upload.Detail
		if det == "" {
			det = fmt.Sprintf("上传中 %d%%", s.upload.Pct)
		}
		y = ctx.DrawStatusMsg(det, 0, x, y, w)
		ctx.DrawProgressBar(s.upload.Pct, sideRect{X: x, Y: y, W: w, H: 5})
		y += 11
	} else if s.upload.Err != "" {
		y = ctx.DrawStatusMsg(s.upload.Err, -1, x, y, w)
	} else if s.upload.OK {
		y = ctx.DrawStatusMsg("上传成功", 1, x, y, w)
	}

	// 选中文件横排行（有文件名才显示）
	if s.upload.File != "" {
		fnR := ctx.DrawFieldRowLabel("选中文件", x, y, w, 34, false)
		ctx.c.FillRoundRect(float32(fnR.X), float32(fnR.Y), float32(fnR.W), float32(fnR.H), 8, colSurface)
		ctx.c.DrawText(s.upload.File, float32(fnR.X+8), float32(fnR.Y), float32(fnR.W-16), float32(fnR.H), 11, false, true, colText2, gdipStringAlignNear, gdipStringAlignCenter, true)
		y += 34
	}

	// 底部上传路径小字
	y += 4
	ctx.c.DrawText(hint2, float32(x), float32(y), float32(w), 16, 10, false, false, colText3, gdipStringAlignNear, gdipStringAlignCenter, true)
	return y + 18
}

func (s *NativeSidebar) toggleUploadDirPopup() {
	if s.popup == nil {
		return
	}
	if s.popup.IsOpen("upload_dir") {
		s.popup.Hide()
		return
	}
	opts := mergeUploadDirCandidates(s.uploadDirs)
	cur := ""
	if s.edUploadDir != nil {
		cur = s.edUploadDir.Text()
	}
	s.popup.Show("upload_dir", s.clientToScreenRect(s.uploadDirAnchor), opts, cur, func(opt sideOption) {
		if s.edUploadDir != nil {
			s.edUploadDir.SetText(opt.Value)
		}
		s.uploadDirErr = ""
		setUploadTargetDir(s.ui.app, opt.Value)
		s.Invalidate()
	}, func() { s.Invalidate() })

	if !s.uploadDirsLoad {
		s.uploadDirsLoad = true
		go func() {
			dirs := s.ui.app.listDeviceDirs()
			s.ui.EvalUploadDirs(dirs)
		}()
	}
}

// ─── 面板 6：批量控制（严格对齐 #tab-batch + updateBatch()）───────────────────

func (s *NativeSidebar) paintPanelCtrl(ctx *sideCtx, st appState, x, y, w int32) int32 {
	y = ctx.DrawSectionTitle("批量控制", x, y, w)

	hasBatch := st.PrimaryAddr != "" || st.SelfAddr != "" || st.Controlled
	if !hasBatch {
		// .empty-state: text-align:center; padding:16px 0
		ctx.c.DrawText("未设置批量控制目标", float32(x), float32(y+16), float32(w), 20, 11, true, false, colText2, gdipStringAlignCenter, gdipStringAlignCenter, true)
		return y + 52
	}

	isPrimary := (st.SelfAddr != "" && st.SelfAddr == st.PrimaryAddr) || (st.SelfAddr == "" && len(st.CtrlList) > 0)

	// .batch-status: display:flex; align-items:center; gap:10px; padding:9px 10px
	rowH := int32(46)
	dotCX := float32(x + 14)
	dotCY := float32(y) + float32(rowH)/2
	if isPrimary {
		ctx.c.FillCircle(dotCX, dotCY, 7, 0x262EAA4A)
		ctx.c.FillCircle(dotCX, dotCY, 4, colOk)
	} else {
		ctx.c.FillCircle(dotCX, dotCY, 4, colText3)
	}
	roleLabel := "被控"
	if isPrimary {
		roleLabel = "主控"
	}
	ctx.c.DrawText(roleLabel, float32(x+28), float32(y+6), float32(w-34), 17, 11.5, true, false, colText1, gdipStringAlignNear, gdipStringAlignCenter, true)
	if st.PrimaryAddr != "" {
		ctx.c.DrawText("主控: "+st.PrimaryAddr, float32(x+28), float32(y+24), float32(w-34), 15, 10, false, true, colText3, gdipStringAlignNear, gdipStringAlignCenter, true)
	}
	y += rowH

	if !isPrimary && st.SelfAddr != "" {
		y += 8
		selfAddr := st.SelfAddr
		ctx.DrawButton("ctrl:setprimary", "设为主控", sideRect{X: x, Y: y, W: w, H: 28}, btnPrimaryOutline, false, 10.5, func() {
			s.ui.app.dispatchMessage(fmt.Sprintf(`{"cmd":"set_primary","arg":%q}`, selfAddr), s.ui)
		})
		y += 34
	}
	return y
}

// ─── 面板 7：音视频推流（严格对齐 #tab-cam）───────────────────────────────────

func (s *NativeSidebar) paintPanelCam(ctx *sideCtx, st appState, x, y, w int32) int32 {
	// 1) 听筒：单行左右排（左「播放设备声音」+状态小字，右小按钮「关闭听筒/开启听筒」）
	y = ctx.DrawSectionTitle("听筒", x, y, w)

	spBtnLbl := "关闭听筒"
	spStatus := "播放中"
	spStatusCol := colOk
	if st.SpeakerOff {
		spBtnLbl = "开启听筒"
		spStatus = "已静音"
		spStatusCol = colText3
	}
	const spRowH = int32(38)
	const spBtnW = int32(66)
	ctx.c.DrawText("播放设备声音", float32(x), float32(y+3), float32(w-spBtnW-8), 16, 11.5, true, false, colText1, gdipStringAlignNear, gdipStringAlignCenter, true)
	ctx.c.DrawText(spStatus, float32(x), float32(y+20), float32(w-spBtnW-8), 14, 10, false, false, spStatusCol, gdipStringAlignNear, gdipStringAlignCenter, true)
	ctx.DrawButton("cam:speaker", spBtnLbl, sideRect{X: x + w - spBtnW, Y: y + 6, W: spBtnW, H: 26}, btnPrimary, false, 10.5, func() {
		s.ui.SetSpeakerOff(!st.SpeakerOff)
		s.ui.syncStateToPanel()
	})
	y += spRowH + 10

	// 2) 推流：横排摄像头/麦克风 + 按钮 + 底部扫码源说明
	y = ctx.DrawSectionTitle("推流", x, y, w)

	camR := ctx.DrawFieldRowLabel("摄像头", x, y, w, 36, true)
	s.camAnchor = camR
	camLbl := s.findOptionLabel(s.camOptions, s.camSelected, "不推视频")
	ctx.DrawDropdownTrigger("dd:cam", camLbl, "加载中...", camR, s.popup != nil && s.popup.IsOpen("cam"), !s.camListLoaded, false, func() {
		if s.popup.IsOpen("cam") {
			s.popup.Hide()
			return
		}
		s.popup.Show("cam", s.clientToScreenRect(s.camAnchor), s.camOptions, s.camSelected, func(opt sideOption) {
			s.camSelected = opt.Value
			s.Invalidate()
		}, func() { s.Invalidate() })
	})
	y += 36

	micR := ctx.DrawFieldRowLabel("麦克风", x, y, w, 36, true)
	s.micAnchor = micR
	micLbl := s.findOptionLabel(s.micOptions, s.micSelected, "不推音频")
	micDis := !s.micListLoaded || (len(s.micOptions) == 1 && s.micOptions[0].Disabled)
	ctx.DrawDropdownTrigger("dd:mic", micLbl, "不推音频", micR, s.popup != nil && s.popup.IsOpen("mic"), micDis, false, func() {
		if s.popup.IsOpen("mic") {
			s.popup.Hide()
			return
		}
		s.popup.Show("mic", s.clientToScreenRect(s.micAnchor), s.micOptions, s.micSelected, func(opt sideOption) {
			s.micSelected = opt.Value
			s.Invalidate()
		}, func() { s.Invalidate() })
	})
	y += 36

	// 3) 传输方式（TCP/WHIP，与 WebView2 侧 side_api.js 同款交互）：
	// WHIP 项按 st.WhipAvailable 置灰（stub 构建/未传 -cam-whip-signal 等启动参数），
	// 置灰项不可选（sideOption.Disabled 已有 mic 未找到麦克风先例）。
	transLbl := s.findOptionLabel(s.transportOptions, s.transportSelected, "TCP")
	transR := ctx.DrawFieldRowLabel("传输", x, y, w, 36, true)
	s.transportAnchor = transR
	ctx.DrawDropdownTrigger("dd:transport", transLbl, "TCP", transR, s.popup != nil && s.popup.IsOpen("transport"), false, false, func() {
		if s.popup.IsOpen("transport") {
			s.popup.Hide()
			return
		}
		s.popup.Show("transport", s.clientToScreenRect(s.transportAnchor), s.transportOptions, s.transportSelected, func(opt sideOption) {
			s.transportSelected = opt.Value
			s.Invalidate()
		}, func() { s.Invalidate() })
	})
	y += 36 + 6

	btnLabel := "开始推流"
	btnVar := btnPrimary
	statusTxt := ""
	statusKind := 0
	if st.CamRunning {
		btnLabel = "停止推流"
		btnVar = btnCamStop
		statusTxt = "推流中"
		statusKind = 1
	} else if st.CamOtherInfo != "" {
		btnLabel = "切换到此设备"
		btnVar = btnCamSwitch
		statusTxt = "正在推流到 " + st.CamOtherInfo
		statusKind = 0
	}
	busy := time.Now().Before(s.camBusyUntil)
	ctx.DrawButton("cam:toggle", btnLabel, sideRect{X: x, Y: y, W: w, H: 28}, btnVar, busy || !s.camListLoaded, 11.5, func() {
		s.toggleCameraPush(st)
	})
	y += 32
	if statusTxt != "" {
		y = ctx.DrawStatusMsg(statusTxt, statusKind, x, y, w)
	}

	// 原版底部扫码源说明
	y += 3
	hint := "将 PC 摄像头/麦克风推流到设备虚拟摄像头；选「扫码源」可把窗口画面喂给设备相机（App 扫码用）"
	_, hh := ctx.c.MeasureText(hint, float32(w), 10, false, false, false)
	if hh < 28 {
		hh = 28
	}
	ctx.c.DrawText(hint, float32(x), float32(y), float32(w), hh+4, 10, false, false, colText3, gdipStringAlignNear, gdipStringAlignNear, false)
	return y + int32(hh) + 8
}

func (s *NativeSidebar) toggleCameraPush(st appState) {
	if time.Now().Before(s.camBusyUntil) {
		return
	}
	s.camBusyUntil = time.Now().Add(500 * time.Millisecond)
	if st.CamRunning {
		go func() {
			s.ui.StopCameraPush()
			s.ui.syncStateToPanel()
		}()
		return
	}
	camName, src := splitCamDropdownValue(s.camSelected)
	micName := s.micSelected
	// 传输方式：仅 "whip" 认可为 WHIP（与 app_dispatch 归一化同口径），其余（含 tcp）
	// 恒 TLV；WHIP 未启用时选项已置灰选不上，未启用选中态也已由 SyncState 回落 TCP。
	transport := s.transportSelected
	if transport != "whip" {
		transport = ""
	}
	go func() {
		s.ui.StartCameraPush(camName, micName, src, transport)
		s.ui.syncStateToPanel()
	}()
}

func (s *NativeSidebar) findOptionLabel(opts []sideOption, val, fallback string) string {
	for _, o := range opts {
		if o.Value == val {
			return o.Label
		}
	}
	if len(opts) > 0 {
		return opts[0].Label
	}
	return fallback
}
