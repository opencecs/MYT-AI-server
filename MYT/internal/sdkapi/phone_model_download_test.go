package sdkapi

import (
	"bytes"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"testing"
)

// newPhoneModelTestClient 构造指向 fake server 的 Client
func newPhoneModelTestClient(t *testing.T, handler http.Handler) (*Client, *httptest.Server) {
	t.Helper()
	srv := httptest.NewServer(handler)
	t.Cleanup(srv.Close)
	u, err := url.Parse(srv.URL)
	if err != nil {
		t.Fatalf("parse server url: %v", err)
	}
	c := NewClient(u.Host)
	c.BaseURL = srv.URL
	return c, srv
}

func TestDownloadPhoneModelBackup_StreamAndOverwrite(t *testing.T) {
	// 2MB 假数据，验证流式写盘与 Content-Length 校验
	payload := bytes.Repeat([]byte("myt-model-backup-"), 2*1024*1024/17)

	var gotName string
	c, _ := newPhoneModelTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/android/backup/modelExport" {
			t.Errorf("unexpected path: %s", r.URL.Path)
			http.NotFound(w, r)
			return
		}
		gotName = r.URL.Query().Get("name")
		w.Header().Set("Content-Type", "application/octet-stream")
		w.Header().Set("Content-Length", fmt.Sprintf("%d", len(payload)))
		// 分块写，模拟流式响应
		for off := 0; off < len(payload); off += 4096 {
			end := off + 4096
			if end > len(payload) {
				end = len(payload)
			}
			if _, err := w.Write(payload[off:end]); err != nil {
				return
			}
		}
	}))

	dir := t.TempDir()
	path, err := c.DownloadPhoneModelBackup("机型 A.zip", dir)
	if err != nil {
		t.Fatalf("DownloadPhoneModelBackup: %v", err)
	}
	if gotName != "机型 A.zip" {
		t.Errorf("query name = %q", gotName)
	}
	want := filepath.Join(dir, "机型 A.zip")
	if path != want {
		t.Errorf("path = %q, want %q", path, want)
	}
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read file: %v", err)
	}
	if !bytes.Equal(data, payload) {
		t.Errorf("content mismatch: got %d bytes, want %d", len(data), len(payload))
	}
	if _, err := os.Stat(path + ".part"); !os.IsNotExist(err) {
		t.Errorf(".part 残留: %v", err)
	}

	// 覆盖规则：同名再下载，直接覆盖旧文件
	if _, err := c.DownloadPhoneModelBackup("机型 A.zip", dir); err != nil {
		t.Fatalf("覆盖下载失败: %v", err)
	}
}

func TestDownloadPhoneModelBackup_AppendZipExt(t *testing.T) {
	payload := []byte("ok")
	c, _ := newPhoneModelTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/octet-stream")
		w.Write(payload)
	}))
	dir := t.TempDir()
	path, err := c.DownloadPhoneModelBackup("xxx_test", dir)
	if err != nil {
		t.Fatalf("DownloadPhoneModelBackup: %v", err)
	}
	want := filepath.Join(dir, "xxx_test.zip")
	if path != want {
		t.Errorf("path = %q, want %q", path, want)
	}
	if _, err := os.Stat(want); err != nil {
		t.Errorf("文件未落盘: %v", err)
	}
}

func TestDownloadPhoneModelBackup_ContentDispositionFilename(t *testing.T) {
	payload := []byte("ok")
	c, _ := newPhoneModelTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/octet-stream")
		w.Header().Set("Content-Disposition", `attachment; filename="model_A.zip"`)
		w.Write(payload)
	}))
	dir := t.TempDir()
	path, err := c.DownloadPhoneModelBackup("xxx_test", dir)
	if err != nil {
		t.Fatalf("DownloadPhoneModelBackup: %v", err)
	}
	want := filepath.Join(dir, "model_A.zip")
	if path != want {
		t.Errorf("path = %q, want %q", path, want)
	}
	if _, err := os.Stat(want); err != nil {
		t.Errorf("文件未落盘: %v", err)
	}
}

func TestDownloadPhoneModelBackup_JSONError(t *testing.T) {
	c, _ := newPhoneModelTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.Write([]byte(`{"code":500,"msg":"备份不存在"}`))
	}))
	_, err := c.DownloadPhoneModelBackup("x", t.TempDir())
	if err == nil {
		t.Fatal("expected error for JSON error response")
	}
}

func TestDownloadPhoneModelBackup_HTTPError(t *testing.T) {
	c, _ := newPhoneModelTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Error(w, "boom", http.StatusInternalServerError)
	}))
	_, err := c.DownloadPhoneModelBackup("x", t.TempDir())
	if err == nil {
		t.Fatal("expected error for HTTP 500")
	}
}

func TestDownloadPhoneModelBackup_PathTraversal(t *testing.T) {
	payload := []byte("ok")
	c, _ := newPhoneModelTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/octet-stream")
		w.Write(payload)
	}))
	dir := t.TempDir()
	path, err := c.DownloadPhoneModelBackup("../evil.zip", dir)
	if err != nil {
		t.Fatalf("DownloadPhoneModelBackup: %v", err)
	}
	if filepath.Dir(path) != dir {
		t.Errorf("路径穿越未被清理: %q", path)
	}
}
