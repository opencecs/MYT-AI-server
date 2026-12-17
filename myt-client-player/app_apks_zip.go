package main

import (
	"archive/zip"
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
)

// createInstallApksZip 把 APKS/XAPK 原包流式放进 /installapks 要求的外层 ZIP。
// 播放器是独立 module，只使用标准库；调用方负责执行返回的 cleanup。
func createInstallApksZip(fileName string, source io.Reader) (string, func(), error) {
	ext := strings.ToLower(filepath.Ext(fileName))
	if ext != ".apks" && ext != ".xapk" {
		return "", nil, fmt.Errorf("不支持的安装包格式: %s", ext)
	}
	tmp, err := os.CreateTemp("", "myt-player-installapks-*.zip")
	if err != nil {
		return "", nil, fmt.Errorf("创建临时ZIP失败: %w", err)
	}
	zipPath := tmp.Name()
	cleanup := func() { _ = os.Remove(zipPath) }
	fail := func(cause error) (string, func(), error) {
		_ = tmp.Close()
		cleanup()
		return "", nil, cause
	}

	zw := zip.NewWriter(tmp)
	header := &zip.FileHeader{Name: filepath.Base(fileName), Method: zip.Store}
	entry, err := zw.CreateHeader(header) // 非 ASCII 文件名由标准库设置 UTF-8 flag
	if err != nil {
		_ = zw.Close()
		return fail(fmt.Errorf("创建ZIP条目失败: %w", err))
	}
	if _, err = io.Copy(entry, source); err != nil {
		_ = zw.Close()
		return fail(fmt.Errorf("打包安装包失败: %w", err))
	}
	if err = zw.Close(); err != nil {
		return fail(fmt.Errorf("完成ZIP写入失败: %w", err))
	}
	if err = tmp.Close(); err != nil {
		cleanup()
		return "", nil, fmt.Errorf("关闭临时ZIP失败: %w", err)
	}
	return zipPath, cleanup, nil
}

func (a *App) installApksUpload(fileName string, data []byte, onStatus uploadStatus) {
	zipPath, cleanup, err := createInstallApksZip(fileName, bytes.NewReader(data))
	if err != nil {
		onStatus(fileName, "打包ZIP失败", 0, true, err)
		return
	}
	defer cleanup()
	a.installApksZip(fileName, zipPath, onStatus)
}

func (a *App) installApksReaderUpload(fileName, filePath string, size int64, onStatus uploadStatus) {
	source, err := os.Open(filePath)
	if err != nil {
		onStatus(fileName, "读取文件失败", 0, true, err)
		return
	}
	zipPath, cleanup, err := createInstallApksZip(fileName, source)
	_ = source.Close()
	if err != nil {
		onStatus(fileName, "打包ZIP失败", 0, true, err)
		return
	}
	defer cleanup()
	a.installApksZip(fileName, zipPath, onStatus)
}

func (a *App) installApksZip(originalName, zipPath string, onStatus uploadStatus) {
	info, err := os.Stat(zipPath)
	if err != nil {
		onStatus(originalName, "读取ZIP失败", 0, true, err)
		return
	}
	a.postFileMultipart("/installapks", originalName+".zip", zipPath, info.Size(), onStatus, a.installApksDone(originalName, onStatus))
}

// installApksResponseError HTTP 状态与设备业务码统一判定，错误保留设备原文。
func installApksResponseError(statusCode int, respBody []byte) error {
	if statusCode < 200 || statusCode >= 300 {
		return fmt.Errorf("HTTP %d: %s", statusCode, strings.TrimSpace(string(respBody)))
	}
	trimmed := strings.TrimSpace(string(respBody))
	if trimmed == "" {
		return nil
	}
	var result struct {
		Code int    `json:"code"`
		Msg  string `json:"msg"`
	}
	if err := json.Unmarshal(respBody, &result); err != nil {
		return nil // 2xx 非 JSON 保留旧版成功兼容
	}
	if result.Code != 0 && result.Code != 200 {
		if result.Msg == "" {
			result.Msg = trimmed
		}
		return fmt.Errorf("code=%d %s", result.Code, result.Msg)
	}
	return nil
}
