package config

import (
	"encoding/json"
	"fmt"
	"log"
	"os"
	"path/filepath"
	"strings"

	"github.com/moyunteng/myt/internal/util"
)

// --- Token & 认证凭证 ---

// SetToken 保存授权 token（内存 + 立即落档）。
func (m *Manager) SetToken(token string) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.config.Token = token
}

// GetToken 返回当前授权 token。
func (m *Manager) GetToken() string {
	m.mu.RLock()
	defer m.mu.RUnlock()
	return m.config.Token
}

// GetAuthCredentials 返回魔云腾账号密码。
func (m *Manager) GetAuthCredentials() (username, password string) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	return m.config.AuthUsername, m.config.AuthPassword
}

// SetAuthCredentials 保存账号密码并立即落档。
func (m *Manager) SetAuthCredentials(username, password string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.config.AuthUsername = username
	m.config.AuthPassword = password
	return m.writeConfigLocked()
}

// ClearAuthCredentials 清除账号密码。
func (m *Manager) ClearAuthCredentials() error {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.config.AuthUsername = ""
	m.config.AuthPassword = ""
	return m.writeConfigLocked()
}

func (m *Manager) credentialsPath() string {
	return filepath.Join(m.root, "config", "credentials.json")
}

// GetRememberedCredentials 读取「记住密码」凭据文件（独立于 config.json）。
func (m *Manager) GetRememberedCredentials() (username, password string) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	var cred struct {
		Username string `json:"username"`
		Password string `json:"password"`
	}
	if err := m.readJSON(m.credentialsPath(), &cred); err == nil {
		return cred.Username, cred.Password
	}
	return "", ""
}

// SetRememberedCredentials 写入「记住密码」凭据文件。
func (m *Manager) SetRememberedCredentials(username, password string) error {
	cred := struct {
		Username string `json:"username"`
		Password string `json:"password"`
	}{Username: username, Password: password}
	return m.writeJSON(m.credentialsPath(), cred)
}

// ClearRememberedCredentials 删除「记住密码」凭据文件。
func (m *Manager) ClearRememberedCredentials() {
	_ = os.Remove(m.credentialsPath())
}

// --- 镜像缓存 mirror_cache.json ---

func (m *Manager) mirrorCachePath() string {
	return filepath.Join(m.root, "data", "mirror_cache.json")
}

// SetMirrorCache 覆写镜像缓存文件。
func (m *Manager) SetMirrorCache(items []util.MirrorItem) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if err := m.writeJSON(m.mirrorCachePath(), items); err != nil {
		log.Printf("写入镜像缓存失败: %v", err)
	}
}

// GetMirrorCache 读取镜像缓存文件（未命中返回 nil）。
func (m *Manager) GetMirrorCache() []util.MirrorItem {
	m.mu.RLock()
	defer m.mu.RUnlock()
	path := m.mirrorCachePath()
	data, err := os.ReadFile(path)
	if err != nil {
		return nil
	}
	var items []util.MirrorItem
	if err := json.Unmarshal(data, &items); err != nil {
		return nil
	}
	return items
}

// --- AppConfig 设置项相关方法 ---

// GetDataStoragePath 返回数据存储目录（未配置时为程序根目录）。
func (m *Manager) GetDataStoragePath() string {
	m.mu.RLock()
	defer m.mu.RUnlock()
	if m.config.DataStoragePath != "" {
		return m.config.DataStoragePath
	}
	return m.root
}

// SetDataStoragePath 设置数据存储目录。
func (m *Manager) SetDataStoragePath(newPath string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if newPath == "" {
		return nil
	}
	m.config.DataStoragePath = newPath
	return m.writeConfigLocked()
}

// GetImageStoragePath 返回配置的镜像存储目录（空串 = 未配置，由调用方决定兜底）。
func (m *Manager) GetImageStoragePath() string {
	m.mu.RLock()
	defer m.mu.RUnlock()
	return m.config.ImageStoragePath
}

// SetImageStoragePath 设置镜像存储目录并持久化。
// 只切换路径，不迁移旧镜像文件（方案 A：旧文件留在原处，列表只扫描新目录）。
func (m *Manager) SetImageStoragePath(newPath string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.config.ImageStoragePath = newPath
	return m.writeConfigLocked()
}

// GetAutoStart 返回开机自启开关。
func (m *Manager) GetAutoStart() bool {
	m.mu.RLock()
	defer m.mu.RUnlock()
	return m.config.AutoStart
}

// SetAutoStart 设置开机自启开关。
func (m *Manager) SetAutoStart(enabled bool) error {
	m.mu.Lock()
	m.config.AutoStart = enabled
	cfgErr := m.writeConfigLocked()
	m.mu.Unlock()

	if cfgErr != nil {
		return cfgErr
	}
	if enabled {
		return enableAutoStart()
	}
	return disableAutoStart()
}

// GetCloseBehavior 返回关闭按钮行为（退出/最小化到托盘）。
func (m *Manager) GetCloseBehavior() string {
	m.mu.RLock()
	defer m.mu.RUnlock()
	return m.config.CloseBehavior
}

// SetCloseBehavior 设置关闭按钮行为。
func (m *Manager) SetCloseBehavior(behavior string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.config.CloseBehavior = behavior
	return m.writeConfigLocked()
}

// GetDeployMode 返回部署模式："local"（局域网直连设备）或 "public"（走线上服务转发）
func (m *Manager) GetDeployMode() string {
	m.mu.RLock()
	defer m.mu.RUnlock()
	if m.config.DeployMode == "" {
		return "local"
	}
	return m.config.DeployMode
}

// SetDeployMode 设置部署模式并持久化。
// 双列表隔离后，切换模式只改 mode，不清空任何设备数据：
// local/public/v2/v4 各自独立存储（device_list_<mode>.json），
// 切换时由上层按新模式读取对应列表，互不污染、互不丢失。
// 合法值校验：未知值直接拒绝——否则会落到 currentModeLocked 的 local 兜底，
// 却把非法字符串写进 config.json（下次启动模式语义与文件内容不一致）。
func (m *Manager) SetDeployMode(mode string) error {
	switch mode {
	case "local", "public", "v2", "v4":
	default:
		return fmt.Errorf("非法的部署模式: %q", mode)
	}
	m.mu.Lock()
	m.config.DeployMode = mode
	err := m.writeConfigLocked()
	m.mu.Unlock()
	return err
}

// GetLogLevel 返回运行日志级别。
func (m *Manager) GetLogLevel() string {
	m.mu.RLock()
	defer m.mu.RUnlock()
	return m.config.LogLevel
}

// GetTeboxReleaseURL 返回 tebox-release 发布站基地址。
// 基座安装/更新链路（maintenance）与 ROM 页（前端 releaseApi.ts）共用此配置。
// 注意：设置页输入框已移除，正常流程下恒有值（Load 对历史空串做迁移兜底）；
// Wails 方法 SetTeboxReleaseURL 保留（不再有 UI 入口）。
func (m *Manager) GetTeboxReleaseURL() string {
	m.mu.RLock()
	defer m.mu.RUnlock()
	return m.config.TeboxReleaseURL
}

// SetTeboxReleaseURL 设置发布站基地址并持久化（设置页保存后立即生效——
// AppService 层同时重新注入 maintenance 包级变量，无需重启）。
func (m *Manager) SetTeboxReleaseURL(url string) error {
	m.mu.Lock()
	m.config.TeboxReleaseURL = strings.TrimSpace(url)
	err := m.writeConfigLocked()
	m.mu.Unlock()
	return err
}

// SetLogLevel 设置运行日志级别（debug/info/warn/error）。
func (m *Manager) SetLogLevel(level string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.config.LogLevel = level
	return m.writeConfigLocked()
}

// GetAutoCheckUpdate 返回自动检查更新开关。
func (m *Manager) GetAutoCheckUpdate() bool {
	m.mu.RLock()
	defer m.mu.RUnlock()
	return m.config.AutoCheckUpdate
}

// SetAutoCheckUpdate 设置自动检查更新开关。
func (m *Manager) SetAutoCheckUpdate(enabled bool) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.config.AutoCheckUpdate = enabled
	return m.writeConfigLocked()
}

// GetAutoDownloadUpdate 返回自动下载更新开关。
func (m *Manager) GetAutoDownloadUpdate() bool {
	m.mu.RLock()
	defer m.mu.RUnlock()
	return m.config.AutoDownloadUpdate
}

// SetAutoDownloadUpdate 设置自动下载更新开关。
func (m *Manager) SetAutoDownloadUpdate(enabled bool) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.config.AutoDownloadUpdate = enabled
	return m.writeConfigLocked()
}

// GetAutoUpgradeSDK 返回设备 SDK 自动升级开关。
func (m *Manager) GetAutoUpgradeSDK() bool {
	m.mu.RLock()
	defer m.mu.RUnlock()
	return m.config.AutoUpgradeSDK
}

// SetAutoUpgradeSDK 设置设备 SDK 自动升级开关。
func (m *Manager) SetAutoUpgradeSDK(enabled bool) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.config.AutoUpgradeSDK = enabled
	return m.writeConfigLocked()
}

// GetNoSidebar 返回投屏隐藏侧边栏开关。
func (m *Manager) GetNoSidebar() bool {
	m.mu.RLock()
	defer m.mu.RUnlock()
	return m.config.NoSidebar
}

// SetNoSidebar 设置投屏隐藏侧边栏开关。
func (m *Manager) SetNoSidebar(enabled bool) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.config.NoSidebar = enabled
	return m.writeConfigLocked()
}

// GetGpuAccel 返回投屏 GPU 硬件加速开关。新配置默认关闭（初始化时 GpuAccel=false）。
func (m *Manager) GetGpuAccel() bool {
	m.mu.RLock()
	defer m.mu.RUnlock()
	return m.config.GpuAccel
}

// SetGpuAccel 设置投屏 GPU 硬件加速并持久化。
func (m *Manager) SetGpuAccel(enabled bool) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.config.GpuAccel = enabled
	return m.writeConfigLocked()
}

// GetSingleCastScale 返回单台投屏窗口大小（倍率，1.0=画面高基准 1140）。
// 无配置（≤0）默认 0.7：竖屏单台画面 448x798（高度对齐壳子画面 798）。
func (m *Manager) GetSingleCastScale() float64 {
	m.mu.RLock()
	defer m.mu.RUnlock()
	if m.config.SingleCastScale <= 0 {
		return 0.7
	}
	return m.config.SingleCastScale
}

// SetSingleCastScale 设置单台投屏窗口大小并持久化（范围 0.35~1.0，越界裁剪）。
func (m *Manager) SetSingleCastScale(scale float64) error {
	if scale < 0.35 {
		scale = 0.35
	}
	if scale > 1.0 {
		scale = 1.0
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	m.config.SingleCastScale = scale
	return m.writeConfigLocked()
}

// GetScreenshotLevel 返回截图清晰度（9082 level：1低质/2中/3原始；0=默认 1）。
func (m *Manager) GetScreenshotLevel() int {
	m.mu.RLock()
	defer m.mu.RUnlock()
	if m.config.ScreenshotLevel < 1 || m.config.ScreenshotLevel > 3 {
		return 1
	}
	return m.config.ScreenshotLevel
}

// SetScreenshotLevel 设置截图清晰度并持久化（范围 1~3，越界裁剪）。
func (m *Manager) SetScreenshotLevel(level int) error {
	if level < 1 {
		level = 1
	}
	if level > 3 {
		level = 3
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	m.config.ScreenshotLevel = level
	return m.writeConfigLocked()
}

// GetStartAndroidIntervalSec 返回批量开机/重启的串行间隔秒数（0=不排队）。
func (m *Manager) GetStartAndroidIntervalSec() int {
	m.mu.RLock()
	defer m.mu.RUnlock()
	if m.config.StartAndroidIntervalSec < 0 || m.config.StartAndroidIntervalSec > 120 {
		return 0
	}
	return m.config.StartAndroidIntervalSec
}

// SetStartAndroidIntervalSec 设置批量开机/重启串行间隔秒数并持久化（范围 0~120，越界裁剪）。
func (m *Manager) SetStartAndroidIntervalSec(sec int) error {
	if sec < 0 {
		sec = 0
	}
	if sec > 120 {
		sec = 120
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	m.config.StartAndroidIntervalSec = sec
	return m.writeConfigLocked()
}

// GetRefreshBootID 返回开机/重启等操作是否自动刷新 Boot ID（默认 false）。
func (m *Manager) GetRefreshBootID() bool {
	m.mu.RLock()
	defer m.mu.RUnlock()
	return m.config.RefreshBootID
}

// SetRefreshBootID 设置开机/重启刷新 Boot ID 开关并持久化。
func (m *Manager) SetRefreshBootID(enabled bool) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.config.RefreshBootID = enabled
	return m.writeConfigLocked()
}

// GetBatchUploadLocalDir 返回批量上传记忆的本地目录（空串表示使用默认 UploadDir）。
func (m *Manager) GetBatchUploadLocalDir() string {
	m.mu.RLock()
	defer m.mu.RUnlock()
	return m.config.BatchUploadLocalDir
}

// SetBatchUploadLocalDir 设置批量上传记忆的本地目录并持久化（空串表示恢复默认）。
func (m *Manager) SetBatchUploadLocalDir(dir string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.config.BatchUploadLocalDir = dir
	return m.writeConfigLocked()
}

// DefaultScreenshotIntervalSec 截图时间默认轮询间隔（秒）：默认 2 秒，保证开箱即跟随刷新。
const DefaultScreenshotIntervalSec = 2

// GetScreenshotIntervalSec 返回截图时间（后台轮询间隔秒数：1/2/3，0=关闭；默认 2）。
func (m *Manager) GetScreenshotIntervalSec() int {
	m.mu.RLock()
	defer m.mu.RUnlock()
	if m.config.ScreenshotIntervalSec < 0 || m.config.ScreenshotIntervalSec > 3 {
		return DefaultScreenshotIntervalSec
	}
	return m.config.ScreenshotIntervalSec
}

// SetScreenshotIntervalSec 设置截图时间并持久化（仅 1/2/3 有效，其余视为关闭=0）。
func (m *Manager) SetScreenshotIntervalSec(sec int) error {
	if sec != 1 && sec != 2 && sec != 3 {
		sec = 0
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	m.config.ScreenshotIntervalSec = sec
	return m.writeConfigLocked()
}

// migrateScreenshotInterval 旧配置迁移：screenshot_realtime_off(bool) →
// screenshot_interval_sec(int)。
//   - 原始 JSON 未显式包含 screenshot_interval_sec 且 screenshot_realtime_off == true：
//     保留老用户的 1 秒实时设置（迁为 1）；
//   - 原始 JSON 未显式包含 screenshot_interval_sec 且 screenshot_realtime_off == false：
//     保持新默认 2（DefaultScreenshotIntervalSec）；
//   - 原始 JSON 显式包含 screenshot_interval_sec（含显式 0 关闭）：
//     保持已保存的新字段值，不被旧字段覆盖。
// Load() 每次启动都会执行一次（幂等），迁移后旧字段不再写回 config.json。
func (m *Manager) migrateScreenshotInterval(hasIntervalSec bool) {
	if !hasIntervalSec && m.config.ScreenshotRealtimeOff {
		m.config.ScreenshotIntervalSec = 1
	}
	m.config.ScreenshotRealtimeOff = false
}

// GetDevicePasswordsMap 返回 deviceID→密码 全量映射。
func (m *Manager) GetDevicePasswordsMap() map[string]string {
	m.mu.RLock()
	defer m.mu.RUnlock()
	cp := make(map[string]string)
	for k, v := range m.config.DevicePasswords {
		cp[k] = v
	}
	return cp
}

// GetDevicePassword 按设备 IP 查密码（未命中返回空串）。
func (m *Manager) GetDevicePassword(deviceIP string) string {
	m.mu.RLock()
	defer m.mu.RUnlock()
	return m.config.DevicePasswords[deviceIP]
}

// SetDevicePasswordInConfig 保存设备密码到配置。
func (m *Manager) SetDevicePasswordInConfig(deviceID, password string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.config.DevicePasswords == nil {
		m.config.DevicePasswords = make(map[string]string)
	}
	if password == "" {
		delete(m.config.DevicePasswords, deviceID)
	} else {
		m.config.DevicePasswords[deviceID] = password
	}
	return m.writeConfigLocked()
}

// RemoveDevicePasswordFromConfig 从配置删除设备密码。
func (m *Manager) RemoveDevicePasswordFromConfig(deviceID string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	delete(m.config.DevicePasswords, deviceID)
	return m.writeConfigLocked()
}

// ClearAllCache/OpenDirectory/writeConfigLocked/enableAutoStart/disableAutoStart
// 已拆分到 settings_system.go
