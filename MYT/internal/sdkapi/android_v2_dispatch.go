// V2 专属接口的按形态分派（对齐安卓客户端 pc-android-client 的做法）。
//
// 设备端「云机操作V2镜像」tag 的接口（POST/PUT /androidV2、/androidV2/copy、
// /move、/switchImage、/change-image、/export、/import 等）只服务 V2 镜像容器；
// V1 容器/模拟器必须走 V1 端点。混合主机的选路依据是实例自身形态
// （androidType，MarkV2Image 标记），而非部署模式。
//
// 分派表（isV2Image: 仅 androidType == "V2" 为 V2 容器镜像；"V3" 模拟器与缺失一律按 V1）：
//
//	copy         V2 → GET  /androidV2/copy?name&indexNum&count（参数同 V1）
//	reset        V2 → PUT  /androidV2 {name, start}（丢弃 V1 的 latitude/longitude/countryCode）
//	switchImage  V2 → POST /androidV2/switchImage（交集参数：name/imageUrl/dns/
//	                  dobox*/enforce/mytBridgeName/macVlanIp；V1 专属
//	                  sandboxSize/mgenable/gmsenable/whiteListDns/randomFile/customBinds/机型字段丢弃）
//	change-image V2 → POST /androidV2/change-image {containerNames, image}
//	move         V2 → POST /androidV2/move {name, indexNum, start:false}（V2 schema 同含 start）
//	export       V2 → POST /androidV2/export；V1 → POST /android/export（请求体同构）
//	import 文件  V2 → POST /androidV2/import；V1 → POST /android/import（按备份包内 myt.json 判型）
package sdkapi

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"log"
	"net/http"
	"net/url"
	"strings"
	"time"
)

// MarkV2Image 标记目标实例为 V2 镜像容器（服务层按 androidType 注入）。
// 标记后 V2 专属接口走 /androidV2* 路径；未标记按 V1。
func (c *Client) MarkV2Image() { c.isV2Image = true }

// v2Path 返回 V2 专属路径（V1 路径 → /androidV2/xxx 形态）。
func v2Path(v1Path string) string {
	const prefix = "/android"
	return "/androidV2" + v1Path[len(prefix):]
}

// pathFor 按 V2 标记选路径：V2 → /androidV2/copy，V1 → /android/copy。
func (c *Client) pathFor(v1Path string) string {
	if c.isV2Image {
		return v2Path(v1Path)
	}
	return v1Path
}

// CopyAndroid 复制安卓云机（一次性读取，无进度回调）
func (c *Client) CopyAndroid(name string, indexNum, count int) error {
	path := fmt.Sprintf("%s?name=%s", c.pathFor("/android/copy"), url.QueryEscape(name))
	if indexNum > 0 {
		path += fmt.Sprintf("&indexNum=%d", indexNum)
	}
	if count > 0 {
		path += fmt.Sprintf("&count=%d", count)
	}
	body, err := c.get(path)
	if err != nil {
		return err
	}
	// /android{V2}/copy 返回 SSE 流，解析最后一个 data: 行
	return parseSSEResponse(body)
}

// CopyAndroidStream 复制安卓云机（流式 SSE，带进度回调）。
// 通过 buildURL + setAuth 构造请求，兼容 local 直连和 public 网关透传。
// onProgress 回调在每个 SSE data 事件触发，可为 nil。
func (c *Client) CopyAndroidStream(name string, indexNum, count int, onProgress CopyProgressCallback) error {
	if c.errorMsg != "" {
		return fmt.Errorf("%s", c.errorMsg)
	}

	path := fmt.Sprintf("%s?name=%s", c.pathFor("/android/copy"), url.QueryEscape(name))
	if indexNum > 0 {
		path += fmt.Sprintf("&indexNum=%d", indexNum)
	}
	if count > 0 {
		path += fmt.Sprintf("&count=%d", count)
	}

	ctx, cancel := context.WithTimeout(c.requestContext(), 10*time.Minute)
	defer cancel()

	req, err := http.NewRequestWithContext(ctx, "GET", c.buildURL(path), nil)
	if err != nil {
		return fmt.Errorf("create request failed: %w", err)
	}
	c.setAuth(req)

	resp, err := c.httpClient.Do(req)
	if err != nil {
		return fmt.Errorf("copy request failed: %w", err)
	}
	defer resp.Body.Close()

	if resp.StatusCode >= 400 {
		return fmt.Errorf("copy failed (HTTP %d)", resp.StatusCode)
	}

	// 流式读取 SSE
	scanner := bufio.NewScanner(resp.Body)
	var lastData string
	var lastEvent string
	for scanner.Scan() {
		line := strings.TrimSpace(scanner.Text())
		if strings.HasPrefix(line, "event:") {
			lastEvent = strings.TrimSpace(strings.TrimPrefix(line, "event:"))
		} else if strings.HasPrefix(line, "data:") {
			data := strings.TrimSpace(strings.TrimPrefix(line, "data:"))
			if data == "" {
				continue
			}
			lastData = data
			// 解析进度并回调
			if onProgress != nil {
				var p struct {
					Current int    `json:"current"`
					Total   int    `json:"total"`
					Status  string `json:"status"`
					Message string `json:"message"`
				}
				if json.Unmarshal([]byte(data), &p) == nil {
					onProgress(p.Current, p.Total, p.Status, p.Message)
				}
			}
		}
	}

	if err := scanner.Err(); err != nil {
		if ctx.Err() != nil {
			return fmt.Errorf("copy canceled: %w", ctx.Err())
		}
		return fmt.Errorf("copy stream interrupted: %w", err)
	}
	if ctx.Err() != nil {
		return fmt.Errorf("copy canceled: %w", ctx.Err())
	}

	if lastEvent == "error" {
		return fmt.Errorf("copy failed: %s", lastData)
	}
	if lastData != "" {
		var result struct {
			Status  string   `json:"status"`
			Message string   `json:"message"`
			Success []string `json:"success"`
		}
		if json.Unmarshal([]byte(lastData), &result) == nil {
			if result.Status == "error" {
				return fmt.Errorf("copy failed: %s", result.Message)
			}
			if result.Status == "done" || result.Status == "success" {
				return nil
			}
			return fmt.Errorf("copy stream ended prematurely (status=%q): %s", result.Status, result.Message)
		}
	}
	return fmt.Errorf("copy response parse failed: %s", lastData)
}

// ResetAndroid 重置安卓容器
func (c *Client) ResetAndroid(name string, start bool) error {
	payload := map[string]any{
		"name":  name,
		"start": start,
	}
	body, err := c.putJSON(c.pathFor("/android"), payload)
	if err != nil {
		return err
	}
	return c.parseMutationResponse(body)
}

// ChangeImage 批量切换容器镜像
func (c *Client) ChangeImage(containerNames []string, image string) (string, string, error) {
	payload := map[string]any{
		"containerNames": containerNames,
		"image":          image,
	}
	body, err := c.postJSON(c.pathFor("/android/change-image"), payload)
	if err != nil {
		return "", "", err
	}
	resp, err := parseAPIResponse(body)
	if err != nil {
		return "", "", err
	}
	var result struct {
		TaskID  string `json:"taskId"`
		Message string `json:"message"`
	}
	if err := parseData(resp.Data, &result); err != nil {
		return "", "", err
	}
	return result.TaskID, result.Message, nil
}

// SwitchImage 切换容器镜像。
// V2 路径按 V2 schema 取交集参数（丢弃 V1 专属 mgenable/gmsenable/whiteListDns/
// randomFile/customBinds/机型字段），宽高/DPI 是 V2 专属字段随结构体透传。
func (c *Client) SwitchImage(req SwitchImageRequest) error {
	if !c.isV2Image {
		body, err := c.postJSON("/android/switchImage", req)
		if err != nil {
			return err
		}
		return c.parseMutationResponse(body)
	}
	payload := map[string]any{
		"name":     req.Name,
		"imageUrl": req.ImageURL,
		"enforce":  req.Enforce,
	}
	if req.DNS != "" {
		payload["dns"] = req.DNS
	}
	if req.DoboxWidth != "" {
		payload["doboxWidth"] = req.DoboxWidth
	}
	if req.DoboxHeight != "" {
		payload["doboxHeight"] = req.DoboxHeight
	}
	if req.DoboxDpi != "" {
		payload["doboxDpi"] = req.DoboxDpi
	}
	if req.MytBridgeName != "" {
		payload["mytBridgeName"] = req.MytBridgeName
	}
	if req.MacVlanIp != "" {
		payload["macVlanIp"] = req.MacVlanIp
	}
	body, err := c.postJSON("/androidV2/switchImage", payload)
	if err != nil {
		return err
	}
	return c.parseMutationResponse(body)
}

// MoveAndroid 移动容器到指定坑位号。
// V2 schema 与 V1 同构（name/indexNum/start，默认不开机），start 恒 false 与原行为一致。
func (c *Client) MoveAndroid(name string, indexNum int) error {
	payload := map[string]any{
		"name":     name,
		"indexNum": indexNum,
		"start":    false,
	}
	body, err := c.postJSON(c.pathFor("/android/move"), payload)
	if err != nil {
		return err
	}
	return c.parseMutationResponse(body)
}

// ExportAndroid 导出安卓云机（POST /androidV2/export，设备端 SSE 进度流）
// exportName: 自定义导出包名（不含 .tar.gz 后缀），空 = 设备端自动生成
func (c *Client) ExportAndroid(name, exportName string) (string, error) {
	return c.ExportAndroidWithProgress(name, exportName, nil)
}

// ExportAndroidWithProgress 导出安卓云机，onEvent 接收设备端 SSE 进度事件：
//
//	config → snapshot（子事件 pause/sync/snapshot/unpause/e2fsck/resize2fs/gzip；
//	非沙盒目录模式为 tar+gzip）→ collect → pack（字节进度子事件）→ complete（含 exportName）
//	任意阶段失败：error（含 msg）。
//
// 长任务：30 分钟独立超时客户端（不用默认 8s，避免中途断开取消设备端 ctx 中断导出）。
func (c *Client) ExportAndroidWithProgress(name, exportName string, onEvent SSEEventFn) (string, error) {
	reqBody := map[string]string{"name": name}
	if exportName != "" {
		reqBody["exportName"] = exportName
	}
	path := c.pathFor("/android/export")
	log.Printf("[ExportAndroid] POST %s name=%s exportName=%q", path, name, exportName)

	// SSE 进度流（30 分钟：快照+压缩可达分钟级，避免中途断开取消设备端 ctx）
	lastBody, err := c.doPostSSE(path, reqBody, typedStageAdapter(onEvent), 30*time.Minute)
	if err != nil {
		return "", err
	}
	result, err := stageFromEvent(lastBody)
	if err != nil {
		return "", err
	}
	log.Printf("[ExportAndroid] 完成: name=%s exportName=%q", name, result.ExportName)
	if result.ExportName != "" {
		return result.ExportName, nil
	}

	// complete 事件未带 exportName 时兜底：从设备端备份列表中查找刚产生的备份文件
	log.Printf("[ExportAndroid] complete 事件无 exportName，回退备份列表查找")
	if foundName, err2 := c.findLatestBackupName(name); err2 == nil {
		return foundName, nil
	}
	return "", fmt.Errorf("导出完成但无法确定备份文件名")
}
