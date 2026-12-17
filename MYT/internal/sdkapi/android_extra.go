package sdkapi

import (
	"encoding/json"
	"fmt"
	"net/url"
)

// CopyProgressCallback 复制进度回调，每收到一个 SSE data 事件时调用
type CopyProgressCallback func(current, total int, status, message string)

// SwitchModelOptions 切换云机机型参数
type SwitchModelOptions struct {
	Name, ModelID, LocalModel, ModelStatic string
	Latitude, Longitude                   float64
	CountryCode                           string
	RestoreOriginal                       bool // 三分支通用（modelStatic/本地/线上）：true=按机型包原始数据恢复身份
	KeepMac                               bool // 保留机型包内 MAC，冲突时设备端自动回退随机
}

// SwitchModel 切换云机机型
func (c *Client) SwitchModel(opts SwitchModelOptions) error {
	payload := map[string]any{"name": opts.Name}
	if opts.ModelID != "" {
		payload["modelId"] = opts.ModelID
	}
	if opts.LocalModel != "" {
		payload["localModel"] = opts.LocalModel
	}
	if opts.ModelStatic != "" {
		payload["modelStatic"] = opts.ModelStatic
	}
	if opts.Latitude != 0 {
		payload["latitude"] = opts.Latitude
	}
	if opts.Longitude != 0 {
		payload["longitude"] = opts.Longitude
	}
	if opts.CountryCode != "" {
		payload["countryCode"] = opts.CountryCode
	}
	if opts.RestoreOriginal {
		payload["restoreOriginal"] = true
	}
	if opts.KeepMac {
		payload["keepMac"] = true
	}
	body, err := c.postJSON("/android/switchModel", payload)
	if err != nil {
		return err
	}
	return c.parseMutationResponse(body)
}

// PruneImages 清理未使用的镜像
func (c *Client) PruneImages() (int, string, error) {
	body, err := c.postJSON("/android/pruneImages", nil)
	if err != nil {
		return 0, "", err
	}
	// 容错：空body或非JSON响应
	if len(body) == 0 {
		return 0, "0B", nil
	}
	resp, err := parseAPIResponse(body)
	if err != nil {
		return 0, "", err
	}
	// 空data容错
	if len(resp.Data) == 0 {
		return 0, "0B", nil
	}
	var result struct {
		PruneCount   int    `json:"pruneCount"`
		ReleaseSpace string `json:"releaseSpace"`
	}
	if err := json.Unmarshal(resp.Data, &result); err != nil {
		return 0, "", fmt.Errorf("解析清理结果失败: %w", err)
	}
	return result.PruneCount, result.ReleaseSpace, nil
}

// GetTaskStatus 获取异步任务状态
func (c *Client) GetTaskStatus(taskID string) (string, error) {
	path := fmt.Sprintf("/task?taskId=%s", url.QueryEscape(taskID))
	body, err := c.get(path)
	if err != nil {
		return "", err
	}
	resp, err := parseAPIResponse(body)
	if err != nil {
		return "", err
	}
	return string(resp.Data), nil
}

// parseData 解析 data 字段到目标结构
func parseData(data []byte, v any) error {
	return parseListData(data, v)
}
