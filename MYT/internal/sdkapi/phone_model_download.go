package sdkapi

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"mime"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"time"
)

// DownloadPhoneModelBackup 下载机型备份文件到本地（流式，避免大文件全量驻留内存）
// GET /android/backup/modelExport?name=xxx
// 与 DownloadBackupWithProgress 行为对齐：.part 原子写、同名单飞、Content-Length 校验。
// 同名文件已存在时直接覆盖（与云机备份 DownloadBackup 的 rename 覆盖规则一致）。
// 注意：机型备份导入走设备侧远程 URL（ImportPhoneModelBackup），本地文件暂无导入链路，
// 下载仅用于本地留存；localDir 由调用方指定（当前为 cloudMachineBackup/phoneModels 子目录）。
func (c *Client) DownloadPhoneModelBackup(name, localDir string) (string, error) {
	reqURL := c.buildURL("/android/backup/modelExport?name=" + url.QueryEscape(name))

	ctx, cancel := context.WithTimeout(c.requestContext(), 30*time.Minute)
	defer cancel()

	req, err := http.NewRequestWithContext(ctx, "GET", reqURL, nil)
	if err != nil {
		return "", err
	}
	c.setAuth(req)

	client := &http.Client{Timeout: 30 * time.Minute, Transport: exportTransport}
	resp, err := client.Do(req)
	if err != nil {
		return "", fmt.Errorf("下载机型备份失败: %s", friendlyNetError(err))
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		body, _ := io.ReadAll(io.LimitReader(resp.Body, 4096))
		return "", fmt.Errorf("下载机型备份失败: HTTP %d, %s", resp.StatusCode, string(body))
	}

	// 设备端出错时可能返回 JSON 错误而非文件流
	if strings.HasPrefix(resp.Header.Get("Content-Type"), "application/json") {
		body, _ := io.ReadAll(io.LimitReader(resp.Body, 4096))
		var apiResp APIResponse
		if err := json.Unmarshal(body, &apiResp); err == nil && !isSuccessCode(apiResp.Code) {
			return "", fmt.Errorf("下载机型备份失败: %s", apiResp.ErrorMsg())
		}
		return "", fmt.Errorf("下载机型备份失败: 服务器返回了JSON而非文件")
	}

	if err := os.MkdirAll(localDir, 0755); err != nil {
		return "", fmt.Errorf("创建本地目录失败: %w", err)
	}

	// 落盘文件名：优先用响应 Content-Disposition 的 filename（取 Base 防路径穿越）；
	// 否则沿用设备端备份名，但 modelImport 只收 ZIP 包，无扩展名时补 .zip
	localName := filepath.Base(name)
	if cd := resp.Header.Get("Content-Disposition"); cd != "" {
		if _, params, err := mime.ParseMediaType(cd); err == nil {
			if fn := params["filename"]; fn != "" {
				localName = filepath.Base(fn)
			}
		}
	}
	if filepath.Ext(localName) == "" {
		localName += ".zip"
	}
	localPath := filepath.Join(localDir, localName)
	partPath := localPath + ".part"

	unlock, ok := tryLockDownloadPath(localPath)
	if !ok {
		return "", fmt.Errorf("该机型备份正在下载中，请勿重复操作: %s", name)
	}
	defer unlock()

	f, err := os.Create(partPath)
	if err != nil {
		return "", fmt.Errorf("创建本地文件失败: %w", err)
	}

	total := resp.ContentLength
	written, err := io.Copy(f, resp.Body)
	if err != nil {
		f.Close()
		os.Remove(partPath)
		return "", fmt.Errorf("下载机型备份失败: %w", err)
	}
	if err := f.Sync(); err != nil {
		f.Close()
		os.Remove(partPath)
		return "", fmt.Errorf("落盘机型备份文件失败: %w", err)
	}
	f.Close()

	if total > 0 && written != total {
		os.Remove(partPath)
		return "", fmt.Errorf("下载不完整: 期望 %d 字节，实际 %d 字节", total, written)
	}

	if err := os.Rename(partPath, localPath); err != nil {
		os.Remove(partPath)
		return "", fmt.Errorf("保存机型备份文件失败: %w", err)
	}

	return localPath, nil
}
