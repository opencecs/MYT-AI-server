package mirrorimg

import (
	"fmt"
	"os"
	"path/filepath"
	"sync"

	"github.com/moyunteng/myt/internal/firmware"
	"github.com/moyunteng/myt/internal/taskqueue"
	"github.com/wailsapp/wails/v3/pkg/application"
)

// FirmwareServiceWrapper 固件列表查询 + 下载服务（doc.opencecs.com 发布接口代理）。
//
// 当前版本来源说明：设备当前固件版本**不在本服务**——前端直接调
// DeviceDetailService.RefreshDeviceInfo(ip)（local REST /info/device，
// public/v2 自动降级 SDK 网关），返回的 DeviceInfo.Version 即固件版本串。
// 本服务负责固件目录与下载（hotlink：mirror CDN 拒 wails.localhost Referer，
// 统一 Go 侧拉包，空 Referer 放行）。
//
// 下载模型：独立 goroutine + 进度事件（firmware:download-progress /
// firmware:download-done / firmware:download-error）+ 状态 map（按 fw.id）+
// CancelDownload——550MB+ 大文件不宜同步阻塞 IPC 调用，与 imagemgr 同模式。
// 刷写已全走任务队列（SubmitFlashTask → firmwareFlash 任务，见
// firmware_flash_task.go 与 internal/taskqueue/handlers_firmware.go），
// 旧即时刷写链（FlashFirmware + firmware:flash-* 事件）已删除。
type FirmwareServiceWrapper struct {
	app *application.App

	// dlMu/dlStates 活跃下载状态（fw.id → 状态）；dlCancels 取消通道
	dlMu      sync.Mutex
	dlStates  map[int64]*downloadState
	dlCancels map[int64]chan struct{}

	// taskSvc 任务队列服务（SubmitFlashTask 提交 firmwareFlash 任务；setup 注入）
	taskSvc *taskqueue.Service

	// submitMu 提交互斥锁：防重「List 快照 → Create」两步之间无原子性，
	// 并发提交同 IP 会双双过检导致重复刷写；锁内重校验 + 创建收成一个临界区
	submitMu sync.Mutex
}

// downloadState 单个固件的下载状态（事件推送 + 前端 GetDownloadState 查询共用）
type downloadState struct {
	FwID       int64  `json:"fwId"`
	Status     string `json:"status"` // downloading | done | error | canceled
	BytesDone  int64  `json:"bytesDone"`
	BytesTotal int64  `json:"bytesTotal"`
	LocalPath  string `json:"localPath,omitempty"`
	Error      string `json:"error,omitempty"`
}

// NewFirmwareServiceWrapper 创建固件服务。
func NewFirmwareServiceWrapper() *FirmwareServiceWrapper {
	return &FirmwareServiceWrapper{
		dlStates:  make(map[int64]*downloadState),
		dlCancels: make(map[int64]chan struct{}),
	}
}

// SetTaskQueueService 注入任务队列服务（setup.go 装配，SubmitFlashTask 提交用）。
//
//wails:ignore
func (s *FirmwareServiceWrapper) SetTaskQueueService(svc *taskqueue.Service) {
	s.taskSvc = svc
}

// SetApp 注入 app（事件推送用）
func (s *FirmwareServiceWrapper) SetApp(app *application.App) {
	s.app = app
}

// FetchFirmwares 拉取固件列表（多类目合并，只含启用的）。
func (s *FirmwareServiceWrapper) FetchFirmwares() ([]firmware.Firmware, error) {
	return firmware.FetchFirmwares()
}

// fwDir 固件缓存根目录：主程序同目录 firmware/（绝对路径，不依赖进程 CWD）。
func fwDir() string {
	if exe, err := os.Executable(); err == nil && exe != "" {
		return filepath.Join(filepath.Dir(exe), "firmware")
	}
	return "firmware"
}

// emit 推送下载事件（app 未注入时静默——单测/极早窗口）
func (s *FirmwareServiceWrapper) emit(event string, data any) {
	if s.app == nil || s.app.Event == nil {
		return
	}
	s.app.Event.Emit(event, data)
}

// setState 更新状态 + 推送对应事件
func (s *FirmwareServiceWrapper) setState(st *downloadState, status string, localPath, errMsg string) {
	s.dlMu.Lock()
	st.Status = status
	st.LocalPath = localPath
	st.Error = errMsg
	snapshot := *st
	if status != "downloading" {
		delete(s.dlCancels, st.FwID)
	}
	s.dlMu.Unlock()

	switch status {
	case "downloading":
		s.emit("firmware:download-progress", snapshot)
	case "done":
		s.emit("firmware:download-done", snapshot)
	case "canceled":
		s.emit("firmware:download-error", snapshot)
	default:
		s.emit("firmware:download-error", snapshot)
	}
}

// DownloadFirmware 发起固件下载（异步：立即返回发起结果，进度经事件推送）。
// 同一固件已在下载中返回明确错误（前端按钮禁用态双保险）。
// 请求体带 subcategory_id——前端传回的条目可能来自序列化后的完整对象。
func (s *FirmwareServiceWrapper) DownloadFirmware(fw firmware.Firmware) error {
	if fw.MirrorURL == "" {
		return fmt.Errorf("固件 %d 无下载地址", fw.ID)
	}
	s.dlMu.Lock()
	if st, ok := s.dlStates[fw.ID]; ok && st.Status == "downloading" {
		s.dlMu.Unlock()
		return fmt.Errorf("固件 %s 正在下载中", fw.Name)
	}
	cancelCh := make(chan struct{})
	st := &downloadState{FwID: fw.ID, Status: "downloading", BytesTotal: fw.FileSize}
	s.dlStates[fw.ID] = st
	s.dlCancels[fw.ID] = cancelCh
	s.dlMu.Unlock()

	// 下载流程已在独立服务内执行，此处仅返回发起确认
	s.setState(st, "downloading", "", "")
	go func() {
		localPath, err := firmware.DownloadFirmware(fwDir(), &fw,
			func(done, total int64) {
				s.dlMu.Lock()
				st.BytesDone, st.BytesTotal = done, total
				snapshot := *st
				s.dlMu.Unlock()
				s.emit("firmware:download-progress", snapshot)
			},
			cancelCh,
		)
		switch {
		case err == nil:
			s.setState(st, "done", localPath, "")
		case err.Error() == "下载已取消":
			s.dlMu.Lock()
			delete(s.dlStates, fw.ID)
			s.dlMu.Unlock()
			s.setState(st, "canceled", "", "")
		default:
			s.dlMu.Lock()
			delete(s.dlStates, fw.ID)
			s.dlMu.Unlock()
			s.setState(st, "error", "", err.Error())
		}
	}()
	return nil
}

// CancelDownload 取消进行中的下载（无进行中任务返回 false；重复取消幂等）
func (s *FirmwareServiceWrapper) CancelDownload(fwID int64) bool {
	s.dlMu.Lock()
	cancelCh, ok := s.dlCancels[fwID]
	if ok {
		// 持锁移除后再关闭：后续取消及下载 goroutine 的清理都看不到该通道。
		delete(s.dlCancels, fwID)
	}
	s.dlMu.Unlock()
	if !ok {
		return false
	}
	close(cancelCh)
	return true
}

// GetDownloadState 查询固件下载状态（前端刷新时拉一次对齐 UI；无记录返回 null 语义错误）
func (s *FirmwareServiceWrapper) GetDownloadState(fwID int64) (*downloadState, error) {
	s.dlMu.Lock()
	defer s.dlMu.Unlock()
	if st, ok := s.dlStates[fwID]; ok {
		snapshot := *st
		return &snapshot, nil
	}
	return nil, fmt.Errorf("无下载记录")
}

// GetCachedFirmwarePath 已缓存固件的本地路径（存在且大小一致返回，否则空串）。
// 前端用它在列表渲染时标记「已缓存」。
func (s *FirmwareServiceWrapper) GetCachedFirmwarePath(fw firmware.Firmware) string {
	return firmware.CachedFirmwarePath(fwDir(), &fw)
}
