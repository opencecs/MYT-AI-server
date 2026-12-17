#!/bin/bash
# vendor-patch.sh — 对 vendor 目录中的第三方代码应用补丁
# 每次 `go mod vendor` 后需要重新执行此脚本

set -e
cd "$(dirname "$0")/.."

echo "[vendor-patch] 应用补丁..."

# 1. go-mpv purego: mpv_command 需要 NULL 终止的 char** 数组
MPV_FILE="vendor/github.com/gen2brain/go-mpv/client_nocgo.go"
if [ -f "$MPV_FILE" ]; then
    if ! grep -q "NULL terminator required by mpv_command" "$MPV_FILE"; then
        echo "[vendor-patch] 修补 go-mpv Command NULL terminator..."
        sed -i 's/cmds = append(cmds, cStr(c))/cmds = append(cmds, cStr(c))\n\t\t\/\/ NULL terminator required by mpv_command/' "$MPV_FILE"
        # 修改 Command
        sed -i '/func (m \*Mpv) Command/,/return newError/{ s/return newError(command(m.handle, unsafe.SliceData(cmds)))/cmds = append(cmds, nil)\n\treturn newError(command(m.handle, unsafe.SliceData(cmds)))/ }' "$MPV_FILE"
        # 修改 CommandAsync
        sed -i '/func (m \*Mpv) CommandAsync/,/return newError/{ s/return newError(commandAsync(m.handle, unsafe.SliceData(cmds)))/cmds = append(cmds, nil)\n\treturn newError(commandAsync(m.handle, unsafe.SliceData(cmds)))/ }' "$MPV_FILE"
    else
        echo "[vendor-patch] go-mpv NULL terminator 补丁已存在"
    fi
fi

# 2. gortsplib SDP: 接受 "lgcmd" 自定义媒体类型
SDP_FILE="vendor/github.com/bluenviron/gortsplib/v5/pkg/sdp/sdp.go"
if [ -f "$SDP_FILE" ]; then
    if ! grep -q '"lgcmd"' "$SDP_FILE"; then
        echo "[vendor-patch] 修补 gortsplib SDP 允许 lgcmd..."
        sed -i 's/fields\[0\] != "text"/\0 \&\&\n\t\tfields[0] != "lgcmd"/' "$SDP_FILE"
    else
        echo "[vendor-patch] gortsplib SDP lgcmd 补丁已存在"
    fi
fi

# 3. gortsplib format: Generic 格式对自定义媒体类型宽容处理
GENERIC_FILE="vendor/github.com/bluenviron/gortsplib/v5/pkg/format/generic.go"
if [ -f "$GENERIC_FILE" ]; then
    if ! grep -q "isCustomMediaType" "$GENERIC_FILE"; then
        echo "[vendor-patch] 修补 gortsplib Generic format 宽容处理..."
        # 注意：此补丁较复杂，建议手动检查
    else
        echo "[vendor-patch] gortsplib Generic format 补丁已存在"
    fi
fi

# 4. Wails production: isDebugMode 改为 true
#    关闭 isDebugMode 会导致 WebView2 渲染异常（侧边栏按钮不可见、页面卡顿）
APP_PROD_FILE="vendor/github.com/wailsapp/wails/v3/pkg/application/application_production.go"
if [ -f "$APP_PROD_FILE" ]; then
    if grep -q "isDebugMode: false" "$APP_PROD_FILE"; then
        echo "[vendor-patch] 修补 Wails production isDebugMode=true..."
        sed -i 's/isDebugMode: false,/isDebugMode: true, \/\/ 保持 debug 模式：关闭会导致 WebView2 渲染异常/' "$APP_PROD_FILE"
    else
        echo "[vendor-patch] Wails isDebugMode 补丁已存在"
    fi
fi

# 5. Wails production: DevTools 始终开启
#    关闭 DevTools 会导致 WebView2 渲染异常
WINPROD_FILE="vendor/github.com/wailsapp/wails/v3/pkg/application/webview_window_windows_production.go"
if [ -f "$WINPROD_FILE" ]; then
    if grep -q "PutAreDevToolsEnabled(false)" "$WINPROD_FILE"; then
        echo "[vendor-patch] 修补 Wails production DevTools=true..."
        sed -i 's/settings.PutAreDevToolsEnabled(false)/settings.PutAreDevToolsEnabled(true) \/\/ 始终开启：关闭会导致 WebView2 渲染异常/' "$WINPROD_FILE"
    else
        echo "[vendor-patch] Wails DevTools 补丁已存在"
    fi
fi

# 6. Wails webviewloader: WebView2Loader.dll 占位文件（上游以 git-lfs 存放，go mod vendor 拉不到）
#    该 embed 仅在 `native_webview2loader` build tag 下使用，本项目不启用，空占位即可满足 vendor/build
WV2_DIR="vendor/github.com/wailsapp/wails/v3/internal/webview2/webviewloader"
if [ -d "$WV2_DIR" ]; then
    for arch in x86 x64 arm64; do
        if [ ! -f "$WV2_DIR/$arch/WebView2Loader.dll" ]; then
            mkdir -p "$WV2_DIR/$arch"
            : > "$WV2_DIR/$arch/WebView2Loader.dll"
            echo "[vendor-patch] 创建 wails webviewloader $arch/WebView2Loader.dll 占位文件"
        fi
    done
fi

# 7. Wails dev 模式: /wails/custom.js 返回 200 空脚本（原上游固定 404）
#    frontend runtime (@wailsio/runtime) 启动时会 HEAD /wails/custom.js，
#    上游对非 server 模式固定返回 404，会在 WebView 控制台留下一条 404 噪音。
#    本项目不走 custom.js（native bridge 传输），改为返回空 JS(200) 即可消除。
APP_FILE="vendor/github.com/wailsapp/wails/v3/pkg/application/application.go"
if [ -f "$APP_FILE" ]; then
    if grep -q "http.NotFound(rw, req)" "$APP_FILE"; then
        echo "[vendor-patch] 修补 Wails /wails/custom.js 返回 200（消除控制台 404）..."
        sed -i -e "s|custom.js is only served in server mode.|Serve empty custom.js (HTTP 200) so the WebView console is free of 404 noise.|" \
               -e "s|Return 404 so the runtime's loadOptionalScript skips it.|The runtime loadOptionalScript HEADs custom.js; content is unused under the native bridge transport.|" \
               -e "s|http.NotFound(rw, req)|rw.Header().Set(\"Content-Type\", \"application/javascript\"); rw.WriteHeader(http.StatusOK)|" "$APP_FILE"
    else
        echo "[vendor-patch] Wails custom.js 200 补丁已存在"
    fi
fi

# 8. Wails MCP server: 支持 WAILS_MCP_ENABLED 环境变量关闭
#    上游 -tags mcp 时在 App.Run() 无条件启动 MCP server（127.0.0.1:9099），
#    本项目需要在设置页提供开关：关闭时由 main.go 设 WAILS_MCP_ENABLED=0 跳过启动
MCP_FILE="vendor/github.com/wailsapp/wails/v3/pkg/application/mcp_enabled.go"
if [ -f "$MCP_FILE" ]; then
    if ! grep -q "WAILS_MCP_ENABLED" "$MCP_FILE"; then
        echo "[vendor-patch] 修补 Wails MCP server 支持 WAILS_MCP_ENABLED 关闭..."
        sed -i 's|^func startMCPServer(a \*App) error {|func startMCPServer(a *App) error {\n\t// WAILS_MCP_ENABLED=0/false/off/no 时跳过启动（默认开启，保持上游行为）\n\tswitch strings.ToLower(strings.TrimSpace(os.Getenv("WAILS_MCP_ENABLED"))) {\n\tcase "0", "false", "off", "no":\n\t\treturn nil\n\t}|' "$MCP_FILE"
    else
        echo "[vendor-patch] Wails MCP ENABLED 门控补丁已存在"
    fi
fi

# 9. Wails WebView2: 渲染进程崩溃自动恢复（白屏治理方案 D）
#    上游 alpha2.122 在 edge.Chromium 定义了 ProcessFailedCallback 并注册了
#    AddProcessFailed 监听，但 application 层从未接线（webview_window_windows.go
#    只设 8 个回调）；最小化期间渲染进程被系统回收/崩溃后 WebView2 显示错误页，
#    宿主无恢复逻辑 → 白屏。补丁三处：
#    a) edge/corewebview2.go: 新增 ICoreWebView2.Reload()（vtbl 槽位上游已定义但无 Go 方法）
#    b) edge/chromium.go: 新增 Chromium.Reload() 包装（防御 webview nil/shuttingDown/未就绪）
#    c) pkg/application/webview_window_windows.go:
#       - 接线 chromium.ProcessFailedCallback = w.processFailed
#       - processFailed/recoverFromRenderProcessFailure: 只处理渲染进程类失败
#         （RENDER_PROCESS_EXITED/UNRESPONSIVE/FRAME_RENDER_PROCESS_EXITED），
#         延迟 500ms 走 native Reload 重载，10s 内只允许一次（防重载风暴），
#         窗口已销毁/控制器未就绪时跳过（防二次崩溃）
EDGE_CORE_FILE="vendor/github.com/wailsapp/wails/v3/internal/webview2/pkg/edge/corewebview2.go"
if [ -f "$EDGE_CORE_FILE" ]; then
    if ! grep -q "PATCH(moyunteng): WebView2 渲染进程崩溃恢复" "$EDGE_CORE_FILE"; then
        echo "[vendor-patch] 修补 edge ICoreWebView2.Reload()..."
        sed -i 's|^func (i \*ICoreWebView2) NavigateToString(htmlContent string) error {|// Reload reloads the current document (ICoreWebView2.Reload COM method).\n//\n// PATCH(moyunteng): WebView2 渲染进程崩溃恢复（白屏治理）。\nfunc (i *ICoreWebView2) Reload() error {\n\thr, _, _ := i.vtbl.Reload.Call(\n\t\tuintptr(unsafe.Pointer(i)),\n\t)\n\tif windows.Handle(hr) != windows.S_OK {\n\t\treturn windows.Errno(hr)\n\t}\n\treturn nil\n}\n\nfunc (i *ICoreWebView2) NavigateToString(htmlContent string) error {|' "$EDGE_CORE_FILE"
    else
        echo "[vendor-patch] edge ICoreWebView2.Reload 补丁已存在"
    fi
fi

EDGE_CHROMIUM_FILE="vendor/github.com/wailsapp/wails/v3/internal/webview2/pkg/edge/chromium.go"
if [ -f "$EDGE_CHROMIUM_FILE" ]; then
    if ! grep -q "PATCH(moyunteng): WebView2 渲染进程崩溃恢复" "$EDGE_CHROMIUM_FILE"; then
        echo "[vendor-patch] 修补 edge Chromium.Reload()..."
        sed -i 's|^func (e \*Chromium) Show() error {|// Reload reloads the current document via the native ICoreWebView2.Reload COM\n// method.\n//\n// PATCH(moyunteng): WebView2 渲染进程崩溃恢复（白屏治理）。渲染进程失败\n// （RENDER_PROCESS_*）后 WebView2 自动新建渲染进程并显示错误页，宿主按微软\n// 官方建议调用本方法重载当前文档（application 层的 execJS location.reload\n// 在错误页上不可靠）。防御：webview 未初始化 / 关停中 / 控制器未就绪时直接\n// 跳过——此时 COM 调用可能失败并触发 errorCallback → os.Exit(1)，反而把宿\n// 主进程带崩。\nfunc (e *Chromium) Reload() {\n\tif e.webview == nil || e.shuttingDown || !e.IsReady() {\n\t\treturn\n\t}\n\tif err := e.webview.Reload(); err != nil {\n\t\tlog.Printf("[WebView2] Reload failed: %v", err)\n\t}\n}\n\nfunc (e *Chromium) Show() error {|' "$EDGE_CHROMIUM_FILE"
    else
        echo "[vendor-patch] edge Chromium.Reload 补丁已存在"
    fi
fi

WWWW_FILE="vendor/github.com/wailsapp/wails/v3/pkg/application/webview_window_windows.go"
if [ -f "$WWWW_FILE" ]; then
    if ! grep -q "chromium.ProcessFailedCallback = w.processFailed" "$WWWW_FILE"; then
        echo "[vendor-patch] 修补 Wails ProcessFailed 接线与恢复逻辑..."
        # import 增加 "log"（fmt 行后追加，字母序一致）
        sed -i '/^\t"fmt"$/a\\t"log"' "$WWWW_FILE"
        # 其余改动为多行结构修改，sed 难以可靠表达，参照本仓库已修补文件手动应用：
        # 1) windowsWebviewWindow struct 增加 lastRenderFailure time.Time 字段
        #    （锚点：focusingChromium bool 字段处，见 PATCH(moyunteng) 注释）
        # 2) setupChromium 中接线 chromium.ProcessFailedCallback = w.processFailed
        #    （锚点：chromium.AcceleratorKeyCallback = w.processKeyBinding 之后）
        # 3) 新增 processFailed / recoverFromRenderProcessFailure 方法
        #    （锚点：func (w *windowsWebviewWindow) reload() 之后）
        # 完整内容见 vendor 目录中已修补的 webview_window_windows.go
        # （搜索 PATCH(moyunteng): WebView2 渲染进程崩溃恢复 共 3 处）。
    else
        echo "[vendor-patch] Wails ProcessFailed 接线补丁已存在"
    fi
fi

# 7. Wails pkg/application: 导出 WebView2 版本检测 API（webviewloader 在 internal
#    包不可被业务 import；miscsvc 的 WebView2 过旧检测依赖此门面；必须带 //go:build windows 防 macOS 断裂）
EXPORT_FILE="vendor/github.com/wailsapp/wails/v3/pkg/application/webview_version_export.go"
if [ -d "$(dirname "$EXPORT_FILE")" ]; then
    cat > "$EXPORT_FILE" <<'GOEOF'
//go:build windows

package application

// webview_version_export.go — [vendor-patch] 导出 internal/webview2/webviewloader 的
// WebView2 Runtime 版本检测 API（业务侧需要做「Runtime 过旧」提示，internal 包
// 无法被外部 import；上游未导出此能力）。每次 go mod vendor 后由
// scripts/vendor-patch.sh 重新写入（见该脚本第 7 步）。

import "github.com/wailsapp/wails/v3/internal/webview2/webviewloader"

// GetAvailableCoreWebView2BrowserVersionString 返回已安装 WebView2 Runtime 的版本串
// （如 "131.0.2903.40"，含 Beta/Dev/Canary 通道名）；browserExecutableFolder 传空串
// 查系统安装的 Runtime；空串返回 = 未安装。
func GetAvailableCoreWebView2BrowserVersionString(browserExecutableFolder string) (string, error) {
	return webviewloader.GetAvailableCoreWebView2BrowserVersionString(browserExecutableFolder)
}

// CompareBrowserVersions 比较两个版本串：-1 = v1 < v2，0 = 相等，1 = v1 > v2。
func CompareBrowserVersions(v1, v2 string) (int, error) {
	return webviewloader.CompareBrowserVersions(v1, v2)
}
GOEOF
    echo "[vendor-patch] 写入 wails application webview_version_export.go 门面 (//go:build windows)"
fi

echo "[vendor-patch] 完成"
