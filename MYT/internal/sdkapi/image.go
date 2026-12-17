package sdkapi

import (
	"bufio"
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"time"
)

// ImageLabels 镜像标签（m=型号, d=日期, v=版本）
type ImageLabels struct {
	Model   string `json:"m"`
	Date    string `json:"d"`
	Version string `json:"v"`
}

type ImageInfo struct {
	ID       string      `json:"id"`
	ImageURL string      `json:"imageUrl"`
	Size     string      `json:"size"`
	Created  string      `json:"created"`
	Labels   ImageLabels `json:"labels"`
}

// DisplayName 返回友好名称：P14-v3-20260208
func (img ImageInfo) DisplayName() string {
	if img.Labels.Model != "" {
		name := img.Labels.Model
		if img.Labels.Version != "" {
			name += "-v" + img.Labels.Version
		}
		if img.Labels.Date != "" {
			name += "-" + img.Labels.Date
		}
		return name
	}
	// fallback: 从 imageUrl 提取
	if idx := len(img.ImageURL) - 1; idx > 0 {
		if colon := lastIndexByte(img.ImageURL, ':'); colon >= 0 {
			return img.ImageURL[colon+1:]
		}
	}
	return img.ImageURL
}

func lastIndexByte(s string, c byte) int {
	for i := len(s) - 1; i >= 0; i-- {
		if s[i] == c {
			return i
		}
	}
	return -1
}

// ListImages 拉取设备镜像列表。
func (c *Client) ListImages() ([]ImageInfo, error) {
	body, err := c.get("/android/image")
	if err != nil {
		return nil, err
	}
	resp, err := parseAPIResponse(body)
	if err != nil {
		return nil, err
	}
	var list []ImageInfo
	if err := parseListData(resp.Data, &list); err != nil {
		return nil, err
	}
	return list, nil
}

// PullImage 从镜像源拉取镜像到设备。
// 设备端 /android/pullImage 返回 text/event-stream（SSE），包含已存在提示
// （data: {"status":"No operation","message":"Image already exists"}）、
// Docker 拉取进度流或 event: error；v2route/老固件可能返回标准 JSON 信封。
func (c *Client) PullImage(imageURL string) error {
	body, err := c.postJSON("/android/pullImage", map[string]string{"imageUrl": imageURL})
	if err != nil {
		return err
	}
	return c.parsePullImageResponse(body)
}

func isPullImageSSE(body []byte) bool {
	trimmed := bytes.TrimSpace(body)
	return bytes.HasPrefix(trimmed, []byte("data:")) || bytes.HasPrefix(trimmed, []byte("event:"))
}

// parsePullImageResponse 解析 /android/pullImage 响应：兼容 SSE 事件流与标准 JSON 信封。
func (c *Client) parsePullImageResponse(body []byte) error {
	if !isPullImageSSE(body) {
		return c.parseMutationResponse(body)
	}
	scanner := bufio.NewScanner(bytes.NewReader(body))
	scanner.Buffer(make([]byte, 0, 64*1024), 1024*1024)
	curEvent := ""
	hasData := false
	for scanner.Scan() {
		line := strings.TrimRight(scanner.Text(), "\r")
		if line == "" {
			curEvent = ""
			continue
		}
		if strings.HasPrefix(line, "event:") {
			curEvent = strings.TrimSpace(strings.TrimPrefix(line, "event:"))
			continue
		}
		if !strings.HasPrefix(line, "data:") {
			continue
		}
		data := strings.TrimSpace(strings.TrimPrefix(line, "data:"))
		if data == "" || data == "[DONE]" {
			continue
		}
		hasData = true
		if curEvent == "error" {
			var errObj struct {
				Msg     string `json:"msg"`
				Message string `json:"message"`
				Error   string `json:"error"`
			}
			if json.Unmarshal([]byte(data), &errObj) == nil {
				for _, m := range []string{errObj.Msg, errObj.Message, errObj.Error} {
					if strings.TrimSpace(m) != "" {
						return fmt.Errorf("拉取镜像失败: %s", strings.TrimSpace(m))
					}
				}
			}
			return fmt.Errorf("拉取镜像失败: %s", data)
		}
		var ev struct {
			Status      string `json:"status"`
			Message     string `json:"message"`
			Msg         string `json:"msg"`
			Error       string `json:"error"`
			ErrorDetail struct {
				Message string `json:"message"`
			} `json:"errorDetail"`
			Code *int `json:"code"`
		}
		if json.Unmarshal([]byte(data), &ev) == nil {
			if msg := strings.TrimSpace(ev.ErrorDetail.Message); msg != "" {
				return fmt.Errorf("拉取镜像失败: %s", msg)
			}
			if msg := strings.TrimSpace(ev.Error); msg != "" {
				return fmt.Errorf("拉取镜像失败: %s", msg)
			}
			if strings.EqualFold(ev.Status, "error") {
				msg := strings.TrimSpace(ev.Message)
				if msg == "" {
					msg = strings.TrimSpace(ev.Msg)
				}
				if msg == "" {
					msg = data
				}
				return fmt.Errorf("拉取镜像失败: %s", msg)
			}
			if ev.Code != nil && *ev.Code != 0 && *ev.Code != 200 {
				msg := strings.TrimSpace(ev.Message)
				if msg == "" {
					msg = strings.TrimSpace(ev.Msg)
				}
				return fmt.Errorf("拉取镜像失败: code=%d %s", *ev.Code, msg)
			}
		}
	}
	if err := scanner.Err(); err != nil {
		return fmt.Errorf("解析拉取镜像响应失败: %w", err)
	}
	if !hasData {
		return fmt.Errorf("拉取镜像响应为空")
	}
	return nil
}

// SwitchImageRequest 更新镜像请求
type SwitchImageRequest struct {
	Name          string `json:"name"`
	ImageURL      string `json:"imageUrl"`
	ModelID       string `json:"modelId,omitempty"`
	ModelName     string `json:"modelName,omitempty"`
	LocalModel    string `json:"localModel,omitempty"`
	DNS           string `json:"dns,omitempty"`
	SandboxSize   string `json:"sandboxSize,omitempty"`
	DoboxWidth    string `json:"doboxWidth,omitempty"`
	DoboxHeight   string `json:"doboxHeight,omitempty"`
	DoboxDpi      string `json:"doboxDpi,omitempty"`
	Enforce       bool   `json:"enforce"`
	Mgenable      string `json:"mgenable,omitempty"`
	Gmsenable     string `json:"gmsenable,omitempty"`
	CountryCode   string `json:"countryCode,omitempty"`
	RandomFile    bool   `json:"randomFile"`
	AdbPort       int    `json:"adbPort,omitempty"`
	MytBridgeName string `json:"mytBridgeName,omitempty"`
	MacVlanIp     string `json:"macVlanIp,omitempty"`
	VpcGroupID    string `json:"vpcGroupId,omitempty"`
	VpcID         string `json:"vpcID,omitempty"`
}

// DeleteImage 删除设备镜像。
func (c *Client) DeleteImage(image string) error {
	body, err := c.deleteWithQuery(fmt.Sprintf("/android/image?image=%s", url.QueryEscape(image)))
	if err != nil {
		return err
	}
	return c.parseMutationResponse(body)
}

// DownloadExportedImage 下载导出后的安卓镜像包到本地
// GET /android/image/download?filename=xxx
func (c *Client) DownloadExportedImage(filename, localDir string) (string, error) {
	reqURL := fmt.Sprintf("%s/android/image/download?filename=%s", c.BaseURL, url.QueryEscape(filename))
	req, err := http.NewRequestWithContext(c.requestContext(), "GET", reqURL, nil)
	if err != nil {
		return "", fmt.Errorf("创建下载请求失败: %w", err)
	}
	if c.Password != "" {
		req.SetBasicAuth(c.Username, c.Password)
	}

	client := &http.Client{Timeout: 10 * time.Minute, Transport: DeviceTransport}
	resp, err := client.Do(req)
	if err != nil {
		return "", fmt.Errorf("下载镜像包失败: %s", friendlyNetError(err))
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		return "", fmt.Errorf("下载镜像包失败: HTTP %d", resp.StatusCode)
	}

	if err := os.MkdirAll(localDir, 0755); err != nil {
		return "", fmt.Errorf("创建本地目录失败: %w", err)
	}

	localPath := filepath.Join(localDir, filename)
	f, err := os.Create(localPath)
	if err != nil {
		return "", fmt.Errorf("创建本地文件失败: %w", err)
	}
	defer f.Close()

	if _, err := io.Copy(f, resp.Body); err != nil {
		os.Remove(localPath)
		return "", fmt.Errorf("写入镜像包失败: %w", err)
	}
	return localPath, nil
}
