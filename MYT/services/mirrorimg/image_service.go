package mirrorimg

import (
	"context"
	"fmt"
	"log"
	"os"
	"sync"

	"github.com/moyunteng/myt/internal/config"
	"github.com/moyunteng/myt/internal/imagemgr"
	"github.com/moyunteng/myt/internal/util"
	"github.com/wailsapp/wails/v3/pkg/application"
)

// ImageServiceWrapper 封装本地镜像管理服务，供Wails前端调用
type ImageServiceWrapper struct {
	mgr               *imagemgr.Service
	cm                *config.Manager // 镜像存储路径持久化（SetImageStoragePath 用）
	dlMgr             *imagemgr.DownloadManager
	ulMgr             *imagemgr.UploadManager
	app               *application.App
	urlMap            sync.Map // mirrorID → imageURL，用于取消时定位 .downloading 文件
	getDevicePassword func(deviceIP string) string
}

// NewImageServiceWrapper 创建镜像服务封装
func NewImageServiceWrapper(mgr *imagemgr.Service, cm *config.Manager) *ImageServiceWrapper {
	return &ImageServiceWrapper{
		mgr:   mgr,
		cm:    cm,
		dlMgr: imagemgr.NewDownloadManager(),
		ulMgr: imagemgr.NewUploadManager(),
	}
}

// SetApp 设置应用实例（用于事件推送）
func (s *ImageServiceWrapper) SetApp(app *application.App) {
	s.app = app
}

// emitEvent 向前端发送事件
func (s *ImageServiceWrapper) emitEvent(name string, data any) {
	if s.app != nil && s.app.Event != nil {
		s.app.Event.Emit(name, data)
	}
}

// DownloadMirror 下载镜像到本地（异步，通过事件推送进度）
func (s *ImageServiceWrapper) DownloadMirror(id, name, url, ttype2, osVer, sysVer, sysVerDes, udesc string) error {
	log.Printf("DownloadMirror 被调用: id=%s name=%s", id, name)

	meta := imagemgr.NewSavedImage(id, name, url, ttype2, osVer, sysVer, sysVerDes, udesc)
	imagesDir := s.mgr.ImagesDir()

	// 单飞锁：同一镜像已有进行中的下载时直接拒绝，避免双 goroutine 写同一个 .downloading 文件
	if s.dlMgr.HasActive(id) {
		return fmt.Errorf("该镜像已有下载任务进行中，请等待完成或先取消")
	}

	s.urlMap.Store(id, url)

	ctx, cancel := context.WithCancel(context.Background())
	s.dlMgr.SetCancel(id, cancel)

	util.GoSafe(func() {
		onProgress := func(stage string, progress float64) {
			s.emitEvent("download-progress", map[string]any{
				"mirrorId": id,
				"stage":    stage,
				"progress": progress,
			})
		}

		err := imagemgr.DownloadImage(url, imagesDir, meta, onProgress, ctx.Done())

		// 清理单飞锁条目：所有退出路径（成功/失败/取消/看门狗超时取消）都走这里。
		// Cancel 返回 false 说明条目已被 CancelDownload 删掉（用户主动取消，事件由它统一发）；
		// 返回 true 说明取消来自看门狗超时或下载自身出错，失败事件需在此补发
		cancelledByUser := !s.dlMgr.Cancel(id)

		if err != nil {
			// 用户主动取消：由 CancelDownload 统一发送事件，此处跳过
			if ctx.Err() != nil && cancelledByUser {
				return
			}
			// 看门狗超时取消（ctx 被取消但不是用户操作）：必须补发失败事件，
			// 否则前端进度条永远停留
			errMsg := err.Error()
			if ctx.Err() != nil {
				errMsg = "下载停滞超过 60 秒，已自动取消"
			}
			log.Printf("下载镜像失败 %s: %v", name, err)
			os.Remove(s.mgr.DownloadingPath(url))
			os.Remove(s.mgr.MetaPath(url))
			s.urlMap.Delete(id)
			s.emitEvent("download-complete", map[string]any{
				"mirrorId": id,
				"success":  false,
				"error":    errMsg,
			})
			return
		}

		// 下载完成，重命名 .downloading → .tar
		if err := s.mgr.FinalizeDownload(url); err != nil {
			log.Printf("重命名镜像文件失败 %s: %v", name, err)
			os.Remove(s.mgr.DownloadingPath(url))
			os.Remove(s.mgr.MetaPath(url))
			s.urlMap.Delete(id)
			s.emitEvent("download-complete", map[string]any{
				"mirrorId": id,
				"success":  false,
				"error":    err.Error(),
			})
			return
		}

		s.urlMap.Delete(id)
		s.emitEvent("download-complete", map[string]any{
			"mirrorId": id,
			"success":  true,
		})
	})

	return nil
}

// CancelDownload 取消下载并清理残留文件
func (s *ImageServiceWrapper) CancelDownload(mirrorID string) {
	log.Printf("CancelDownload 被调用: %s", mirrorID)

	// 取消下载 goroutine
	s.dlMgr.Cancel(mirrorID)

	// 通过 urlMap 找到 imageURL 来定位 .downloading 和 .meta.json 文件
	if urlVal, ok := s.urlMap.LoadAndDelete(mirrorID); ok {
		imageURL, _ := urlVal.(string)
		os.Remove(s.mgr.DownloadingPath(imageURL))
		os.Remove(s.mgr.MetaPath(imageURL))
	}

	// 通知前端下载已取消（统一由此处发送，goroutine 检测到取消后不再发送）
	s.emitEvent("download-complete", map[string]any{
		"mirrorId": mirrorID,
		"success":  false,
		"error":    "下载已取消",
	})

	log.Printf("CancelDownload 完成: %s", mirrorID)
}

// CancelUpload 取消单个设备的上传
func (s *ImageServiceWrapper) CancelUpload(mirrorID, deviceIP string) {
	s.ulMgr.CancelDevice(mirrorID, deviceIP)
}

// CancelAllUploads 取消某镜像的所有上传
func (s *ImageServiceWrapper) CancelAllUploads(mirrorID string) {
	s.ulMgr.CancelAll(mirrorID)
}

// GetSavedMirrors 获取所有已保存的镜像记录
func (s *ImageServiceWrapper) GetSavedMirrors() []imagemgr.SavedImage {
	return s.mgr.GetSavedImages()
}

// DeleteSavedMirror 删除已保存的镜像文件
func (s *ImageServiceWrapper) DeleteSavedMirror(id string) error {
	log.Printf("DeleteSavedMirror: id=%s", id)
	err := s.mgr.DeleteSavedImage(id)
	if err != nil {
		log.Printf("DeleteSavedMirror 失败: id=%s, err=%v", id, err)
	}
	return err
}

// SetGetDevicePassword 注入设备密码查询。
func (s *ImageServiceWrapper) SetGetDevicePassword(fn func(deviceIP string) string) {
	s.getDevicePassword = fn
}

// PushToDevices 将本地镜像推送到多台设备（异步，通过事件推送进度和结果）
func (s *ImageServiceWrapper) PushToDevices(mirrorID string, deviceIPs []string) error {
	localPath := s.mgr.FindTarPath(mirrorID)
	if localPath == "" {
		return fmt.Errorf("本地镜像文件不存在")
	}

	onProgress := func(deviceIP string, progress float64) {
		s.emitEvent("upload-progress", map[string]any{
			"mirrorId": mirrorID,
			"deviceIP": deviceIP,
			"progress": progress,
		})
	}

	onComplete := func(deviceIP string, success bool, errMsg string) {
		s.emitEvent("upload-complete", map[string]any{
			"mirrorId": mirrorID,
			"deviceIP": deviceIP,
			"success":  success,
			"error":    errMsg,
		})
	}

	getPwd := s.getDevicePassword
	if getPwd == nil {
		getPwd = func(string) string { return "" }
	}

	util.GoSafe(func() {
		imagemgr.UploadToDevices(mirrorID, localPath, deviceIPs, onProgress, onComplete, s.ulMgr, getPwd)
	})
	return nil
}

// GetImageStoragePath 获取镜像存储路径
func (s *ImageServiceWrapper) GetImageStoragePath() string {
	return s.mgr.ImagesDir()
}

// SetImageStoragePath 设置镜像存储路径并持久化。
// 顺序保证一致性：先切内存目录（MkdirAll），持久化失败则把内存目录切回原值并返回错误——
// 避免出现「本次会话生效但重启后丢失」的不一致状态。
// 不迁移旧镜像文件（方案 A）：旧文件留在原目录，列表/清理只扫描新目录；
// 活跃下载继续写旧路径直到完成/取消，新任务走新路径（见 SetImagesDir 注释）。
func (s *ImageServiceWrapper) SetImageStoragePath(newPath string) (string, error) {
	oldDir := s.mgr.ImagesDir()
	if err := s.mgr.SetImagesDir(newPath); err != nil {
		return "", err
	}
	if err := s.cm.SetImageStoragePath(newPath); err != nil {
		// 持久化失败：回滚内存目录，保持「内存 = 配置文件」一致
		if rbErr := s.mgr.SetImagesDir(oldDir); rbErr != nil {
			log.Printf("回滚镜像存储目录失败: %v", rbErr)
		}
		return "", err
	}
	return s.mgr.ImagesDir(), nil
}

// OpenImageDirectory 打开镜像存储目录
func (s *ImageServiceWrapper) OpenImageDirectory() error {
	dir := s.mgr.ImagesDir()
	if err := os.MkdirAll(dir, 0755); err != nil {
		return fmt.Errorf("创建镜像目录失败: %w", err)
	}
	return util.OpenDirectory(dir)
}
