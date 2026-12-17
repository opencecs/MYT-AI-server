//go:build windows

package main

import (
	"strings"
	"sync"
	"syscall"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
)

// sideui_core.go — 原生 Win32/GDI+ 侧边栏核心控制器 + 52px/48px 图标轨。
// 取代 WebView2 侧边栏，实现 0 WebView2、0ms 秒开与 1:1 浅色主题还原。

const (
	sideEditIDBase = 3100
	edIDIP         = sideEditIDBase + 1
	edIDLang       = sideEditIDBase + 2
	edIDSmsNum     = sideEditIDBase + 3
	edIDSmsBody    = sideEditIDBase + 4
	edIDContactNm  = sideEditIDBase + 5
	edIDContactPh  = sideEditIDBase + 6
	edIDUploadDir  = sideEditIDBase + 7
	edIDKmRename   = sideEditIDBase + 8
	edIDKmImport   = sideEditIDBase + 9

	timerSideTooltip   = 9001
	timerSideKmStatus  = 9002
	timerSideKmDelArm  = 9003
	sideRailExpandedW  = int32(48)
	sidePanelHeaderH   = int32(36)
	sideConnBarH       = int32(30)
	sideRailBtnSize    = int32(30)
	sideRailBtnGap     = int32(3)
)

type uploadUIState struct {
	File   string
	Detail string
	Pct    int
	Active bool
	OK     bool
	Err    string
}

type NativeSidebar struct {
	ui    *WindowsUI
	hwnd  windows.HWND
	hInst uintptr

	// 双缓冲 DIB
	memDC  uintptr
	memBmp uintptr
	oldBmp uintptr
	bufW   int32
	bufH   int32

	// EDIT 共享字体与背景刷
	hEditFont  uintptr
	hEditBrush uintptr

	// 子控件与浮层
	popup   *sidePopup
	tooltip *sideTooltip

	edIP        *sideEdit
	edLang      *sideEdit
	edSmsNum    *sideEdit
	edSmsBody   *sideEdit
	edContactNm *sideEdit
	edContactPh *sideEdit
	edUploadDir *sideEdit
	edKmRename  *sideEdit
	edKmImport  *sideEdit
	allEdits    []*sideEdit

	// 交互状态
	activeTab     string // ""=收起；"clarity"|"iploc"|"sms"|"contact"|"upload"|"ctrl"|"cam"|"keymap"
	hoverID       string
	pressID       string
	dragHit       *sideHit
	tracking      bool
	hits          []sideHit
	railScrollY   int32
	railContentH  int32
	panelScrollY  int32
	panelContentH int32
	tipPendingID  string
	tipPendingTxt string
	tipPendingRc  sideRect

	// 业务状态快照
	mu    sync.Mutex
	state appState

	// IP 定位状态
	ipLangVal    string
	ipBusy       bool
	ipStatusText string
	ipStatusKind int // -1 err, 0 neutral, 1 ok
	ipLastSummary string
	ipLangAnchor sideRect

	// 短信状态
	smsBusy       bool
	smsStatusText string
	smsStatusKind int

	// 联系人状态
	contactBusy       bool
	contactStatusText string
	contactStatusKind int

	// 文件上传状态
	uploadAutoGrant bool
	uploadDirErr    string
	uploadDirs      []string
	uploadDirsLoad  bool
	uploadDirAnchor sideRect
	upload          uploadUIState

	// 音视频推流状态
	camListLoaded     bool
	micListLoaded     bool
	camOptions        []sideOption
	micOptions        []sideOption
	camSelected       string
	micSelected       string
	camBusyUntil      time.Time
	camAnchor         sideRect
	micAnchor         sideRect
	transportOptions  []sideOption // 传输方式下拉（TCP/WHIP；WHIP 项按 st.WhipAvailable 动态置灰）
	transportSelected string       // 默认 "tcp"，WHIP 可用时支持用户手动切换
	transportAnchor   sideRect

	// 键位映射状态
	kmPayload       keymapEvalPayload
	kmHints         bool
	kmOpacity       int
	kmIOOpen        bool
	kmRenaming      bool
	kmPendingRename bool
	kmDelArmed      bool
	kmStatusText    string
	kmStatusKind    int
	kmCapturing     bool
	kmCaptureSlot   int
	kmPresetAnchor  sideRect
	kmAndroidAnchor sideRect
}

// NewNativeSidebar 创建并绑定到 ui.hSidePanel；若 gdiplus.dll 不可用返回 nil（由调用方回退 WebView2）。
func NewNativeSidebar(ui *WindowsUI) *NativeSidebar {
	if ui == nil || ui.hSidePanel == 0 {
		return nil
	}
	if !acquireGdip() {
		return nil
	}
	hInst, _, _ := procGetModuleHandleW.Call(0)
	fontName, _ := syscall.UTF16PtrFromString("Microsoft YaHei UI")
	hEditFont, _, _ := procCreateFontW.Call(^uintptr(12), 0, 0, 0, 400, 0, 0, 0, 1, 0, 0, 5, 0, uintptr(unsafe.Pointer(fontName))) // -13px ClearType，与面板 11.5px 视觉一致
	hEditBrush, _, _ := procCreateSolidBrush.Call(0x00F5F5F5)                                                                     // COLORREF BGR = #f5f5f5

	s := &NativeSidebar{
		ui:              ui,
		hwnd:            ui.hSidePanel,
		hInst:           hInst,
		hEditFont:       hEditFont,
		hEditBrush:      hEditBrush,
		uploadAutoGrant: false,
		kmHints:         true,
		kmOpacity:       75,
		kmCaptureSlot:   -1,
		camOptions:      []sideOption{{Value: "", Label: "加载中...", Disabled: true}},
		micOptions:      []sideOption{{Value: "", Label: "不推音频"}},
		transportSelected: "tcp",
	}

	s.popup = newSidePopup(ui.hParent, hInst)
	s.tooltip = newSideTooltip(ui.hParent, hInst)

	// 创建所有面板需要的 Win32 EDIT 控件（初始隐藏，placeholder 严格对齐 ui/side_body.html）
	s.edIP = s.makeEdit(edIDIP, false, "例: 23.247.138.215")
	s.edLang = s.makeEdit(edIDLang, false, "搜索语言...")
	s.edSmsNum = s.makeEdit(edIDSmsNum, false, "例: 13800138000")
	s.edSmsBody = s.makeEdit(edIDSmsBody, true, "输入短信内容")
	s.edContactNm = s.makeEdit(edIDContactNm, false, "例: 张三")
	s.edContactPh = s.makeEdit(edIDContactPh, false, "例: 13800138000")
	s.edUploadDir = s.makeEdit(edIDUploadDir, false, "/sdcard/upload")
	s.edKmRename = s.makeEdit(edIDKmRename, false, "输入方案名")
	s.edKmImport = s.makeEdit(edIDKmImport, true, "粘贴键位方案 JSON 后点导入")

	s.wireEditCallbacks()

	// 允许把文件直接拖到侧边栏上传（含 UIPI 放行）
	enableFileDrop(ui.hSidePanel)

	// 初始同步一次状态
	s.SyncState(ui.app.snapshotState())
	logf("[sideui] native GDI+ sidebar initialized (0 WebView2)\n")
	return s
}

func (s *NativeSidebar) makeEdit(id int, multiline bool, placeholder string) *sideEdit {
	ed := newSideEdit(s.hwnd, s.hInst, s.hEditFont, id, multiline, placeholder)
	if ed != nil {
		s.allEdits = append(s.allEdits, ed)
	}
	return ed
}

func (s *NativeSidebar) Destroy() {
	if s == nil {
		return
	}
	procKillTimer.Call(uintptr(s.hwnd), timerSideTooltip)
	procKillTimer.Call(uintptr(s.hwnd), timerSideKmStatus)
	procKillTimer.Call(uintptr(s.hwnd), timerSideKmDelArm)
	if s.popup != nil {
		s.popup.Destroy()
		s.popup = nil
	}
	if s.tooltip != nil {
		s.tooltip.Destroy()
		s.tooltip = nil
	}
	for _, ed := range s.allEdits {
		ed.Destroy()
	}
	s.allEdits = nil
	s.freeBuf()
	if s.hEditFont != 0 {
		procDeleteObject.Call(s.hEditFont)
		s.hEditFont = 0
	}
	if s.hEditBrush != 0 {
		procDeleteObject.Call(s.hEditBrush)
		s.hEditBrush = 0
	}
	releaseGdip()
}

func (s *NativeSidebar) CloseOverlays() {
	if s == nil {
		return
	}
	if s.popup != nil {
		s.popup.Hide()
	}
	if s.tooltip != nil {
		s.tooltip.Hide()
	}
}

func (s *NativeSidebar) Invalidate() {
	if s == nil || s.hwnd == 0 {
		return
	}
	procInvalidateRect.Call(uintptr(s.hwnd), 0, 0)
}

func (s *NativeSidebar) freeBuf() {
	if s.memDC != 0 {
		procSelectObject.Call(s.memDC, s.oldBmp)
		procDeleteObject.Call(s.memBmp)
		procDeleteDC.Call(s.memDC)
		s.memDC, s.memBmp, s.oldBmp = 0, 0, 0
		s.bufW, s.bufH = 0, 0
	}
}

func (s *NativeSidebar) ensureBuf(hdc uintptr, w, h int32) bool {
	if w <= 0 || h <= 0 {
		return false
	}
	if s.memDC != 0 && s.bufW == w && s.bufH == h {
		return true
	}
	s.freeBuf()
	dc, _, _ := procCreateCompatibleDC.Call(hdc)
	if dc == 0 {
		return false
	}
	var bmi struct {
		Size          uint32
		Width, Height int32
		Planes        uint16
		BitCount      uint16
		Compression   uint32
		SizeImage     uint32
		XPels, YPels  int32
		ClrUsed       uint32
		ClrImportant  uint32
	}
	bmi.Size = uint32(unsafe.Sizeof(bmi))
	bmi.Width = w
	bmi.Height = -h
	bmi.Planes = 1
	bmi.BitCount = 32
	var bits unsafe.Pointer
	bmp, _, _ := procCreateDIBSection.Call(dc, uintptr(unsafe.Pointer(&bmi)), 0, uintptr(unsafe.Pointer(&bits)), 0, 0)
	if bmp == 0 {
		procDeleteDC.Call(dc)
		return false
	}
	old, _, _ := procSelectObject.Call(dc, bmp)
	s.memDC, s.memBmp, s.oldBmp = dc, bmp, old
	s.bufW, s.bufH = w, h
	return true
}

func (s *NativeSidebar) clientToScreenRect(r sideRect) sideRect {
	pt := struct{ X, Y int32 }{r.X, r.Y}
	procClientToScreen.Call(uintptr(s.hwnd), uintptr(unsafe.Pointer(&pt)))
	return sideRect{X: pt.X, Y: pt.Y, W: r.W, H: r.H}
}

// ─── 状态同步入口（全部在 UI 线程调用）────────────────────────────────────────

func (s *NativeSidebar) SyncState(st appState) {
	if s == nil {
		return
	}
	s.mu.Lock()
	prevUploadDir := s.state.UploadDir
	s.state = st
	s.mu.Unlock()

	// 上传目录从 App 持久化回填（避免覆盖用户正在打字的值）
	if st.UploadDir != prevUploadDir && s.edUploadDir != nil && !s.edUploadDir.focused {
		s.edUploadDir.SetText(st.UploadDir)
	}
	// 推流源回显（面板首次打开或状态变化时同步下拉选项）
	if st.CamSource != "" && s.camListLoaded {
		s.echoCamSource(st.CamSource)
	}
	// 传输方式选项按 WHIP 能力重建（st.WhipAvailable=已配置 WHIP 信令/媒体端口，见
	// CameraPusher.WhipAvailable）；默认保持 TCP 避免影响老镜像，用户可手动切 WHIP；
	// 能力被关闭时回落 TCP，避免残留无效的 WHIP 选择。
	s.transportOptions = sideTransportOptions(st.WhipAvailable)
	if !st.WhipAvailable && s.transportSelected == "whip" {
		s.transportSelected = "tcp"
	}
	if s.ui.app.Keymap != nil {
		s.kmHints = s.ui.app.Keymap.uiState().Hints
	}
	s.Invalidate()
}

// sideTransportOptions 构造传输方式下拉选项：TCP（默认）+ WHIP。
// whipAvail=false（stub 构建/未传 -cam-whip-signal 等启动参数）时 WHIP 项置灰，
// label 加「（未启用）」——与 WebView2 侧 side_api.js 的 applyWhipAvailability 同口径。
func sideTransportOptions(whipAvail bool) []sideOption {
	whip := sideOption{Value: "whip", Label: "WHIP"}
	if !whipAvail {
		whip.Label = "WHIP（未启用）"
		whip.Disabled = true
	}
	return []sideOption{{Value: "tcp", Label: "TCP"}, whip}
}

func (s *NativeSidebar) SetIPLocResult(ok bool, errMsg string) {
	if s == nil {
		return
	}
	s.ipBusy = false
	if ok {
		s.ipStatusText = "设置成功"
		s.ipStatusKind = 1
		ip := ""
		if s.edIP != nil {
			ip = s.edIP.Text()
		}
		langLbl := findSideLangLabel(s.ipLangVal)
		if ip != "" && langLbl != "" {
			s.ipLastSummary = ip + " · " + langLbl
		} else if ip != "" {
			s.ipLastSummary = ip
		} else if langLbl != "" {
			s.ipLastSummary = langLbl
		}
	} else {
		if errMsg == "" {
			errMsg = "设置失败"
		}
		s.ipStatusText = errMsg
		s.ipStatusKind = -1
	}
	s.Invalidate()
}

func (s *NativeSidebar) SetSMSResult(ok bool, errMsg string) {
	if s == nil {
		return
	}
	s.smsBusy = false
	if ok {
		s.smsStatusText = "发送成功"
		s.smsStatusKind = 1
		if s.edSmsBody != nil {
			s.edSmsBody.SetText("")
		}
	} else {
		if errMsg == "" {
			errMsg = "发送失败"
		}
		s.smsStatusText = errMsg
		s.smsStatusKind = -1
	}
	s.Invalidate()
}

func (s *NativeSidebar) SetContactResult(ok bool, errMsg string) {
	if s == nil {
		return
	}
	s.contactBusy = false
	if ok {
		s.contactStatusText = "添加成功"
		s.contactStatusKind = 1
		if s.edContactNm != nil {
			s.edContactNm.SetText("")
		}
		if s.edContactPh != nil {
			s.edContactPh.SetText("")
		}
	} else {
		if errMsg == "" {
			errMsg = "添加失败"
		}
		s.contactStatusText = errMsg
		s.contactStatusKind = -1
	}
	s.Invalidate()
}

func (s *NativeSidebar) SetUploadState(text, detail string, pct int, done bool, err error) {
	if s == nil {
		return
	}
	if text != "" {
		s.upload.File = text
		// 非 .apk 文件自动取消自动授权限勾选（对齐 side_api.js:208-209）
		if !isAPKFileName(text) {
			s.uploadAutoGrant = false
			apkAutoGrant.Store(false)
		}
	}
	if done {
		s.upload.Active = false
		if err == nil {
			s.upload.OK = true
			s.upload.Err = ""
			s.upload.Pct = 0
			s.upload.Detail = "上传成功"
		} else {
			s.upload.OK = false
			if detail != "" {
				s.upload.Err = detail
			} else {
				s.upload.Err = err.Error()
			}
			s.upload.Detail = ""
		}
	} else {
		s.upload.Active = true
		s.upload.OK = false
		s.upload.Err = ""
		s.upload.Pct = pct
		s.upload.Detail = detail
	}
	s.Invalidate()
}

func (s *NativeSidebar) SetUploadDirs(dirs []string) {
	if s == nil {
		return
	}
	s.uploadDirs = dirs
	s.uploadDirsLoad = false
	if s.popup != nil && s.popup.IsOpen("upload_dir") {
		opts := mergeUploadDirCandidates(dirs)
		cur := ""
		if s.edUploadDir != nil {
			cur = s.edUploadDir.Text()
		}
		s.popup.UpdateOptions(s.clientToScreenRect(s.uploadDirAnchor), opts, cur)
	}
	s.Invalidate()
}

func (s *NativeSidebar) SetCameraList(cameras []string) {
	if s == nil {
		return
	}
	s.camListLoaded = true
	opts := []sideOption{
		{Value: "", Label: "不推视频"},
		{Value: "screen:screenWindowRect", Label: "桌面画面捕获", Group: "扫码源（虚拟相机）"},
	}
	for _, name := range cameras {
		opts = append(opts, sideOption{Value: name, Label: name, Group: "摄像头"})
	}
	s.camOptions = opts
	s.mu.Lock()
	src := s.state.CamSource
	s.mu.Unlock()
	if src != "" {
		s.echoCamSource(src)
	}
	s.Invalidate()
}

func (s *NativeSidebar) echoCamSource(src string) {
	target := sidePseudoCamValue(src)
	if target == "" {
		return
	}
	for _, o := range s.camOptions {
		if o.Value == target {
			s.camSelected = target
			return
		}
	}
}

func (s *NativeSidebar) SetMicList(mics []string) {
	if s == nil {
		return
	}
	s.micListLoaded = true
	if len(mics) == 0 {
		s.micOptions = []sideOption{{Value: "", Label: "未找到麦克风", Disabled: true}}
		s.micSelected = ""
	} else {
		opts := make([]sideOption, 0, len(mics)+1)
		opts = append(opts, sideOption{Value: "", Label: "不推音频"})
		for _, m := range mics {
			opts = append(opts, sideOption{Value: m, Label: m})
		}
		s.micOptions = opts
	}
	s.Invalidate()
}

func (s *NativeSidebar) SetKeymapUI(payload keymapEvalPayload) {
	if s == nil {
		return
	}
	prevActive := s.kmPayload.Active
	s.kmPayload = payload
	if s.ui.app.Keymap != nil {
		st := s.ui.app.Keymap.uiState()
		s.kmHints = st.Hints
		s.kmOpacity = st.Opacity
	}
	s.kmDisarmDel()
	if s.kmPendingRename {
		s.kmPendingRename = false
		if payload.Active != "" && payload.Active != prevActive {
			s.kmStartRename()
		}
	}
	if !payload.Editing {
		s.kmCapturing = false
		s.kmCaptureSlot = -1
	}
	s.Invalidate()
}

// ─── Tab 展开/收起与动作分发 ─────────────────────────────────────────────────

func (s *NativeSidebar) openOrToggleTab(tab string) {
	s.CloseOverlays()
	s.kmCapturing = false
	s.kmCaptureSlot = -1
	if s.activeTab == tab {
		s.collapsePanel()
		return
	}
	s.activeTab = tab
	s.panelScrollY = 0
	s.hideAllEdits()
	if !s.ui.panelExpanded {
		s.ui.TogglePanel(true)
	}
	// 打开特定 Tab 时的按需初始化
	switch tab {
	case "cam":
		if !s.camListLoaded {
			go func() {
				cams := s.ui.ListCameras()
				s.ui.EvalCameraList(cams)
			}()
		}
		if !s.micListLoaded {
			go func() {
				mics := s.ui.ListMics()
				s.ui.EvalMicList(mics)
			}()
		}
	case "keymap":
		s.ui.EvalKeymapUI()
	case "upload":
		if s.edUploadDir != nil && s.edUploadDir.Text() == "" && s.state.UploadDir != "" {
			s.edUploadDir.SetText(s.state.UploadDir)
		}
	}
	s.Invalidate()
}

func (s *NativeSidebar) collapsePanel() {
	s.CloseOverlays()
	s.activeTab = ""
	s.kmRenaming = false
	s.kmCapturing = false
	s.kmCaptureSlot = -1
	s.hideAllEdits()
	if s.ui.panelExpanded {
		s.ui.TogglePanel(false)
	}
	s.Invalidate()
}

// ensureUploadTabOpen 拖拽上传时确保侧边栏处于“文件上传”面板（已打开则不收起），
// 并同步当前目标目录输入框与 apkAutoGrant 复选框状态。目标目录格式非法时返回 false。
func (s *NativeSidebar) ensureUploadTabOpen() bool {
	if s == nil {
		return true
	}
	if !s.state.SmsEnabled {
		return false
	}
	if s.activeTab != "upload" {
		s.openOrToggleTab("upload")
	} else if !s.ui.panelExpanded {
		s.ui.TogglePanel(true)
	}
	if s.edUploadDir != nil {
		norm, errMsg := validateUploadDirInput(s.edUploadDir.Text())
		s.uploadDirErr = errMsg
		if errMsg != "" {
			s.Invalidate()
			return false
		}
		setUploadTargetDir(s.ui.app, norm)
	}
	apkAutoGrant.Store(s.uploadAutoGrant)
	s.Invalidate()
	return true
}

func (s *NativeSidebar) hideAllEdits() {
	for _, ed := range s.allEdits {
		ed.Hide()
	}
}

func (s *NativeSidebar) isChildEditFocused() bool {
	for _, ed := range s.allEdits {
		if ed.focused {
			return true
		}
	}
	return false
}

// ─── 图标轨渲染（严格对齐 ui/side_body.html：14 图标 + 3 分隔线）───────────────

type railItemDef struct {
	id      string
	tip     string
	sep     bool
	isPanel bool
}

var railItems = []railItemDef{
	{id: "clarity", tip: "清晰度", isPanel: true},
	{id: "topmost", tip: "置顶"},
	{id: "rotate", tip: "横竖切换"},
	{sep: true},
	{id: "screenshot", tip: "截图"},
	{id: "volup", tip: "音量+"},
	{id: "voldown", tip: "音量-"},
	{sep: true},
	{id: "iploc", tip: "IP定位", isPanel: true},
	{id: "sms", tip: "接收短信", isPanel: true},
	{id: "upload", tip: "文件上传", isPanel: true},
	{id: "contact", tip: "添加联系人", isPanel: true},
	{sep: true},
	{id: "arrange", tip: "排列窗口"},
	{id: "ctrl", tip: "批量控制", isPanel: true},
	{id: "cam", tip: "摄像头/麦克风推流", isPanel: true},
	{id: "keymap", tip: "键盘映射", isPanel: true},
}

func (s *NativeSidebar) paintRail(c *gdipCanvas, railW, h int32) {
	c.FillRect(0, 0, float32(railW), float32(h), colBgRail)
	// 右侧分割线（展开时与面板之间，对齐 .panel.expanded .sidebar border-right）
	if s.activeTab != "" {
		c.DrawLine(float32(railW)-0.5, 0, float32(railW)-0.5, float32(h), 1, colLine)
	}

	s.mu.Lock()
	st := s.state
	s.mu.Unlock()

	btnSz := sideRailBtnSize
	if railW < 38 {
		btnSz = railW - 8
		if btnSz < 20 {
			btnSz = 20
		}
	}
	iconSz := float32(16)
	if btnSz < 26 {
		iconSz = float32(btnSz) * 0.56
	}

	hasBatch := st.PrimaryAddr != "" || st.SelfAddr != "" || st.Controlled
	isPrimary := hasBatch && ((st.SelfAddr != "" && st.SelfAddr == st.PrimaryAddr) || (st.SelfAddr == "" && len(st.CtrlList) > 0))

	viewRect := sideRect{X: 0, Y: 0, W: railW, H: h}
	c.SetClip(0, 0, railW, h)
	ctx := &sideCtx{c: c, hoverID: s.hoverID, pressID: s.pressID, hits: &s.hits, clip: viewRect}

	y := int32(8) - s.railScrollY
	totalY := int32(8)
	for _, it := range railItems {
		if !it.sep {
			if (it.id == "sms" || it.id == "upload") && !st.SmsEnabled {
				continue
			}
			if it.id == "cam" && !st.CamAvailable {
				continue
			}
		}
		if it.sep {
			// 对齐 .sep: width:18px; height:1px; margin:3px 0 (+ gap 3px)
			c.DrawLine(float32(railW)/2-9, float32(y+3)+0.5, float32(railW)/2+9, float32(y+3)+0.5, 1, colLine)
			y += 7 + sideRailBtnGap
			totalY += 7 + sideRailBtnGap
			continue
		}
		bx := (railW - btnSz) / 2
		r := sideRect{X: bx, Y: y, W: btnSz, H: btnSz}
		hitID := "rail:" + it.id

		// 原版 .ib.on 仅激活在当前展开 tab 与 topmost（横竖切换不常亮）
		active := (it.isPanel && s.activeTab == it.id) || (it.id == "topmost" && st.Topmost)
		hov := ctx.isHover(hitID)
		prs := ctx.isPress(hitID)

		fg := colText2
		if active {
			c.FillRoundRect(float32(r.X), float32(r.Y), float32(r.W), float32(r.H), 8, colAccentTint)
			fg = colAccent
		} else if it.id == "ctrl" && hasBatch {
			if isPrimary {
				c.FillRoundRect(float32(r.X), float32(r.Y), float32(r.W), float32(r.H), 8, colOkTint)
				fg = colOk
			} else {
				c.FillRoundRect(float32(r.X), float32(r.Y), float32(r.W), float32(r.H), 8, 0x0D000000)
				fg = colText3
			}
		} else if prs {
			c.FillRoundRect(float32(r.X), float32(r.Y), float32(r.W), float32(r.H), 8, colSurfacePress)
			fg = colText1
		} else if hov {
			c.FillRoundRect(float32(r.X), float32(r.Y), float32(r.W), float32(r.H), 8, colSurfaceHi)
			fg = colText1
		}

		// .ib.on::before 左侧 2.5px 蓝条指示器
		if active {
			c.FillRoundRect(1, float32(r.Y+6), 2.5, float32(r.H-12), 1.5, colAccent)
		}

		drawRailIcon(c, it.id, float32(r.X)+float32(r.W)/2, float32(r.Y)+float32(r.H)/2, iconSz, fg)

		// 批量控制：主控左下角 5px 绿圆点（.ib.is-primary::after）+ 右上角蓝色角标（.badge）
		if it.id == "ctrl" && hasBatch {
			if isPrimary {
				c.FillCircle(float32(r.X)+4.5, float32(r.Y+r.H)-3.5, 2.5, colOk)
			}
			if st.PrimaryAddr != "" {
				c.FillRoundRect(float32(r.X+r.W)-9, float32(r.Y)-3, 14, 14, 7, colAccent)
				c.DrawText("1", float32(r.X+r.W)-9, float32(r.Y)-3, 14, 14, 9, true, false, colOnAccent, gdipStringAlignCenter, gdipStringAlignCenter, true)
			}
		}

		item := it
		ctx.addHit(sideHit{
			ID:      hitID,
			Rect:    r,
			Tooltip: item.tip,
			Hand:    true,
			OnClick: func() { s.onRailClick(item) },
		})

		y += btnSz + sideRailBtnGap
		totalY += btnSz + sideRailBtnGap
	}
	s.railContentH = totalY + 4
	c.ResetClip()
}

func (s *NativeSidebar) onRailClick(it railItemDef) {
	if it.isPanel {
		s.openOrToggleTab(it.id)
		return
	}
	// 非面板即时按钮：执行完归还焦点到视频区，保障 F9 / 键盘直通
	switch it.id {
	case "topmost":
		s.ui.ToggleTopmost()
	case "rotate":
		s.ui.ToggleRotate()
	case "screenshot":
		go s.ui.app.saveScreenshot()
	case "volup":
		s.ui.app.SendCmd(CmdAndroidKey, KeyVolUp)
	case "voldown":
		s.ui.app.SendCmd(CmdAndroidKey, KeyVolDown)
	case "arrange":
		go s.ui.ArrangeWindows()
	}
	if s.ui.hSdlArea != 0 {
		procSetFocus.Call(uintptr(s.ui.hSdlArea))
	}
	s.Invalidate()
}

// ─── 窗口消息处理（sideWndProc 完整委托入口）────────────────────────────────

func (s *NativeSidebar) WndProc(hwnd, msg, wParam, lParam uintptr) uintptr {
	switch uint32(msg) {
	case WM_ERASEBKGND:
		return 1
	case WM_SIZE:
		s.CloseOverlays()
		s.Invalidate()
		return 0
	case WM_PAINT:
		s.paint(hwnd)
		return 0
	case WM_NCHITTEST:
		// 仅主控收起态点击非按钮空白区允许拖动窗口，按钮与展开面板一律正常响应点击
		s.ui.app.ctrlMu.Lock()
		hasCtrl := len(s.ui.app.CtrlItems) > 0
		s.ui.app.ctrlMu.Unlock()
		if s.ui.app.Controlled && hasCtrl && s.activeTab == "" {
			pt := struct{ X, Y int32 }{int32(int16(lParam & 0xFFFF)), int32(int16((lParam >> 16) & 0xFFFF))}
			procScreenToClient.Call(hwnd, uintptr(unsafe.Pointer(&pt)))
			if s.findHit(pt.X, pt.Y) == nil {
				return HTCAPTION
			}
		}
		return HTCLIENT
	case WM_MOUSEMOVE:
		s.onMouseMove(int32(int16(lParam&0xFFFF)), int32(int16((lParam>>16)&0xFFFF)))
		return 0
	case WM_MOUSELEAVE:
		s.tracking = false
		s.hoverID = ""
		s.cancelTooltip()
		s.Invalidate()
		return 0
	case WM_LBUTTONDOWN:
		s.onLButtonDown(int32(int16(lParam&0xFFFF)), int32(int16((lParam>>16)&0xFFFF)))
		return 0
	case WM_LBUTTONUP:
		s.onLButtonUp(int32(int16(lParam&0xFFFF)), int32(int16((lParam>>16)&0xFFFF)))
		return 0
	case WM_MOUSEWHEEL:
		delta := int32(int16((wParam >> 16) & 0xFFFF))
		s.onMouseWheel(delta, int32(int16(lParam&0xFFFF)), int32(int16((lParam>>16)&0xFFFF)))
		return 0
	case WM_SETCURSOR:
		curID := uintptr(IDC_ARROW)
		if s.hoverID != "" {
			for i := range s.hits {
				if s.hits[i].ID == s.hoverID && s.hits[i].Hand {
					curID = 32649 // IDC_HAND
					break
				}
			}
		}
		hc, _, _ := procLoadCursorW.Call(0, curID)
		procSetCursor.Call(hc)
		return 1
	case WM_CTLCOLOREDIT:
		procSetTextColor.Call(wParam, 0x002E1E1E) // BGR for #1e1e2e
		procSetBkColor.Call(wParam, 0x00F5F5F5)   // BGR for #f5f5f5
		return s.hEditBrush
	case WM_COMMAND:
		s.onEditCommand(int(wParam&0xFFFF), int((wParam>>16)&0xFFFF))
		return 0
	case WM_KEYDOWN, WM_SYSKEYDOWN:
		if s.onKeyDown(int(wParam & 0xFFFF)) {
			return 0
		}
	case WM_TIMER:
		s.onTimer(wParam)
		return 0
	case WM_DROPFILES:
		s.ui.handleDropFiles(wParam)
		return 0
	}
	ret, _, _ := procDefWindowProcW.Call(hwnd, msg, wParam, lParam)
	return ret
}

func (s *NativeSidebar) paint(hwnd uintptr) {
	var ps struct {
		Hdc         uintptr
		Erase       int32
		RcPaint     struct{ Left, Top, Right, Bottom int32 }
		Restored    int32
		IncUpdate   int32
		RgbReserved [32]byte
	}
	procBeginPaint.Call(hwnd, uintptr(unsafe.Pointer(&ps)))
	defer procEndPaint.Call(hwnd, uintptr(unsafe.Pointer(&ps)))
	if ps.Hdc == 0 {
		return
	}
	var rc struct{ Left, Top, Right, Bottom int32 }
	procGetClientRect.Call(hwnd, uintptr(unsafe.Pointer(&rc)))
	w := rc.Right - rc.Left
	h := rc.Bottom - rc.Top
	if w <= 0 || h <= 0 || !s.ensureBuf(ps.Hdc, w, h) {
		return
	}
	c := newGdipCanvas(s.memDC)
	if c == nil {
		return
	}
	defer c.Close()

	s.hits = s.hits[:0]
	c.FillRect(0, 0, float32(w), float32(h), colBgPanel)

	if s.activeTab == "" {
		s.hideAllEdits()
		s.paintRail(c, w, h)
	} else {
		railW := sideRailExpandedW
		if railW > w {
			railW = w
		}
		s.paintRail(c, railW, h)
		if w > railW {
			s.paintActivePanel(c, sideRect{X: railW, Y: 0, W: w - railW, H: h})
		}
	}

	procBitBlt.Call(ps.Hdc, 0, 0, uintptr(w), uintptr(h), s.memDC, 0, 0, 0x00CC0020)
}

func (s *NativeSidebar) findHit(x, y int32) *sideHit {
	// 后画的优先命中
	for i := len(s.hits) - 1; i >= 0; i-- {
		if s.hits[i].Rect.Contains(x, y) {
			return &s.hits[i]
		}
	}
	return nil
}

func (s *NativeSidebar) onMouseMove(x, y int32) {
	if !s.tracking {
		s.tracking = true
		var tme struct {
			CbSize    uint32
			DwFlags   uint32
			HwndTrack uintptr
			HoverTime uint32
		}
		tme.CbSize = uint32(unsafe.Sizeof(tme))
		tme.DwFlags = 0x00000002 // TME_LEAVE
		tme.HwndTrack = uintptr(s.hwnd)
		procTrackMouseEvent.Call(uintptr(unsafe.Pointer(&tme)))
	}
	if s.dragHit != nil && s.dragHit.OnDrag != nil {
		s.dragHit.OnDrag(x, false)
		return
	}
	hit := s.findHit(x, y)
	newID := ""
	if hit != nil {
		newID = hit.ID
	}
	if newID != s.hoverID {
		s.hoverID = newID
		s.cancelTooltip()
		if hit != nil && hit.Tooltip != "" {
			s.tipPendingID = hit.ID
			s.tipPendingTxt = hit.Tooltip
			s.tipPendingRc = hit.Rect
			procSetTimer.Call(uintptr(s.hwnd), timerSideTooltip, 320, 0)
		}
		s.Invalidate()
	}
}

func (s *NativeSidebar) onLButtonDown(x, y int32) {
	s.cancelTooltip()
	// 若下拉浮层打开，点在侧边栏其他位置时先关闭（如果是点击对应触发按钮，由 onClick 避免立即重开）
	hit := s.findHit(x, y)
	if s.popup != nil && s.popup.visible {
		// 记录原 key，若点在非该触发器上直接关掉
		openKey := s.popup.key
		isSameTrigger := hit != nil && hit.ID == "dd:"+openKey
		if !isSameTrigger {
			s.popup.Hide()
			// 语言搜索下拉关闭时恢复显示名
			if openKey == "ip_lang" && s.edLang != nil {
				s.edLang.SetText(findSideLangLabel(s.ipLangVal))
			}
		}
	}
	// 点击非捕获区域退出按键捕获态（仅 km:capture 与 km:slot:* 保留捕获）
	if s.kmCapturing && (hit == nil || (hit.ID != "km:capture" && !strings.HasPrefix(hit.ID, "km:slot:"))) {
		s.kmCapturing = false
		s.kmCaptureSlot = -1
	}
	if hit == nil {
		// 点面板空白处：交还焦点给视频区（若正在重命名，EDIT 失焦会自动提交）
		if s.ui.hSdlArea != 0 {
			procSetFocus.Call(uintptr(s.ui.hSdlArea))
		}
		s.Invalidate()
		return
	}
	s.pressID = hit.ID
	if hit.OnDrag != nil {
		copyHit := *hit
		s.dragHit = &copyHit
		procSetCapture.Call(uintptr(s.hwnd))
		copyHit.OnDrag(x, false)
	}
	s.Invalidate()
}

func (s *NativeSidebar) onLButtonUp(x, y int32) {
	if s.dragHit != nil {
		dh := s.dragHit
		s.dragHit = nil
		s.pressID = ""
		procReleaseCapture.Call()
		if dh.OnDrag != nil {
			dh.OnDrag(x, true)
		}
		s.Invalidate()
		return
	}
	pid := s.pressID
	s.pressID = ""
	hit := s.findHit(x, y)
	if hit != nil && hit.ID == pid && hit.OnClick != nil {
		hit.OnClick()
	}
	s.Invalidate()
}

func (s *NativeSidebar) onMouseWheel(delta, screenX, screenY int32) {
	if s.popup != nil && s.popup.visible {
		s.popup.ScrollBy(delta / 3)
		return
	}
	pt := struct{ X, Y int32 }{screenX, screenY}
	procScreenToClient.Call(uintptr(s.hwnd), uintptr(unsafe.Pointer(&pt)))

	var rc struct{ Left, Top, Right, Bottom int32 }
	procGetClientRect.Call(uintptr(s.hwnd), uintptr(unsafe.Pointer(&rc)))
	h := rc.Bottom - rc.Top

	step := delta / 3 // ~40px per notch
	if s.activeTab == "" || pt.X < sideRailExpandedW {
		s.railScrollY -= step
		maxS := s.railContentH - h
		if maxS < 0 {
			maxS = 0
		}
		if s.railScrollY < 0 {
			s.railScrollY = 0
		}
		if s.railScrollY > maxS {
			s.railScrollY = maxS
		}
	} else {
		viewH := h - sidePanelHeaderH - sideConnBarH
		s.panelScrollY -= step
		maxS := s.panelContentH - viewH
		if maxS < 0 {
			maxS = 0
		}
		if s.panelScrollY < 0 {
			s.panelScrollY = 0
		}
		if s.panelScrollY > maxS {
			s.panelScrollY = maxS
		}
	}
	s.Invalidate()
}

func (s *NativeSidebar) cancelTooltip() {
	procKillTimer.Call(uintptr(s.hwnd), timerSideTooltip)
	s.tipPendingID = ""
	s.tipPendingTxt = ""
	if s.tooltip != nil {
		s.tooltip.Hide()
	}
}

func (s *NativeSidebar) onTimer(id uintptr) {
	switch id {
	case timerSideTooltip:
		procKillTimer.Call(uintptr(s.hwnd), timerSideTooltip)
		if s.tipPendingID != "" && s.tipPendingID == s.hoverID && s.tooltip != nil {
			s.tooltip.ShowLeft(s.tipPendingTxt, s.clientToScreenRect(s.tipPendingRc))
		}
	case timerSideKmStatus:
		procKillTimer.Call(uintptr(s.hwnd), timerSideKmStatus)
		s.kmStatusText = ""
		s.kmStatusKind = 0
		s.Invalidate()
	case timerSideKmDelArm:
		procKillTimer.Call(uintptr(s.hwnd), timerSideKmDelArm)
		s.kmDisarmDel()
		s.Invalidate()
	}
}

func (s *NativeSidebar) onEditCommand(ctrlID, code int) {
	var target *sideEdit
	for _, ed := range s.allEdits {
		if ed.id == ctrlID {
			target = ed
			break
		}
	}
	if target == nil {
		return
	}
	switch code {
	case EN_SETFOCUS:
		target.focused = true
		if target.onFocus != nil {
			target.onFocus(true)
		}
		s.Invalidate()
	case EN_KILLFOCUS:
		target.focused = false
		if target.onFocus != nil {
			target.onFocus(false)
		}
		s.Invalidate()
	case EN_CHANGE:
		if !target.suppressChg && target.onChange != nil {
			target.onChange(target.Text())
		}
	}
}

func (s *NativeSidebar) onKeyDown(vk int) bool {
	if s.kmCapturing {
		if vk == 0x1B { // Escape 取消捕获
			s.kmCapturing = false
			s.kmCaptureSlot = -1
			s.Invalidate()
			return true
		}
		if vk == kmToggleVK { // F9 保留为全局开关
			return false
		}
		if code := vkToJSCodeName(vk); code != "" {
			slot := s.kmCaptureSlot
			s.kmCapturing = false
			s.kmCaptureSlot = -1
			s.ui.KeymapBindCode(code, slot)
			s.Invalidate()
			return true
		}
	}
	// 非输入框聚焦时，F9 等按键直接交回主窗口键位处理
	if !s.isChildEditFocused() {
		s.ui.handleWin32Keyboard(WM_KEYDOWN, uintptr(vk), 0)
		return true
	}
	return false
}
