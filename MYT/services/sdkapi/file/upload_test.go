package file

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/moyunteng/myt/internal/config"
)

func TestBatchUploadLocalDirPersistenceAndScan(t *testing.T) {
	root := t.TempDir()
	cm := config.NewManager(root)
	if err := cm.InitDirs(); err != nil {
		t.Fatal(err)
	}
	svc := NewFileService(cm)

	defDir := svc.GetUploadDir()
	if got := svc.GetBatchUploadDir(); got != defDir {
		t.Fatalf("default GetBatchUploadDir = %q, want %q", got, defDir)
	}

	// 扫描默认目录：不存在时自动创建并返回空列表
	entries, err := svc.ScanDirUploadFiles("")
	if err != nil {
		t.Fatalf("ScanDirUploadFiles default failed: %v", err)
	}
	if len(entries) != 0 {
		t.Fatalf("expected 0 entries in fresh default dir, got %d", len(entries))
	}

	// 切换为自定义目录并验证持久化（重建 Manager 后仍能读到）
	customDir := filepath.Join(t.TempDir(), "my_apks")
	if err := os.MkdirAll(filepath.Join(customDir, "subdir"), 0755); err != nil {
		t.Fatal(err)
	}
	for name, body := range map[string]string{
		"b.APK":      "apk-bytes",
		"a.txt":      "hello",
		".hidden":    "skip",
		"~temp.apk":  "skip",
		"draft.TMP":  "skip",
		"c.xapk":     "xapk-bytes",
	} {
		if err := os.WriteFile(filepath.Join(customDir, name), []byte(body), 0644); err != nil {
			t.Fatal(err)
		}
	}

	if err := svc.SetBatchUploadDir(customDir); err != nil {
		t.Fatalf("SetBatchUploadDir failed: %v", err)
	}
	if got := svc.GetBatchUploadDir(); got != filepath.Clean(customDir) {
		t.Fatalf("GetBatchUploadDir = %q, want %q", got, filepath.Clean(customDir))
	}

	// 模拟重启客户端，重新加载 config.json
	cm2 := config.NewManager(root)
	if err := cm2.Load(); err != nil {
		t.Fatalf("Load failed: %v", err)
	}
	svc2 := NewFileService(cm2)
	if got := svc2.GetBatchUploadDir(); got != filepath.Clean(customDir) {
		t.Fatalf("after reload GetBatchUploadDir = %q, want %q", got, filepath.Clean(customDir))
	}

	// 扫描自定义目录：仅返回普通文件（按小写名排序），跳过子目录/隐藏/临时文件
	scanned, err := svc2.ScanDirUploadFiles(customDir)
	if err != nil {
		t.Fatalf("ScanDirUploadFiles custom failed: %v", err)
	}
	if len(scanned) != 3 {
		t.Fatalf("scanned len = %d (%#v), want 3", len(scanned), scanned)
	}
	wantNames := []string{"a.txt", "b.APK", "c.xapk"}
	wantExts := []string{".txt", ".apk", ".xapk"}
	for i, want := range wantNames {
		if scanned[i].Name != want || scanned[i].Ext != wantExts[i] {
			t.Fatalf("scanned[%d] = {%q, %q}, want {%q, %q}", i, scanned[i].Name, scanned[i].Ext, want, wantExts[i])
		}
	}

	// 恢复默认（传默认目录路径或空串均归一为空存储）
	if err := svc2.SetBatchUploadDir(defDir); err != nil {
		t.Fatalf("reset to default dir failed: %v", err)
	}
	if cm2.GetBatchUploadLocalDir() != "" {
		t.Fatalf("stored custom dir = %q, want empty", cm2.GetBatchUploadLocalDir())
	}
	if got := svc2.GetBatchUploadDir(); got != defDir {
		t.Fatalf("after reset GetBatchUploadDir = %q, want %q", got, defDir)
	}
}
