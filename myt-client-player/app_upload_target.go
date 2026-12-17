package main

// app_upload_target.go — 侧边栏上传「目标目录」（可选）支持。
//
// 语义：普通文件（非 .apk/.apks/.xapk/.apkm 安装链）上传到容器 /sdcard/upload 后，
// 若配置了目标目录则追加 mv 到目标目录（mkdir -p 幂等建目录）。与主仓
// sdkapi_service_file.go 的 moveToTargetDir 同一命令序列与成功判定语义。
//
// 持久化：侧边栏是 NavigateToString 的 opaque origin 页面，localStorage 不可靠，
// 目标目录写到 %LOCALAPPDATA%\MYT\player\upload-target.json（仿 keymap/kmBaseDir
// 目录约定 + camera_push writeState 原子写），启动时读回，并经 SyncState 的
// uploadDir 字段在侧边栏 NavigationCompleted 时回填输入框。

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
)

// uploadTargetMu 目标目录读写锁（多窗口 = 每窗口独立进程，无跨进程并发，mutex 足够）。
var uploadTargetMu sync.Mutex

// uploadTargetFile 持久化文件路径：LOCALAPPDATA 回退 TEMP 再回退当前目录
// （对照 keymap.go kmBaseDir 的回退顺序），格式 upload-target.json。
func uploadTargetFile() string {
	base := ""
	if v, ok := os.LookupEnv("LOCALAPPDATA"); ok && v != "" {
		base = v
	} else if v, ok := os.LookupEnv("TEMP"); ok && v != "" {
		base = v
	} else {
		base = "."
	}
	return filepath.Join(base, "MYT", "player", "upload-target.json")
}

// loadUploadTargetDir 启动时读回持久化的目标目录（文件缺失/损坏返回 ""）。
func loadUploadTargetDir() string {
	data, err := os.ReadFile(uploadTargetFile())
	if err != nil {
		return ""
	}
	var st struct {
		TargetDir string `json:"targetDir"`
	}
	if json.Unmarshal(data, &st) != nil {
		return ""
	}
	// 兜底再校验一次（防手改配置文件引入穿越路径）
	if d, ok := normalizeUploadTargetDir(st.TargetDir); ok {
		return d
	}
	return ""
}

// setUploadTargetDir 校验并设置 App 级目标目录 + 落盘持久化。
// 校验失败（非法路径）忽略该次设置，保留原值。
func setUploadTargetDir(a *App, dir string) {
	dir, ok := normalizeUploadTargetDir(dir)
	if !ok {
		return
	}
	a.UploadTargetDir.Store(&dir)
	uploadTargetMu.Lock()
	defer uploadTargetMu.Unlock()
	data, _ := json.Marshal(map[string]string{"targetDir": dir})
	tmp := uploadTargetFile() + ".tmp"
	if os.MkdirAll(filepath.Dir(tmp), 0o755) == nil {
		if os.WriteFile(tmp, data, 0o644) == nil {
			os.Rename(tmp, uploadTargetFile())
		}
	}
}

// uploadTargetDir 读取当前目标目录（stateJSON 用，""=默认 /sdcard/upload）。
func uploadTargetDir(a *App) string {
	if v := a.UploadTargetDir.Load(); v != nil {
		return *v
	}
	return ""
}

// normalizeUploadTargetDir 目标目录规范化校验：去空白、去尾斜杠；
// 必须 / 开头（设备端 POSIX 绝对路径）且不含 ..（防路径穿越）。
// 空串合法（= 未指定，返回 ok=true）；非法返回 ok=false。
func normalizeUploadTargetDir(dir string) (string, bool) {
	dir = strings.TrimSpace(dir)
	if dir == "" {
		return "", true
	}
	if !strings.HasPrefix(dir, "/") || strings.Contains(dir, "..") {
		return "", false
	}
	return strings.TrimSuffix(dir, "/"), true
}

// shellQuote POSIX shell 单引号包裹转义：' → '\''（闭合引号 + 转义引号 + 重开引号），
// 使用户输入的目标目录/文件名中的单引号、空格等元字符安全嵌入容器 shell 命令串。
// （对照主仓 sdkapi_service_file.go shellQuote）
func shellQuote(s string) string {
	return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'"
}

// moveFileToTargetDir 把已上传到 /sdcard/upload 的文件挪到目标目录（容器内 shell）。
// 命令序列 mkdir -p → mv -f（81 shell 的 exitCode/stdout 回显均不可靠，mv 只发不看
// 输出），落位确认走独立通道：MYTOS files?list=<targetDir> 列表里看到目标文件名才算
// 成功（对齐主仓 sdkapi_service_file.go moveToTargetDir 的列表确认语义）。
// 失败 best-effort rm -f 清 upload 残留（不删 target：mv 原子，误删已存在同名文件
// 反而破坏数据）。
func (a *App) moveFileToTargetDir(remotePath, targetDir, fileName string, onStatus uploadStatus) error {
	target := targetDir + "/" + fileName
	cmd := fmt.Sprintf("mkdir -p %s && mv -f %s %s",
		shellQuote(targetDir), shellQuote(remotePath), shellQuote(target))

	onStatus(fileName, "正在移动到 "+targetDir+"...", 85, false, nil)
	_, _ = a.sdkExec(cmd) // mv 只发不看结果：输出判定不可靠，落位由列表确认

	ok, err := a.listDeviceEntries(targetDir, fileName)
	if err != nil {
		go a.sdkExec(fmt.Sprintf("rm -f %s", shellQuote(remotePath)))
		return fmt.Errorf("移动文件到 %s 失败: 列表确认不可用: %w", targetDir, err)
	}
	if !ok {
		go a.sdkExec(fmt.Sprintf("rm -f %s", shellQuote(remotePath)))
		return fmt.Errorf("移动文件到 %s 失败: 列表确认未发现目标文件 %s", targetDir, fileName)
	}
	return nil
}
