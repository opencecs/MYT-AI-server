package maintenance

// tebox_player SDK（tobox_player）远程安装——V3 本地模式设备右键「tebox 安装」。
//
// 安装编排（全部动作客户端 SSH 编排，无设备端安装脚本——install-sdk.sh 与
// newapi zip 取包链路已退役）：
//
//	SSH 连设备（user/myt，ssh_utils）→ 解析基座镜像来源（发布站
//	/hosts/latest，未配置发布站直接报错——无内置兜底）→
//	docker pull 基座镜像（loadTeboxBaseImage，本地已有则跳过）→
//	startTeboxBase 启动基座容器（发布站 compose up 或 compose→run 转换）→
//	轮询 8088 /health 就绪。
//
// tobox_player SDK 本体由基座容器内程序负责安装/管理（镜像即发布物），客户端
// 不再上传脚本与 zip。版本语义见 teboxsdk_status.go（发布站 version 为准）。

import (
	"fmt"
	"log"
	"strings"
	"time"

	"github.com/pkg/sftp"
)

const (
	// teboxHealthPort tobox_player SDK HTTP 端口（基座容器内 player 默认 8088）
	teboxHealthPort = 8088
	// teboxHealthPollTimeout /health 就绪轮询上限（冷启动二进制加载/守护循环拉起）。
	teboxHealthPollTimeout = 60 * time.Second
)

// teboxSdkProgress 安装进度回调（stage: prepare/pull/base/verify）
type teboxSdkProgress func(stage, message string)

// CheckTeboxSdkHealth 探测设备 8088 /health 是否就绪（tobox_player SDK）。
// 判定：HTTP 200 + 响应体含 "ok"（/health 返回 {"status":"ok"}，宽松匹配
// 避免对字段顺序/引号格式过度约束）。
func CheckTeboxSdkHealth(deviceIP string) bool {
	resp, err := httpGetFast(fmt.Sprintf("http://%s:%d/health", extractPureIP(deviceIP), teboxHealthPort))
	if err != nil {
		return false
	}
	if resp.StatusCode != 200 {
		return false
	}
	return strings.Contains(resp.Body, "ok")
}

// TeboxSdkStatus 见 teboxsdk_status.go（增强版：+version/instanceCount）。

// InstallTeboxSdk 对一台 V3 ARM 设备安装 tobox_player（完整链路，阻塞执行）。
//
// 步骤：SSH 连接 → 解析基座镜像来源（发布站 /hosts/latest，未配置报错）→
// pull 基座镜像（已有则跳过）→ 启动基座容器（双路径编排）→ 轮询 8088
// /health 就绪。
// 幂等：镜像已存在跳过 pull；compose/run 路径自带 docker rm -f 前置清理；
// 重复安装安全。
func InstallTeboxSdk(deviceIP string, progress teboxSdkProgress) error {
	if progress == nil {
		progress = func(string, string) {}
	}
	ip := extractPureIP(deviceIP)
	log.Printf("[teboxsdk] 开始安装 tobox_player: %s", ip)

	// 解析基座镜像来源先行（SSH 连接之前）：发布站未配置 = 配置缺失，直接
	// 报错——不浪费一次 SSH 连接（resolveTeboxBaseSourceImage 查 /hosts/latest
	// 的 image 字段，发布站不可达同样在此中断）。stage 仍报 pull（镜像来源
	// 属于拉取阶段的子步骤，与编排注释一致）。
	progress("pull", "解析发布站基座镜像")
	sourceRef, releaseVer, err := fetchLatestTeboxHost(teboxReleaseSlug)
	if err != nil {
		return fmt.Errorf("基座镜像来源解析失败（pull 阶段）: %w", err)
	}
	log.Printf("[teboxsdk] 发布站基座镜像: %s（version=%s）", sourceRef, releaseVer)

	progress("prepare", "连接设备")
	sshClient, err := dialSSH(ip)
	if err != nil {
		return fmt.Errorf("SSH 连接失败: %w", err)
	}
	defer sshClient.Close()
	sftpClient, err := sftp.NewClient(sshClient)
	if err != nil {
		return fmt.Errorf("SFTP 连接失败: %w", err)
	}
	defer sftpClient.Close()

	// pull 基座镜像：pull 原名不 tag（本地镜像名跟发布站 image 走，启动路径
	// 内部对齐）。pull 失败中断安装并报错（错误已带阶段语义）。
	if err := loadTeboxBaseImage(sshClient, sourceRef, progress); err != nil {
		return fmt.Errorf("基座镜像拉取失败: %w", err)
	}

	// 启动基座容器（双路径编排 startTeboxBase：发布站 compose up 或 compose
	// → docker run 转换，内部先 docker rm -f tebox 清存量容器；tobox_player
	// SDK 本体由基座容器内程序管理）。
	// 发布站未配置 / compose 获取失败 / 转换失败都中断安装并报错（无内置脚本兜底）。
	progress("base", "准备启动基座容器")
	if err := startTeboxBase(sftpClient, sshClient, sourceRef, progress); err != nil {
		return fmt.Errorf("基座容器启动失败: %w", err)
	}

	// 健康验证：基座容器就绪后再确认 tobox_player SDK（8088 /health）就绪。
	// 基座起得慢，给 60s 重试窗口。50051 gRPC 不再探测：发布站 compose 为
	// network_mode: bridge + ports 只发布 9000/8088，50051 未发布到宿主机，
	// 远程 TCP 探测必然超时。
	progress("verify", "验证服务")
	deadline := time.Now().Add(teboxHealthPollTimeout)
	healthOK := false
	for time.Now().Before(deadline) {
		if CheckTeboxSdkHealth(ip) {
			healthOK = true
			break
		}
		time.Sleep(time.Second)
	}
	if !healthOK {
		return fmt.Errorf("基座容器启动后 %ds 内 8088 /health 仍未就绪（详见容器日志）",
			int(teboxHealthPollTimeout.Seconds()))
	}
	// 将发布站基座版本号写入容器持久化挂载目录 /opt/tebox/override/.base_version，
	// 供 8088 /info 返回准确基座版本（即使镜像使用 :latest tag 也能精确比对）。
	if releaseVer != "" {
		writeCmd := fmt.Sprintf(
			"echo '%s' | sudo -S docker exec %s sh -c 'mkdir -p /opt/tebox/override && printf \"%%s\\n\" %s > /opt/tebox/override/.base_version' >/dev/null 2>&1 || true",
			sshPassword, teboxBaseContainer, quoteShellArg(releaseVer),
		)
		if _, werr := runSSHCmd(sshClient, writeCmd); werr != nil {
			log.Printf("[teboxsdk] %s 写入基座版本标记失败（不阻断安装）: %v", ip, werr)
		}
	}
	progress("verify", "基座服务（8088 /health）已就绪")
	log.Printf("[teboxsdk] %s 安装成功（/health 就绪，baseVersion=%s）", ip, releaseVer)
	return nil
}
