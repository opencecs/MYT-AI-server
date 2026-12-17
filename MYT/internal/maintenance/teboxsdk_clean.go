package maintenance

// tebox 全量根除——设备右键「tebox 插件」卸载升级后的新语义（替代保守卸载
// UninstallTeboxSdk 的对外入口，保守实现保留用于内部回退/对照）。
//
// 与保守卸载的差异：保守卸载只删 tobox_player SDK 本体（crontab → 杀进程 →
// 删安装目录），不动 tebox 基座与云机数据；根除（TeboxClean）= 机器级清除：
//   1. 删容器：tebox 四合一基座 + 所有 tebox-cm-* 云机容器（rm -f）
//   2. 删镜像：tebox-bundle / mytos/dobox / suyunfei tebox·dobox / tebox-admin
//   3. 删数据目录：/mmc/tebox（含云机 userdata）、/mmc/tebox-images
//   4. 杀 QEMU 残留进程 + prune docker dangling 层
//   5. 清宿主 SDK 残留：/home/user/tobox_player + crontab run.sh 自启条目 +
//      宿主 tobox_player/run.sh 进程（旧 install-sdk.sh 装的本体，幂等清理，
//      参照 teboxsdk_uninstall.go 的清理做法）
//
// 执行方式与 install-sdk.sh 同型：go:embed 内嵌脚本 → SFTP 上传到 /tmp →
// sudo bash 执行，输出逐行流式回调进度（脚本带 [N/6] 步骤标记）。
// 脚本只按名字模式精确匹配 tebox 体系资源，不动其他容器/镜像与 docker 本体。
// 删除决策在客户端确认弹窗（算术题），脚本无交互。

import (
	_ "embed"
	"fmt"
	"log"
	"strings"
	"time"

	"github.com/pkg/sftp"
)

//go:embed scripts/clean-tebox.sh
var teboxCleanScript []byte

const (
	// teboxCleanRemoteScript 设备端根除脚本路径（/tmp，重启即清）
	teboxCleanRemoteScript = "/tmp/clean-tebox.sh"
	// teboxCleanOverallTimeout 根除整体超时：rm -rf /mmc/tebox（云机 userdata
	// 可能数十 GB）+ 镜像删除都慢，与安装链路对齐给 10 分钟（任务队列层另有
	// 20min 兜底）。
	teboxCleanOverallTimeout = 10 * time.Minute
)

// TeboxClean 对一台设备执行 tebox 全量根除（阻塞执行，SSH 两步：上传 → sudo 执行）。
// 输出逐行经 progress(stage, message) 透传（stage 固定 "clean"，脚本自带
// [N/7] 步骤标记，任务面板按行显示当前动作）。
func TeboxClean(deviceIP string, progress teboxSdkProgress) error {
	if progress == nil {
		progress = func(string, string) {}
	}
	ip := extractPureIP(deviceIP)
	log.Printf("[teboxsdk] 开始 tebox 全量根除: %s", ip)

	progress("clean", "连接设备")
	sshClient, err := dialSSH(ip)
	if err != nil {
		return fmt.Errorf("SSH 连接失败: %w", err)
	}
	defer sshClient.Close()

	progress("clean", "上传清理脚本")
	sftpClient, err := sftp.NewClient(sshClient)
	if err != nil {
		return fmt.Errorf("SFTP 连接失败: %w", err)
	}
	defer sftpClient.Close()
	if err := sftpWriteBytes(sftpClient, teboxCleanScript, teboxCleanRemoteScript, 0755); err != nil {
		return fmt.Errorf("上传清理脚本失败: %w", err)
	}

	// sudo 提权执行（docker / rm /mmc 都要 root）：与 install 链路同凭据模式。
	// 输出逐行透传进度；结束后清理设备端脚本（失败不阻断——/tmp 重启即清）。
	progress("clean", "执行清理脚本")
	cmd := fmt.Sprintf("echo '%s' | sudo -S -p '' bash %s 2>&1", sshPassword, teboxCleanRemoteScript)
	var lastLine string
	var residues []string
	err = sshExecStreaming(sshClient, cmd, teboxCleanOverallTimeout, func(line string) {
		lastLine = line
		if strings.Contains(line, "[RESIDUE]") {
			residues = append(residues, strings.TrimSpace(line))
		}
		progress("clean", line)
	})
	_, _ = runSSHCmd(sshClient, fmt.Sprintf("rm -f %s", teboxCleanRemoteScript))
	if err != nil {
		if len(residues) > 0 {
			return fmt.Errorf("tebox 根除不彻底（存在残留）: %s", strings.Join(residues, "; "))
		}
		if detail := truncateForLog(lastLine, 200); detail != "" {
			return fmt.Errorf("%w（最后输出: %s）", err, detail)
		}
		return err
	}
	if len(residues) > 0 {
		return fmt.Errorf("tebox 根除不彻底（存在残留）: %s", strings.Join(residues, "; "))
	}
	if strings.Contains(lastLine, "全量根除完成") {
		log.Printf("[teboxsdk] %s tebox 全量根除完成", ip)
		progress("clean", "tebox 全量根除完成")
		return nil
	}
	return fmt.Errorf("清理脚本退出异常（未输出完成标记，请检查设备）")
}

// TeboxCleanWithTimeout 带整体超时的根除入口（任务队列 handler 用，防单步挂死占队列）。
func TeboxCleanWithTimeout(deviceIP string, progress teboxSdkProgress) error {
	done := make(chan error, 1)
	go func() { done <- TeboxClean(deviceIP, progress) }()
	select {
	case err := <-done:
		return err
	case <-time.After(teboxCleanOverallTimeout + 30*time.Second):
		return fmt.Errorf("tebox 根除整体超时（%d 分钟），已中止", int((teboxCleanOverallTimeout + 30*time.Second).Minutes()))
	}
}
