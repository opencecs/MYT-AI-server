package clientcore

// raw_api.go — 二进制/流式端点（截图/下载/设备快照/文件列表/上传），两端逐字节相同。

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log"
	"mime/multipart"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/moyunteng/myt/internal/mytos"
	"github.com/moyunteng/myt/internal/util"
)

// Screenshot 轻量截图（JPG格式，适合状态监控）。
func (t *Transport) Screenshot(quality int) ([]byte, error) {
	rawURL := t.BuildURL(fmt.Sprintf("/snapshot?quality=%d", quality))
	req, err := http.NewRequest("GET", rawURL, nil)
	if err != nil {
		return nil, fmt.Errorf("创建请求失败: %w", err)
	}
	t.SetAuth(req)
	resp, err := t.HTTP.Do(req)
	if err != nil {
		return nil, fmt.Errorf("%s截图失败: %s", t.Variant.DevWord, util.FriendlyNetError(err))
	}
	defer resp.Body.Close()

	data, err := io.ReadAll(resp.Body)
	if err != nil {
		return nil, fmt.Errorf("读取截图数据失败: %w", err)
	}
	return data, nil
}

// DeviceSnap 设备截图（多分辨率级别）。
func (t *Transport) DeviceSnap(level int) ([]byte, error) {
	rawURL := t.BuildURL(fmt.Sprintf("/?task=snap&level=%d", level))
	req, err := http.NewRequest("GET", rawURL, nil)
	if err != nil {
		return nil, fmt.Errorf("创建请求失败: %w", err)
	}
	t.SetAuth(req)
	resp, err := t.HTTP.Do(req)
	if err != nil {
		return nil, fmt.Errorf("设备截图失败: %s", util.FriendlyNetError(err))
	}
	defer resp.Body.Close()
	return io.ReadAll(resp.Body)
}

// Download 下载文件。
func (t *Transport) Download(filePath string) ([]byte, error) {
	rawURL := t.BuildURL("/download?path=" + url.QueryEscape(filePath))
	req, err := http.NewRequest("GET", rawURL, nil)
	if err != nil {
		return nil, fmt.Errorf("创建请求失败: %w", err)
	}
	t.SetAuth(req)
	resp, err := t.HTTP.Do(req)
	if err != nil {
		return nil, fmt.Errorf("下载失败: %s", util.FriendlyNetError(err))
	}
	defer resp.Body.Close()

	// 状态码校验：非 2xx 时错误报文（JSON 提示）不能当文件内容返回
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		body, _ := io.ReadAll(io.LimitReader(resp.Body, 100))
		return nil, fmt.Errorf("下载失败: HTTP %d %s", resp.StatusCode, strings.TrimSpace(string(body)))
	}
	return io.ReadAll(resp.Body)
}

// DownloadToFile 流式下载文件到本地路径（避免大文件撑爆内存）。
func (t *Transport) DownloadToFile(filePath, savePath string) error {
	return t.DownloadToFileCtx(context.Background(), filePath, savePath)
}

// DownloadToFileCtx DownloadToFile 的可取消变体（ctx 取消断在途 HTTP）。
func (t *Transport) DownloadToFileCtx(ctx context.Context, filePath, savePath string) error {
	reqURL := t.BuildURL("/download?path=" + url.QueryEscape(filePath))
	longClient := &http.Client{Timeout: 30 * time.Minute}
	req, err := http.NewRequestWithContext(ctx, "GET", reqURL, nil)
	if err != nil {
		return fmt.Errorf("创建请求失败: %w", err)
	}
	t.SetAuth(req)
	resp, err := longClient.Do(req)
	if err != nil {
		return fmt.Errorf("下载失败: %s", util.FriendlyNetError(err))
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("下载失败: HTTP %d", resp.StatusCode)
	}

	f, err := os.Create(savePath)
	if err != nil {
		return fmt.Errorf("创建本地文件失败: %w", err)
	}
	defer f.Close()

	if _, err := io.Copy(f, resp.Body); err != nil {
		return fmt.Errorf("写入文件失败: %w", err)
	}
	return nil
}

// ListFiles 获取云机指定目录下的文件列表（API: GET /files?list={path}）。
func (t *Transport) ListFiles(dirPath string) ([]mytos.CloudFileEntry, error) {
	rawURL := t.BuildURL("/files?list=" + url.QueryEscape(dirPath))
	log.Printf("[%s] GET %s", t.Variant.Tag, rawURL)

	req, err := http.NewRequest("GET", rawURL, nil)
	if err != nil {
		return nil, fmt.Errorf("创建请求失败: %w", err)
	}
	t.SetAuth(req)
	resp, err := t.HTTP.Do(req)
	if err != nil {
		return nil, fmt.Errorf("获取文件列表失败: %s", util.FriendlyNetError(err))
	}
	defer resp.Body.Close()

	body, err := io.ReadAll(resp.Body)
	if err != nil {
		return nil, fmt.Errorf("读取响应失败: %w", err)
	}

	var result struct {
		Code  int                    `json:"code"`
		Files []mytos.CloudFileEntry `json:"files"`
	}
	if err := json.Unmarshal(body, &result); err != nil {
		return nil, fmt.Errorf("解析文件列表失败: %w", err)
	}
	if result.Code == 202 {
		return nil, fmt.Errorf("该路径不可访问，请检查云机存储状态（FUSE挂载可能失效）")
	}
	if result.Code != 200 {
		return nil, fmt.Errorf("获取文件列表失败: code=%d", result.Code)
	}
	return result.Files, nil
}

// UploadFile 上传文件到云机（multipart POST 到 /upload），返回设备端文件路径。
func (t *Transport) UploadFile(filePath string) (string, error) {
	return t.UploadFileWithProgress(filePath, nil)
}

// UploadFileWithProgress 上传文件到云机（带进度回调）。
// 设备端正常返回 {code:200, data:{path:...}}；非 JSON/字段缺失时兜底
// /sdcard/upload/<文件名>（既有约定：上传成功后文件通常在该目录）。
func (t *Transport) UploadFileWithProgress(filePath string, onProgress func(uploaded, total int64)) (string, error) {
	return t.UploadFileWithProgressCtx(context.Background(), filePath, onProgress)
}

// UploadFileWithProgressCtx UploadFileWithProgress 的可取消变体。
// ctx 取消两条中断路径同时生效：
//  1. http.NewRequestWithContext：HTTP 在途请求随 ctx 取消立即断开；
//  2. writer goroutine select ctx.Done() → pw.CloseWithError：multipart 写端
//     被主动关闭，ProgressReader 的 io.Copy 立即返回错误，不再继续读盘。
func (t *Transport) UploadFileWithProgressCtx(ctx context.Context, filePath string, onProgress func(uploaded, total int64)) (string, error) {
	file, err := os.Open(filePath)
	if err != nil {
		return "", fmt.Errorf("打开文件失败: %w", err)
	}
	defer file.Close()

	fi, err := file.Stat()
	if err != nil {
		return "", fmt.Errorf("获取文件信息失败: %w", err)
	}

	pr, pw := io.Pipe()
	writer := multipart.NewWriter(pw)

	go func() {
		defer func() {
			if r := recover(); r != nil {
				log.Printf("[PANIC] upload goroutine recovered: %v", r)
			}
		}()
		defer pw.Close()
		defer writer.Close()

		part, partErr := writer.CreateFormFile("file", filepath.Base(filePath))
		if partErr != nil {
			pw.CloseWithError(partErr)
			return
		}
		progReader := &ProgressReader{R: file, Total: fi.Size(), OnProg: onProgress}
		if _, copyErr := io.Copy(part, progReader); copyErr != nil {
			pw.CloseWithError(copyErr)
			return
		}
	}()

	// ctx 取消 → 主动关闭 multipart 写端：正在 io.Copy 的 goroutine 收到
	// 写端错误立即退出（避免大文件上传取消后仍继续读盘数秒）。
	stopWatch := make(chan struct{})
	defer close(stopWatch)
	go func() {
		select {
		case <-ctx.Done():
			pw.CloseWithError(ctx.Err())
		case <-stopWatch:
		}
	}()

	longClient := &http.Client{Timeout: 7200 * time.Second}
	req, err := http.NewRequestWithContext(ctx, "POST", t.BuildURL("/upload"), pr)
	if err != nil {
		return "", err
	}
	req.Header.Set("Content-Type", writer.FormDataContentType())
	t.SetAuth(req)

	resp, err := longClient.Do(req)
	if err != nil {
		return "", fmt.Errorf("上传失败: %s", util.FriendlyNetError(err))
	}
	defer resp.Body.Close()

	respBody, _ := io.ReadAll(resp.Body)
	var result map[string]interface{}
	if err := json.Unmarshal(respBody, &result); err == nil {
		if data, ok := result["data"].(map[string]interface{}); ok {
			if p, ok := data["path"].(string); ok && p != "" {
				return p, nil
			}
		}
	}
	return "/sdcard/upload/" + filepath.Base(filePath), nil
}
