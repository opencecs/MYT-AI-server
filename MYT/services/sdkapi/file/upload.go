package file

import (
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"github.com/moyunteng/myt/internal/util"
)

// UploadFileEntry 上传目录中的文件条目
type UploadFileEntry struct {
	Name    string `json:"name"`    // 文件名
	Path    string `json:"path"`    // 完整路径
	Size    int64  `json:"size"`    // 文件大小(字节)
	ModTime int64  `json:"modTime"` // 修改时间(Unix秒)
	Ext     string `json:"ext"`     // 扩展名(小写, 含.)
}

// GetUploadDir 获取默认批量上传专用目录路径
func (f *FileService) GetUploadDir() string {
	if f.cm == nil {
		return ""
	}
	return f.cm.UploadDir()
}

// GetBatchUploadDir 获取批量上传当前使用的本地目录（优先返回用户记忆目录，未设置时返回默认上传目录）
func (f *FileService) GetBatchUploadDir() string {
	if f.cm == nil {
		return ""
	}
	if custom := strings.TrimSpace(f.cm.GetBatchUploadLocalDir()); custom != "" {
		return custom
	}
	return f.cm.UploadDir()
}

// SetBatchUploadDir 保存批量上传本地目录到配置；传空串或等于默认目录时恢复默认。
func (f *FileService) SetBatchUploadDir(dir string) error {
	if f.cm == nil {
		return fmt.Errorf("配置管理器未初始化")
	}
	cleaned := strings.TrimSpace(dir)
	if cleaned != "" {
		cleaned = filepath.Clean(cleaned)
		if def := filepath.Clean(f.cm.UploadDir()); strings.EqualFold(cleaned, def) {
			cleaned = ""
		}
	}
	return f.cm.SetBatchUploadLocalDir(cleaned)
}

// OpenUploadDir 在系统文件管理器中打开默认上传目录
func (f *FileService) OpenUploadDir() error {
	return f.OpenLocalDir("")
}

// OpenLocalDir 在系统文件管理器中打开指定本地目录（空串时打开默认上传目录，不存在则自动创建）
func (f *FileService) OpenLocalDir(dir string) error {
	target := strings.TrimSpace(dir)
	defaultDir := f.GetUploadDir()
	isDefault := false
	if target == "" {
		target = defaultDir
		isDefault = true
	} else if defaultDir != "" && strings.EqualFold(filepath.Clean(target), filepath.Clean(defaultDir)) {
		isDefault = true
	}
	if target == "" {
		return fmt.Errorf("目录路径为空")
	}
	if isDefault {
		if err := os.MkdirAll(target, 0755); err != nil {
			return fmt.Errorf("创建上传目录失败: %w", err)
		}
	} else {
		info, err := os.Stat(target)
		if err != nil {
			return fmt.Errorf("目录不存在或无法访问: %w", err)
		}
		if !info.IsDir() {
			return fmt.Errorf("路径不是文件夹: %s", target)
		}
	}
	return util.OpenDirectory(target)
}

// ScanUploadFiles 扫描默认上传目录中的文件（跳过子目录、隐藏文件和临时文件）
func (f *FileService) ScanUploadFiles() ([]UploadFileEntry, error) {
	return f.ScanDirUploadFiles("")
}

// ScanDirUploadFiles 扫描指定本地目录中的文件（跳过子目录、隐藏文件和临时文件）。
// dir 为空或等于默认上传目录时，不存在会自动创建。
func (f *FileService) ScanDirUploadFiles(dir string) ([]UploadFileEntry, error) {
	target := strings.TrimSpace(dir)
	defaultDir := f.GetUploadDir()
	isDefault := false
	if target == "" {
		target = defaultDir
		isDefault = true
	} else if defaultDir != "" && strings.EqualFold(filepath.Clean(target), filepath.Clean(defaultDir)) {
		isDefault = true
	}
	if target == "" {
		return nil, fmt.Errorf("上传目录未配置")
	}
	if isDefault {
		if err := os.MkdirAll(target, 0755); err != nil {
			return nil, fmt.Errorf("创建上传目录失败: %w", err)
		}
	}

	var files []UploadFileEntry
	entries, err := os.ReadDir(target)
	if err != nil {
		return nil, fmt.Errorf("扫描目录失败: %w", err)
	}

	for _, entry := range entries {
		if entry.IsDir() {
			continue
		}
		name := entry.Name()
		if strings.HasPrefix(name, ".") || strings.HasPrefix(name, "~") || strings.HasSuffix(strings.ToLower(name), ".tmp") {
			continue
		}
		info, err := entry.Info()
		if err != nil {
			continue
		}
		files = append(files, UploadFileEntry{
			Name:    name,
			Path:    filepath.Join(target, name),
			Size:    info.Size(),
			ModTime: info.ModTime().Unix(),
			Ext:     strings.ToLower(filepath.Ext(name)),
		})
	}

	sort.Slice(files, func(i, j int) bool {
		return strings.ToLower(files[i].Name) < strings.ToLower(files[j].Name)
	})
	return files, nil
}

// BuildUploadEntries 将文件路径列表转为 UploadFileEntry 列表（stat 真实文件，跳过目录和不存在项）。
// 供原生文件选择对话框和窗口拖拽 drop handler 复用，消除多处重复的 stat 逻辑。
func (f *FileService) BuildUploadEntries(paths []string) []UploadFileEntry {
	entries := make([]UploadFileEntry, 0, len(paths))
	for _, p := range paths {
		info, err := os.Stat(p)
		if err != nil || info.IsDir() {
			continue
		}
		name := filepath.Base(p)
		entries = append(entries, UploadFileEntry{
			Name:    name,
			Path:    p,
			Size:    info.Size(),
			ModTime: info.ModTime().Unix(),
			Ext:     strings.ToLower(filepath.Ext(name)),
		})
	}
	return entries
}
