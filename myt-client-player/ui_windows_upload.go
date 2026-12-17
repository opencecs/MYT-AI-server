//go:build windows

package main

import (
	"encoding/base64"
	"fmt"
	"os"
	"path/filepath"
	"unicode/utf16"
	"unsafe"

	"golang.org/x/sys/windows"
)

// ─── File upload（Windows UI 层） ─────────────────────────────────────────────
//
// 上传/安装的协议逻辑在平台无关的 app_upload.go（App.UploadAndInstall），
// 本文件只负责：Win32 文件选择对话框、拖拽、base64 消息解码。
// 状态反馈全部走侧边栏 WebView（upload-status 文本 + upload-progress 进度条，
// 经 uploadJS 队列转 UI 线程 Eval），不再使用视频区 overlay 浮窗。

var (
	comdlg32             = windows.NewLazyDLL("comdlg32.dll")
	procGetOpenFileNameW = comdlg32.NewProc("GetOpenFileNameW")
)

type openFileName struct {
	lStructSize       uint32
	hwndOwner         uintptr
	hInstance         uintptr
	lpstrFilter       *uint16
	lpstrCustomFilter *uint16
	nMaxCustFilter    uint32
	nFilterIndex      uint32
	lpstrFile         *uint16
	nMaxFile          uint32
	lpstrFileTitle    *uint16
	nMaxFileTitle     uint32
	lpstrInitialDir   *uint16
	lpstrTitle        *uint16
	flags             uint32
	nFileOffset       uint16
	nFileExtension    uint16
	lpstrDefExt       *uint16
	lCustData         uintptr
	lpfnHook          uintptr
	lpTemplateName    *uint16
	pvReserved        uintptr
	dwReserved        uint32
	flagsEx           uint32
}

const (
	ofnFileMustExist = 0x00001000
	ofnNoChangeDir   = 0x00000008
)

// uploadStatusToSidebar 协议层状态回调 → 侧边栏（原生侧边栏优先，WebView2 兜底）。
// 每次覆盖最新值再 PostMessage——高频进度下消息自然合并，UI 线程取最新值。
func (ui *WindowsUI) uploadStatusToSidebar(text, detail string, pct int, done bool, err error) {
	ui.mu.Lock()
	ui.uploadJS = uploadStateJS(text, detail, pct, done, err)
	ui.uploadResPend = true
	ui.uploadResText = text
	ui.uploadResDetail = detail
	ui.uploadResPct = pct
	ui.uploadResDone = done
	ui.uploadResErr = err
	ui.mu.Unlock()
	procPostMessageW.Call(uintptr(ui.hParent), WM_APP_UPLOAD_SIDEBAR, 0, 0)
}

// pushUploadJS 写入待执行 JS 并投递到 UI 线程（WM_APP_UPLOAD_SIDEBAR 消费）。
func (ui *WindowsUI) pushUploadJS(js string) {
	ui.mu.Lock()
	ui.uploadJS = js
	ui.mu.Unlock()
	procPostMessageW.Call(uintptr(ui.hParent), WM_APP_UPLOAD_SIDEBAR, 0, 0)
}

// uploadStateJS 组装侧边栏 updateState 消息（upload_file cmd 路径的文件名也带上）。
func uploadStateJS(text, detail string, pct int, done bool, err error) string {
	if done {
		if err == nil {
			return fmt.Sprintf(`if(window.updateState)updateState({uploadFile:%q,uploadOK:true})`, text)
		}
		return fmt.Sprintf(`if(window.updateState)updateState({uploadFile:%q,uploadOK:false,uploadErr:%q})`, text, detail)
	}
	return fmt.Sprintf(`if(window.updateState)updateState({uploadFile:%q,uploadPct:%d,uploadDetail:%q})`, text, pct, detail)
}

func (ui *WindowsUI) UploadFile() {
	if ui.app.ApiPort <= 0 {
		ui.uploadStatusToSidebar("提示", "需要 -apiport 参数", 0, true, fmt.Errorf("未配置API端口"))
		return
	}
	if ui.app.RTSPURL == "" {
		ui.uploadStatusToSidebar("提示", "未连接设备", 0, true, fmt.Errorf("未连接设备"))
		return
	}
	procPostMessageW.Call(uintptr(ui.hParent), WM_APP_UPLOAD, 0, 0)
}

func (ui *WindowsUI) handleDropFiles(hDrop uintptr) {
	countPtr, _, _ := procDragQueryFileW.Call(hDrop, 0xFFFFFFFF, 0, 0)
	count := int(countPtr)
	if count <= 0 {
		procDragFinish.Call(hDrop)
		return
	}
	paths := make([]string, 0, count)
	for i := 0; i < count; i++ {
		n, _, _ := procDragQueryFileW.Call(hDrop, uintptr(i), 0, 0)
		if n == 0 {
			continue
		}
		buf := make([]uint16, n+1)
		procDragQueryFileW.Call(hDrop, uintptr(i), uintptr(unsafe.Pointer(&buf[0])), n+1)
		if p := windows.UTF16PtrToString(&buf[0]); p != "" {
			paths = append(paths, p)
		}
	}
	procDragFinish.Call(hDrop)
	if len(paths) == 0 {
		return
	}
	logf("[upload] dropped %d item(s): %v\n", len(paths), paths)

	files := make([]string, 0, len(paths))
	skippedDirs := 0
	for _, p := range paths {
		fi, err := os.Stat(p)
		if err != nil {
			logf("[upload] drop stat failed for %s: %v\n", p, err)
			files = append(files, p)
			continue
		}
		if fi.IsDir() {
			skippedDirs++
			continue
		}
		files = append(files, p)
	}
	if len(files) == 0 {
		ui.showToast("暂不支持文件夹", "请拖入单个或多个文件", "", nil)
		if ui.nativeSide != nil || ui.chromium != nil {
			ui.uploadStatusToSidebar("提示", "暂不支持上传文件夹", 0, true, fmt.Errorf("不支持上传文件夹"))
		}
		return
	}

	if ui.app.ApiPort <= 0 {
		ui.showToast("当前模式不支持拖放上传", "未配置设备上传接口（-apiport）", "", nil)
		if ui.nativeSide != nil || ui.chromium != nil {
			ui.uploadStatusToSidebar("提示", "需要 -apiport 参数", 0, true, fmt.Errorf("未配置API端口"))
		}
		return
	}
	if ui.app.RTSPURL == "" {
		ui.showToast("当前模式不支持拖放上传", "设备未连接", "", nil)
		if ui.nativeSide != nil || ui.chromium != nil {
			ui.uploadStatusToSidebar("提示", "未连接设备", 0, true, fmt.Errorf("未连接设备"))
		}
		return
	}

	hasSidebar := false
	if ui.nativeSide != nil {
		hasSidebar = true
		if !ui.nativeSide.ensureUploadTabOpen() {
			ui.showToast("目标目录格式无效", "请在侧边栏修正上传目录", "", nil)
			return
		}
	} else if ui.chromium != nil {
		hasSidebar = true
		if !ui.panelExpanded {
			ui.TogglePanel(true)
		}
		ui.chromium.Eval("if(window.switchTab){switchTab('upload');if(window.showExpanded)showExpanded(true);}")
	}

	if skippedDirs > 0 {
		ui.showToast("已跳过文件夹", fmt.Sprintf("已忽略 %d 个文件夹，开始上传 %d 个文件", skippedDirs, len(files)), "", nil)
	} else if !hasSidebar {
		title := fmt.Sprintf("开始上传 %s", filepath.Base(files[0]))
		if len(files) > 1 {
			title = fmt.Sprintf("开始上传 %d 个文件", len(files))
		}
		ui.showToast(title, "正在上传到设备...", "", nil)
	}

	ui.startDroppedUploads(files, !hasSidebar)
}

func (ui *WindowsUI) startDroppedUploads(files []string, notifyToast bool) {
	go func() {
		total := len(files)
		okCount := 0
		failCount := 0
		var lastErrDetail string
		var lastFailName string
		for idx, fp := range files {
			fileName := filepath.Base(fp)
			prefix := ""
			if total > 1 {
				prefix = fmt.Sprintf("[%d/%d] ", idx+1, total)
			}
			var fileErr error
			var fileDetail string
			ui.app.UploadAndInstallPath(fp, func(text, detail string, pct int, done bool, err error) {
				if done {
					fileErr = err
					fileDetail = detail
				}
				// 多文件尚未到最后一个且成功时，维持进行中状态避免提前闪出“上传成功”
				if total > 1 && idx < total-1 && done && err == nil {
					ui.uploadStatusToSidebar(prefix+text, detail, 100, false, nil)
					return
				}
				ui.uploadStatusToSidebar(prefix+text, detail, pct, done, err)
			})
			if fileErr != nil {
				failCount++
				lastFailName = fileName
				lastErrDetail = fileDetail
				if lastErrDetail == "" {
					lastErrDetail = fileErr.Error()
				}
				if fileErr.Error() == "上传冲突" {
					break
				}
			} else {
				okCount++
			}
		}
		if total > 1 {
			if failCount == 0 && okCount > 0 {
				summary := fmt.Sprintf("共上传完成 %d 个文件", okCount)
				ui.uploadStatusToSidebar(summary, "全部上传成功", 100, true, nil)
			} else if failCount > 0 && okCount > 0 {
				summary := fmt.Sprintf("完成 %d/%d 个文件", okCount, total)
				ui.uploadStatusToSidebar(summary, fmt.Sprintf("%d 个失败：%s", failCount, lastErrDetail), 0, true, fmt.Errorf("%s", lastErrDetail))
			}
		}
		if notifyToast {
			if failCount == 0 && okCount > 0 {
				line2 := filepath.Base(files[0])
				if total > 1 {
					line2 = fmt.Sprintf("共完成 %d 个文件", okCount)
				}
				ui.postSideAsync(func() {
					ui.showToast("上传成功", line2, "", nil)
				})
			} else if failCount > 0 {
				line1 := "上传失败: " + lastFailName
				if total > 1 {
					line1 = fmt.Sprintf("上传完成 %d/%d（%d 失败）", okCount, total, failCount)
				}
				msg := lastErrDetail
				ui.postSideAsync(func() {
					ui.showToast(line1, msg, "", nil)
				})
			}
		}
	}()
}

func (ui *WindowsUI) startFileUpload(filePath string) {
	if ui.app.ApiPort <= 0 {
		ui.uploadStatusToSidebar("提示", "需要 -apiport 参数", 0, true, fmt.Errorf("未配置API端口"))
		return
	}
	if ui.app.RTSPURL == "" {
		ui.uploadStatusToSidebar("提示", "未连接设备", 0, true, fmt.Errorf("未连接设备"))
		return
	}
	go ui.app.UploadAndInstallPath(filePath, ui.uploadStatusToSidebar)
}

// UploadFileBase64 侧边栏 WebView 上传（拖拽 FileReader base64，≤200MB）。
func (ui *WindowsUI) UploadFileBase64(name, b64 string) {
	if ui.app.ApiPort <= 0 {
		ui.uploadStatusToSidebar(name, "需要 -apiport 参数", 0, true, fmt.Errorf("未配置API端口"))
		return
	}
	if ui.app.RTSPURL == "" {
		ui.uploadStatusToSidebar(name, "未连接设备", 0, true, fmt.Errorf("未连接设备"))
		return
	}
	go func() {
		data, err := base64.StdEncoding.DecodeString(b64)
		if err != nil {
			ui.uploadStatusToSidebar(name, "文件数据解码失败", 0, true, err)
			return
		}
		ui.app.UploadAndInstall(name, data, ui.uploadStatusToSidebar)
	}()
}

func (ui *WindowsUI) handleUploadFilePick() {
	var fileBuf [1024]uint16
	filterBuf := utf16.Encode([]rune("All Files"))
	filterBuf = append(filterBuf, 0)
	filterBuf = append(filterBuf, utf16.Encode([]rune("*.*"))...)
	filterBuf = append(filterBuf, 0, 0)
	ofn := openFileName{
		lStructSize: uint32(unsafe.Sizeof(openFileName{})),
		hwndOwner:   uintptr(ui.hParent),
		lpstrFilter: &filterBuf[0],
		lpstrFile:   &fileBuf[0],
		nMaxFile:    uint32(len(fileBuf)),
		lpstrTitle:  windows.StringToUTF16Ptr("选择要上传的文件"),
		flags:       ofnFileMustExist | ofnNoChangeDir,
	}
	ret, _, _ := procGetOpenFileNameW.Call(uintptr(unsafe.Pointer(&ofn)))
	if ret == 0 {
		return
	}
	filePath := windows.UTF16PtrToString(&fileBuf[0])
	logf("[upload] selected: %s\n", filePath)
	ui.startFileUpload(filePath)
}
