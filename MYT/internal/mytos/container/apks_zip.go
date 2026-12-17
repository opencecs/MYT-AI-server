package container

import (
	"archive/zip"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
)

// CreateApksZip 将单个 .apks/.xapk 包进 /installapks 要求的外层 ZIP。
// 返回清理函数；调用方必须在安装结束后执行，批量安装可复用同一个 ZIP。
func CreateApksZip(sourcePath string) (zipPath string, cleanup func(), err error) {
	ext := strings.ToLower(filepath.Ext(sourcePath))
	if ext != ".apks" && ext != ".xapk" {
		return "", nil, fmt.Errorf("不支持的安装包格式: %s", ext)
	}

	source, err := os.Open(sourcePath)
	if err != nil {
		return "", nil, fmt.Errorf("打开安装包失败: %w", err)
	}
	defer source.Close()

	tmp, err := os.CreateTemp("", "myt-installapks-*.zip")
	if err != nil {
		return "", nil, fmt.Errorf("创建临时ZIP失败: %w", err)
	}
	zipPath = tmp.Name()
	removeTemp := func() { _ = os.Remove(zipPath) }
	fail := func(cause error) (string, func(), error) {
		_ = tmp.Close()
		removeTemp()
		return "", nil, cause
	}

	zw := zip.NewWriter(tmp)
	header := &zip.FileHeader{Name: filepath.Base(sourcePath), Method: zip.Store}
	if info, statErr := source.Stat(); statErr == nil {
		header.SetModTime(info.ModTime())
	}
	// Go 会按文件名自动设置 UTF-8 flag，中文名在非 ASCII 时以 UTF-8 写入。
	entry, err := zw.CreateHeader(header)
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
		removeTemp()
		return "", nil, fmt.Errorf("关闭临时ZIP失败: %w", err)
	}
	return zipPath, removeTemp, nil
}
