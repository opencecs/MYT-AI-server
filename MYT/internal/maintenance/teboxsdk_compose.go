package maintenance

// tebox 基座容器的 compose 启动分支（发布站链路）。
//
// 发布站已配置且设备有 compose 插件时的基座容器启动分支（发布站链路，
// 失败直接报错，调用方不回退）。
//
// 流程：拉取 compose → SFTP 写 /mmc/tebox/docker-compose.yml → docker rm -f
// tebox（存量 docker run 容器无 compose 标签，compose up 不接管会撞名）→
// `docker compose -f /mmc/tebox/docker-compose.yml up -d`。
//
// 设备无 docker compose 插件（`docker compose version` exit != 0）→ 调用方
// 改走转换器链路 runTeboxBaseViaConvertedRun（同为发布站配置，不是降级）。
//
// 两条启动路径同为发布站配置的执行方式（不是降级关系），任一失败直接报错，
// 无内置脚本回退。安装成功判定为 8088 /health 轮询（InstallTeboxSdk verify
// 阶段）——50051 gRPC 不再探测：发布站 compose 为 network_mode: bridge +
// ports 只发布 9000/8088，50051 未发布到宿主机，远程 TCP 探测必然超时。

import (
	"fmt"
	"log"
	"strings"

	"github.com/pkg/sftp"
	"golang.org/x/crypto/ssh"
)

// teboxComposeRemote compose 文件在设备端的常驻路径（/mmc 持久，重启保留，
// 数据目录 /mmc/tebox 与转换 run 脚本的 mkdir 行为一致）。
const teboxComposeRemote = "/mmc/tebox/docker-compose.yml"

// runTeboxBaseViaCompose 发布站 compose 链路：拉取 compose → SFTP 写入设备 →
// docker compose up -d。任何一步失败直接返回 error（调用方不回退）。
func runTeboxBaseViaCompose(sftpClient *sftp.Client, sshClient *ssh.Client, image string, progress teboxSdkProgress) error {
	progress("base", "从发布站获取基座 compose")
	yaml, err := fetchTeboxCompose(teboxReleaseSlug)
	if err != nil {
		return fmt.Errorf("拉取基座 compose 失败: %w", err)
	}

	// compose 模版自带 image:（发布站渲染时已写入完整引用，与 /hosts/latest
	// 的 image 字段当前同串，但发布站两者独立存储——只改一边时会分叉）。本地
	// 镜像名跟发布站 image 走（loadTeboxBaseImage 只 pull 了 sourceRef 原名），
	// 故 compose up 前按需 docker tag sourceRef → compose 内 image（同串时
	// tag 幂等无害；分叉时补齐本地缺失的 compose 名）。
	if composeImage := extractTeboxComposeImage(yaml); composeImage != "" && composeImage != image && image != "" {
		progress("base", fmt.Sprintf("对齐镜像名 %s → %s", image, composeImage))
		if _, err := runSSHCmd(sshClient, fmt.Sprintf("echo '%s' | sudo -S docker tag %s %s", sshPassword, quoteShellArg(image), quoteShellArg(composeImage))); err != nil {
			return fmt.Errorf("对齐基座镜像名 %s → %s 失败: %w", image, composeImage, err)
		}
	}

	// 设备直通存在性过滤：宿主机缺 /dev/kvm 等设备节点时，docker compose up
	// 直通不存在的设备必失败（容器起不来）。写文件前逐项远程 test -e，缺失项
	// 从 YAML 的 devices: 块剔除（文本按行过滤，保序）并记录日志；全部设备都
	// 缺时仍剔除继续（容器内 QEMU 报错由安装验证阶段的容器日志暴露），不保留
	// 原样让 docker 在启动步骤报错。
	missing, err := filterTeboxComposeDevices(sshClient, yaml, progress)
	if err != nil {
		return fmt.Errorf("设备存在性检查失败: %w", err)
	}
	yaml = missing

	progress("base", "准备目录并写入 docker-compose.yml")
	// 首装或根除后 /mmc/tebox 尚未建立，且 SFTP 登录用户对 /mmc 可能无写权限：
	// 先 sudo 建目录、SFTP 写 /tmp 临时文件，再 sudo mv 落盘到 /mmc/tebox/docker-compose.yml。
	if _, err := runSSHCmd(sshClient, fmt.Sprintf("echo '%s' | sudo -S mkdir -p /mmc/tebox/data /mmc/tebox/user-images /mmc/tebox/instances", sshPassword)); err != nil {
		return fmt.Errorf("创建 /mmc/tebox 目录失败: %w", err)
	}
	const tmpCompose = "/tmp/tebox-docker-compose.yml"
	if err := sftpWriteBytes(sftpClient, []byte(yaml), tmpCompose, 0644); err != nil {
		return fmt.Errorf("上传 compose 临时文件失败: %w", err)
	}
	if _, err := runSSHCmd(sshClient, fmt.Sprintf("echo '%s' | sudo -S mv -f %s %s", sshPassword, tmpCompose, teboxComposeRemote)); err != nil {
		return fmt.Errorf("落盘 compose 文件失败: %w", err)
	}

	// 前置清理：存量容器由 docker run 启动（无 compose 标签），compose up 会
	// 因容器名冲突失败；统一 rm -f 后由 compose 重建。失败不阻断（容器不存在
	// 时 rm 报错属正常，docker compose up 自会暴露真实冲突）。
	_, _ = runSSHCmd(sshClient, fmt.Sprintf("echo '%s' | sudo -S docker rm -f tebox 2>/dev/null", sshPassword))

	progress("base", "docker compose up 启动基座容器")
	log.Printf("[teboxsdk] compose 启动基座容器（%s）", teboxComposeRemote)
	cmd := fmt.Sprintf("echo '%s' | sudo -S docker compose -f %s up -d 2>&1", sshPassword, teboxComposeRemote)
	out, err := runSSHCmd(sshClient, cmd)
	if err != nil {
		return fmt.Errorf("docker compose 启动失败: %w（输出: %s）", err, truncateForLog(out, 200))
	}
	progress("base", "基座容器已启动（compose）")
	log.Printf("[teboxsdk] 基座容器 compose 启动完成: %s", truncateForLog(out, 200))
	return nil
}

// extractTeboxComposeImage 从 compose YAML 文本提取 services 主容器的 image:
// 行值（`    image: xxx`——tebox 发布站模版固定缩进层级，按前导空格精匹配，
// 排除 volumes 里的 image:ro 挂载行等）。提取失败返回空串（跳过防御性 tag，
// compose up 自会暴露真实缺镜像错误）。
func extractTeboxComposeImage(yaml string) string {
	for _, line := range strings.Split(yaml, "\n") {
		if !strings.HasPrefix(line, "    image: ") {
			continue
		}
		value := strings.TrimSpace(strings.TrimPrefix(line, "    image: "))
		if value != "" {
			return value
		}
	}
	return ""
}

// filterTeboxComposeDevices compose YAML 设备直通存在性过滤：提取 devices:
// 块（4 空格缩进 `- ` 列表项）中的宿主机设备路径，逐项远程 `test -e` 探测，
// 缺失项从 YAML 按行剔除（保序），每项缺失记 progress + 日志；/dev/kvm 缺失
// 额外提示（容器内 QEMU 无 KVM 可能起不来或软模拟极慢，若安装后 /health 一直
// 不通可关联本提示）。返回过滤后的 YAML 文本。
//
// 探测目标为 `- ` 后的首段（短语法 host:container 取 host 侧；长语法在发布
// 站模版中不出现，出现时原样保留并跳过过滤——不猜语义）。全部缺失时剔除后
// 继续启动（容器内报错由 /health 验证阶段的容器日志暴露）。设备路径仅用于 test -e 与日志，不
// 拼接进其他命令。
func filterTeboxComposeDevices(sshClient *ssh.Client, yamlText string, progress teboxSdkProgress) (string, error) {
	lines := strings.Split(yamlText, "\n")
	var devices []string
	inBlock := false
	for _, line := range lines {
		if strings.HasPrefix(line, "    devices:") {
			inBlock = true
			continue
		}
		if inBlock {
			if strings.HasPrefix(line, "      - ") {
				item := strings.TrimSpace(strings.TrimPrefix(line, "      - "))
				if item != "" && !strings.Contains(item, " ") {
					devices = append(devices, item)
				}
				continue
			}
			inBlock = false // devices: 块结束（非列表项行）
		}
	}
	if len(devices) == 0 {
		return yamlText, nil
	}

	missing := map[string]bool{}
	for _, dev := range devices {
		host := dev
		if i := strings.IndexByte(dev, ':'); i >= 0 {
			host = dev[:i]
		}
		out, err := runSSHCmd(sshClient, fmt.Sprintf("test -e %s && echo yes || echo no", quoteShellArg(host)))
		if err != nil {
			return "", fmt.Errorf("探测设备 %s 失败: %w", host, err)
		}
		if strings.Contains(out, "yes") {
			continue
		}
		missing[dev] = true
		msg := fmt.Sprintf("跳过不存在的设备 %s", host)
		log.Printf("[teboxsdk] %s", msg)
		progress("base", msg)
		if host == "/dev/kvm" {
			log.Printf("[teboxsdk] 设备缺 KVM，基座可能无法启动或性能受限")
			progress("base", "设备缺 KVM，基座可能无法启动或性能受限")
		}
	}
	if len(missing) == 0 {
		return yamlText, nil
	}

	allMissing := len(missing) == len(devices)
	var kept []string
	inBlock = false
	for _, line := range lines {
		if strings.HasPrefix(line, "    devices:") {
			inBlock = true
			// 若全部设备均缺失，连同 devices: 键一并移除，避免空键解析为 null 被 compose 拒绝
			if !allMissing {
				kept = append(kept, line)
			}
			continue
		}
		if inBlock && strings.HasPrefix(line, "      - ") {
			item := strings.TrimSpace(strings.TrimPrefix(line, "      - "))
			if missing[item] {
				continue // 剔除缺失项
			}
			kept = append(kept, line)
			continue
		}
		if inBlock {
			inBlock = false
		}
		kept = append(kept, line)
	}
	return strings.Join(kept, "\n"), nil
}

// deviceSupportsCompose 探测设备 docker compose 插件可用性（exit 0 即可用）。
func deviceSupportsCompose(sshClient *ssh.Client) bool {
	out, err := runSSHCmd(sshClient, "docker compose version >/dev/null 2>&1 && echo yes || echo no")
	if err != nil {
		return false
	}
	return strings.Contains(out, "yes")
}
