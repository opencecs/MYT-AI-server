//go:build windows

package miscsvc

import (
	"context"
	"errors"
	"fmt"
	"os/exec"
	"path/filepath"
	"runtime"
	"sync"
	"syscall"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
)

const webviewInstallTimeout = 5 * time.Minute

const (
	errElevationRequired syscall.Errno = 740

	seeMaskNoCloseProcess = 0x00000040

	mbOK              = 0x00000000
	mbYesNo           = 0x00000004
	mbIconError       = 0x00000010
	mbIconWarning     = 0x00000030
	mbTopMost         = 0x00040000
	idYes             = 6
	swShow            = 5
	swHide            = 0
	smCXScreen        = 0
	smCYScreen        = 1
	wsCaption         = 0x00C00000
	wsVisible         = 0x10000000
	wsChild           = 0x40000000
	wsExTopMost       = 0x00000008
	wsExToolWindow    = 0x00000080
	ssCenter          = 0x00000001
	wmClose           = 0x0010
	wmDestroy         = 0x0002
	wmSetFont         = 0x0030
	wmCtlColorStatic  = 0x0138
	colorWindow       = 5
	defaultGUIFont    = 17
	createNoWindowFlg = 0x08000000
)

var (
	modUser32  = windows.NewLazySystemDLL("user32.dll")
	modGdi32   = windows.NewLazySystemDLL("gdi32.dll")
	modShell32 = windows.NewLazySystemDLL("shell32.dll")
	modKernel  = windows.NewLazySystemDLL("kernel32.dll")

	procMessageBoxW      = modUser32.NewProc("MessageBoxW")
	procRegisterClassExW = modUser32.NewProc("RegisterClassExW")
	procCreateWindowExW  = modUser32.NewProc("CreateWindowExW")
	procDefWindowProcW   = modUser32.NewProc("DefWindowProcW")
	procGetMessageW      = modUser32.NewProc("GetMessageW")
	procTranslateMessage = modUser32.NewProc("TranslateMessage")
	procDispatchMessageW = modUser32.NewProc("DispatchMessageW")
	procPostMessageW     = modUser32.NewProc("PostMessageW")
	procPostQuitMessage  = modUser32.NewProc("PostQuitMessage")
	procDestroyWindow    = modUser32.NewProc("DestroyWindow")
	procShowWindow       = modUser32.NewProc("ShowWindow")
	procUpdateWindow     = modUser32.NewProc("UpdateWindow")
	procSendMessageW     = modUser32.NewProc("SendMessageW")
	procGetSystemMetrics = modUser32.NewProc("GetSystemMetrics")
	procGetSysColorBrush = modUser32.NewProc("GetSysColorBrush")
	procGetStockObject   = modGdi32.NewProc("GetStockObject")
	procCreateFontW      = modGdi32.NewProc("CreateFontW")
	procDeleteObject     = modGdi32.NewProc("DeleteObject")
	procShellExecuteExW  = modShell32.NewProc("ShellExecuteExW")
	procGetModuleHandleW = modKernel.NewProc("GetModuleHandleW")
)

type shellExecuteInfoW struct {
	cbSize         uint32
	fMask          uint32
	hwnd           uintptr
	lpVerb         *uint16
	lpFile         *uint16
	lpParameters   *uint16
	lpDirectory    *uint16
	nShow          int32
	hInstApp       uintptr
	lpIDList       uintptr
	lpClass        *uint16
	hkeyClass      uintptr
	dwHotKey       uint32
	hIconOrMonitor uintptr
	hProcess       windows.Handle
}

type wndClassExW struct {
	cbSize        uint32
	style         uint32
	lpfnWndProc   uintptr
	cbClsExtra    int32
	cbWndExtra    int32
	hInstance     uintptr
	hIcon         uintptr
	hCursor       uintptr
	hbrBackground uintptr
	lpszMenuName  *uint16
	lpszClassName *uint16
	hIconSm       uintptr
}

type winMsg struct {
	hwnd    uintptr
	message uint32
	wParam  uintptr
	lParam  uintptr
	time    uint32
	pt      struct{ x, y int32 }
}

// acquireWebviewInstallMutex 获取进程间命名互斥锁，串行化多开实例时的 WebView2 安装，防 EdgeUpdate 冲突。
func acquireWebviewInstallMutex() func() {
	name, err := windows.UTF16PtrFromString("Local\\MYT_WebView2_Install_Mutex")
	if err != nil {
		return func() {}
	}
	h, err := windows.CreateMutex(nil, false, name)
	if err != nil && h == 0 {
		return func() {}
	}
	waitMs := uint32(webviewInstallTimeout / time.Millisecond)
	status, _ := windows.WaitForSingleObject(h, waitMs)
	acquired := status == windows.WAIT_OBJECT_0 || status == uint32(windows.WAIT_ABANDONED)
	return func() {
		if acquired {
			_ = windows.ReleaseMutex(h)
		}
		_ = windows.CloseHandle(h)
	}
}

// runOfflineWebviewInstaller 静默执行离线安装器（带 5 分钟超时）；若需要提权（错误码 740），
// 自动回退到 ShellExecuteExW("runas") 提权启动并带超时等待结束。
func runOfflineWebviewInstaller(installerPath string) (int, error) {
	ctx, cancel := context.WithTimeout(context.Background(), webviewInstallTimeout)
	defer cancel()

	cmd := exec.CommandContext(ctx, installerPath, "/silent", "/install")
	cmd.Dir = filepath.Dir(installerPath)
	cmd.SysProcAttr = &syscall.SysProcAttr{CreationFlags: createNoWindowFlg}

	err := cmd.Run()
	if err == nil {
		return 0, nil
	}
	if ctx.Err() == context.DeadlineExceeded {
		return -1, fmt.Errorf("WebView2 安装超时（超过 %v）", webviewInstallTimeout)
	}

	var exitErr *exec.ExitError
	if errors.As(err, &exitErr) {
		return exitErr.ExitCode(), nil
	}

	// 非管理员运行且安装程序清单要求提权时，走 ShellExecuteExW("runas") 弹出 UAC 并同步等待
	if errors.Is(err, errElevationRequired) {
		return runElevatedAndWait(installerPath, "/silent /install")
	}
	return -1, err
}

func runElevatedAndWait(exePath, params string) (int, error) {
	verbPtr, err := windows.UTF16PtrFromString("runas")
	if err != nil {
		return -1, err
	}
	filePtr, err := windows.UTF16PtrFromString(exePath)
	if err != nil {
		return -1, err
	}
	paramsPtr, err := windows.UTF16PtrFromString(params)
	if err != nil {
		return -1, err
	}
	dirPtr, err := windows.UTF16PtrFromString(filepath.Dir(exePath))
	if err != nil {
		return -1, err
	}

	sei := shellExecuteInfoW{
		cbSize:       uint32(unsafe.Sizeof(shellExecuteInfoW{})),
		fMask:        seeMaskNoCloseProcess,
		lpVerb:       verbPtr,
		lpFile:       filePtr,
		lpParameters: paramsPtr,
		lpDirectory:  dirPtr,
		nShow:        swHide,
	}
	r, _, callErr := procShellExecuteExW.Call(uintptr(unsafe.Pointer(&sei)))
	if r == 0 {
		return -1, fmt.Errorf("UAC 提权启动失败: %w", callErr)
	}
	if sei.hProcess == 0 {
		return 0, nil
	}
	defer windows.CloseHandle(sei.hProcess)

	waitMs := uint32(webviewInstallTimeout / time.Millisecond)
	status, err := windows.WaitForSingleObject(sei.hProcess, waitMs)
	if err != nil {
		return -1, fmt.Errorf("等待安装进程失败: %w", err)
	}
	if status == uint32(windows.WAIT_TIMEOUT) {
		return -1, fmt.Errorf("WebView2 提权安装超时（超过 %v）", webviewInstallTimeout)
	}
	var code uint32
	if err := windows.GetExitCodeProcess(sei.hProcess, &code); err != nil {
		return -1, fmt.Errorf("读取安装退出码失败: %w", err)
	}
	return int(int32(code)), nil
}

func showNativeErrorBox(title, message string) {
	tPtr, _ := windows.UTF16PtrFromString(title)
	mPtr, _ := windows.UTF16PtrFromString(message)
	procMessageBoxW.Call(0, uintptr(unsafe.Pointer(mPtr)), uintptr(unsafe.Pointer(tPtr)), mbOK|mbIconError|mbTopMost)
}

func confirmNativeContinueBox(title, message string) bool {
	tPtr, _ := windows.UTF16PtrFromString(title)
	mPtr, _ := windows.UTF16PtrFromString(message)
	ret, _, _ := procMessageBoxW.Call(0, uintptr(unsafe.Pointer(mPtr)), uintptr(unsafe.Pointer(tPtr)), mbYesNo|mbIconWarning|mbTopMost)
	return ret == idYes
}

var (
	progressClassOnce sync.Once
	progressClassName = "MYTWebView2InstallProgressWnd"
	progressWndProcCB = syscall.NewCallback(func(hwnd uintptr, msg uint32, wParam, lParam uintptr) uintptr {
		switch msg {
		case wmCtlColorStatic:
			// 返回真实系统窗口底色画刷，使静态文本与白底窗口融为一体
			brush, _, _ := procGetSysColorBrush.Call(colorWindow)
			return brush
		case wmClose:
			procDestroyWindow.Call(hwnd)
			return 0
		case wmDestroy:
			procPostQuitMessage.Call(0)
			return 0
		}
		ret, _, _ := procDefWindowProcW.Call(hwnd, uintptr(msg), wParam, lParam)
		return ret
	})
)

// showNativeProgressWindow 创建轻量原生 Win32 居中等待窗，避免静默安装期间用户误以为程序无响应。
func showNativeProgressWindow(title, message string) func() {
	hwndCh := make(chan uintptr, 1)
	doneCh := make(chan struct{})

	go func() {
		runtime.LockOSThread()
		defer runtime.UnlockOSThread()
		defer close(doneCh)

		hInst, _, _ := procGetModuleHandleW.Call(0)
		clsPtr, _ := windows.UTF16PtrFromString(progressClassName)
		progressClassOnce.Do(func() {
			wc := wndClassExW{
				cbSize:        uint32(unsafe.Sizeof(wndClassExW{})),
				lpfnWndProc:   progressWndProcCB,
				hInstance:     hInst,
				hbrBackground: uintptr(colorWindow + 1),
				lpszClassName: clsPtr,
			}
			procRegisterClassExW.Call(uintptr(unsafe.Pointer(&wc)))
		})

		const winW, winH = 440, 132
		scrW, _, _ := procGetSystemMetrics.Call(smCXScreen)
		scrH, _, _ := procGetSystemMetrics.Call(smCYScreen)
		x := (int(scrW) - winW) / 2
		y := (int(scrH) - winH) / 2
		if x < 0 {
			x = 100
		}
		if y < 0 {
			y = 100
		}

		titlePtr, _ := windows.UTF16PtrFromString(title)
		hwnd, _, _ := procCreateWindowExW.Call(
			wsExTopMost|wsExToolWindow,
			uintptr(unsafe.Pointer(clsPtr)),
			uintptr(unsafe.Pointer(titlePtr)),
			wsCaption|wsVisible,
			uintptr(x), uintptr(y), winW, winH,
			0, 0, hInst, 0,
		)
		hwndCh <- hwnd
		if hwnd == 0 {
			return
		}

		staticPtr, _ := windows.UTF16PtrFromString("STATIC")
		msgPtr, _ := windows.UTF16PtrFromString(message)
		lbl, _, _ := procCreateWindowExW.Call(
			0,
			uintptr(unsafe.Pointer(staticPtr)),
			uintptr(unsafe.Pointer(msgPtr)),
			wsChild|wsVisible|ssCenter,
			20, 32, winW-56, 56,
			hwnd, 0, hInst, 0,
		)

		var customFont uintptr
		if lbl != 0 {
			fontFace, _ := windows.UTF16PtrFromString("Microsoft YaHei UI")
			fontHeight := int32(-16)
			customFont, _, _ = procCreateFontW.Call(
				uintptr(fontHeight),
				0, 0, 0, 400, 0, 0, 0, 1, 0, 0, 0, 0,
				uintptr(unsafe.Pointer(fontFace)),
			)
			if customFont != 0 {
				procSendMessageW.Call(lbl, wmSetFont, customFont, 1)
			} else if defFont, _, _ := procGetStockObject.Call(defaultGUIFont); defFont != 0 {
				procSendMessageW.Call(lbl, wmSetFont, defFont, 1)
			}
		}

		procShowWindow.Call(hwnd, swShow)
		procUpdateWindow.Call(hwnd)

		var m winMsg
		for {
			r, _, _ := procGetMessageW.Call(uintptr(unsafe.Pointer(&m)), 0, 0, 0)
			if int32(r) <= 0 {
				break
			}
			procTranslateMessage.Call(uintptr(unsafe.Pointer(&m)))
			procDispatchMessageW.Call(uintptr(unsafe.Pointer(&m)))
		}
		if customFont != 0 {
			procDeleteObject.Call(customFont)
		}
	}()

	hwnd := <-hwndCh
	var closeOnce sync.Once
	return func() {
		closeOnce.Do(func() {
			if hwnd != 0 {
				procPostMessageW.Call(hwnd, wmClose, 0, 0)
			}
			<-doneCh
		})
	}
}
