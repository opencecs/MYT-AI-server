package v3

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"strings"
)

// PullAndroidImage 拉取安卓镜像
// 注意：/android/pullImage 返回 SSE 流（Content-Type: text/event-stream），不走 doPost
func (c *Controller) PullAndroidImage(ctx context.Context, req *PullAndroidImageReq, opts ...PullOption) (res *PullAndroidImageRes, err error) {
	// 应用选项
	cfg := &pullConfig{}
	for _, opt := range opts {
		opt(cfg)
	}

	reqURL := c.url("/android/pullImage")

	jsonData, err := json.Marshal(req)
	if err != nil {
		return nil, fmt.Errorf("failed to marshal request: %v", err)
	}

	httpReq, err := http.NewRequestWithContext(ctx, "POST", reqURL, bytes.NewBuffer(jsonData))
	if err != nil {
		return nil, fmt.Errorf("failed to create request: %v", err)
	}
	httpReq.Header.Set("Content-Type", "application/json")

	httpRes, err := c.doSSERequest(httpReq)
	if err != nil {
		return nil, fmt.Errorf("failed to send request: %v", err)
	}
	defer httpRes.Body.Close()

	// 流式读取 SSE 响应，逐行解析，回调进度事件
	var lastStatus, lastMessage string
	scanner := bufio.NewScanner(httpRes.Body)
	scanner.Buffer(make([]byte, 0, 64*1024), 1024*1024) // 最大 1MB 行，防止异常长行
	for scanner.Scan() {
		// 检查 context 取消
		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		default:
		}

		line := strings.TrimSpace(scanner.Text())
		if !strings.HasPrefix(line, "data: ") {
			continue
		}
		jsonPart := strings.TrimPrefix(line, "data: ")

		// 解析完整进度事件
		var progress PullProgress
		if err := json.Unmarshal([]byte(jsonPart), &progress); err != nil {
			continue
		}
		lastStatus = progress.Status
		lastMessage = progress.Message

		// 回调进度（保护 panic）
		if cfg.onProgress != nil {
			func() {
				defer func() {
					recover() // 防止用户回调 panic 导致 SDK 崩溃
				}()
				cfg.onProgress(progress)
			}()
		}
	}
	if err := scanner.Err(); err != nil {
		return nil, fmt.Errorf("error reading SSE stream: %v", err)
	}

	if lastStatus == "" {
		return nil, fmt.Errorf("no SSE event received from pullImage API")
	}

	// 某些状态表示失败
	if lastStatus == "error" || lastStatus == "failed" {
		return nil, fmt.Errorf("pull image failed: %s", lastMessage)
	}

	return &PullAndroidImageRes{Status: lastStatus, Message: lastMessage}, nil
}

// GetDockerImageList 获取Docker镜像列表
func (c *Controller) GetDockerImageList(ctx context.Context, req *GetDockerImageListReq) (res *GetDockerImageListRes, err error) {
	var data struct {
		Count int               `json:"count"`
		List  []DockerImageItem `json:"list"`
	}
	query := map[string]string{
		"imageName": req.ImageName,
	}
	if err = c.doGet(ctx, "/android/image", query, &data); err != nil {
		return nil, err
	}
	return &GetDockerImageListRes{Count: data.Count, List: data.List}, nil
}

// RemoveAndroidImage 删除安卓镜像
func (c *Controller) RemoveAndroidImage(ctx context.Context, req *RemoveAndroidImageReq) (res *RemoveAndroidImageRes, err error) {
	path := fmt.Sprintf("/android/image?image=%s", url.QueryEscape(req.Image))
	if err = c.doDelete(ctx, path, nil, nil); err != nil {
		return nil, err
	}
	return &RemoveAndroidImageRes{}, nil
}

// GetAndroidImageTarList 获取安卓镜像压缩包列表
func (c *Controller) GetAndroidImageTarList(ctx context.Context, req *GetAndroidImageTarListReq) (res *GetAndroidImageTarListRes, err error) {
	var data struct {
		Count int             `json:"count"`
		List  []ImageFileItem `json:"list"`
	}
	query := map[string]string{
		"filename": req.Filename,
	}
	if err = c.doGet(ctx, "/android/imageTar", query, &data); err != nil {
		return nil, err
	}
	return &GetAndroidImageTarListRes{Count: data.Count, List: data.List}, nil
}

// RemoveAndroidImageTar 删除安卓镜像压缩包
func (c *Controller) RemoveAndroidImageTar(ctx context.Context, req *RemoveAndroidImageTarReq) (res *RemoveAndroidImageTarRes, err error) {
	path := fmt.Sprintf("/android/imageTar?filename=%s", url.QueryEscape(req.Filename))
	if err = c.doDelete(ctx, path, nil, nil); err != nil {
		return nil, err
	}
	return &RemoveAndroidImageTarRes{}, nil
}

// ExportAndroidImage 导出安卓镜像
func (c *Controller) ExportAndroidImage(ctx context.Context, req *ExportAndroidImageReq) (res *ExportAndroidImageRes, err error) {
	var data struct {
		Filename string `json:"filename"`
	}
	if err = c.doPost(ctx, "/android/image/export", req, nil, nil, &data); err != nil {
		return nil, err
	}
	return &ExportAndroidImageRes{Filename: data.Filename}, nil
}

// DownloadImageTarFile 下载镜像压缩包
func (c *Controller) DownloadImageTarFile(ctx context.Context, req *DownloadImageTarFileReq) (res *DownloadImageTarFileRes, err error) {
	query := map[string]string{
		"filename": req.Filename,
	}
	if err = c.doGet(ctx, "/android/image/download", query, nil); err != nil {
		return nil, err
	}
	return &DownloadImageTarFileRes{}, nil
}

// ImportAndroidImage 导入安卓镜像
func (c *Controller) ImportAndroidImage(ctx context.Context, req *ImportAndroidImageReq) (res *ImportAndroidImageRes, err error) {
	if err = c.doPost(ctx, "/android/image/import", req, nil, nil, nil); err != nil {
		return nil, err
	}
	return &ImportAndroidImageRes{}, nil
}

// AndroidPruneAllImages 清理所有镜像
func (c *Controller) AndroidPruneAllImages(ctx context.Context, req *AndroidPruneAllImagesReq) (res *AndroidPruneAllImagesRes, err error) {
	var data struct {
		PruneCount   int    `json:"pruneCount"`
		ReleaseSpace string `json:"releaseSpace"`
	}
	if err = c.doPost(ctx, "/android/pruneImages", req, nil, nil, &data); err != nil {
		return nil, err
	}
	return &AndroidPruneAllImagesRes{PruneCount: data.PruneCount, ReleaseSpace: data.ReleaseSpace}, nil
}
