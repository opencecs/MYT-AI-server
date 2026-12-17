package v2host

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"

	"github.com/moyunteng/myt/internal/util"
)

// --- 主机级操作（81 mytsdk 插件机制 + 主机重启）---
// 对齐 V2 Web hostDetail.html：超级 SDK 是一种"插件"（myt_plugin_*），更新 =
// 卸载（del_plugin）+ 重装（install_plugin）两步；重启主机走 reboot_host。

// pluginActionURL 组装 81 端口插件操作 URL
func pluginActionURL(base, ip, action, name, yamlAddr string) (string, error) {
	switch action {
	case "install":
		if yamlAddr == "" {
			return "", fmt.Errorf("缺少插件 yaml 地址")
		}
		return fmt.Sprintf("%s/install_plugin/%s?addr=%s", base, ip, url.QueryEscape(yamlAddr)), nil
	case "del":
		if name == "" || yamlAddr == "" {
			return "", fmt.Errorf("缺少插件名或 yaml 地址")
		}
		return fmt.Sprintf("%s/del_plugin/%s/%s?addr=%s", base, ip, name, url.QueryEscape(yamlAddr)), nil
	case "start", "stop":
		if name == "" {
			return "", fmt.Errorf("缺少插件名")
		}
		return fmt.Sprintf("%s/%s_plugin/%s/%s", base, action, ip, name), nil
	default:
		return "", fmt.Errorf("不支持的插件操作: %s", action)
	}
}

// PluginAction 插件操作（install/del/start/stop）。MYT_SDK_WEB 返回
// {code, message}，code==200 视为成功。
func (c *Client) PluginAction(ctx context.Context, ip, action, name, yamlAddr string) error {
	u, err := pluginActionURL(c.sdkBaseURL(ip), ip, action, name, yamlAddr)
	if err != nil {
		return err
	}
	return c.callOpsAPI(ctx, u)
}

// RebootHost 重启主机（mytsdk 内部对 ARM 执行重启，连接会中断属预期）。
func (c *Client) RebootHost(ctx context.Context, ip string) error {
	err := c.callOpsAPI(ctx, fmt.Sprintf("%s/reboot_host/%s", c.sdkBaseURL(ip), ip))
	if err != nil && isExpectedRebootDisconnect(err) {
		return nil
	}
	return err
}

func isExpectedRebootDisconnect(err error) bool {
	if errors.Is(err, io.EOF) || errors.Is(err, io.ErrUnexpectedEOF) {
		return true
	}
	lower := strings.ToLower(err.Error())
	return strings.Contains(lower, "eof") ||
		strings.Contains(lower, "connection reset") ||
		strings.Contains(lower, "forcibly closed") ||
		strings.Contains(lower, "broken pipe")
}

// HostImage 主机本地镜像（2375 /images/json）。
// json tag 小写：Docker 返回的 Id/RepoTags 反序列化大小写不敏感，
// 而前端 bindings 按小写读取（与 V2SourceImage 一致）。
type HostImage struct {
	ID         string   `json:"id"`
	RepoTags   []string `json:"repoTags"`
	Size       int64    `json:"size"`
	Created    int64    `json:"created"`
	Containers int64    `json:"containers"`
}

// ListHostImages 主机本地镜像列表（2375 /images/json）。
// 当调用方 ctx 自带 deadline（如建机/镜像页 10~30s）时使用 opsHC 避免被 hc 2.5s 硬截断。
func (c *Client) ListHostImages(ctx context.Context, ip string) ([]HostImage, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, fmt.Sprintf("http://%s:%d/images/json", ip, c.port), nil)
	if err != nil {
		return nil, err
	}
	hc := c.hc
	if _, hasDeadline := ctx.Deadline(); hasDeadline && c.opsHC != nil {
		hc = c.opsHC
	}
	resp, err := hc.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("http %d", resp.StatusCode)
	}
	var images []HostImage
	if err := json.NewDecoder(resp.Body).Decode(&images); err != nil {
		return nil, err
	}
	return images, nil
}

// DeleteHostImage 删除主机本地镜像（2375 DELETE /images/{tag}?force=1）。
func (c *Client) DeleteHostImage(ctx context.Context, ip, tag string) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodDelete,
		fmt.Sprintf("http://%s:%d/images/%s?force=1", ip, c.port, url.PathEscape(tag)), nil)
	if err != nil {
		return err
	}
	resp, err := c.opsHC.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode >= 400 {
		body, _ := io.ReadAll(io.LimitReader(resp.Body, 512))
		return fmt.Errorf("删除镜像失败: http %d %s", resp.StatusCode, strings.TrimSpace(string(body)))
	}
	return nil
}

// PullImage 拉取镜像到主机：2375 POST /images/create?fromImage=（LG.js
// createImage:1822-1834 同款；super_sdk SDK_pull_image 同语义）。
// 镜像拉取分钟级——专用无上限客户端，超时由调用方 ctx 控制。
func (c *Client) PullImage(ctx context.Context, ip, imageAddr string) error {
	return c.PullImageDirect(ctx, ip, imageAddr)
}

// PullImageDirect 经 2375 拉取镜像（POST /images/create?fromImage=...，stream
// 响应读完即拉取完成；pullHC 无超时上限，分钟级耗时由调用方 ctx 控制）。
// onProgress 可选：每收到带 progressDetail 的 stream 行回调 (current, total)，
// nil 保持原有行为。
func (c *Client) PullImageDirect(ctx context.Context, ip, imageAddr string, onProgress ...func(current, total int64)) error {
	var progress func(current, total int64)
	if len(onProgress) > 0 {
		progress = onProgress[0]
	}
	u := fmt.Sprintf("http://%s:%d/images/create?fromImage=%s", ip, c.port, url.QueryEscape(imageAddr))
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, u, nil)
	if err != nil {
		return err
	}
	resp, err := c.pullHC.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("拉取镜像失败: http %d", resp.StatusCode)
	}
	// 流式读取进度行：任一行带 error 字段即拉取失败（Docker stream 协议）
	dec := json.NewDecoder(resp.Body)
	for {
		var line dockerProgressLine
		if err := dec.Decode(&line); err != nil {
			if err == io.EOF {
				return nil // 流结束 = 拉取完成
			}
			return err
		}
		if line.Error != "" {
			return fmt.Errorf("%s", line.Error)
		}
		if progress != nil && line.ProgressDetail != nil && line.ProgressDetail.Total > 0 {
			progress(line.ProgressDetail.Current, line.ProgressDetail.Total)
		}
	}
}

// PruneImages 清理主机悬空镜像：2375 POST /images/prune?filters=...（对齐 www
// LG.js deleteNotUsedImage:3132-3137 的 filters 参数写法 dangling:["0"]）。
func (c *Client) PruneImages(ctx context.Context, ip string) error {
	filter := url.QueryEscape(`{"dangling":["0"]}`)
	u := fmt.Sprintf("http://%s:%d/images/prune?filters=%s", ip, c.port, filter)
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, u, nil)
	if err != nil {
		return err
	}
	resp, err := c.opsHC.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	body, _ := io.ReadAll(io.LimitReader(resp.Body, 4096))
	if resp.StatusCode >= 400 {
		return fmt.Errorf("清理镜像失败: http %d %s", resp.StatusCode, strings.TrimSpace(string(body)))
	}
	return nil
}

// callOpsAPI 调用 81 端口操作接口（长超时，操作耗时高于探测/查询）。
func (c *Client) callOpsAPI(ctx context.Context, u string) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u, nil)
	if err != nil {
		return err
	}
	resp, err := c.opsHC.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(io.LimitReader(resp.Body, 64*1024))
	if err != nil {
		return err
	}
	if err := requireEnvelopeOK(body, "操作"); err != nil {
		return err
	}
	return nil
}

// requireEnvelopeOK 校验 81 端口 dc_api 响应信封（code 200/0 成功，msg/message
// 双字段兼容）。判定统一走 util.ParseEnvelope；非 JSON 明确报错（第二批修复语义：
// 设备返回非 JSON 不再假成功），opName 用于错误文案区分调用点。
func requireEnvelopeOK(body []byte, opName string) error {
	if _, err := util.ParseEnvelope(body, util.EnvelopeOpts{}); err != nil {
		return fmt.Errorf("%s响应异常: %w", opName, err)
	}
	return nil
}
