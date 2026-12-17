package maintenance

import (
	"fmt"
	"log"
	"strings"

	"golang.org/x/crypto/ssh"
)

// V2 SDK 的 OpenRC 服务注册（设备重启后 SDK 自启）。
//
// 背景：SSH 部署链（DeployV2SdkVersion：v2.sh restart / sudo nohup 兜底）只在
// 部署时拉起进程，设备端没有任何自启机制（实测 192.0.2.5 完全没有；192.0.2.202
// 有 /etc/init.d/myt-sdk-v2 但未 rc-update enable），设备重启后 8000 无人监听。
// 本文件在部署成功后顺带注册 OpenRC 服务（Alpine 无 systemd）：
//
//	检查/写入 /etc/init.d/myt-sdk-v2（模板 = 192.0.2.202 现役脚本全文逐字固化，
//	含 V2 内核模式感知 start_pre：仅 /proc/config.gz 有 CONFIG_MYT_V2=y 才启动，
//	跨模式刷写成 V3 后不会与固件 myt_sdk 抢 8000）→ chmod +x →
//	rc-update add myt-sdk-v2 default（幂等）→ 进程未跑则 rc-service start。
//
// 失败容忍：服务注册是增强不是硬依赖，调用方对返回错误只记日志、不阻断部署。
const (
	// v2SdkServiceName OpenRC 服务名（与 init.d 文件名一致）
	v2SdkServiceName = "myt-sdk-v2"
	// v2SdkInitdPath 设备端服务脚本路径
	v2SdkInitdPath = "/etc/init.d/myt-sdk-v2"
	// v2SdkInitdTmpPath 写盘中转：先以 user 身份写 /tmp，再 sudo 安装到 /etc/init.d
	// （固定名即可：同一设备的部署由 installMu 串行，无并发写冲突）
	v2SdkInitdTmpPath = "/tmp/myt-sdk-v2.initd.new"
)

// v2SdkInitdTemplate OpenRC 服务脚本模板（设备重启后自动在 8000 端口拉起 myt-sdk-go-v2）。
// 仅保留 V2 内核模式感知 start_pre（CONFIG_MYT_V2=y 才启动，刷成 V3 后不与固件 myt_sdk 抢 8000）。
// 不再注入验证环境残留的 GF_GCFG_FILE / GF_SERVER_ADDRESS=":8002"，确保默认监听 :8000。
const v2SdkInitdTemplate = `#!/sbin/openrc-run
supervisor=supervise-daemon

name="MYT SDK V2"
description="V2 box SDK (myt-sdk-go-v2) on port 8000"

command="/home/user/v2/myt-sdk-go-v2"
command_args=""
MYTSDKV2_LOGFILE="/var/log/myt-sdk-v2.log"
supervise_daemon_args="--chdir /home/user/v2 --stderr \"${MYTSDKV2_LOGFILE}\" --stdout \"${MYTSDKV2_LOGFILE}\""
retry="TERM/60/KILL/10"

depend() {
	after firewall docker
}

start_pre() {
	# 模式感知自启：仅 V2 内核模式（/proc/config.gz 有 CONFIG_MYT_V2=y）启动；
	# V3 模式跳过——固件体系在该模式下拉起 myt_sdk 占 8000，我们不与之抢。
	# 判定失败（config.gz 不可读）→ 保守跳过，模式未知不启动。
	# 口径对齐 kernelupgrade.DetectModeFromConfig：^ 锚定，CONFIG_MYT_V2_MODULE=y 不算。
	if ! zcat /proc/config.gz 2>/dev/null | grep -q "^CONFIG_MYT_V2=y"; then
		ewarn "myt-sdk-v2: 非 V2 内核模式（或 config.gz 不可读），跳过启动"
		return 1
	fi
}
`

// v2SdkInitdKeyLines 判定设备端已有脚本是否「内容一致」的关键行：
// 缺任一行即视为陈旧/残缺，用模板覆盖。比对关键行而非全文，容忍注释差异——
// 服务能否正确工作取决于这几行（openrc-run 头、supervise-daemon 守护、
// 约定二进制路径、V2 内核模式裁决）。
var v2SdkInitdKeyLines = []string{
	"#!/sbin/openrc-run",
	"supervisor=supervise-daemon",
	`command="/home/user/v2/myt-sdk-go-v2"`,
	"^CONFIG_MYT_V2=y",
}

// v2SdkInitdContentOK 判定已有 init.d 脚本内容是否可用（关键行全命中且不含旧 8002 残留）。
func v2SdkInitdContentOK(content string) bool {
	if strings.Contains(content, `GF_SERVER_ADDRESS=":8002"`) || strings.Contains(content, `GF_GCFG_FILE="/home/user/v2/config.yaml"`) {
		return false
	}
	for _, key := range v2SdkInitdKeyLines {
		if !strings.Contains(content, key) {
			return false
		}
	}
	return true
}

// v2SdkInitdWriteCmd 生成「写 /tmp → sudo 安装到 /etc/init.d（+x）」的远程命令。
// heredoc 引号定界（<<'EOF'）防变量展开：模板里的 ${MYTSDKV2_LOGFILE} 原样落盘。
func v2SdkInitdWriteCmd() string {
	return "cat > " + v2SdkInitdTmpPath + " <<'MYT_INITD_EOF'\n" +
		v2SdkInitdTemplate +
		"MYT_INITD_EOF\n" +
		fmt.Sprintf("printf '%%s\\n' myt | sudo -S -p '' sh -c %q 2>&1",
			"cat "+v2SdkInitdTmpPath+" > "+v2SdkInitdPath+
				" && chmod +x "+v2SdkInitdPath+" && rm -f "+v2SdkInitdTmpPath)
}

// ensureV2SdkServiceScriptOnly 仅检查并同步 /etc/init.d/myt-sdk-v2 脚本（不触发 start）。
func ensureV2SdkServiceScriptOnly(client *ssh.Client, deviceIP string) error {
	out, _ := RunSSHCmd(client, "cat "+v2SdkInitdPath+" 2>/dev/null; true")
	if v2SdkInitdContentOK(out) {
		log.Printf("[v2sdk] %s OpenRC 服务脚本 %s 已一致，跳过写盘", deviceIP, v2SdkInitdPath)
		return nil
	}
	if _, err := RunSSHCmd(client, v2SdkInitdWriteCmd()); err != nil {
		return fmt.Errorf("写入 %s 失败: %w", v2SdkInitdPath, err)
	}
	log.Printf("[v2sdk] %s 已写入 OpenRC 服务脚本 %s", deviceIP, v2SdkInitdPath)
	return nil
}

// ensureV2SdkService 注册 OpenRC 自启服务（幂等）：
//  1. init.d 脚本：已存在且关键行齐全 → 跳过写盘；缺失/残缺 → 模板覆盖；
//  2. chmod +x + rc-update add default（先 rc-update show 查重，重复 add 不报错）；
//  3. 进程未跑则顺带 rc-service start（走 start_pre 模式裁决；失败仅记日志）。
//
// 步骤 1/2 失败返回 error（调用方容忍）；步骤 3 是锦上添花，失败仅记日志。
func ensureV2SdkService(client *ssh.Client, deviceIP string) error {
	if err := ensureV2SdkServiceScriptOnly(client, deviceIP); err != nil {
		return err
	}
	// rc-update add 需 root（写 /etc/runlevels）；show 查重幂等，已注册不再 add
	ensureCmd := fmt.Sprintf("printf '%%s\\n' myt | sudo -S -p '' sh -c %q 2>&1",
		fmt.Sprintf("chmod +x %[2]s 2>/dev/null; rc-update show default 2>/dev/null | grep -q %[1]s || rc-update add %[1]s default",
			v2SdkServiceName, v2SdkInitdPath))
	if _, err := RunSSHCmd(client, ensureCmd); err != nil {
		return fmt.Errorf("rc-update 注册 %s 失败: %w", v2SdkServiceName, err)
	}
	// 当前进程已在跑（部署链刚拉起）则不重复拉起；未跑顺带 start
	startCmd := fmt.Sprintf(
		"pgrep -f 'myt-sdk(-go)?-v2' >/dev/null 2>&1 || (printf '%%s\\n' myt | sudo -S -p '' rc-service %[1]s start 2>&1)",
		v2SdkServiceName)
	if _, err := RunSSHCmd(client, startCmd); err != nil {
		log.Printf("[v2sdk] %s 顺带 rc-service start 失败（不阻断）: %v", deviceIP, err)
	}
	return nil
}

// EnsureV2SdkServiceOpenRC 注册 OpenRC 自启服务的导出入口（自建 SSH 连接），
// 供 8000 自升级安装链（services/sdkapi sdkinstall_v2）在版本确认成功后调用。
// 部署链内部（DeployV2SdkVersion 已持有连接）直接用 ensureV2SdkService。
func EnsureV2SdkServiceOpenRC(deviceIP string) error {
	client, err := DialSSH(deviceIP)
	if err != nil {
		return fmt.Errorf("SSH 连接失败: %w", err)
	}
	defer client.Close()
	return ensureV2SdkService(client, deviceIP)
}
