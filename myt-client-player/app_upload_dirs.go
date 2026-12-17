package main

// app_upload_dirs.go — 侧边栏上传「目标目录」选择器的动态目录列表 + 目录条目确认。
//
// 侧边栏点「选择」→ upload_pick_dirs 消息 → 本层 GET MYTOS
// GET http://{DeviceHost}:{ApiPort}/files?list=/sdcard 拉一级目录，
// 过滤出文件夹后经 EvalUploadDirs 推回面板渲染（staticCandidates 兜底在 JS 侧）。
// listDeviceEntries 复用同一通道：列任意目录条目，供「目标目录」mv 落位确认
//（app_upload_target.go moveFileToTargetDir）。
//
// 响应结构对齐主仓 internal/mytos/container/client_file.go ListFiles
// （CloudFileEntry：file/flag/length/name）。

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"sort"
	"time"
)

// dirListTimeout 目录列表是轻请求，短超时即可（失败走 JS 静态候选兜底）。
const dirListTimeout = 8 * time.Second

// dirListClient 目录列表专用 client（独立于上传/安装长超时链路）。
var dirListClient = &http.Client{Timeout: dirListTimeout}

// staticUploadDirs 静态候选集：手机常用目录（动态列表拉取失败时的兜底，
// 也始终作为「手输示例」展示）。动态列表出现后按字母序合并去重。
var staticUploadDirs = []string{
	"/sdcard/Download",
	"/sdcard/Pictures",
	"/sdcard/Movies",
	"/sdcard/Music",
	"/sdcard/DCIM",
	"/sdcard/Documents",
	"/sdcard",
}

// listDeviceEntries 列任意设备目录条目，匹配文件名（flag=false 才算命中）。
// 命中返回 (true, nil)；目录列出但无该文件返回 (false, nil)；通道失败返回 error。
func (a *App) listDeviceEntries(dir, name string) (bool, error) {
	host := a.DeviceHost()
	if host == "" || a.ApiPort <= 0 {
		return false, fmt.Errorf("设备地址未配置")
	}
	targetURL := fmt.Sprintf("http://%s:%d/files?list=%s", host, a.ApiPort, url.QueryEscape(dir))
	ctx, cancel := context.WithTimeout(context.Background(), dirListTimeout)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, targetURL, nil)
	if err != nil {
		return false, err
	}
	resp, err := dirListClient.Do(req)
	if err != nil {
		return false, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return false, fmt.Errorf("HTTP %d", resp.StatusCode)
	}
	body, err := io.ReadAll(io.LimitReader(resp.Body, 256*1024))
	if err != nil {
		return false, err
	}
	var result struct {
		Code  int `json:"code"`
		Files []struct {
			File string `json:"file"`
			Flag bool   `json:"flag"` // true=文件夹
			Name string `json:"name"`
		} `json:"files"`
	}
	if json.Unmarshal(body, &result) != nil || (result.Code != 0 && result.Code != 200) {
		return false, fmt.Errorf("响应异常 (%d bytes)", len(body))
	}
	for _, f := range result.Files {
		if !f.Flag && f.Name == name {
			return true, nil
		}
	}
	return false, nil
}

// listDeviceDirs 拉取设备 /sdcard 一级目录列表（仅文件夹）。
// 任何错误返回 nil —— 调用方照常推送空列表，JS 侧回落静态候选。
func (a *App) listDeviceDirs() []string {
	host := a.DeviceHost()
	if host == "" || a.ApiPort <= 0 {
		return nil
	}
	targetURL := fmt.Sprintf("http://%s:%d/files?list=%s", host, a.ApiPort, url.QueryEscape("/sdcard"))
	ctx, cancel := context.WithTimeout(context.Background(), dirListTimeout)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, targetURL, nil)
	if err != nil {
		return nil
	}
	resp, err := dirListClient.Do(req)
	if err != nil {
		logf("[uploaddir] list /sdcard failed: %v\n", err)
		return nil
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		logf("[uploaddir] list /sdcard status=%d\n", resp.StatusCode)
		return nil
	}
	body, err := io.ReadAll(io.LimitReader(resp.Body, 256*1024))
	if err != nil {
		return nil
	}
	var result struct {
		Code  int `json:"code"`
		Files []struct {
			File string `json:"file"`
			Flag bool   `json:"flag"` // true=文件夹
			Name string `json:"name"`
		} `json:"files"`
	}
	if json.Unmarshal(body, &result) != nil || (result.Code != 0 && result.Code != 200) {
		logf("[uploaddir] list /sdcard bad response (%d bytes)\n", len(body))
		return nil
	}
	seen := make(map[string]struct{}, len(result.Files))
	dirs := make([]string, 0, len(result.Files))
	for _, f := range result.Files {
		if !f.Flag {
			continue
		}
		p := f.File
		if p == "" {
			p = f.Name
		}
		// 设备端可能返回带尾斜杠/非 / 开头条目：归一化 + 防穿越（对齐 normalizeUploadTargetDir）
		p = normalizeUploadDirPath(p)
		if p == "" || stringsContainsPath(p, "..") {
			continue
		}
		if _, dup := seen[p]; dup {
			continue
		}
		seen[p] = struct{}{}
		dirs = append(dirs, p)
	}
	sort.Strings(dirs)
	return dirs
}

// normalizeUploadDirPath 目录路径归一化：去空白、去尾斜杠、确保 / 开头；非法返回 ""。
func normalizeUploadDirPath(p string) string {
	for len(p) > 0 && (p[len(p)-1] == '/' || p[len(p)-1] == ' ' || p[len(p)-1] == '\t' || p[len(p)-1] == '\r' || p[len(p)-1] == '\n') {
		p = p[:len(p)-1]
	}
	if p == "" || p[0] != '/' {
		return ""
	}
	return p
}

// stringsContainsPath 判断路径里是否含 ".." 路径段（严格按段匹配，避免误伤 "..foo" 目录名）。
func stringsContainsPath(p, seg string) bool {
	for i := 0; i+len(seg) <= len(p); i++ {
		if p[i:i+len(seg)] != seg {
			continue
		}
		beforeOK := i == 0 || p[i-1] == '/'
		after := i + len(seg)
		afterOK := after == len(p) || p[after] == '/'
		if beforeOK && afterOK {
			return true
		}
	}
	return false
}
