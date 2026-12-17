//go:build windows

package miscsvc

import (
	"fmt"
	"log"
	"os"
	"path/filepath"
)

// WebviewOfflineInstallerName 微软官方 x64 Evergreen 离线独立安装包文件名。
const WebviewOfflineInstallerName = "MicrosoftEdgeWebView2RuntimeInstallerX64.exe"

// minOfflineInstallerSize 离线安装器体积下限（10MB）：防止把 1.8MB 在线引导器误认作离线包。
const minOfflineInstallerSize int64 = 10 * 1024 * 1024

// webviewEnsureDeps 可注入依赖，便于单元测试覆写系统调用。
type webviewEnsureDeps struct {
	checkVersion    func() WebviewVersionInfo
	findInstaller   func(rootDir string) string
	runInstaller    func(installerPath string) (int, error)
	showProgress    func(title, message string) func()
	showError       func(title, message string)
	confirmContinue func(title, message string) bool
}

func defaultWebviewEnsureDeps() webviewEnsureDeps {
	return webviewEnsureDeps{
		checkVersion:    CheckWebviewVersion,
		findInstaller:   findOfflineWebviewInstaller,
		runInstaller:    runOfflineWebviewInstaller,
		showProgress:    showNativeProgressWindow,
		showError:       showNativeErrorBox,
		confirmContinue: confirmNativeContinueBox,
	}
}

// EnsureWebviewRuntime 启动前检测本机 WebView2 Runtime：
//   - 已安装且版本 ≥ MinWebviewVersion：直接返回 true（零额外开销）
//   - 缺失或版本过旧：若在程序目录（runtime/ 或根目录）找到离线独立安装包，
//     则弹出原生等待窗并静默安装/升级，随后二次复核版本；
//   - 若无离线安装包：完全未安装时弹出原生错误提示并返回 false（优雅退出），
//     已有旧版时返回 true 放行（交由前端顶部警告条提示，不阻断紧急使用）。
func EnsureWebviewRuntime(rootDir string) bool {
	// 首次快速检查：已满足直接放行，零互斥开销
	if info := CheckWebviewVersion(); info.Installed && !info.TooOld {
		return true
	}
	// 多开实例串行化安装，拿到锁后再复检一次（可能已被前一个实例装好）
	unlock := acquireWebviewInstallMutex()
	defer unlock()
	return ensureWebviewRuntimeWithDeps(rootDir, defaultWebviewEnsureDeps())
}

func ensureWebviewRuntimeWithDeps(rootDir string, deps webviewEnsureDeps) bool {
	info := deps.checkVersion()
	if info.Installed && !info.TooOld {
		return true
	}

	if !info.Installed {
		log.Printf("[webview2] 未检测到本机 WebView2 Runtime（最低要求 %s）", MinWebviewVersion)
	} else {
		log.Printf("[webview2] 本机 WebView2 Runtime 版本过旧: %s < %s", info.Version, MinWebviewVersion)
	}

	installerPath := deps.findInstaller(rootDir)
	if installerPath == "" {
		if !info.Installed {
			deps.showError(
				"魔云腾-AI - 缺少运行环境",
				fmt.Sprintf(
					"当前系统未安装 Microsoft Edge WebView2 运行环境（要求版本 ≥ %s），无法启动客户端。\n\n"+
						"解决方法（无需联网）：\n"+
						"1. 使用「魔云腾-AI 完整离线安装包」重新安装；或\n"+
						"2. 将 %s 放入程序目录的 runtime 文件夹后重新启动。",
					MinWebviewVersion, WebviewOfflineInstallerName,
				),
			)
			return false
		}
		log.Printf("[webview2] 未找到本地离线安装包，放行旧版 %s 启动（界面将显示升级提示）", info.Version)
		return true
	}

	action := "安装"
	progressMsg := "未检测到 WebView2 运行环境，正在离线安装（约 10~30 秒），请稍候..."
	if info.Installed {
		action = "升级"
		progressMsg = fmt.Sprintf("检测到旧版 WebView2（%s），正在离线升级运行环境（约 10~30 秒），请稍候...", info.Version)
	}

	log.Printf("[webview2] 发现本地离线安装包，开始静默%s: %s", action, installerPath)
	closeProgress := deps.showProgress("魔云腾-AI", progressMsg)
	exitCode, err := deps.runInstaller(installerPath)
	if closeProgress != nil {
		closeProgress()
	}
	if err != nil {
		log.Printf("[webview2] 离线%s执行异常: exitCode=%d err=%v", action, exitCode, err)
	} else {
		log.Printf("[webview2] 离线%s进程结束: exitCode=%d", action, exitCode)
	}

	// 无论退出码是否为 0/3010，一律以二次检测结果为准（微软安装器在已有更高通道版本时可能返回非零码）
	after := deps.checkVersion()
	if after.Installed && !after.TooOld {
		log.Printf("[webview2] 离线%s成功，当前版本: %s", action, after.Version)
		return true
	}

	detail := fmt.Sprintf("退出码：%d", exitCode)
	if err != nil {
		detail = fmt.Sprintf("退出码：%d，原因：%v", exitCode, err)
	}
	if !after.Installed {
		deps.showError(
			"魔云腾-AI - 运行环境安装失败",
			fmt.Sprintf(
				"WebView2 运行环境离线安装失败（%s）。\n\n"+
					"请尝试右键以「管理员身份」重新运行客户端，或手动双击运行以下安装程序：\n%s",
				detail, installerPath,
			),
		)
		return false
	}

	return deps.confirmContinue(
		"魔云腾-AI - 运行环境升级未完成",
		fmt.Sprintf(
			"WebView2 运行环境离线升级未完成（%s），当前版本仍为 %s（低于建议版本 %s），界面可能显示异常。\n\n"+
				"是否仍尝试继续启动客户端？",
			detail, after.Version, MinWebviewVersion,
		),
	)
}

// findOfflineWebviewInstaller 按优先级查找本地离线独立安装包（跳过体积不足的在线引导器）。
func findOfflineWebviewInstaller(rootDir string) string {
	var dirs []string
	if rootDir != "" {
		dirs = append(dirs, rootDir)
	}
	if exePath, err := os.Executable(); err == nil {
		exeDir := filepath.Dir(exePath)
		if exeDir != "" && exeDir != rootDir {
			dirs = append(dirs, exeDir)
		}
	}

	seen := make(map[string]struct{}, 4)
	for _, dir := range dirs {
		candidates := []string{
			filepath.Join(dir, "runtime", WebviewOfflineInstallerName),
			filepath.Join(dir, WebviewOfflineInstallerName),
		}
		for _, p := range candidates {
			clean := filepath.Clean(p)
			if _, ok := seen[clean]; ok {
				continue
			}
			seen[clean] = struct{}{}
			if st, err := os.Stat(clean); err == nil && !st.IsDir() && st.Size() >= minOfflineInstallerSize {
				return clean
			}
		}
	}
	return ""
}
