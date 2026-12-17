package container

import (
	"archive/zip"
	"bytes"
	"github.com/moyunteng/myt/internal/mytos/clientcore"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestCreateApksZipPreservesNameAndStreamsContent(t *testing.T) {
	for _, ext := range []string{".apks", ".xapk"} {
		t.Run(ext, func(t *testing.T) {
			name := "中文分包" + ext
			sourcePath := filepath.Join(t.TempDir(), name)
			content := bytes.Repeat([]byte("apks-stream-content-"), 256*1024)
			if err := os.WriteFile(sourcePath, content, 0600); err != nil {
				t.Fatal(err)
			}

			zipPath, cleanup, err := CreateApksZip(sourcePath)
			if err != nil {
				t.Fatalf("CreateApksZip() error = %v", err)
			}
			archive, err := zip.OpenReader(zipPath)
			if err != nil {
				cleanup()
				t.Fatal(err)
			}
			if len(archive.File) != 1 {
				t.Fatalf("ZIP entries = %d, want 1", len(archive.File))
			}
			entry := archive.File[0]
			if entry.Name != name {
				t.Errorf("ZIP entry = %q, want %q", entry.Name, name)
			}
			if entry.Flags&0x800 == 0 {
				t.Error("中文文件名的 UTF-8 flag 未设置")
			}
			if entry.Method != zip.Store {
				t.Errorf("ZIP method = %d, want Store（流式原样打包）", entry.Method)
			}
			if entry.UncompressedSize64 != uint64(len(content)) {
				t.Errorf("entry size = %d, want %d", entry.UncompressedSize64, len(content))
			}
			r, err := entry.Open()
			if err != nil {
				t.Fatal(err)
			}
			got, err := io.ReadAll(r)
			_ = r.Close()
			_ = archive.Close()
			if err != nil || !bytes.Equal(got, content) {
				t.Fatalf("ZIP content mismatch: readErr=%v", err)
			}

			cleanup()
			if _, err := os.Stat(zipPath); !os.IsNotExist(err) {
				t.Errorf("cleanup 后临时ZIP仍存在: %v", err)
			}
		})
	}
}

func TestCreateApksZipRejectsAPK(t *testing.T) {
	if _, _, err := CreateApksZip("single.apk"); err == nil {
		t.Fatal("CreateApksZip(.apk) 应拒绝，避免改变单 APK 安装路径")
	}
}

func TestInstallApksResponseError(t *testing.T) {
	tests := []struct {
		name       string
		statusCode int
		body       string
		wantErr    string
	}{
		{name: "2xx JSON成功", statusCode: 200, body: `{"code":200}`},
		{name: "2xx code0成功", statusCode: 200, body: `{"code":0}`},
		{name: "2xx 非JSON成功", statusCode: 200, body: "installed"},
		{name: "2xx 空响应成功", statusCode: 204},
		{name: "2xx 业务失败", statusCode: 200, body: `{"code":500,"msg":"split missing"}`, wantErr: "split missing"},
		{name: "HTTP失败不能因code200通过", statusCode: 500, body: `{"code":200,"msg":"bad gateway"}`, wantErr: "HTTP 500"},
		{name: "非JSON失败带设备文本", statusCode: 400, body: "device rejected ZIP", wantErr: "device rejected ZIP"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			err := clientcore.InstallApksResponseError(tt.statusCode, []byte(tt.body))
			if tt.wantErr == "" && err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			if tt.wantErr != "" && (err == nil || !strings.Contains(err.Error(), tt.wantErr)) {
				t.Fatalf("error = %v, want contains %q", err, tt.wantErr)
			}
		})
	}
}
