package maintenance

// ssh_service.go — 魔云互联面板的 SSH 服务注册（Alpine rc-service / Debian
// systemd / nohup+inittab respawn 兜底），从 ssh_utils.go 拆出（行数指标）。

import (
	"fmt"
	"log"
	"strings"

	"golang.org/x/crypto/ssh"
)

// installAlpineService 注册 Alpine 系统服务；失败降级 nohup 拉起（V2 主机等
// 精简系统无 rc-update/rc-service——os-release 检测可能仍判 alpine）。
// form 由调用方（InstallMytPanel，host IP 已解析）传入——nohup 兜底/respawn
// 的 v2 启动参数需要 -host-ip <真实IP>，此处不能自行按空 IP 构造形态。
func installAlpineService(sshClient *ssh.Client, form PanelForm) error {
	steps := []struct{ desc, cmd string }{
		{"复制服务文件", fmt.Sprintf("echo '%s' | sudo -S sh -c 'cp /home/user/deploy/alpine-openrc /etc/init.d/myt-panel && sed -i \"s/\\\\r$//\" /etc/init.d/myt-panel && chmod +x /etc/init.d/myt-panel'", sshPassword)},
		{"创建日志目录", fmt.Sprintf("echo '%s' | sudo -S mkdir -p /home/user/logs", sshPassword)},
		{"注册开机启动", fmt.Sprintf("echo '%s' | sudo -S rc-update add myt-panel default 2>/dev/null || true", sshPassword)},
		{"启动服务", fmt.Sprintf("echo '%s' | sudo -S rc-service myt-panel start", sshPassword)},
	}
	if err := runInstallSteps(sshClient, steps); err != nil {
		return fallbackNohupStart(sshClient, form, "alpine(rc-update/rc-service 不可用)", err)
	}
	return nil
}

// installDebianService 注册 Debian 系统服务；失败降级 nohup 拉起（V2 主机等
// 精简系统无 systemd——os-release 检测可能仍判 debian）。form 同上由调用方传入。
func installDebianService(sshClient *ssh.Client, form PanelForm) error {
	steps := []struct{ desc, cmd string }{
		{"复制服务文件", fmt.Sprintf("echo '%s' | sudo -S sh -c 'cp /home/user/deploy/debian-systemd.service /etc/systemd/system/myt-panel.service && sed -i \"s/\\\\r$//\" /etc/systemd/system/myt-panel.service'", sshPassword)},
		{"重载systemd", fmt.Sprintf("echo '%s' | sudo -S systemctl daemon-reload", sshPassword)},
		{"注册开机启动", fmt.Sprintf("echo '%s' | sudo -S systemctl enable myt-panel", sshPassword)},
		{"创建日志目录", fmt.Sprintf("echo '%s' | sudo -S mkdir -p /home/user/logs", sshPassword)},
		{"启动服务", fmt.Sprintf("echo '%s' | sudo -S systemctl start myt-panel", sshPassword)},
	}
	if err := runInstallSteps(sshClient, steps); err != nil {
		return fallbackNohupStart(sshClient, form, "debian(systemctl 不可用)", err)
	}
	return nil
}

// fallbackNohupStart 服务注册失败时的 nohup 兜底拉起（V2 主机实测无 OpenRC/
// systemd；SDK 部署链路 v2sdk.go 同款模式：sudo nohup 后台拉起，进程自杀或断电
// 后不自动重启、重启后需重新安装——与 SDK 兜底的自启语义一致）。
// nohup 拉起成功后追加 busybox inittab respawn 注册（registerInittabRespawn），
// 覆盖 nohup 兜底「设备重启后面板丢失」的缺口。
// 日志路径与 OpenRC/systemd 配置一致（/home/user/logs/myt-panel.log）。
// 启动命令与 kill/pkill 模式按面板形态取（v2: myt-panel-v2 全参数）。
func fallbackNohupStart(sshClient *ssh.Client, form PanelForm, cause string, regErr error) error {
	log.Printf("[维护] 服务注册失败（%s）: %v，降级 nohup 拉起", cause, regErr)
	killCmd := fmt.Sprintf(
		"echo '%s' | sudo -S sh -c 'pkill -f \"(^|/)%s$\" 2>/dev/null; true'", sshPassword, form.Binary)
	RunSSHCmd(sshClient, killCmd) // 无旧进程返回 1 正常，不阻断
	startCmd := nohupStartCmd(form)
	if _, err := sshExecWithOutput(sshClient, startCmd); err != nil {
		return fmt.Errorf("服务注册失败且 nohup 兜底拉起失败（%s）: %w", cause, regErr)
	}
	// respawn 注册失败不影响安装结果（只读 fs 等场景容忍），仅告警。
	if err := registerInittabRespawn(sshClient, form); err != nil {
		log.Printf("[维护] inittab respawn 注册失败（设备重启后面板不会自启）: %v", err)
	}
	log.Printf("[维护] nohup 兜底拉起成功 + inittab respawn 已注册（当前进程由 nohup 管，设备重启后 init 接管）")
	return nil
}

// nohupStartCmd 面板 nohup 后台拉起命令（/home/user 下相对路径执行）。
// v3: ./myt-panel -port 8081；v2: ./myt-panel-v2 -host-ip <ip> -sdk-port 81 -port 8181。
func nohupStartCmd(form PanelForm) string {
	return fmt.Sprintf(
		"cd /home/user && echo '%s' | sudo -S -p '' sh -c 'nohup %s >> /home/user/logs/myt-panel.log 2>&1 &' 2>&1",
		sshPassword, form.RelCommandLine())
}

// registerInittabRespawn 向 /etc/inittab 追加 busybox respawn 条目
// 「::respawn:<形态启动命令>」，保障设备重启后面板自启。
//
// 生效与防冲突取舍：
//   - busybox init 只在自身启动（或收到 SIGHUP，行为随版本不一）时重读
//     inittab。这里**不做 kill -HUP 1 热加载**：当前会话进程刚被 nohup 拉起，
//     若 init 立即接管 respawn 会再拉一份，端口冲突第二个实例退出（无害
//     但日志噪音）；respawn 条目写盘即够——我们主要保的就是重启场景，重启后
//     init 必然重读 inittab 接管。
//   - 幂等 + 旧条目替换：专查本形态二进制（v2 查 myt-panel-v2，v3 查
//     myt-panel 且排除 v2 行）；若存在**另一形态**的旧条目（如设备此前装过
//     v3 口径的 myt-panel -port 8081，现切 v2），先 sed 删旧行再追加——避免
//     双 respawn 抢同一日志/行为混乱。删除是宽匹配（含 'myt-panel' 的行），
//     因为旧条目格式不可枚举。
func registerInittabRespawn(sshClient *ssh.Client, form PanelForm) error {
	// 词边界精确匹配，避免 v3 查 'myt-panel' 误命中残留的 v2 条目 'myt-panel-v2'
	checkCmd := fmt.Sprintf("grep -qE '(^|/)%s( |$)' /etc/inittab 2>/dev/null && echo EXISTS || echo ABSENT", form.Binary)
	output, err := sshExecWithOutput(sshClient, checkCmd)
	if err == nil && strings.Contains(output, "EXISTS") {
		log.Printf("[维护] /etc/inittab 已有 %s respawn 条目，跳过注册", form.Binary)
		return nil
	}
	// 删除另一形态的旧条目（含 'myt-panel' 但不含本形态二进制名的行）；
	// v3 形态下 myt-panel 是 v2 条目 myt-panel-v2 的子串，grep -v 反向排除
	// 会把 v3 自己的行也留下——用词边界锚定：先按完整二进制名匹配删。
	// v2 旧条目（myt-panel-v2 ...）在 v3 模式下同样被此宽删清掉。
	legacyCmd := fmt.Sprintf(
		"echo '%s' | sudo -S sh -c \"sed -i '/myt-panel/d' /etc/inittab 2>/dev/null; true\"", sshPassword)
	if _, err := sshExecWithOutput(sshClient, legacyCmd); err != nil {
		log.Printf("[维护] 清理 /etc/inittab 旧 myt-panel 条目失败（继续追加）: %v", err)
	}
	appendCmd := fmt.Sprintf(
		"echo '%s' | sudo -S sh -c 'echo \"::respawn:%s\" >> /etc/inittab'",
		sshPassword, form.CommandLine())
	if _, err := sshExecWithOutput(sshClient, appendCmd); err != nil {
		return fmt.Errorf("追加 /etc/inittab 失败: %w", err)
	}
	// 回读校验：sudo 无输出，grep 命中即视为写入成功（同时覆盖只读 fs
	// 的场景——echo >> 失败时 grep 不会命中，不依赖上一条命令的退出码）。
	verify, err := sshExecWithOutput(sshClient, checkCmd)
	if err != nil || !strings.Contains(verify, "EXISTS") {
		return fmt.Errorf("/etc/inittab 写入后回读校验未命中（可能只读 fs）")
	}
	log.Printf("[维护] 已注册 busybox inittab respawn: ::respawn:%s", form.CommandLine())
	return nil
}

func runInstallSteps(sshClient *ssh.Client, steps []struct{ desc, cmd string }) error {
	for _, step := range steps {
		output, err := sshExecWithOutput(sshClient, step.cmd)
		if err != nil {
			errMsg := fmt.Sprintf("%s失败", step.desc)
			clean := strings.TrimSpace(strings.ReplaceAll(output, "[sudo] password for user:", ""))
			if clean != "" {
				errMsg = fmt.Sprintf("%s失败: %s", step.desc, clean)
			}
			log.Printf("[维护] %s", errMsg)
			return fmt.Errorf("%s", errMsg)
		}
		log.Printf("[维护] %s成功", step.desc)
	}
	return nil
}
