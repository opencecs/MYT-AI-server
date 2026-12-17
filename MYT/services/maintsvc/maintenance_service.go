// Package maintsvc 维护域 Wails 服务层：tebox SDK 安装卸载、魔云互联面板、
// 日志清理与群控（屏幕镜像/远程控制）。
package maintsvc

import (
	"fmt"
	"sync"

	"github.com/moyunteng/myt/internal/config"
	"github.com/moyunteng/myt/internal/maintenance"
	mytsdkapi "github.com/moyunteng/myt/internal/sdkapi"
	"github.com/moyunteng/myt/internal/taskqueue"
	sdkapisvc "github.com/moyunteng/myt/services/sdkapi"
)

type MaintenanceServiceWrapper struct {
	cm        *config.Manager
	sdkApiSvc sdkapisvc.ClientFactory
	taskSvc   *taskqueue.Service
}

// NewMaintenanceServiceWrapper 创建维护服务。
func NewMaintenanceServiceWrapper(cm *config.Manager) *MaintenanceServiceWrapper {
	return &MaintenanceServiceWrapper{cm: cm}
}

// SetSdkApiService 注入 SDK API 服务（用于公网模式客户端创建）
func (m *MaintenanceServiceWrapper) SetSdkApiService(svc sdkapisvc.ClientFactory) {
	m.sdkApiSvc = svc
}

// SetTaskQueueService 注入任务队列服务（SubmitTeboxInstallTask 提交任务用）
//
//wails:ignore
func (m *MaintenanceServiceWrapper) SetTaskQueueService(svc *taskqueue.Service) {
	m.taskSvc = svc
}

// newClient 创建带密码的 SDK 客户端（公网模式走网关透传）
func (m *MaintenanceServiceWrapper) newClient(deviceIP string) *mytsdkapi.Client {
	if m.sdkApiSvc != nil {
		return m.sdkApiSvc.NewClient(deviceIP)
	}
	// 降级：sdkApiSvc 未注入时走本地直连
	client := mytsdkapi.NewClient(deviceIP)
	if m.cm != nil {
		if pwd := m.cm.GetDevicePassword(deviceIP); pwd != "" {
			client.SetPassword(pwd)
		}
	}
	return client
}

// isV4Mode v4 模式判定。
//
// V4 主机（tobox_player）只提供 8088 的实例/镜像管理接口；维护类操作全部依赖
// V3 设备的 SSH 通道或 8000 SDK 接口（/server/device/*、/android/pruneImages…），
// 在 V4 下必然失败。这些入口在 UI 上照旧显示（与其他模式一致），点击后走
// v4Unsupported 返回明确原因，而不是让用户等几十秒超时或看到"指令已发送"的假成功。
func (m *MaintenanceServiceWrapper) isV4Mode() bool {
	return m.cm != nil && m.cm.GetDeployMode() == "v4"
}

// v4Unsupported 维护类操作的 V4 拒绝返回（与 maintenance 包的 errResult 同构）
func v4Unsupported(op string) map[string]interface{} {
	return map[string]interface{}{
		"success": false,
		"message": "tebox 模式暂不支持「" + op + "」（tebox 主机只提供 8088 实例管理接口，无 SSH/8000 维护通道）",
	}
}

// InstallMytPanel 安装魔云互联面板。
func (m *MaintenanceServiceWrapper) InstallMytPanel(deviceIP string) map[string]interface{} {
	if m.isV4Mode() {
		return v4Unsupported("安装魔云互联")
	}
	return maintenance.InstallMytPanel(deviceIP)
}

// UninstallMytPanel 卸载魔云互联面板。
func (m *MaintenanceServiceWrapper) UninstallMytPanel(deviceIP string) map[string]interface{} {
	if m.isV4Mode() {
		return v4Unsupported("卸载魔云互联")
	}
	return maintenance.UninstallMytPanel(deviceIP)
}

// CheckMytPanelInstalled 检查面板是否已安装。
func (m *MaintenanceServiceWrapper) CheckMytPanelInstalled(deviceIP string) map[string]interface{} {
	if m.isV4Mode() {
		return v4Unsupported("查询魔云互联状态")
	}
	return maintenance.CheckMytPanelInstalled(deviceIP)
}

// StartMytPanel 拉起设备上已安装但未运行的魔云互联面板（SSH nohup，重启后
// 进程丢失场景的手动补救；v2 与 v3 统一走 internal 的 SSH 路径）。
func (m *MaintenanceServiceWrapper) StartMytPanel(deviceIP string) map[string]interface{} {
	if m.isV4Mode() {
		return v4Unsupported("启动魔云互联")
	}
	return maintenance.StartMytPanel(deviceIP)
}

// --- 公网穿透（frp）：设备端 frpc + 用户服务器端 frps ---

// InstallTunnel 安装隧道服务。
func (m *MaintenanceServiceWrapper) InstallTunnel(deviceIP string, serverAddr string, serverPort int, token string) map[string]interface{} {
	if m.isV4Mode() {
		return v4Unsupported("安装公网穿透")
	}
	return maintenance.InstallTunnel(deviceIP, serverAddr, serverPort, token)
}

// UninstallTunnel 卸载隧道服务。
func (m *MaintenanceServiceWrapper) UninstallTunnel(deviceIP string) map[string]interface{} {
	if m.isV4Mode() {
		return v4Unsupported("卸载公网穿透")
	}
	return maintenance.UninstallTunnel(deviceIP)
}

// InstallTunnelServer / UninstallTunnelServer 作用于「用户自己的服务器」，与设备模式无关，不做 v4 拦截。

// InstallTunnelServer 在服务器上安装隧道服务端。
func (m *MaintenanceServiceWrapper) InstallTunnelServer(serverIP string, srvUser string, srvPassword string, srvPort int, bindPort int, dashboardPort int, dashboardUser string, dashboardPassword string) map[string]interface{} {
	return maintenance.InstallTunnelServer(serverIP, srvUser, srvPassword, srvPort, bindPort, dashboardPort, dashboardUser, dashboardPassword)
}

// UninstallTunnelServer 卸载隧道服务端。
func (m *MaintenanceServiceWrapper) UninstallTunnelServer(serverIP string, srvUser string, srvPassword string, srvPort int) map[string]interface{} {
	return maintenance.UninstallTunnelServer(serverIP, srvUser, srvPassword, srvPort)
}

// GetLogUsage 查询设备日志占用。
func (m *MaintenanceServiceWrapper) GetLogUsage(deviceIP, androidName string) map[string]interface{} {
	if m.isV4Mode() {
		return v4Unsupported("查询日志占用")
	}
	return maintenance.GetLogUsage(deviceIP, androidName, m.newClient(deviceIP))
}

// CleanLogs 清理设备日志。
func (m *MaintenanceServiceWrapper) CleanLogs(deviceIP, androidName string, categories []string) map[string]interface{} {
	if m.isV4Mode() {
		return v4Unsupported("清理日志")
	}
	return maintenance.CleanLogs(deviceIP, androidName, categories, m.newClient(deviceIP))
}

// GetAndroidCacheUsage 查询容器缓存占用。
func (m *MaintenanceServiceWrapper) GetAndroidCacheUsage(deviceIP, androidName string) map[string]interface{} {
	if m.isV4Mode() {
		return v4Unsupported("查询云机缓存占用")
	}
	return maintenance.GetAndroidCacheUsage(deviceIP, androidName, m.newClient(deviceIP))
}

// CleanAndroidCache 清理容器缓存。
func (m *MaintenanceServiceWrapper) CleanAndroidCache(deviceIP, androidName string, categories []string) map[string]interface{} {
	if m.isV4Mode() {
		return v4Unsupported("清理云机缓存")
	}
	return maintenance.CleanAndroidCache(deviceIP, androidName, categories, m.newClient(deviceIP))
}

// ResetDevice 重置设备（清数据）。
func (m *MaintenanceServiceWrapper) ResetDevice(deviceIP string) map[string]interface{} {
	if m.isV4Mode() {
		return v4Unsupported("格式化磁盘")
	}
	return maintenance.ResetDevice(deviceIP)
}

// RebootDevice 重启设备（与重置不同，不清数据）。
func (m *MaintenanceServiceWrapper) RebootDevice(deviceIP string) map[string]interface{} {
	if m.isV4Mode() {
		return v4Unsupported("重启设备")
	}
	return maintenance.RebootDevice(deviceIP)
}

// PruneDeviceImages 清理设备无用镜像。
func (m *MaintenanceServiceWrapper) PruneDeviceImages(deviceIP string) map[string]interface{} {
	if m.isV4Mode() {
		return v4Unsupported("清理设备镜像")
	}
	return maintenance.PruneDeviceImages(deviceIP)
}

// --- tebox_player SDK（tobox_player）安装 ---

// installTeboxMu 安装防重入：同一设备同时只装一次（任务队列已限并发，但
// 用户可能同时右键两台/双击重复提交——同一 IP 二次提交直接拒绝）。
var installTeboxMu sync.Mutex
var installingTeboxIPs = make(map[string]bool)

// CheckTeboxSdkInstalled 查询设备 tobox_player SDK 安装状态（8088 /health）。
func (m *MaintenanceServiceWrapper) CheckTeboxSdkInstalled(deviceIP string) map[string]interface{} {
	if m.isV4Mode() {
		return v4Unsupported("查询 tebox SDK 状态")
	}
	return maintenance.TeboxSdkStatus(deviceIP)
}

// SubmitTeboxInstallTask 提交 tebox SDK 安装任务（任务队列执行，进度在任务面板）。
// 返回任务 ID；同一设备已有安装任务时返回错误。
func (m *MaintenanceServiceWrapper) SubmitTeboxInstallTask(deviceIP string) (string, error) {
	if m.isV4Mode() {
		return "", fmt.Errorf("tebox 模式无需安装 tebox SDK（主机即 tobox_player）")
	}
	if deviceIP == "" {
		return "", fmt.Errorf("未选择目标设备")
	}
	ip := maintenance.ExtractPureIP(deviceIP)
	if !tryLockTeboxInstall(ip) {
		return "", fmt.Errorf("设备 %s 正在安装 tebox SDK，请勿重复操作", ip)
	}
	// 锁在 handler 内释放（teboxInstall handler 完成时经注入钩子 UnlockTeboxInstall）
	taskSvc := m.taskSvc
	if taskSvc == nil {
		UnlockTeboxInstall(ip)
		return "", fmt.Errorf("任务队列服务未初始化")
	}
	return taskSvc.CreateTeboxInstallTask(ip), nil
}

// tryLockTeboxInstall / unlockTeboxInstall 安装防重入：同时检查卸载/根除锁，避免「正在卸载/根除时并发发起安装」。
func tryLockTeboxInstall(ip string) bool {
	teboxUninstallMu.Lock()
	defer teboxUninstallMu.Unlock()
	installTeboxMu.Lock()
	defer installTeboxMu.Unlock()
	if installingTeboxIPs[ip] || uninstallingTeboxIPs[ip] {
		return false
	}
	installingTeboxIPs[ip] = true
	return true
}

// UnlockTeboxInstall 导出给任务队列 handler 在任务终态释放锁（exported：
// taskqueue 包不能引用 main 的未导出符号，经 hook 函数注入）。
func UnlockTeboxInstall(ip string) {
	installTeboxMu.Lock()
	defer installTeboxMu.Unlock()
	delete(installingTeboxIPs, ip)
}

// HasTeboxInstallLock 查询某设备是否正持有安装锁（队列恢复场景：客户端重启后
// 锁丢失，handler 用它避免重复锁提示——目前仅防御性查询）。
func HasTeboxInstallLock(ip string) bool {
	installTeboxMu.Lock()
	defer installTeboxMu.Unlock()
	return installingTeboxIPs[ip]
}

// teboxUninstallMu 卸载防重入（与安装锁同型：提交侧获取、handler 终态释放）。
// 两把锁互查防重入：同设备「正在装时不能卸、正在卸时不能装」。
var teboxUninstallMu sync.Mutex
var uninstallingTeboxIPs = make(map[string]bool)

// tryLockTeboxUninstall 获取卸载锁；同一设备已在卸载 → false。
// 同时检查安装锁：正在安装时拒绝卸载。
func tryLockTeboxUninstall(ip string) bool {
	teboxUninstallMu.Lock()
	defer teboxUninstallMu.Unlock()
	installTeboxMu.Lock()
	defer installTeboxMu.Unlock()
	if uninstallingTeboxIPs[ip] || installingTeboxIPs[ip] {
		return false
	}
	uninstallingTeboxIPs[ip] = true
	return true
}

// UnlockTeboxUninstall 导出给任务队列 handler 在任务终态释放卸载锁。
func UnlockTeboxUninstall(ip string) {
	teboxUninstallMu.Lock()
	defer teboxUninstallMu.Unlock()
	delete(uninstallingTeboxIPs, ip)
}

// SubmitTeboxUninstallTask 提交 tebox SDK 卸载任务（任务队列执行，进度在任务
// 面板）。返回任务 ID；同设备正在安装/卸载时返回错误。
func (m *MaintenanceServiceWrapper) SubmitTeboxUninstallTask(deviceIP string) (string, error) {
	if m.isV4Mode() {
		return "", fmt.Errorf("tebox 模式无需卸载 tebox SDK（主机即 tobox_player）")
	}
	if deviceIP == "" {
		return "", fmt.Errorf("未选择目标设备")
	}
	ip := maintenance.ExtractPureIP(deviceIP)
	if !tryLockTeboxUninstall(ip) {
		return "", fmt.Errorf("设备 %s 正在安装/卸载 tebox SDK，请勿重复操作", ip)
	}
	// 锁在 handler 内释放（teboxUninstall handler 完成时经注入钩子 UnlockTeboxUninstall）
	taskSvc := m.taskSvc
	if taskSvc == nil {
		UnlockTeboxUninstall(ip)
		return "", fmt.Errorf("任务队列服务未初始化")
	}
	return taskSvc.CreateTeboxUninstallTask(ip), nil
}

// SubmitTeboxCleanTask 提交 tebox 全量根除任务（任务队列执行，进度在任务
// 面板）。机器级根除：删 tebox 基座容器 + tebox-cm-* 云机容器 + 全部镜像 +
// /mmc/tebox 数据目录（含云机 userdata）+ QEMU 残留 + dangling 层，不可恢复。
// 返回任务 ID；同设备正在安装/卸载/根除时返回错误。
// 卸载锁复用：tryLockTeboxUninstall / UnlockTeboxUninstall——「装/卸/根除」
// 互斥语义一致，无需第三把锁。
func (m *MaintenanceServiceWrapper) SubmitTeboxCleanTask(deviceIP string) (string, error) {
	if m.isV4Mode() {
		return "", fmt.Errorf("tebox 模式无需根除（主机即 tobox_player，请用设备恢复出厂）")
	}
	if deviceIP == "" {
		return "", fmt.Errorf("未选择目标设备")
	}
	ip := maintenance.ExtractPureIP(deviceIP)
	if !tryLockTeboxUninstall(ip) {
		return "", fmt.Errorf("设备 %s 正在安装/卸载 tebox SDK，请勿重复操作", ip)
	}
	// 锁在 handler 内释放（teboxClean handler 完成时经注入钩子 UnlockTeboxUninstall）
	taskSvc := m.taskSvc
	if taskSvc == nil {
		UnlockTeboxUninstall(ip)
		return "", fmt.Errorf("任务队列服务未初始化")
	}
	return taskSvc.CreateTeboxCleanTask(ip), nil
}

// TeboxBaseUpdateCheck 检查一台设备的 tebox 四合一基座是否有更新（V4 / local 统一，
// 以发布站 /api/v1/hosts/latest?slug=qemu 的 version 为版本口径）。返回结构内带
// message/notConfigured 状态说明（不报错中断，前端按状态渲染设置页引导）。
func (m *MaintenanceServiceWrapper) TeboxBaseUpdateCheck(deviceIP string) *maintenance.TeboxBaseCheckResult {
	return maintenance.TeboxBaseUpdateCheck(deviceIP)
}

// TeboxSdkVersionCheck 检查一台 v4 主机的 tobox_player SDK 是否有更新
// （8088 /info version vs newapi tebox_sdk latest，见 maintenance/update_check_sdk.go）。
// v4 的「基座更新」语义 = SDK 自身更新（主机即 tobox_player，无独立基座容器，
// 发布站也没有 v4 基座 hosts 条目），故本方法仅 v4 模式有意义；local 模式由
// TeboxBaseUpdateCheck 承担。
func (m *MaintenanceServiceWrapper) TeboxSdkVersionCheck(deviceIP string) *maintenance.TeboxSdkCheckResult {
	if !m.isV4Mode() {
		return &maintenance.TeboxSdkCheckResult{
			Message: "仅 tebox（v4）模式需要检查 tobox_player SDK 版本",
		}
	}
	return maintenance.TeboxSdkVersionCheck(deviceIP)
}
