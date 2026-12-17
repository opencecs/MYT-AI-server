package maintenance

// tebox 基座更新检查（统一适用于 V4 与 local 四合一基座架构）。
//
// 对比两端（以发布站 /api/v1/hosts/latest?slug=qemu 的 version 为主版本口径）：
//   - 设备当前：
//     1) 优先调 8088 /info（零 SSH、响应快）读取 baseVersion / baseImage / version；
//     2) 若老镜像 /info 未返回 baseVersion 或 baseImage，再回退 SSH 读取
//        tebox 容器镜像名与 /opt/tebox/override/.base_version。
//   - 发布站 latest：复用 fetchLatestTeboxHostMeta（/api/v1/hosts/latest?slug=qemu）
//     返回 image / version / changelog。
//
// 判定 hasUpdate：
//   - 若两端都有版本号（currentVersion 与 latestVersion）：按归一字符串比对
//     （忽略可选前导 v/V），不等即视为有更新；
//   - 若设备未记录版本号但发布站有版本号（如旧镜像使用 :latest）：提示可更新到最新基座；
//   - 若发布站未填 version：按镜像引用 currentImage 与 latestImage 等值比对。

import (
	"fmt"
	"strings"

	"github.com/moyunteng/myt/internal/v4host"
)

// teboxBaseContainer 基座容器统一容器名（compose 链路 docker rm -f 的对象，
// 见 teboxsdk_composeconvert.go 的 teboxBaseContainerName）
const teboxBaseContainer = "tebox"

// TeboxBaseCheckResult 设备基座版本检查结果（前端展示字段）。
//
// 导出为 TeboxBaseCheckResult：main 包 Wails 包装层返回类型须导出
// （Wails bindings 生成器要求，内部小写类型生成不出前端类型）。
type TeboxBaseCheckResult struct {
	// Current 设备上 tebox 容器当前使用的镜像引用（容器不存在时为空）
	Current string `json:"current"`
	// CurrentVersion 设备上当前基座版本号（与发布站 version 同体系，如 "1.0.1"）
	CurrentVersion string `json:"currentVersion"`
	// Latest 发布站最新镜像引用（发布站未配置/不可达时为空）
	Latest string `json:"latest"`
	// HasUpdate 当前基座与发布站最新不一致（有更新）；无法判定时为 false
	HasUpdate bool `json:"hasUpdate"`
	// LatestVersion 发布站返回的版本号（如 "1.0.1"）
	LatestVersion string `json:"latestVersion"`
	// Changelog 发布站返回的基座更新说明（可空）
	Changelog string `json:"changelog"`
	// SdkVersion 设备内嵌 tobox_player SDK 整型版本号（参考展示，0 表示未取到）
	SdkVersion int `json:"sdkVersion"`
	// Message 面向用户的状态说明（发布站未配置/容器不存在/已是最新/有更新）
	Message string `json:"message"`
	// NotConfigured 发布站未配置（配置缺失）——前端据此展示设置页跳转引导
	NotConfigured bool `json:"notConfigured"`
}

// TeboxBaseUpdateCheck 检查一台设备的 tebox 四合一基座是否有更新（V4 / local 统一）。
// 设备不可达/容器不存在/发布站未配置都不报错中断——返回结构内带 message 说明。
func TeboxBaseUpdateCheck(deviceIP string) *TeboxBaseCheckResult {
	ip := extractPureIP(deviceIP)
	res := &TeboxBaseCheckResult{}

	// 1) 优先从 8088 /info 读取基座版本与镜像（免 SSH，最快）
	httpOK := false
	if info, err := v4host.NewInstanceClient(ip, v4host.DefaultUser, v4host.DefaultPassword).GetInfo(nil); err == nil && info != nil {
		httpOK = true
		res.SdkVersion = info.Version
		res.CurrentVersion = strings.TrimSpace(info.BaseVersion)
		res.Current = strings.TrimSpace(info.BaseImage)
	}

	// 2) 老镜像 /info 未带 baseVersion 或 baseImage 时，回退 SSH 探测 tebox 容器
	if res.Current == "" || res.CurrentVersion == "" {
		cmd := fmt.Sprintf(
			"echo '%s' | sudo -S sh -c \"img=\\$(docker inspect %s --format '{{.Config.Image}}' 2>/dev/null || true); ver=\\$(docker exec %s cat /opt/tebox/override/.base_version 2>/dev/null || true); printf 'IMG=%%s\\nVER=%%s\\n' \\\"\\$img\\\" \\\"\\$ver\\\"\"",
			sshPassword, teboxBaseContainer, teboxBaseContainer,
		)
		if out, err := SSHExecSimple(ip, cmd); err == nil {
			for _, line := range strings.Split(out, "\n") {
				line = strings.TrimSpace(line)
				if strings.HasPrefix(line, "IMG=") && res.Current == "" {
					res.Current = strings.TrimSpace(strings.Trim(strings.TrimPrefix(line, "IMG="), "'\""))
				} else if strings.HasPrefix(line, "VER=") && res.CurrentVersion == "" {
					res.CurrentVersion = strings.TrimSpace(strings.Trim(strings.TrimPrefix(line, "VER="), "'\""))
				}
			}
		} else if !httpOK {
			res.Message = "设备不可达（8088 /info 与 SSH 均失败），无法读取基座信息"
			return res
		}
	}

	// 若未显式记录版本号，但镜像带有非 latest 的版本 tag，作为当前版本展示
	if res.CurrentVersion == "" {
		if tag := extractNonLatestTag(res.Current); tag != "" {
			res.CurrentVersion = tag
		}
	}

	// 3) 发布站 latest
	if !TeboxReleaseConfigured() {
		res.NotConfigured = true
		res.Message = "发布站未配置，无法获取最新基座版本（请在设置中配置发布站地址）"
		return res
	}
	image, version, changelog, err := fetchLatestTeboxHostMeta(teboxReleaseSlug)
	if err != nil {
		res.Message = fmt.Sprintf("发布站请求失败: %v", err)
		return res
	}
	res.Latest = image
	res.LatestVersion = version
	res.Changelog = changelog

	if !httpOK && res.Current == "" && res.CurrentVersion == "" {
		res.Message = "设备上未发现 tebox 基座容器"
		return res
	}

	// 4) 版本比对：优先以发布站 version 字符串为准
	switch {
	case res.CurrentVersion != "" && version != "":
		res.HasUpdate = !baseVersionEqual(res.CurrentVersion, version)
		if res.HasUpdate {
			res.Message = fmt.Sprintf("发现新基座版本：v%s → v%s", normalizeBaseVersion(res.CurrentVersion), normalizeBaseVersion(version))
		} else {
			res.Message = fmt.Sprintf("基座已是最新（v%s）", normalizeBaseVersion(res.CurrentVersion))
		}
	case version != "" && res.CurrentVersion == "":
		// 设备在线且运行着 tebox（例如 :latest 未写版本标记的老基座），允许一键更新对齐发布站版本
		res.HasUpdate = true
		res.Message = fmt.Sprintf("当前基座未标记版本，可更新至 v%s", normalizeBaseVersion(version))
	case res.Current != "" && image != "":
		res.HasUpdate = !baseImageRefEqual(res.Current, image)
		if res.HasUpdate {
			res.Message = fmt.Sprintf("基座有更新：%s → %s", res.Current, image)
		} else {
			res.Message = "基座已是最新"
		}
	default:
		res.Message = "无法比对基座版本"
	}
	return res
}

// normalizeBaseVersion 去掉前导 v/V 和空白，用于版本号归一化比较与展示。
func normalizeBaseVersion(v string) string {
	v = strings.TrimSpace(v)
	v = strings.TrimPrefix(v, "v")
	v = strings.TrimPrefix(v, "V")
	return strings.TrimSpace(v)
}

// baseVersionEqual 基座版本号等值比较（大小写不敏感，忽略前导 v）。
func baseVersionEqual(a, b string) bool {
	return strings.EqualFold(normalizeBaseVersion(a), normalizeBaseVersion(b))
}

// extractNonLatestTag 从镜像引用提取非 latest 的 tag（如 :20261207 → "20261207"，:latest → ""）。
func extractNonLatestTag(ref string) string {
	ref = strings.TrimSpace(ref)
	if ref == "" {
		return ""
	}
	if idx := strings.Index(ref, "@"); idx >= 0 {
		ref = ref[:idx]
	}
	lastSlash := strings.LastIndex(ref, "/")
	lastColon := strings.LastIndex(ref, ":")
	if lastColon <= lastSlash {
		return ""
	}
	tag := strings.TrimSpace(ref[lastColon+1:])
	if tag == "" || strings.EqualFold(tag, "latest") {
		return ""
	}
	return tag
}

// baseImageRefEqual 镜像引用等值比较：全小写化后比较（registry 路径与 repo 名
// 大小写不敏感；tag 理论上大小写敏感但实践中全小写，统一归一可避免误报差异）。
// digest 引用（@sha256:...）原样参与比较——digest 不同必然是不同镜像。
func baseImageRefEqual(a, b string) bool {
	return strings.ToLower(strings.TrimSpace(a)) == strings.ToLower(strings.TrimSpace(b))
}
