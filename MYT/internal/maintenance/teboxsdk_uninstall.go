package maintenance

// tebox_player SDK（tobox_player）远程卸载——V3 本地模式设备右键「tebox 卸载」。
//
// 卸载范围（决策已拍板）：只删 tobox_player 本体，**不删 tebox 基座容器**——
// 基座是云机运行底座，删掉会导致已创建的云机全部无法启动；重装 SDK（右键
// 「tebox 安装」）即可恢复完整链路。
//
// SSH 三步（root 提权，凭据同安装链路 user/myt + TOBOX_SUDO_PASS）：
//  1. crontab 清理：删除指向 run.sh 的 @reboot 自启条目（install-sdk.sh [6/8]
//     装的，按安装目录路径 grep 过滤；crontab -l 为空时跳过，不算错误）
//  2. pkill 进程：tobox_player 二进制（锚定结尾防误杀 run.sh 里路径字符串，
//     与 install-sdk.sh service_running 同款匹配式）+ run.sh 守护循环
//     （守护不杀会立刻把 player 拉回来）
//  3. rm -rf 安装目录：默认 /home/user/tobox_player（install-sdk.sh --dir 默认值）。
//     **目录存在性确认防误删**：删除前 test -d 确认存在、且路径必须含
//     tobox_player 段（防配置漂移把根目录/家目录整个端掉），删除后复查已消失。
//
// /tmp 下的安装脚本与 zip 是旧 install-sdk.sh 链路的安装残留，一并清理
// （rm -f，不存在不报错）。

import (
	"fmt"
	"log"
	"strings"
	"time"
)

const (
	// teboxInstallDir tobox_player 安装目录（install-sdk.sh --dir 默认值）
	teboxInstallDir = "/home/user/tobox_player"
	// teboxUninstallTimeout 卸载整体超时（rm -rf 目录含 sdk.log 等大文件可能
	// 慢，给足余量；任务队列层还有 20min 兜底）
	teboxUninstallTimeout = 2 * time.Minute
)

// teboxUninstallProgress 卸载进度回调（step: cron/kill/dir）
type teboxUninstallProgress func(step, message string)

// UninstallTeboxSdk 卸载一台设备的 tobox_player SDK（阻塞执行，SSH 三步）。
// 不动 tebox 基座容器与镜像。设备未安装（目录不存在）返回明确提示而非报错——
// 卸载幂等，重复执行安全。
func UninstallTeboxSdk(deviceIP string, progress teboxUninstallProgress) error {
	if progress == nil {
		progress = func(string, string) {}
	}
	ip := extractPureIP(deviceIP)
	log.Printf("[teboxsdk] 开始卸载 tobox_player SDK: %s", ip)

	progress("cron", "连接设备")
	sshClient, err := dialSSH(ip)
	if err != nil {
		return fmt.Errorf("SSH 连接失败: %w", err)
	}
	defer sshClient.Close()

	// 提权前缀（root 则免）：与 install-sdk.sh 的 TOBOX_SUDO_PASS 提权语义一致
	sudo := fmt.Sprintf("echo '%s' | sudo -S -p '' ", sshPassword)

	// ---- 第 1 步：crontab 清理 ----
	// @reboot 条目按安装目录路径过滤（install-sdk.sh 装的行必含 run.sh 全路径）；
	// crontab -l 无条目时 grep 退出码 1，`|| true` 吞掉——root 无 crontab 是常态。
	progress("cron", "清理 crontab 自启条目")
	cleanCron := fmt.Sprintf(
		"%s sh -c 'crontab -l 2>/dev/null | grep -Fv %q | crontab -' || true",
		sudo, teboxInstallDir)
	if _, err := sshExecWithOutput(sshClient, cleanCron); err != nil {
		return fmt.Errorf("清理 crontab 失败: %w", err)
	}

	// ---- 第 2 步：杀进程 ----
	// player 进程匹配 (^|/)tobox_player$（锚定结尾，与 install-sdk.sh
	// service_running 同款）；run.sh 守护按安装目录路径锚定结尾。
	// pkill 无匹配退出码 1，`|| true` 吞掉。杀完 sleep 1 等进程退出。
	progress("kill", "停止 tobox_player 与守护进程")
	killCmd := fmt.Sprintf(
		"%s sh -c 'pkill -f \"(^|/)tobox_player$\" || true; pkill -f \"%s/run.sh$\" || true; sleep 1' 2>&1",
		sudo, teboxInstallDir)
	if _, err := sshExecWithOutput(sshClient, killCmd); err != nil {
		return fmt.Errorf("停止进程失败: %w", err)
	}

	// ---- 第 3 步：删安装目录（存在性确认防误删） ----
	progress("dir", "确认安装目录")
	// 前置防线：路径必须含 tobox_player 段（防常量被误改后把根目录端掉）
	if !strings.Contains(teboxInstallDir, "tobox_player") {
		return fmt.Errorf("安装目录配置异常（%s），拒绝删除", teboxInstallDir)
	}
	checkOut, err := sshExecWithOutput(sshClient, fmt.Sprintf(
		"%s sh -c 'test -d %s && echo exists || echo missing'", sudo, teboxInstallDir))
	if err != nil {
		return fmt.Errorf("检查安装目录失败: %w", err)
	}
	if !strings.Contains(checkOut, "exists") {
		// 目录不存在：crontab/进程清理已做（幂等），删除步骤无事可做。
		// 视为成功——「未安装」不是错误，避免重装中断后的二次卸载被卡死。
		log.Printf("[teboxsdk] %s 安装目录不存在（视为已卸载）", ip)
		progress("dir", "安装目录不存在（无需删除）")
		return nil
	}

	progress("dir", fmt.Sprintf("删除安装目录 %s", teboxInstallDir))
	rmCmd := fmt.Sprintf("%s sh -c 'rm -rf %s && test ! -d %s && echo removed'",
		sudo, teboxInstallDir, teboxInstallDir)
	out, err := sshExecWithOutput(sshClient, rmCmd)
	if err != nil {
		return fmt.Errorf("删除安装目录失败: %w", err)
	}
	if !strings.Contains(out, "removed") {
		return fmt.Errorf("删除后复查：安装目录 %s 仍存在（可能有进程占用）", teboxInstallDir)
	}

	// /tmp 安装残留（install-sdk.sh 时代的脚本 + zip，链路已退役）：rm -f，
	// 失败不阻断（重启即清）
	_, _ = sshExecWithOutput(sshClient, "rm -f /tmp/install-sdk.sh /tmp/tebox-sdk.zip")

	// 终态确认：8088 /health 应不可达（进程已死）
	deadline := time.Now().Add(10 * time.Second)
	for time.Now().Before(deadline) {
		if !CheckTeboxSdkHealth(ip) {
			log.Printf("[teboxsdk] %s 卸载完成（/health 已不可达）", ip)
			progress("dir", "卸载完成")
			return nil
		}
		time.Sleep(time.Second)
	}
	return fmt.Errorf("卸载完成但 8088 /health 仍可达（进程可能未退出，请检查设备）")
}

// UninstallTeboxSdkWithTimeout 带整体超时的卸载入口（任务队列 handler 用，
// SSH 命令内部各自有超时，这里兜整体上限，防单步挂死占队列）。
func UninstallTeboxSdkWithTimeout(deviceIP string, progress teboxUninstallProgress) error {
	done := make(chan error, 1)
	go func() { done <- UninstallTeboxSdk(deviceIP, progress) }()
	select {
	case err := <-done:
		return err
	case <-time.After(teboxUninstallTimeout):
		return fmt.Errorf("卸载整体超时（%d 分钟），已中止", int(teboxUninstallTimeout.Minutes()))
	}
}
