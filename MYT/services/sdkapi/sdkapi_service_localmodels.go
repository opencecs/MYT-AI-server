package sdkapi

// sdkapi_service_localmodels.go — 本地机型管理（SdkApiServiceWrapper），从 extra 拆出。

import (
	"encoding/json"

	"github.com/moyunteng/myt/internal/util"
	"log"
	"os"
	"path/filepath"

	"github.com/moyunteng/myt/internal/sdkapi"
)

// --- 本地机型管理 ---

// ListLocalPhoneModels 列出设备本地机型。
func (s *SdkApiServiceWrapper) ListLocalPhoneModels(deviceIP string) ([]sdkapi.PhoneModelEntry, error) {
	return s.NewClient(deviceIP).ListLocalPhoneModels()
}

// DeleteLocalPhoneModel 删除设备本地机型。
func (s *SdkApiServiceWrapper) DeleteLocalPhoneModel(deviceIP, name string) error {
	return s.NewClient(deviceIP).DeleteLocalPhoneModel(name)
}

// ExportLocalPhoneModel 导出设备本地机型。
func (s *SdkApiServiceWrapper) ExportLocalPhoneModel(deviceIP, name string) error {
	return s.NewClient(deviceIP).ExportLocalPhoneModel(name)
}

// ImportLocalPhoneModel 导入机型到设备。
func (s *SdkApiServiceWrapper) ImportLocalPhoneModel(deviceIP, fileURL string) (string, error) {
	return s.NewClient(deviceIP).ImportLocalPhoneModel(fileURL)
}

// --- 机型备份管理 ---

// ListPhoneModelBackups 列出机型编辑备份。
func (s *SdkApiServiceWrapper) ListPhoneModelBackups(deviceIP string) ([]sdkapi.PhoneModelBackup, error) {
	return s.NewClient(deviceIP).ListPhoneModelBackups()
}

// SavePhoneModelBackup 保存机型编辑备份。
func (s *SdkApiServiceWrapper) SavePhoneModelBackup(deviceIP, name, suffix string) error {
	return s.NewClient(deviceIP).SavePhoneModelBackup(name, suffix)
}

// DeletePhoneModelBackup 删除机型编辑备份。
func (s *SdkApiServiceWrapper) DeletePhoneModelBackup(deviceIP, name string) error {
	return s.NewClient(deviceIP).DeletePhoneModelBackup(name)
}

// ExportPhoneModelBackup 导出机型备份文件（返回文件字节）
func (s *SdkApiServiceWrapper) ExportPhoneModelBackup(deviceIP, name string) ([]byte, error) {
	return s.NewClient(deviceIP).ExportPhoneModelBackup(name)
}

// ImportPhoneModelBackup 导入机型备份文件（fileURL 为设备侧可访问的远程地址）
func (s *SdkApiServiceWrapper) ImportPhoneModelBackup(deviceIP, fileURL string) error {
	return s.NewClient(deviceIP).ImportPhoneModelBackup(fileURL)
}

// DownloadPhoneModelBackup 下载机型备份到本地（流式落盘，返回本地绝对路径）
// 落盘目录：GetDataStoragePath()/model_edited，与 services/phonemodel 的
// editedDir() 同路径（两服务都持有 cm，未抽公共方法）——备份产物可直接被
// 本地机型列表 / PushModelToDevice / 机型编辑器消费。重名时直接覆盖，
// 与 phonemodel.DownloadTemplate、设备侧下载实现一致。
func (s *SdkApiServiceWrapper) DownloadPhoneModelBackup(deviceIP, name string) (string, error) {
	localDir := "model_edited"
	if s.cm != nil {
		localDir = filepath.Join(s.cm.GetDataStoragePath(), "model_edited")
	}
	log.Printf("[DownloadPhoneModelBackup] 开始: deviceIP=%s name=%s localDir=%s", deviceIP, name, localDir)
	localPath, err := s.NewClient(deviceIP).DownloadPhoneModelBackup(name, localDir)
	log.Printf("[DownloadPhoneModelBackup] 结果: localPath=%q err=%v", localPath, err)
	if err != nil {
		return "", err
	}
	return localPath, nil
}

// --- SDK 升级 ---

// CheckUpgrade 检查 SDK 升级。
func (s *SdkApiServiceWrapper) CheckUpgrade(deviceIP string) (string, error) {
	client := s.NewClient(deviceIP)
	onEvent := func(body []byte) {
		var p sdkapi.SSEProgress
		if err := json.Unmarshal(body, &p); err == nil {
			s.emitEvent("upgrade:progress", map[string]any{
				"deviceIP": deviceIP,
				"progress": p.Progress,
				"current":  p.Current,
				"total":    p.Total,
			})
		}
	}
	return client.CheckUpgradeWithProgress(onEvent)
}

// --- VPC 方法已全部迁移至 VpcServiceWrapper (vpc_service.go)，避免 Wails methodID 冲突 ---
// AddVpcRuleBatch, DeleteVpcRuleBatch, SetVpcSocks, EnableWhiteListDNS, DeleteVpc 等均在 VpcServiceWrapper 上

// OpenBackupDirectory 打开本地备份目录
func (s *SdkApiServiceWrapper) OpenBackupDirectory() error {
	if s.cm == nil {
		return os.ErrNotExist
	}
	dir := s.cm.CloudMachineBackupDir()
	// InitDirs 在配置加载前执行，数据存储路径下的备份目录需在此兜底创建
	if err := os.MkdirAll(dir, 0755); err != nil {
		return err
	}
	return util.OpenDirectory(dir)
}

// OpenPhoneModelBackupDirectory 打开机型备份本地目录（model_edited，与下载落盘一致）
func (s *SdkApiServiceWrapper) OpenPhoneModelBackupDirectory() error {
	if s.cm == nil {
		return os.ErrNotExist
	}
	dir := filepath.Join(s.cm.GetDataStoragePath(), "model_edited")
	if err := os.MkdirAll(dir, 0755); err != nil {
		return err
	}
	return util.OpenDirectory(dir)
}

// --- 备份下载 ---

// DownloadBackup 下载设备备份镜像。
func (s *SdkApiServiceWrapper) DownloadBackup(deviceIP, filename string, deleteAfterDownload bool, taskID string) (string, error) {
	localDir := "backups"
	if s.cm != nil {
		localDir = s.cm.CloudMachineBackupDir()
	}
	log.Printf("[DownloadBackup] 开始: deviceIP=%s filename=%s localDir=%s", deviceIP, filename, localDir)
	s.emitEvent("android:export-progress", map[string]any{
		"deviceIP": deviceIP,
		"stage":    "downloading",
		"progress": 0,
	})
	client := s.NewClient(deviceIP)
	// 对接任务取消机制：taskID 非空时注册可取消 ctx，CancelTaskOp 可中断下载
	if taskID != "" {
		ctx := s.registerCancel(taskID)
		defer s.unregisterCancel(taskID)
		client.SetContext(ctx)
	}
	onProgress := func(downloaded, total int64) {
		pct := 0
		if total > 0 {
			pct = int(downloaded * 100 / total)
		}
		s.emitEvent("android:export-progress", map[string]any{
			"deviceIP":   deviceIP,
			"stage":      "downloading",
			"progress":   pct,
			"downloaded": downloaded,
			"total":      total,
		})
	}
	localPath, err := client.DownloadBackupWithProgress(filename, localDir, deleteAfterDownload, onProgress)
	log.Printf("[DownloadBackup] 结果: localPath=%q err=%v", localPath, err)
	if err != nil {
		s.emitEvent("android:export-progress", map[string]any{
			"deviceIP": deviceIP,
			"stage":    "error",
			"error":    err.Error(),
		})
		return "", err
	}
	return localPath, nil
}

// DownloadExportedImage 下载导出后的安卓镜像包到本地
func (s *SdkApiServiceWrapper) DownloadExportedImage(deviceIP, filename string) error {
	localDir := "backups"
	if s.cm != nil {
		localDir = s.cm.CloudMachineBackupDir()
	}
	client := s.NewClient(deviceIP)
	_, err := client.DownloadExportedImage(filename, localDir)
	return err
}
