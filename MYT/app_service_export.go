package main

// app_service_export.go — 文本导出（系统保存对话框 + 落盘）。
// 从 app_service.go 拆出（行数指标）。

import (
	"fmt"
	"os"
	"strings"
	"time"

	"github.com/wailsapp/wails/v3/pkg/application"
)

// ExportDeviceIPs 弹出系统保存对话框，把设备 IP 列表（每行一个）写入用户选择的 .txt 文件。
// 返回保存的绝对路径；用户取消时返回空串（不视为错误）。
func (s *AppService) ExportDeviceIPs(ips []string) (string, error) {
	if s.app == nil || s.app.Dialog == nil {
		return "", fmt.Errorf("应用未初始化")
	}
	if len(ips) == 0 {
		return "", fmt.Errorf("没有可导出的设备")
	}
	dialog := s.app.Dialog.SaveFileWithOptions(&application.SaveFileDialogOptions{
		Title:    "导出设备 IP 列表",
		Filename: fmt.Sprintf("设备IP列表_%s.txt", time.Now().Format("20060102")),
		Filters:  []application.FileFilter{{DisplayName: "文本文件", Pattern: "*.txt"}},
	})
	path, err := dialog.PromptForSingleSelection()
	if err != nil {
		// 用户取消：Wails 返回 cfd.ErrorCancelled（internal 包不可引用，按文案判定）
		if strings.Contains(strings.ToLower(err.Error()), "cancel") {
			return "", nil
		}
		return "", err
	}
	if path == "" {
		return "", nil
	}
	// CRLF 换行：Windows 记事本对纯 \n 的兼容性差
	content := strings.Join(ips, "\r\n") + "\r\n"
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		return "", fmt.Errorf("写入文件失败: %w", err)
	}
	return path, nil
}
