package file

// file_local.go — FileService 本地文件操作（双栏本地侧），从 sdkapi_service_file.go 拆出。

import (
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"sort"
	"strings"
)

// --- 本地文件操作 ---

// LocalFileEntry 本地文件条目
type LocalFileEntry struct {
	Name    string `json:"name"`    // 文件名
	Path    string `json:"path"`    // 完整路径
	IsDir   bool   `json:"isDir"`   // 是否文件夹
	Size    int64  `json:"size"`    // 文件大小(字节)
	ModTime int64  `json:"modTime"` // 修改时间(Unix秒)
}

// ListLocalDir 列出本地目录下的文件
func (f *FileService) ListLocalDir(dirPath string) ([]LocalFileEntry, error) {
	if dirPath == "" {
		// 默认：用户主目录
		home, err := os.UserHomeDir()
		if err != nil {
			return nil, fmt.Errorf("获取主目录失败: %w", err)
		}
		dirPath = home
	}

	entries, err := os.ReadDir(dirPath)
	if err != nil {
		return nil, fmt.Errorf("读取目录失败: %w", err)
	}

	var files []LocalFileEntry
	for _, entry := range entries {
		info, err := entry.Info()
		if err != nil {
			continue // 跳过无权限等异常
		}
		files = append(files, LocalFileEntry{
			Name:    entry.Name(),
			Path:    filepath.Join(dirPath, entry.Name()),
			IsDir:   entry.IsDir(),
			Size:    info.Size(),
			ModTime: info.ModTime().Unix(),
		})
	}

	// 排序：文件夹在前，文件在后，各自按名称排序
	sort.Slice(files, func(i, j int) bool {
		if files[i].IsDir != files[j].IsDir {
			return files[i].IsDir
		}
		return strings.ToLower(files[i].Name) < strings.ToLower(files[j].Name)
	})
	return files, nil
}

// GetDefaultLocalDir 获取默认本地目录（用户主目录）
func (f *FileService) GetDefaultLocalDir() string {
	home, err := os.UserHomeDir()
	if err != nil {
		if runtime.GOOS == "windows" {
			return "C:\\Users"
		}
		return os.Getenv("HOME")
	}
	return home
}

// --- 辅助方法 ---
