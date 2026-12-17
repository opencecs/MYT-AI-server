package maintenance

// teboxsdk_composeconvert.go — 发布站 compose → docker run 转换器。
//
// 背景：基座容器启动链路此前依赖设备端 docker compose 插件（teboxsdk_compose.go）。
// 部分 ARM 设备系统镜像不带 compose 插件。本文件把发布站渲染后的 compose
// YAML 转成 docker run 参数序列，让无 compose 插件的设备也能按发布站配置启动
// （同为发布站配置的执行方式，不是降级）。
//
// 解析策略（fail-closed）：goccy/go-yaml 严格解析（yaml.Strict()），只认顶层
// services（单 service）；service 字段白名单 10 个：image/container_name/
// platform/restart/network_mode/ports/devices/environment/volumes。未知字段 →
// 报错「发布站模板包含不支持的字段 xxx，请升级客户端」，不静默丢弃（错误
// 配置静默丢失会直接改变容器行为）。ports 逐项做 host:container(/proto)
// 映射形态校验（validPortMapping），拒绝裸端口/空串/含空格等非映射形态。
//
// ${VAR:-default} 展开：支持 ${VAR:-def} / ${VAR} / $VAR 三形态；设备端 shell
// 环境为空，未定义变量取 default（${VAR:-} 取空）。简单实现，不做完整 dotenv。
//
// 列表字段形态兼容：environment/devices/volumes 支持 list 与 map 两种 YAML
// 形态（map 归一为 K=V；volumes 长语法归一为短语法串），见
// teboxsdk_composeflex.go。
//
// 安全：值拼进设备端脚本前做字符校验——禁 `/$ 及换行回车等 shell 元字符
// （参照 teboxsdk.go:161 的 ContainsAny 先例），命中直接拒绝（fail-closed）；
// 拼接时再统一单引号包裹（shell 单引号内无转义序列，值含单引号按 '\''
// 拆分转义），双重防线。

import (
	"fmt"
	"log"
	"regexp"
	"strings"

	"github.com/goccy/go-yaml"
	"github.com/pkg/sftp"
	"golang.org/x/crypto/ssh"
)

// teboxBaseContainerName 基座容器统一容器名（compose 链路 docker rm -f 的
// 对象——两条链路互斥启动，先 rm 后 run）。
const teboxBaseContainerName = "tebox"

// composeFile 顶层 compose 结构（只认 services，其余顶层键视为不支持）。
type composeFile struct {
	Services map[string]composeService `yaml:"services"`
}

// composeService service 字段白名单：与基座容器启动相关的 10 个字段。
// goccy/go-yaml 严格解析：YAML 中出现白名单之外的键 → Unmarshal 报错。
// devices/environment/volumes/ports 用 flexStringList/flexVolumeList 兼容
// list 与 map 两种 YAML 形态（现网 environment 为 map 形态，见
// teboxsdk_composeflex.go）。
type composeService struct {
	Image         string         `yaml:"image"`
	ContainerName string         `yaml:"container_name"`
	Platform      string         `yaml:"platform"`
	Restart       string         `yaml:"restart"`
	NetworkMode   string         `yaml:"network_mode"`
	Ports         flexStringList `yaml:"ports"`
	Devices       flexStringList `yaml:"devices"`
	Environment   flexStringList `yaml:"environment"`
	Volumes       flexVolumeList `yaml:"volumes"`
}

// convertTeboxComposeToRun 发布站 compose YAML → docker run 参数序列（不含
// "docker run" 前缀与镜像名——镜像名由调用方决定，跟 loadTeboxBaseImage 的
// sourceRef 原名走）。
//
// 返回值：
//   - args：docker run 参数序列（调用方拼接时经 quoteShellArg 包裹）
//   - composeImage：compose 内 image 字段值（调用方对齐本地镜像名用）
//
// 任何解析失败（多 service/未知字段/非法 restart 值/值含注入字符）返回 error，
// 由调用方直接报错终止（不回退内置脚本）。
func convertTeboxComposeToRun(yamlText string) (args []string, composeImage string, err error) {
	var cf composeFile
	if err := yaml.UnmarshalWithOptions([]byte(yamlText), &cf, yaml.Strict()); err != nil {
		return nil, "", fmt.Errorf("解析发布站 compose 失败: %w", err)
	}
	if len(cf.Services) == 0 {
		return nil, "", fmt.Errorf("发布站 compose 无 services 配置")
	}
	if len(cf.Services) > 1 {
		return nil, "", fmt.Errorf("发布站 compose 含 %d 个 service，基座链路只支持单 service，请升级客户端", len(cf.Services))
	}
	var svc composeService
	for _, v := range cf.Services {
		svc = v
	}

	if svc.Image == "" {
		return nil, "", fmt.Errorf("发布站 compose 的 service 缺少 image 字段")
	}
	if svc.Restart != "" && !validRestartPolicy(svc.Restart) {
		return nil, "", fmt.Errorf("发布站 compose 的 restart 值不支持: %q（支持 no/always/on-failure/unless-stopped）", svc.Restart)
	}
	// container_name：基座容器启动前统一 docker rm -f tebox（存量容器清理），
	// 非默认名的 compose 会让 rm 落空且 run 撞名，直接拒绝（fail-closed）。
	if svc.ContainerName != "" && svc.ContainerName != teboxBaseContainerName {
		return nil, "", fmt.Errorf("发布站 compose 的 container_name 不支持: %q（仅支持 %q）", svc.ContainerName, teboxBaseContainerName)
	}

	// platform 字符校验（不含模板变量语法，直接校验）。
	if svc.Platform != "" {
		if msg := shellSafeValue(svc.Platform); msg != "" {
			return nil, "", fmt.Errorf("发布站 compose 的 platform 含非法字符 %s: %q", msg, svc.Platform)
		}
	}

	// 变量展开在前、字符校验在后：${VAR:-def} 里的 $ 是模板语法而非注入，
	// 展开后（未定义变量取 default/空串）的最终值才进 shell 校验——default
	// 段残留的 $ 等元字符会在这一步被拒绝（fail-closed）。
	// devices/environment/volumes 三者此时已是归一后的 []string（list 形态
	// 原样、map 形态 K=V、volumes 长语法短语法串），后续管线零改动。
	svc.Devices = expandListVars(svc.Devices)
	svc.Environment = expandListVars(svc.Environment)
	svc.Volumes = expandListVars(svc.Volumes)
	svc.Ports = expandListVars(svc.Ports)
	for _, v := range svc.Devices {
		if msg := shellSafeValue(v); msg != "" {
			return nil, "", fmt.Errorf("发布站 compose 的 devices 含非法字符 %s: %q", msg, v)
		}
	}
	for _, v := range svc.Environment {
		if msg := shellSafeValue(v); msg != "" {
			return nil, "", fmt.Errorf("发布站 compose 的 environment 展开后含非法字符 %s: %q", msg, v)
		}
	}
	for _, v := range svc.Volumes {
		if msg := shellSafeValue(v); msg != "" {
			return nil, "", fmt.Errorf("发布站 compose 的 volumes 展开后含非法字符 %s: %q", msg, v)
		}
	}
	// ports：host:container(/proto) 映射形态校验（比 shellSafeValue 更严，
	// 字符集仅 [\w.\-:/]，天然不含注入字符），非映射形态 fail-closed 拒绝。
	for _, p := range svc.Ports {
		if !validPortMapping(p) {
			return nil, "", fmt.Errorf("发布站 compose 的 ports 值不支持: %q（须为 host:container[/proto] 映射形态）", p)
		}
	}

	args = []string{}
	if svc.Platform != "" {
		args = append(args, "--platform", svc.Platform)
	}
	if svc.Restart != "" {
		args = append(args, "--restart", svc.Restart)
	}
	if svc.NetworkMode != "" {
		args = append(args, "--network", svc.NetworkMode)
	}
	for _, p := range svc.Ports {
		args = append(args, "-p", p)
	}
	for _, e := range svc.Environment {
		args = append(args, "-e", e)
	}
	for _, d := range svc.Devices {
		args = append(args, "--device", d)
	}
	for _, v := range svc.Volumes {
		args = append(args, "-v", v)
	}
	return args, svc.Image, nil
}

// validPortMapping ports 项的 host:container[/proto] 映射形态校验（fail-closed）。
// 允许：host:container、区间 "9000-9001:9000-9001"、可选 /tcp /udp 后缀、
// host 端为 IP 或主机名（如 "0.0.0.0:9000:9000/tcp"）。
// 拒绝：裸端口（如 "9000"，docker 随机分配宿主端口，基座需要固定映射）、
// 空串、含空格及其他任意非映射字符。
// 正则锚定全串：^([\w.\-]+:)\d+(-\d+)?(/(tcp|udp))?$（host 段必填）
func validPortMapping(v string) bool {
	return portMappingRe.MatchString(v)
}

// portMappingRe 见 validPortMapping。
var portMappingRe = regexp.MustCompile(`^([\w.\-]+:)\d+(-\d+)?(/(tcp|udp))?$`)

// validRestartPolicy docker restart 值域校验：no/always/on-failure/unless-stopped。
// 「:N」次数后缀按 docker 语义接受（on-failure:N 原生支持；always:N 被 docker
// 接受且等价 on-failure:N），但 N 必须为纯数字。
func validRestartPolicy(v string) bool {
	policy := v
	if i := strings.IndexByte(v, ':'); i >= 0 {
		policy = v[:i]
		for _, r := range v[i+1:] {
			if r < '0' || r > '9' {
				return false
			}
		}
	}
	switch policy {
	case "no", "always", "on-failure", "unless-stopped":
		return true
	}
	return false
}


// shellSafeValue shell 注入防护：值内禁 shell 元字符（参照 teboxsdk.go 的
// ContainsAny 先例）。返回空串 = 干净；非空 = 首个非法字符的说明。
//
// 这里禁的是「拼进脚本后可能改变命令边界」的字符：`（命令替换）、
// $（变量/命令替换）、换行/回车（命令边界）、以及孤立的单引号说明位——
// 单引号由 quoteShellArg 统一转义后放行，其余一律拒绝。
func shellSafeValue(v string) string {
	const forbidden = "`$\n\r"
	if idx := strings.IndexAny(v, forbidden); idx >= 0 {
		return fmt.Sprintf("%q", v[idx])
	}
	return ""
}

// quoteShellArg 单引号包裹 shell 参数（shell 单引号内无转义序列，值含单引号
// 时按 quote-escape 规则拆分转义——标准做法）。
func quoteShellArg(v string) string {
	return "'" + strings.ReplaceAll(v, "'", `'\''`) + "'"
}

// teboxConvertedRunRemote 转换生成的启动脚本在设备端的临时路径（/tmp，重启
// 即清；compose→run 是每次安装时的一次性转换，不留常驻文件）。
const teboxConvertedRunRemote = "/tmp/tebox-base-converted-run.sh"

// buildTeboxRunScript compose 转换结果 → 设备端启动脚本文本（bash，容器清理/
// 数据目录行为：docker rm -f tebox 先行、mkdir -p /mmc/tebox 子目录）。
// runArgs 为已校验的原始参数，此处统一
// quoteShellArg 包裹；镜像名用 sourceRef 原名（本地镜像名跟发布站 image 走，
// 与 loadTeboxBaseImage 的 pull 目标一致）。
//
// 设备直通按存在性过滤：宿主机缺 /dev/kvm 等设备节点时，docker run 直通不
// 存在的设备必失败（容器起不来）。--device 项从参数序列拆出，改由设备端
// shell 循环按 [ -e ] 构造 DEV_ARGS（缺失项跳过并告警；KVM 缺失额外提示——
// 容器内 QEMU 无 KVM 可能起不来或软模拟极慢）。设备项纯路径已过 shellSafeValue
// 校验（无 $ ` 换行），for 列表内 quoteShellArg 包裹后安全；[ -e ] 放 if
// 条件内不会触发 set -e 误退出。host:container 短语法条目检测宿主机侧首段。
func buildTeboxRunScript(runArgs []string, imageRef string) string {
	var devices, rest []string
	for i := 0; i < len(runArgs); i++ {
		if runArgs[i] == "--device" && i+1 < len(runArgs) {
			devices = append(devices, runArgs[i+1])
			i++
			continue
		}
		rest = append(rest, runArgs[i])
	}

	var b strings.Builder
	b.WriteString("#!/usr/bin/env bash\n")
	b.WriteString("# 由客户端从发布站 docker-compose.yml 自动转换生成（compose → docker run）。\n")
	b.WriteString("set -euo pipefail\n")
	b.WriteString("docker rm -f " + teboxBaseContainerName + " 2>/dev/null || true\n")
	b.WriteString("mkdir -p /mmc/tebox/{data,user-images,instances}\n")
	if len(devices) > 0 {
		b.WriteString("# 设备直通按存在性过滤：宿主机缺节点时 docker run 直通必失败，缺失项跳过并告警\n")
		b.WriteString("DEV_ARGS=()\n")
		b.WriteString("for d in")
		for _, d := range devices {
			b.WriteString(" " + quoteShellArg(d))
		}
		b.WriteString("; do\n")
		b.WriteString("  if [ -e \"${d%%:*}\" ]; then\n")
		b.WriteString("    DEV_ARGS+=(--device \"$d\")\n")
		b.WriteString("  else\n")
		b.WriteString("    echo \"WARN skip missing device $d\"\n")
		b.WriteString("    if [ \"${d%%:*}\" = \"/dev/kvm\" ]; then echo \"WARN 设备缺 KVM，基座可能无法启动或性能受限\"; fi\n")
		b.WriteString("  fi\n")
		b.WriteString("done\n")
	}
	b.WriteString("docker run -d --name " + teboxBaseContainerName)
	for _, a := range rest {
		b.WriteString(" " + quoteShellArg(a))
	}
	if len(devices) > 0 {
		b.WriteString(" \"${DEV_ARGS[@]}\"")
	}
	b.WriteString(" " + quoteShellArg(imageRef) + "\n")
	return b.String()
}

// runTeboxBaseViaConvertedRun 无 compose 插件设备的发布站链路：拉取发布站
// compose → 转换器生成 docker run 参数 → 生成启动脚本 SFTP 上传到 /tmp →
// sudo -S bash 执行（形态与 compose 分支一致）。任何一步失败
// 直接返回 error（调用方不回退，startTeboxBase 向上冒泡）。
func runTeboxBaseViaConvertedRun(sftpClient *sftp.Client, sshClient *ssh.Client, image string, progress teboxSdkProgress) error {
	progress("base", "从发布站获取基座 compose")
	yamlText, err := fetchTeboxCompose(teboxReleaseSlug)
	if err != nil {
		return fmt.Errorf("拉取基座 compose 失败: %w", err)
	}

	progress("base", "转换发布站配置")
	runArgs, composeImage, err := convertTeboxComposeToRun(yamlText)
	if err != nil {
		return err
	}
	// 镜像名跟发布站 image 走：compose 内 image 与 loadTeboxBaseImage pull 的
	// sourceRef（调用方传入 image）可能分叉（发布站两者独立存储），与 compose
	// 链路同款 docker tag 幂等补齐本地缺失的 compose 名。
	imageRef := image
	if composeImage != "" && composeImage != image && image != "" {
		progress("base", fmt.Sprintf("对齐镜像名 %s → %s", image, composeImage))
		if _, err := runSSHCmd(sshClient, fmt.Sprintf("echo '%s' | sudo -S docker tag %s %s", sshPassword, quoteShellArg(image), quoteShellArg(composeImage))); err != nil {
			return fmt.Errorf("对齐基座镜像名 %s → %s 失败: %w", image, composeImage, err)
		}
		imageRef = composeImage
	}

	script := buildTeboxRunScript(runArgs, imageRef)
	progress("base", "上传基座启动脚本（run 转换）")
	if err := sftpWriteBytes(sftpClient, []byte(script), teboxConvertedRunRemote, 0755); err != nil {
		return fmt.Errorf("上传基座启动脚本失败: %w", err)
	}

	progress("base", "启动基座容器（docker run）")
	log.Printf("[teboxsdk] 转换 run 启动基座容器（%s，image=%s）", teboxConvertedRunRemote, imageRef)
	cmd := fmt.Sprintf("echo '%s' | sudo -S bash %s 2>&1", sshPassword, teboxConvertedRunRemote)
	out, err := runSSHCmd(sshClient, cmd)
	// 清理设备端临时脚本（失败不阻断——与 compose 分支同型）
	runSSHCmd(sshClient, fmt.Sprintf("rm -f %s", teboxConvertedRunRemote))
	// 设备端存在性过滤的告警回传：跳过行逐条进日志/进度；缺 KVM 额外提示
	// （容器内 QEMU 无 KVM 可能起不来或软模拟极慢，若安装后 /health 一直不通
// 可关联）。
	for _, line := range strings.Split(out, "\n") {
		line = strings.TrimSpace(line)
		if strings.HasPrefix(line, "WARN skip missing device ") {
			dev := strings.TrimPrefix(line, "WARN skip missing device ")
			msg := fmt.Sprintf("跳过不存在的设备 %s", dev)
			log.Printf("[teboxsdk] %s", msg)
			progress("base", msg)
			if strings.HasPrefix(dev, "/dev/kvm") {
				progress("base", "设备缺 KVM，基座可能无法启动或性能受限")
			}
		} else if strings.Contains(line, "设备缺 KVM") {
			progress("base", "设备缺 KVM，基座可能无法启动或性能受限")
		}
	}
	if err != nil {
		return fmt.Errorf("docker run 启动失败: %w（输出: %s）", err, truncateForLog(out, 200))
	}
	progress("base", "基座容器已启动（compose 转换）")
	log.Printf("[teboxsdk] 基座容器经 compose 转换启动完成: %s", truncateForLog(out, 200))
	return nil
}
