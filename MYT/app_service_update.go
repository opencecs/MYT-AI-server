package main

// app_service_update.go — 应用自更新（检查/下载/重启），从 app_service.go 拆出。

// 注：AppService 方法拆分文件，随宿主留守根目录（embed+ldflags 约束）；可迁 services/appsvc，取舍见 README.md。
import (
	"fmt"
	"log"
	"os"
	"path/filepath"

	"github.com/moyunteng/myt/internal/updater"
)

// UpdateCheckResult 检查更新结果，前端使用
type UpdateCheckResult struct {
	HasUpdate    bool   `json:"hasUpdate"`
	Version      string `json:"version,omitempty"`
	DownloadURL  string `json:"downloadUrl,omitempty"`
	Checksum     string `json:"checksum,omitempty"`
	FileSize     int64  `json:"fileSize,omitempty"`
	ReleaseNotes string `json:"releaseNotes,omitempty"`
	Mandatory    bool   `json:"mandatory,omitempty"`
	Error        string `json:"error,omitempty"`
}

// CheckUpdate 检查客户端更新（未启用自动下载时仅提示）。
func (s *AppService) CheckUpdate() UpdateCheckResult {
	client := updater.NewClient()
	info, err := client.Check(Version, updater.GetPlatform(), "")
	if err != nil {
		log.Printf("[updater] 检查更新失败: %v", err)
		return UpdateCheckResult{Error: err.Error()}
	}
	if info == nil {
		return UpdateCheckResult{HasUpdate: false}
	}
	return UpdateCheckResult{
		HasUpdate: true, Version: info.Version, DownloadURL: info.DownloadURL,
		Checksum: info.Checksum, FileSize: info.FileSize,
		ReleaseNotes: info.ReleaseNotes, Mandatory: info.Mandatory,
	}
}

// DownloadUpdateProgress 下载更新进度
type DownloadUpdateProgress struct {
	Downloading bool   `json:"downloading"`
	Progress    int    `json:"progress"`
	Step        string `json:"step,omitempty"`
	Error       string `json:"error,omitempty"`
}

// DownloadUpdate 下载更新包（SHA256 校验）。
func (s *AppService) DownloadUpdate(downloadUrl, checksum string) error {
	if downloadUrl == "" {
		return fmt.Errorf("下载地址为空")
	}
	if !updater.AcquireUpdateLock() {
		return fmt.Errorf("更新正在进行中，请勿重复操作")
	}
	go s.doDownloadUpdate(downloadUrl, checksum)
	return nil
}

func (s *AppService) doDownloadUpdate(downloadUrl, checksum string) {
	defer updater.ReleaseUpdateLock()

	emit := func(step string, progress int, err string) {
		if s.app != nil {
			s.app.Event.Emit("update:download-progress", DownloadUpdateProgress{
				Downloading: err == "" && step != "", Progress: progress, Step: step, Error: err,
			})
		}
	}

	// 1. 下载到临时目录
	tmpDir, err := os.MkdirTemp("", "myt-update-*")
	if err != nil {
		emit("", 0, "创建临时目录失败")
		return
	}
	zipPath := filepath.Join(tmpDir, "update.zip")

	dl := updater.NewDownloader()
	if err := dl.Download(downloadUrl, zipPath, func(percent int, _, _ int64) { emit("正在下载...", percent, "") }); err != nil {
		os.RemoveAll(tmpDir)
		emit("", 0, "下载失败: "+err.Error())
		return
	}

	// 2. SHA256 校验
	emit("正在校验...", 100, "")
	if err := updater.VerifyChecksum(zipPath, checksum); err != nil {
		os.RemoveAll(tmpDir)
		emit("", 0, "校验失败: "+err.Error())
		return
	}

	// 3. 启动 --update 进程替换文件
	emit("正在替换，即将重启...", 100, "")
	pid := os.Getpid()
	var elevateErr error
	if updater.NeedsElevation() {
		elevateErr = updater.StartElevatedUpdate(zipPath, pid)
	} else {
		elevateErr = updater.StartNormalUpdate(zipPath, pid)
	}
	if elevateErr != nil {
		os.RemoveAll(tmpDir)
		emit("", 0, "启动更新进程失败: "+elevateErr.Error())
		return
	}

	// 更新进程接管，当前应用退出
	if s.cm != nil {
		s.cm.StopFlushLoop()
	}
	os.Exit(0)
}

// RestartApp 重启应用（更新进程接管场景）。
func (s *AppService) RestartApp() error {
	return updater.RestartApp()
}

// SDKUpgradeStatus 单台设备的 SDK 升级状态（前端判断显示升级按钮还是已最新）。
type SDKUpgradeStatus struct {
	DeviceID       string `json:"deviceId"`
	CurrentVersion int    `json:"currentVersion"`
	LatestVersion  int    `json:"latestVersion"`
	NeedsUpgrade   bool   `json:"needsUpgrade"`
	Online         bool   `json:"online"`
}
