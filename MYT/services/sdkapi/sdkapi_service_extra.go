package sdkapi

import (
	"context"
	"fmt"
	"log"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/moyunteng/myt/internal/maintenance"
	sdkapi "github.com/moyunteng/myt/internal/sdkapi"
	"github.com/wailsapp/wails/v3/pkg/application"
)

// --- 安卓管理补充 ---

// CopyProgress 复制进度事件数据
type CopyProgress struct {
	DeviceIP string `json:"deviceIP"`
	Current  int    `json:"current"`
	Total    int    `json:"total"`
	Status   string `json:"status"`
	Message  string `json:"message"`
}

// ImportProgress 导入进度事件数据（客户端上传 + 设备端 SSE 事件透传）
type ImportProgress struct {
	TaskID      string `json:"taskId,omitempty"`
	DeviceIP    string `json:"deviceIP"`
	MachineName string `json:"machineName"`
	Uploaded    int64  `json:"uploaded"`
	Total       int64  `json:"total"`
	Progress    int    `json:"progress"`
	Stage       string `json:"stage,omitempty"` // verify_local/upload/verify/extract/restore/start/complete
	Msg         string `json:"msg,omitempty"`   // 阶段描述
}

// CopyAndroid 克隆容器（taskID 关联进度取消）。
func (s *SdkApiServiceWrapper) CopyAndroid(deviceIP, name string, indexNum, count int, taskID string) error {
	ctx := s.registerCancel(taskID)
	defer s.unregisterCancel(taskID)
	client := s.NewClientWithTimeout(deviceIP, 10*time.Minute)
	client.SetContext(ctx)
	s.markV2ImageFor(client, deviceIP, name)
	err := client.CopyAndroidStream(name, indexNum, count, func(current, total int, status, message string) {
		s.emitEvent("android:copy-progress", CopyProgress{
			DeviceIP: deviceIP,
			Current:  current,
			Total:    total,
			Status:   status,
			Message:  message,
		})
	})
	if err == nil {
		s.notifyAndroidsChanged([]string{deviceIP})
	}
	return err
}

// ResetAndroid 重置容器。
func (s *SdkApiServiceWrapper) ResetAndroid(deviceIP, name string, start bool) error {
	// V4 模式：8088 /android/reset（wipe_data=false，与 V3「重置=重建环境不清数据」对齐）
	if s.isV4Mode() {
		return s.resetAndroidV4(deviceIP, name, false, start)
	}
	// 重置=恢复出厂（设备端重建容器数据），同步等待可能超过默认超时——与容器操作同档
	client := s.NewClientWithTimeout(deviceIP, androidOpTimeout)
	s.markV2ImageFor(client, deviceIP, name)
	err := client.ResetAndroid(name, start)
	if err == nil {
		s.notifyAndroidsChanged([]string{deviceIP})
	}
	return err
}

// CrossDeviceMove 跨设备移动云机（Go侧流式管道，不经过前端内存）
func (s *SdkApiServiceWrapper) CrossDeviceMove(srcIP, dstIP, androidName, imageURL string, targetSlot int, taskID string) error {
	ctx := s.registerCancel(taskID)
	defer s.unregisterCancel(taskID)
	onStage := func(stage, message string) {
		s.emitEvent("android:move-progress", map[string]any{
			"srcIP":   srcIP,
			"dstIP":   dstIP,
			"stage":   stage,
			"message": message,
		})
	}
	srcClient := s.NewClientWithTimeout(srcIP, 30*time.Minute)
	srcClient.SetContext(ctx)
	dstClient := s.NewClientWithTimeout(dstIP, 30*time.Minute)
	dstClient.SetContext(ctx)
	// 按源设备实例形态同步标记两端：V2 容器源端走 /androidV2/export、目标端走 /androidV2/import
	if s.isV2ImageInstance(srcIP, androidName) {
		srcClient.MarkV2Image()
		dstClient.MarkV2Image()
	}
	err := sdkapi.CrossDeviceMove(ctx, srcClient, dstClient, androidName, imageURL, targetSlot, onStage)
	if err == nil {
		s.notifyAndroidsChanged([]string{srcIP, dstIP})
	}
	return err
}

// ExportAndroid 导出容器。
func (s *SdkApiServiceWrapper) ExportAndroid(deviceIP, name, taskID, exportName string) (string, error) {
	log.Printf("[ExportAndroid] 开始: deviceIP=%s name=%s exportName=%q", deviceIP, name, exportName)
	ctx := s.registerCancel(taskID)
	defer s.unregisterCancel(taskID)
	client := s.NewClient(deviceIP)
	client.SetContext(ctx)
	s.markV2ImageFor(client, deviceIP, name)
	// 设备端 SSE 进度事件（config/snapshot/.../pack）逐条透传给前端任务队列
	result, err := client.ExportAndroidWithProgress(name, exportName, func(ev sdkapi.SSEResult) {
		s.emitEvent("android:export-progress", map[string]any{
			"deviceIP": deviceIP,
			"stage":    ev.Stage,
			"progress": ev.Progress,
			"msg":      ev.Msg,
		})
	})
	log.Printf("[ExportAndroid] 结果: deviceIP=%s name=%s exportName=%q err=%v", deviceIP, name, result, err)
	if err != nil {
		s.emitEvent("android:export-progress", map[string]any{
			"deviceIP": deviceIP,
			"stage":    "error",
			"error":    err.Error(),
		})
	}
	return result, err
}

// ImportAndroid 导入容器（默认自动识别）。
func (s *SdkApiServiceWrapper) ImportAndroid(deviceIP, name string, indexNum int, newName string, start bool, keepMac bool, taskID string) (string, error) {
	return s.ImportAndroidWithType(deviceIP, name, indexNum, newName, start, keepMac, "", taskID)
}

// ImportAndroidWithType 从设备端备份包导入云机，支持显式指定容器/模拟器类型：
// androidType: "" / "auto"（自动）| "V2"（容器）| "V3"（模拟器）。
func (s *SdkApiServiceWrapper) ImportAndroidWithType(deviceIP, name string, indexNum int, newName string, start bool, keepMac bool, androidType string, taskID string) (string, error) {
	ctx := s.registerCancel(taskID)
	defer s.unregisterCancel(taskID)
	client := s.NewClient(deviceIP)
	client.SetContext(ctx)
	// 设备端 SSE 进度事件（verify/extract/restore/start）透传给前端任务队列
	result, err := client.ImportAndroidWithType(name, indexNum, newName, start, keepMac, androidType, func(ev sdkapi.SSEResult) {
		s.emitEvent("android:import-progress", ImportProgress{
			TaskID:      taskID,
			DeviceIP:    deviceIP,
			MachineName: name,
			Uploaded:    ev.Current,
			Total:       ev.Total,
			Progress:    ev.Progress,
			Stage:       ev.Stage,
			Msg:         ev.Msg,
		})
	})
	if err == nil {
		s.notifyAndroidsChanged([]string{deviceIP})
	}
	return result, err
}

// registerCancel 为长任务注册可取消的 context，返回 ctx。CancelTaskOp 调 cancelFn 可中断执行。
func (s *SdkApiServiceWrapper) registerCancel(taskID string) context.Context {
	ctx, cancel := context.WithCancel(context.Background())
	s.cancelOpsMu.Lock()
	s.cancelOps[taskID] = cancel
	s.cancelOpsMu.Unlock()
	return ctx
}

// unregisterCancel 任务结束后清理 cancelFn
func (s *SdkApiServiceWrapper) unregisterCancel(taskID string) {
	s.cancelOpsMu.Lock()
	delete(s.cancelOps, taskID)
	s.cancelOpsMu.Unlock()
}

// CancelTaskOp 取消指定任务的执行（前端长任务取消按钮调用）
func (s *SdkApiServiceWrapper) CancelTaskOp(taskID string) {
	s.cancelOpsMu.Lock()
	cancel, ok := s.cancelOps[taskID]
	s.cancelOpsMu.Unlock()
	if ok {
		cancel()
		log.Printf("[sdkapi] 取消任务执行: %s", taskID)
	}
}

// resolveLocalBackupFile 根据 machineName 在本机备份目录查找对应备份文件路径。
func (s *SdkApiServiceWrapper) resolveLocalBackupFile(machineName string) (string, error) {
	if s.cm == nil {
		return "", os.ErrNotExist
	}
	backupDir := s.cm.CloudMachineBackupDir()
	entries, err := os.ReadDir(backupDir)
	if err != nil {
		return "", err
	}
	// 优先匹配 .tar.gz 文件，避免匹配到旧的无后缀文件
	for _, entry := range entries {
		if entry.IsDir() {
			continue
		}
		name := entry.Name()
		if strings.Contains(name, machineName) && strings.HasSuffix(name, ".tar.gz") {
			return filepath.Join(backupDir, name), nil
		}
	}
	// fallback: 匹配任意包含 machineName 的文件
	for _, entry := range entries {
		if entry.IsDir() {
			continue
		}
		if strings.Contains(entry.Name(), machineName) {
			return filepath.Join(backupDir, entry.Name()), nil
		}
	}
	return "", os.ErrNotExist
}

// PickedBackupFile 用户通过系统文件对话框选取的任意路径本地备份文件信息。
type PickedBackupFile struct {
	Path         string `json:"path"`
	Name         string `json:"name"`
	Size         int64  `json:"size"`
	DetectedType string `json:"detectedType"` // "V2"（容器）| "V3"（模拟器）| ""（未识别）
}

// SelectLocalBackupFile 弹出原生单选文件对话框，让用户从任意目录选择云机备份包（.tar.gz/.tgz/.tar），
// 无需手动拷贝到默认 cloudMachineBackup 目录；选中后立即预检包内 myt.json 返回类型。
// 用户取消选择时返回 (nil, nil)。
func (s *SdkApiServiceWrapper) SelectLocalBackupFile() (*PickedBackupFile, error) {
	if s.app == nil || s.app.Dialog == nil {
		return nil, fmt.Errorf("应用未初始化")
	}
	startDir := ""
	if s.cm != nil {
		startDir = s.cm.CloudMachineBackupDir()
	}
	dialog := s.app.Dialog.OpenFileWithOptions(&application.OpenFileDialogOptions{
		Title:                "选择云机备份文件",
		CanChooseFiles:       true,
		CanChooseDirectories: false,
		AllowsOtherFileTypes: true,
		Directory:            startDir,
		Filters: []application.FileFilter{
			{DisplayName: "云机备份包 (*.tar.gz, *.tgz, *.tar)", Pattern: "*.tar.gz;*.tgz;*.tar"},
			{DisplayName: "所有文件", Pattern: "*.*"},
		},
	})
	filePath, err := dialog.PromptForSingleSelection()
	if err != nil {
		// 用户主动取消文件对话框（Wails 返回 "cancelled by user" / "canceled"），静默返回 nil
		lower := strings.ToLower(err.Error())
		if strings.Contains(lower, "cancel") {
			return nil, nil
		}
		return nil, err
	}
	if strings.TrimSpace(filePath) == "" {
		return nil, nil
	}
	fi, err := os.Stat(filePath)
	if err != nil {
		return nil, fmt.Errorf("读取文件信息失败: %w", err)
	}
	return &PickedBackupFile{
		Path:         filePath,
		Name:         filepath.Base(filePath),
		Size:         fi.Size(),
		DetectedType: sdkapi.InspectBackupArchiveType(filePath),
	}, nil
}

// resolveLocalBackupInput 解析本地备份入参：支持任意绝对/存在路径直接上传，或按名称在默认备份目录查找。
func (s *SdkApiServiceWrapper) resolveLocalBackupInput(nameOrPath string) (filePath string, displayName string, err error) {
	trimmed := strings.TrimSpace(nameOrPath)
	if trimmed == "" {
		return "", "", os.ErrNotExist
	}
	if fi, statErr := os.Stat(trimmed); statErr == nil && !fi.IsDir() {
		base := filepath.Base(trimmed)
		clean := strings.TrimSuffix(base, ".tar.gz")
		clean = strings.TrimSuffix(clean, ".tgz")
		clean = strings.TrimSuffix(clean, ".tar")
		if clean == "" {
			clean = base
		}
		return trimmed, clean, nil
	}
	resolved, err := s.resolveLocalBackupFile(trimmed)
	if err != nil {
		return "", "", err
	}
	return resolved, trimmed, nil
}

// DetectLocalBackupType 预检本地备份包的云机类型（支持备份名或任意绝对文件路径）：
// 返回 "V2"（容器）、"V3"（模拟器）或 ""（未识别）。
func (s *SdkApiServiceWrapper) DetectLocalBackupType(nameOrPath string) string {
	filePath, _, err := s.resolveLocalBackupInput(nameOrPath)
	if err != nil {
		return ""
	}
	return sdkapi.InspectBackupArchiveType(filePath)
}

// ImportAndroidFromFile 从本地备份文件导入安卓容器到设备（自动识别 V2 容器 / V3 模拟器，默认导入后开机）
func (s *SdkApiServiceWrapper) ImportAndroidFromFile(deviceIP, machineName string, indexNum int, newName string, keepMac bool, taskID string) (string, error) {
	return s.ImportAndroidFromFileWithType(deviceIP, machineName, indexNum, newName, true, keepMac, "", taskID)
}

// ImportAndroidFromFileWithType 从本地备份文件导入安卓云机（支持默认目录备份名或任意本地文件路径），
// 支持前端控制导入后开机（start）与显式覆盖导入类型：
// androidType: "" / "auto"（自动识别）| "V2"（容器 /androidV2/import）| "V3"（模拟器 /android/import）。
func (s *SdkApiServiceWrapper) ImportAndroidFromFileWithType(deviceIP, machineNameOrPath string, indexNum int, newName string, start bool, keepMac bool, androidType string, taskID string) (string, error) {
	filePath, machineName, err := s.resolveLocalBackupInput(machineNameOrPath)
	if err != nil {
		return "", err
	}
	ctx := s.registerCancel(taskID)
	defer s.unregisterCancel(taskID)
	client := s.NewClient(deviceIP)
	client.SetContext(ctx)
	s.markV2ImageFor(client, deviceIP, machineName)
	// 客户端流式校验/上传 + 设备端 SSE 进度事件（verify_local/upload/verify/extract/restore/start）逐条透传给前端任务队列。
	// keepPorts 默认 false（新分配端口）。
	result, err := client.ImportAndroidFromFileWithType(filePath, machineName, newName, indexNum, start, keepMac, false, androidType, func(ev sdkapi.SSEResult) {
		s.emitEvent("android:import-progress", ImportProgress{
			TaskID:      taskID,
			DeviceIP:    deviceIP,
			MachineName: machineName,
			Uploaded:    ev.Current,
			Total:       ev.Total,
			Progress:    ev.Progress,
			Stage:       ev.Stage,
			Msg:         ev.Msg,
		})
	})
	if err == nil {
		s.notifyAndroidsChanged([]string{deviceIP})
	}
	return result, err
}

// LocalBackupMachine 本地备份云机信息
type LocalBackupMachine struct {
	Name string `json:"name"`
	Size int64  `json:"size"`
}

// ListLocalBackupMachines 列出本地备份云机文件
func (s *SdkApiServiceWrapper) ListLocalBackupMachines() []LocalBackupMachine {
	if s.cm == nil {
		return nil
	}
	backupDir := s.cm.CloudMachineBackupDir()
	entries, err := os.ReadDir(backupDir)
	if err != nil {
		return nil
	}
	var result []LocalBackupMachine
	for _, entry := range entries {
		if entry.IsDir() {
			continue
		}
		fi, err := entry.Info()
		if err != nil {
			continue
		}
		name := strings.TrimSuffix(entry.Name(), filepath.Ext(entry.Name()))
		result = append(result, LocalBackupMachine{
			Name: name,
			Size: fi.Size(),
		})
	}
	return result
}

// SwitchModelOptions 切换云机机型参数（Wails 绑定透传）
type SwitchModelOptions = sdkapi.SwitchModelOptions

// SwitchModel 切换容器机型。
func (s *SdkApiServiceWrapper) SwitchModel(deviceIP string, opts SwitchModelOptions) error {
	err := s.NewClient(deviceIP).SwitchModel(opts)
	if err == nil {
		s.notifyAndroidsChanged([]string{deviceIP})
	}
	return err
}

// ChangeImage 批量切换容器镜像：按实例真实形态拆分为 V1（模拟器）/ V2（容器）分别调用对应端点，
// 即使调用方传入混选列表也不会打错接口。
func (s *SdkApiServiceWrapper) ChangeImage(deviceIP string, containerNames []string, image string) (string, string, error) {
	var v1Names, v2Names []string
	for _, name := range containerNames {
		if s.isV2ImageInstance(deviceIP, name) {
			v2Names = append(v2Names, name)
		} else {
			v1Names = append(v1Names, name)
		}
	}
	var taskIDs, msgs []string
	if len(v1Names) > 0 {
		tid, msg, err := s.NewClient(deviceIP).ChangeImage(v1Names, image)
		if err != nil {
			return "", "", err
		}
		if tid != "" {
			taskIDs = append(taskIDs, tid)
		}
		if msg != "" {
			msgs = append(msgs, msg)
		}
	}
	if len(v2Names) > 0 {
		v2Client := s.NewClient(deviceIP)
		v2Client.MarkV2Image()
		tid, msg, err := v2Client.ChangeImage(v2Names, image)
		if err != nil {
			return strings.Join(taskIDs, ","), strings.Join(msgs, "; "), err
		}
		if tid != "" {
			taskIDs = append(taskIDs, tid)
		}
		if msg != "" {
			msgs = append(msgs, msg)
		}
	}
	if len(v1Names) > 0 || len(v2Names) > 0 {
		s.notifyAndroidsChanged([]string{deviceIP})
	}
	return strings.Join(taskIDs, ","), strings.Join(msgs, "; "), nil
}

// PruneImages 清理设备无用镜像。
func (s *SdkApiServiceWrapper) PruneImages(deviceIP string) (int, string, error) {
	return s.NewClient(deviceIP).PruneImages()
}

// CleanLogs 清理设备/云机日志（委托 maintenance 包，复用带密码的 SDK 客户端）。
// 返回 (success, message, error)，供任务队列与维护 modal 复用。
func (s *SdkApiServiceWrapper) CleanLogs(deviceIP, androidName string, categories []string) (bool, string, error) {
	r := maintenance.CleanLogs(deviceIP, androidName, categories, s.NewClient(deviceIP))
	success, _ := r["success"].(bool)
	message, _ := r["message"].(string)
	return success, message, nil
}

// CleanLogsWithProgress 带进度回调的日志清理（任务队列用，按 category 推进度）。
func (s *SdkApiServiceWrapper) CleanLogsWithProgress(deviceIP, androidName string, categories []string, cb func(done, total int, stage string)) (bool, string, error) {
	r := maintenance.CleanLogsWithProgress(deviceIP, androidName, categories, s.NewClient(deviceIP), cb)
	success, _ := r["success"].(bool)
	message, _ := r["message"].(string)
	return success, message, nil
}

// CleanAndroidCache 清理云机缓存（委托 maintenance 包，复用带密码的 SDK 客户端）。
func (s *SdkApiServiceWrapper) CleanAndroidCache(deviceIP, androidName string, categories []string) (bool, string, error) {
	r := maintenance.CleanAndroidCache(deviceIP, androidName, categories, s.NewClient(deviceIP))
	success, _ := r["success"].(bool)
	message, _ := r["message"].(string)
	return success, message, nil
}

// CleanAndroidCacheWithProgress 带进度回调的缓存清理（任务队列用，按 category 推进度）。
func (s *SdkApiServiceWrapper) CleanAndroidCacheWithProgress(deviceIP, androidName string, categories []string, cb func(done, total int, stage string)) (bool, string, error) {
	r := maintenance.CleanAndroidCacheWithProgress(deviceIP, androidName, categories, s.NewClient(deviceIP), cb)
	success, _ := r["success"].(bool)
	message, _ := r["message"].(string)
	return success, message, nil
}

// ResetDevice 格式化设备磁盘（设备级清盘，委托 maintenance 包调 /server/device/reset）。
// 返回 (success, message, error)，供任务队列 formatDisk handler 使用。
func (s *SdkApiServiceWrapper) ResetDevice(deviceIP string) (bool, string, error) {
	r := maintenance.ResetDevice(deviceIP)
	success, _ := r["success"].(bool)
	message, _ := r["message"].(string)
	return success, message, nil
}

// GetTaskStatus 查询设备任务状态。
func (s *SdkApiServiceWrapper) GetTaskStatus(deviceIP, taskID string) (string, error) {
	return s.NewClient(deviceIP).GetTaskStatus(taskID)
}
