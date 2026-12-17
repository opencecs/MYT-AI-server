package file

import (
	"fmt"
	"github.com/moyunteng/myt/services/mirrorimg"

	"github.com/moyunteng/myt/internal/config"
	"github.com/moyunteng/myt/internal/mytos"
	"github.com/moyunteng/myt/internal/ports"
	"github.com/wailsapp/wails/v3/pkg/application"
)

// FileService 文件管理服务（双栏：云机 + 本地）
type FileService struct {
	cm        *config.Manager
	mirrorSvc mirrorimg.MirrorLookup
	sdkApiSvc ClientFactory
	app       *application.App
}

// NewFileService 创建文件管理服务
func NewFileService(cm *config.Manager) *FileService {
	return &FileService{cm: cm}
}

// SetMirrorService 注入镜像服务（用于按镜像类型分派 mytos 客户端）
func (f *FileService) SetMirrorService(ms mirrorimg.MirrorLookup) { f.mirrorSvc = ms }

// SetSdkApiService 注入 SDK API 服务（用于公网模式客户端创建）
func (f *FileService) SetSdkApiService(svc ClientFactory) { f.sdkApiSvc = svc }

// SetApp 设置应用实例（用于事件推送）
func (f *FileService) SetApp(app *application.App) { f.app = app }

// emitEvent 向前端发送事件
func (f *FileService) emitEvent(name string, data any) {
	if f.app != nil && f.app.Event != nil {
		f.app.Event.Emit(name, data)
	}
}

// getMytosClient 根据设备IP和实例名创建 MYTOS 客户端
func (f *FileService) getMytosClient(deviceIP, androidName string) (mytos.Client, error) {
	androids, err := f.getAndroid(deviceIP, androidName)
	if err != nil {
		return nil, err
	}

	// 公网模式：走网关透传
	if f.cm != nil && f.cm.GetDeployMode() == "public" && f.sdkApiSvc != nil {
		token, err := f.sdkApiSvc.GetPublicToken()
		if err != nil {
			return nil, fmt.Errorf("获取公网 token 失败: %w", err)
		}
		return mirrorimg.NewPublicMytosClientForAndroid(f.mirrorSvc, androids, deviceIP, token), nil
	}

	var addr ports.Addr
	if ports.IsMacvlanDirect(androids.NetworkName, androids.PortBindings) && androids.ContainerIP != "" {
		addr = ports.MYTOSDirect(*androids)
	} else {
		// 主机地址用 android.IP：v2/public 下传入的 deviceIP 可能是序列号，不能当主机名连
		addr = ports.MYTOS(*androids, androids.IP)
	}

	return mirrorimg.NewMytosClientForAndroid(f.mirrorSvc, androids, addr.Host, addr.Port), nil
}

// getAndroid 根据设备标识与容器名查配置缓存中的云机。
// 状态护栏：命中后校验容器状态为可操作（running/starting/restarting/resetting），
// 关机（exited/dead/stopped/created）容器按缓存端口拨号必然失败（dial refused），
// 返回明确错误而非让调用方拿到一个注定拨不通的客户端。
// 注意：本护栏作用于 getMytosClient 的全部入口（单发上传/下载/列目录等）。
func (f *FileService) getAndroid(deviceIP, name string) (*config.AndroidInfo, error) {
	a, err := f.getAndroidLoose(deviceIP, name)
	if err != nil {
		return nil, err
	}
	if !runnableContainerStatus(a.Status) {
		return nil, fmt.Errorf("云机 %s 已关机（状态 %s），无法进行文件操作", a.Name, a.Status)
	}
	return a, nil
}

// runnableContainerStatus 容器状态是否可操作（与前端 isRunnableStatus 口径同源：
// running/starting/restarting/resetting；paused 归一 starting）。
func runnableContainerStatus(status string) bool {
	switch status {
	case "running", "starting", "restarting", "resetting", "paused":
		return true
	default:
		return false
	}
}
