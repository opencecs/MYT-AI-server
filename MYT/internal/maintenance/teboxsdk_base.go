package maintenance

// tebox 安装流程的基座容器三步：解析镜像来源（发布站）→ pull 基座镜像 →
// run 基座容器（双路径：compose 插件 / compose→run 转换）。
//
// 基座镜像统一从发布站（tebox-release）获取：resolveTeboxBaseSourceImage 返回
// /api/v1/hosts/latest 的 image 字段（teboxsdk_release.go），loadTeboxBaseImage
// pull 原名不 tag（本地镜像名跟发布站 image 走）。未配置发布站 = 配置缺失，
// 直接报错（见 teboxReleaseNotConfiguredErr）——基座链路无内置兜底。
//
// run 步骤双路径（teboxsdk_compose.go / teboxsdk_composeconvert.go）：
//   - 设备有 docker compose 插件 → runTeboxBaseViaCompose（发布站 compose up）
//   - 无插件 → runTeboxBaseViaConvertedRun（发布站 compose 转 docker run）
//
// 两条路径同为发布站配置的执行方式（不是降级关系），任一失败直接报错，无
// 内置脚本回退。安装成功判定为 8088 /health 轮询（InstallTeboxSdk verify 阶段，
// teboxsdk.go）——50051 gRPC 不再探测：发布站 compose 为 network_mode: bridge
// + ports 只发布 9000/8088，50051 未发布到宿主机，远程 TCP 探测必然超时。

import (
	"fmt"
	"log"
	"strings"
	"time"

	"github.com/pkg/sftp"
	"golang.org/x/crypto/ssh"
)

const (
	// teboxPullTimeout 基座镜像 pull 超时：镜像数百 MB 级，设备外网带宽不可控，
	// 放宽到 10 分钟（与 dobox 镜像拉取同窗，任务队列整体兜底 20min 覆盖）。
	teboxPullTimeout = 10 * time.Minute
)

// startTeboxBase 启动 tebox 基座容器（阻塞执行，双路径编排）：
//   - 发布站未配置 → 配置缺失错误（无内置兜底）
//   - 设备有 docker compose 插件 → runTeboxBaseViaCompose
//   - 否则 → runTeboxBaseViaConvertedRun（compose → docker run 转换）
//
// image 为发布站 /hosts/latest 的镜像引用（loadTeboxBaseImage 的 pull 目标），
// 两条启动路径内部各自对齐 compose 内 image 与该引用（docker tag 幂等补齐）。
// 任一路径失败直接返回错误（调用方不回退）。
func startTeboxBase(sftpClient *sftp.Client, sshClient *ssh.Client, image string, progress teboxSdkProgress) error {
	if !TeboxReleaseConfigured() {
		return fmt.Errorf("%s", teboxReleaseNotConfiguredErr)
	}
	if deviceSupportsCompose(sshClient) {
		progress("base", "启动基座容器（compose）")
		return runTeboxBaseViaCompose(sftpClient, sshClient, image, progress)
	}
	progress("base", "启动基座容器（compose 转 run）")
	return runTeboxBaseViaConvertedRun(sftpClient, sshClient, image, progress)
}

// loadTeboxBaseImage 确保设备上存在发布站指定的基座镜像（阻塞执行）。
//   - 源镜像引用由调用方传入（resolveTeboxBaseSourceImage 的返回值，发布站
//     /hosts/latest 的 image 字段），pull 原名、不 docker tag——本地镜像名跟
//     启动路径的 compose/run 参数走（两条启动路径内部各自对齐）
//   - 镜像已存在 → 跳过（幂等，不覆盖已有镜像）
//   - pull 失败 → 报错（设备外网与 registry 仓库可用性）
//   - pull 输出逐行经 progress("load", ...) 透传（与 pull 步骤同型）
// isFloatingImageTag 判断镜像引用是否为浮动 tag（如 :latest 或无显式 tag，不含 @sha256 digest）。
// 浮动 tag 每次升级都必须执行 docker pull，不能因为本地存在同名 tag 就跳过。
func isFloatingImageTag(ref string) bool {
	ref = strings.TrimSpace(ref)
	if ref == "" || strings.Contains(ref, "@") {
		return false
	}
	lastSlash := strings.LastIndex(ref, "/")
	lastColon := strings.LastIndex(ref, ":")
	if lastColon <= lastSlash {
		return true // 未指定 tag，docker 默认 :latest
	}
	tag := strings.ToLower(strings.TrimSpace(ref[lastColon+1:]))
	return tag == "" || tag == "latest"
}

func loadTeboxBaseImage(sshClient *ssh.Client, sourceRef string, progress teboxSdkProgress) error {
	if !isFloatingImageTag(sourceRef) {
		progress("load", "检查基座镜像")
		out, err := runSSHCmd(sshClient, fmt.Sprintf("echo '%s' | sudo -S docker image inspect %s >/dev/null 2>&1 && echo yes || echo no", sshPassword, quoteShellArg(sourceRef)))
		if err != nil {
			return fmt.Errorf("检查基座镜像失败: %w", err)
		}
		if strings.Contains(out, "yes") {
			progress("load", "基座镜像已存在，跳过拉取")
			log.Printf("[teboxsdk] 本地已有 %s，跳过基座镜像拉取", sourceRef)
			return nil
		}
	}

	progress("load", fmt.Sprintf("拉取基座镜像 %s（可能需要数分钟）", sourceRef))
	log.Printf("[teboxsdk] 开始拉取基座镜像: %s", sourceRef)
	cmd := fmt.Sprintf("echo '%s' | sudo -S docker pull %s 2>&1", sshPassword, quoteShellArg(sourceRef))
	var lastLine string
	err := sshExecStreaming(sshClient, cmd, teboxPullTimeout, func(line string) {
		lastLine = line
		progress("load", line)
	})
	if err != nil {
		// exit 1 时 docker 的真实报错（permission denied/manifest unknown 等）
		// 在 stderr 流里，带上最后输出行（与 pull 步骤错误格式一致）。
		detail := truncateForLog(lastLine, 200)
		if detail != "" {
			return fmt.Errorf("基座镜像拉取失败，请检查设备外网与 registry 仓库可用性（拉取 %s）: %w（最后输出: %s）",
				sourceRef, err, detail)
		}
		return fmt.Errorf("基座镜像拉取失败，请检查设备外网与 registry 仓库可用性（拉取 %s）: %w", sourceRef, err)
	}
	progress("load", "基座镜像就绪")
	log.Printf("[teboxsdk] 基座镜像就绪: %s（来自发布站）", sourceRef)
	return nil
}
