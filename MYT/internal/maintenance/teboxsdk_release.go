package maintenance

// tebox-release 发布站客户端（基座链路，Go 侧）。
//
// 发布站（tebox-release，公开接口 /api/v1，无鉴权）提供 QEMU 基座的最新
// Docker 镜像引用与渲染后的 docker-compose.yml。基座安装流程在
// TeboxReleaseURL 已配置时统一走发布站（无静默降级）：
//   - 镜像 pull 目标 = /api/v1/hosts/latest?slug={slug} 的 image 字段
//     （失败直接报错；未配置同样报错——基座只走发布站，无内置兜底）
//   - 容器启动 = /api/v1/hosts/{slug}/compose?raw=1 的 YAML（docker compose up
//     或经转换器转 docker run，任一失败直接报错，不回退内置脚本）
//
// 容错约定（已收紧为「只走发布站」）：URL 未配置 = 配置缺失，明确报错
// （基座镜像来源与容器启动都不再有内置兜底链路，错误信息指向设置页配置
// 入口）；已配置但发布站不可达 / 接口失败 = 明确报错终止，让用户看到
// 「发布站不可达」而不是悄悄用旧配置跑。
//
// ROM 链路不经 Go：前端 releaseApi.ts 直连发布站（CORS 已放开）。

import (
	"encoding/json"
	"fmt"
	"io"
	"log"
	"net"
	"net/http"
	"strings"
	"time"
)

const (
	// teboxReleaseSlug 基座在发布站上的 slug（tebox-release 的 host 发布模型）
	teboxReleaseSlug = "qemu"
	// teboxReleaseTimeout 发布站 HTTP 客户端超时：元数据小响应，10s 足够
	teboxReleaseTimeout = 10 * time.Second
	// teboxReleaseNotConfiguredErr 发布站未配置的统一错误文案（基座镜像来源
	// 解析与容器启动共用——指向设置页配置入口，前端按同口径引导）
	teboxReleaseNotConfiguredErr = "发布站未配置，无法获取基座配置（请在设置中配置发布站地址）"
)

// teboxReleaseBase 发布站基地址（含协议，不含 /api/v1 路径）。
// 包级变量 + 注入函数：setup.go 按 config 设置（与 SetV2HostIPResolver 同型，
// maintenance 不反向依赖 main/config 的组装层）。
var teboxReleaseBase string

// SetTeboxReleaseBase 注入发布站基地址（setup.go 调用；空值 = 未配置，基座
// 链路相关操作统一报配置缺失错误，见 teboxReleaseNotConfiguredErr）。
func SetTeboxReleaseBase(url string) {
	teboxReleaseBase = strings.TrimRight(strings.TrimSpace(url), "/")
}

// TeboxReleaseConfigured 发布站是否已配置（调用方分支判断用）。
func TeboxReleaseConfigured() bool { return teboxReleaseBase != "" }

// teboxReleaseHostJSON GET /api/v1/hosts/latest 的 data 结构。
type teboxReleaseHostJSON struct {
	Image     string `json:"image"`
	Version   string `json:"version"`
	Changelog string `json:"changelog"`
}

// releaseAPIEnvelope 发布站统一响应壳：公开接口成功码为 0。
type releaseAPIEnvelope struct {
	Code    int             `json:"code"`
	Message string          `json:"message"`
	Data    json.RawMessage `json:"data"`
}

// releaseHTTPGet 发布站 GET（尊重系统代理：强制代理网络下经系统代理访问
// 发布站；超时放宽到 10s）。
func releaseHTTPGet(url string) ([]byte, error) {
	client := &http.Client{
		Timeout: teboxReleaseTimeout,
		Transport: &http.Transport{
			Proxy:       http.ProxyFromEnvironment,
			DialContext: (&net.Dialer{Timeout: teboxReleaseTimeout}).DialContext,
		},
	}
	resp, err := client.Get(url)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("HTTP %d", resp.StatusCode)
	}
	// 元数据小响应，限读 4MB 防误配到大文件地址
	body, err := io.ReadAll(io.LimitReader(resp.Body, 4<<20))
	if err != nil {
		return nil, err
	}
	return body, nil
}

// releaseAPICall GET {base}{path} 并解析统一响应壳（code==0 → data 原始 JSON）。
func releaseAPICall(path string) (json.RawMessage, error) {
	if teboxReleaseBase == "" {
		return nil, fmt.Errorf("%s", teboxReleaseNotConfiguredErr)
	}
	url := teboxReleaseBase + path
	body, err := releaseHTTPGet(url)
	if err != nil {
		return nil, fmt.Errorf("请求发布站失败: %w", err)
	}
	var env releaseAPIEnvelope
	if err := json.Unmarshal(body, &env); err != nil {
		return nil, fmt.Errorf("解析发布站响应失败: %w", err)
	}
	if env.Code != 0 {
		return nil, fmt.Errorf("发布站返回错误 code=%d: %s", env.Code, env.Message)
	}
	return env.Data, nil
}

// fetchLatestTeboxHostMeta 拉取发布站最新基座元数据：image / version / changelog。
func fetchLatestTeboxHostMeta(slug string) (image, version, changelog string, err error) {
	data, err := releaseAPICall(fmt.Sprintf("/api/v1/hosts/latest?slug=%s", slug))
	if err != nil {
		return "", "", "", err
	}
	var host teboxReleaseHostJSON
	if err := json.Unmarshal(data, &host); err != nil {
		return "", "", "", fmt.Errorf("解析基座信息失败: %w", err)
	}
	if strings.TrimSpace(host.Image) == "" {
		return "", "", "", fmt.Errorf("发布站基座 image 为空（slug=%s）", slug)
	}
	return strings.TrimSpace(host.Image), strings.TrimSpace(host.Version), strings.TrimSpace(host.Changelog), nil
}

// fetchLatestTeboxHost 拉取发布站最新基座镜像引用：GET /api/v1/hosts/latest?slug={slug}。
// 返回 image（完整 docker 引用，供 pull）与 version（日志/进度展示）。
func fetchLatestTeboxHost(slug string) (image, version string, err error) {
	image, version, _, err = fetchLatestTeboxHostMeta(slug)
	return image, version, err
}

// fetchTeboxCompose 拉取渲染后的基座 compose YAML：GET /api/v1/hosts/{slug}/compose?raw=1。
// raw=1 直接下发 text/yaml（无响应壳），原样返回 YAML 文本。
func fetchTeboxCompose(slug string) (string, error) {
	if teboxReleaseBase == "" {
		return "", fmt.Errorf("%s", teboxReleaseNotConfiguredErr)
	}
	url := teboxReleaseBase + fmt.Sprintf("/api/v1/hosts/%s/compose?raw=1", slug)
	body, err := releaseHTTPGet(url)
	if err != nil {
		return "", fmt.Errorf("请求发布站 compose 失败: %w", err)
	}
	yaml := strings.TrimSpace(string(body))
	if yaml == "" {
		return "", fmt.Errorf("发布站 compose 为空（slug=%s）", slug)
	}
	return yaml, nil
}

// resolveTeboxBaseSourceImage 决定基座镜像 pull 来源：发布站 /api/v1/hosts/latest
// 的 image 字段。
//   - 发布站已配置 → 查 /hosts/latest，失败直接报错（无静默降级——让用户
//     看到「发布站不可达」而不是悄悄用旧镜像装）
//   - 未配置 → 配置缺失，明确报错（基座安装只走发布站，没有内置兜底镜像；
//     原内置常量 teboxBaseSourceImage 与内置脚本链路已一并删除）
func resolveTeboxBaseSourceImage() (string, error) {
	if !TeboxReleaseConfigured() {
		return "", fmt.Errorf("%s", teboxReleaseNotConfiguredErr)
	}
	image, version, err := fetchLatestTeboxHost(teboxReleaseSlug)
	if err != nil {
		return "", fmt.Errorf("获取发布站基座镜像失败: %w", err)
	}
	log.Printf("[teboxsdk] 发布站基座镜像: %s（version=%s）", image, version)
	return image, nil
}
