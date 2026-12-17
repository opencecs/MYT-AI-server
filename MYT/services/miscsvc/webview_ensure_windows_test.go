//go:build windows

package miscsvc

import (
	"errors"
	"os"
	"path/filepath"
	"testing"
)

func TestEnsureWebviewRuntime_AlreadyValid(t *testing.T) {
	runCalled := false
	ok := ensureWebviewRuntimeWithDeps(t.TempDir(), webviewEnsureDeps{
		checkVersion: func() WebviewVersionInfo {
			return WebviewVersionInfo{Version: "131.0.2903.112", Installed: true, TooOld: false}
		},
		findInstaller: func(string) string {
			t.Fatal("版本满足时不应扫描离线安装包")
			return ""
		},
		runInstaller: func(string) (int, error) {
			runCalled = true
			return 0, nil
		},
		showProgress:    func(string, string) func() { return func() {} },
		showError:       func(string, string) { t.Fatal("不应弹错") },
		confirmContinue: func(string, string) bool { t.Fatal("不应弹确认"); return false },
	})
	if !ok || runCalled {
		t.Fatalf("期望直接放行，实际 ok=%v runCalled=%v", ok, runCalled)
	}
}

func TestEnsureWebviewRuntime_MissingAndInstallSucceeds(t *testing.T) {
	checks := 0
	progressShown := false
	progressClosed := false
	var installedPath string

	ok := ensureWebviewRuntimeWithDeps("C:\\app", webviewEnsureDeps{
		checkVersion: func() WebviewVersionInfo {
			checks++
			if checks == 1 {
				return WebviewVersionInfo{}
			}
			return WebviewVersionInfo{Version: "134.0.3124.51", Installed: true, TooOld: false}
		},
		findInstaller: func(string) string {
			return "C:\\app\\runtime\\" + WebviewOfflineInstallerName
		},
		runInstaller: func(p string) (int, error) {
			installedPath = p
			return 0, nil
		},
		showProgress: func(string, string) func() {
			progressShown = true
			return func() { progressClosed = true }
		},
		showError:       func(string, string) { t.Fatal("安装成功后不应弹错") },
		confirmContinue: func(string, string) bool { t.Fatal("安装成功后不应弹确认"); return false },
	})
	if !ok || !progressShown || !progressClosed || checks != 2 || installedPath == "" {
		t.Fatalf("离线安装成功流程异常: ok=%v shown=%v closed=%v checks=%d path=%q",
			ok, progressShown, progressClosed, checks, installedPath)
	}
}

func TestEnsureWebviewRuntime_MissingAndNoInstaller(t *testing.T) {
	errShown := false
	ok := ensureWebviewRuntimeWithDeps(t.TempDir(), webviewEnsureDeps{
		checkVersion:    func() WebviewVersionInfo { return WebviewVersionInfo{} },
		findInstaller:   func(string) string { return "" },
		runInstaller:    func(string) (int, error) { t.Fatal("无安装包不应执行"); return 0, nil },
		showProgress:    func(string, string) func() { return func() {} },
		showError:       func(string, string) { errShown = true },
		confirmContinue: func(string, string) bool { return false },
	})
	if ok || !errShown {
		t.Fatalf("期望未装且无离线包时弹错并中止启动，实际 ok=%v errShown=%v", ok, errShown)
	}
}

func TestEnsureWebviewRuntime_TooOldAndNoInstallerContinues(t *testing.T) {
	ok := ensureWebviewRuntimeWithDeps(t.TempDir(), webviewEnsureDeps{
		checkVersion: func() WebviewVersionInfo {
			return WebviewVersionInfo{Version: "105.0.1343.53", Installed: true, TooOld: true}
		},
		findInstaller:   func(string) string { return "" },
		runInstaller:    func(string) (int, error) { t.Fatal("无安装包不应执行"); return 0, nil },
		showProgress:    func(string, string) func() { return func() {} },
		showError:       func(string, string) { t.Fatal("旧版无离线包应放行交前端提示，不应硬弹窗中止") },
		confirmContinue: func(string, string) bool { return false },
	})
	if !ok {
		t.Fatal("旧版且无离线包时应放行启动")
	}
}

func TestEnsureWebviewRuntime_TooOldUpgradeFailedAsksConfirm(t *testing.T) {
	asked := false
	ok := ensureWebviewRuntimeWithDeps("C:\\app", webviewEnsureDeps{
		checkVersion: func() WebviewVersionInfo {
			return WebviewVersionInfo{Version: "105.0.1343.53", Installed: true, TooOld: true}
		},
		findInstaller: func(string) string { return "C:\\app\\runtime\\" + WebviewOfflineInstallerName },
		runInstaller:  func(string) (int, error) { return 1603, errors.New("fatal error") },
		showProgress:  func(string, string) func() { return func() {} },
		showError:     func(string, string) { t.Fatal("已有旧版时应弹确认框而非直接报错退出") },
		confirmContinue: func(string, string) bool {
			asked = true
			return true
		},
	})
	if !asked || !ok {
		t.Fatalf("期望升级失败后询问用户并遵循选择，实际 asked=%v ok=%v", asked, ok)
	}
}

func TestEnsureWebviewRuntime_MissingInstallFailedAborts(t *testing.T) {
	errShown := false
	ok := ensureWebviewRuntimeWithDeps("C:\\app", webviewEnsureDeps{
		checkVersion:    func() WebviewVersionInfo { return WebviewVersionInfo{} },
		findInstaller:   func(string) string { return "C:\\app\\runtime\\" + WebviewOfflineInstallerName },
		runInstaller:    func(string) (int, error) { return 1603, nil },
		showProgress:    func(string, string) func() { return func() {} },
		showError:       func(string, string) { errShown = true },
		confirmContinue: func(string, string) bool { return true },
	})
	if ok || !errShown {
		t.Fatalf("期望全新安装失败后弹错并退出，实际 ok=%v errShown=%v", ok, errShown)
	}
}

func TestFindOfflineWebviewInstaller_RejectsSmallBootstrapper(t *testing.T) {
	dir := t.TempDir()
	runtimeDir := filepath.Join(dir, "runtime")
	if err := os.MkdirAll(runtimeDir, 0o755); err != nil {
		t.Fatal(err)
	}
	target := filepath.Join(runtimeDir, WebviewOfflineInstallerName)
	// 写一个 1KB 假文件，模拟 1.8MB 在线引导器 → 应被体积下限拦截
	if err := os.WriteFile(target, make([]byte, 1024), 0o644); err != nil {
		t.Fatal(err)
	}
	if got := findOfflineWebviewInstaller(dir); got != "" {
		t.Fatalf("体积不足的假文件不应被识别为离线安装包，got=%q", got)
	}

	// 稀疏截断到 12MB → 应正常命中
	f, err := os.OpenFile(target, os.O_WRONLY, 0o644)
	if err != nil {
		t.Fatal(err)
	}
	if err := f.Truncate(minOfflineInstallerSize + 1024); err != nil {
		f.Close()
		t.Fatal(err)
	}
	f.Close()

	if got := findOfflineWebviewInstaller(dir); got != filepath.Clean(target) {
		t.Fatalf("期望命中 %q，实际 got=%q", filepath.Clean(target), got)
	}
}
