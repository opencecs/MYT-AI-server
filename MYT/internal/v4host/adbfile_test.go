package v4host

// adbfile_test.go — /android/file/push 与 /android/apk/install 客户端测试
//（httptest 注入，同 instance_test.go 风格）。

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// adbServer 收 multipart 请求并回放固定响应（记录字段与文件名）
type adbServer struct {
	srv    *httptest.Server
	path   string
	fields map[string]string
	fname  string
	fbody  string
	authOK bool
	status int
	body   string
}

func newAdbServer(t *testing.T, path, respBody string, status int) *adbServer {
	t.Helper()
	s := &adbServer{path: path, status: status, body: respBody, fields: map[string]string{}}
	s.srv = newHTTPServer(t, func(w http.ResponseWriter, r *http.Request) {
		user, pass, ok := r.BasicAuth()
		s.authOK = ok && user == DefaultUser && pass == DefaultPassword
		if r.URL.Path != s.path {
			t.Errorf("path = %q, want %q", r.URL.Path, s.path)
			w.WriteHeader(404)
			return
		}
		if err := r.ParseMultipartForm(1 << 20); err != nil {
			t.Errorf("ParseMultipartForm: %v", err)
			w.WriteHeader(400)
			return
		}
		for k, v := range r.MultipartForm.Value {
			if len(v) > 0 {
				s.fields[k] = v[0]
			}
		}
		if len(r.MultipartForm.File["file"]) > 0 {
			fh := r.MultipartForm.File["file"][0]
			s.fname = fh.Filename
			f, _ := fh.Open()
			raw, _ := io.ReadAll(f)
			_ = f.Close()
			s.fbody = string(raw)
		}
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(s.status)
		_, _ = w.Write([]byte(s.body))
	})
	return s
}

func TestAdbPushOK(t *testing.T) {
	const resp = `{"code":0,"message":"ok","data":{"results":[{"instance_id":"cm-1","ok":true,"detail":"pushed"}]}}`
	srv := newAdbServer(t, "/android/file/push", resp, 200)
	c := NewInstanceClient(srv.srv.URL, "", "")

	tmp := t.TempDir()
	file := filepath.Join(tmp, "hello.txt")
	if err := os.WriteFile(file, []byte("hello v4"), 0644); err != nil {
		t.Fatal(err)
	}

	results, err := c.AdbPush(context.Background(), []string{"cm-1"}, file, "/sdcard/upload")
	if err != nil {
		t.Fatalf("AdbPush: %v", err)
	}
	if len(results) != 1 || !results[0].OK || results[0].Detail != "pushed" {
		t.Fatalf("results = %+v", results)
	}
	if !srv.authOK {
		t.Error("Basic Auth 未带或凭据不符")
	}
	if srv.fields["instance_ids"] != `["cm-1"]` {
		t.Errorf("instance_ids = %q", srv.fields["instance_ids"])
	}
	if srv.fields["remote_path"] != "/sdcard/upload" {
		t.Errorf("remote_path = %q", srv.fields["remote_path"])
	}
	if srv.fname != "hello.txt" || srv.fbody != "hello v4" {
		t.Errorf("file = %q body=%q", srv.fname, srv.fbody)
	}
}

func TestAdbPushEmptyRemotePathOmitted(t *testing.T) {
	srv2 := newAdbServer(t, "/android/file/push", `{"code":0,"data":{"results":[{"instance_id":"cm-1","ok":true}]}}`, 200)
	c := NewInstanceClient(srv2.srv.URL, "", "")
	tmp := t.TempDir()
	file := filepath.Join(tmp, "a.bin")
	_ = os.WriteFile(file, []byte("x"), 0644)
	if _, err := c.AdbPush(context.Background(), []string{"cm-1"}, file, ""); err != nil {
		t.Fatalf("AdbPush: %v", err)
	}
	if _, ok := srv2.fields["remote_path"]; ok {
		t.Errorf("remote_path 不应发送，got %q", srv2.fields["remote_path"])
	}
}

func TestAdbPushPartialFailure(t *testing.T) {
	srv := newAdbServer(t, "/android/file/push", `{"code":0,"data":{"results":[{"instance_id":"cm-1","ok":true},{"instance_id":"cm-2","ok":false,"error":"device offline"}]}}`, 200)
	c := NewInstanceClient(srv.srv.URL, "", "")
	tmp := t.TempDir()
	file := filepath.Join(tmp, "a.bin")
	_ = os.WriteFile(file, []byte("x"), 0644)
	results, err := c.AdbPush(context.Background(), []string{"cm-1", "cm-2"}, file, "")
	if err != nil {
		t.Fatalf("部分失败不应整体报错: %v", err)
	}
	if len(results) != 2 || results[1].OK || results[1].Error != "device offline" {
		t.Fatalf("results = %+v", results)
	}
}

func TestAdbPushResultFailureAsError(t *testing.T) {
	srv := newAdbServer(t, "/android/file/push", `{"code":0,"data":{"results":[{"instance_id":"cm-1","ok":false,"error":"no such directory"}]}}`, 200)
	c := NewInstanceClient(srv.srv.URL, "", "")
	tmp := t.TempDir()
	file := filepath.Join(tmp, "a.bin")
	_ = os.WriteFile(file, []byte("x"), 0644)
	_, err := c.AdbPush(context.Background(), []string{"cm-1"}, file, "")
	if err == nil || !strings.Contains(err.Error(), "no such directory") {
		t.Fatalf("want 逐实例失败归一为 error, got %v", err)
	}
}

func TestAdbInstallResultFailureAsError(t *testing.T) {
	srv := newAdbServer(t, "/android/apk/install", `{"code":0,"data":{"results":[{"instance_id":"cm-1","ok":false,"detail":"Failure [INSTALL_PARSE_FAILED_NO_CERTIFICATES]"}]}}`, 200)
	c := NewInstanceClient(srv.srv.URL, "", "")
	tmp := t.TempDir()
	apk := filepath.Join(tmp, "app.apk")
	_ = os.WriteFile(apk, []byte("apk"), 0644)
	_, err := c.AdbInstall(context.Background(), []string{"cm-1"}, apk, false, true)
	if err == nil || !strings.Contains(err.Error(), "INSTALL_PARSE_FAILED") {
		t.Fatalf("want 安装失败透出, got %v", err)
	}
}

func TestAdbPushEmptyResults(t *testing.T) {
	srv := newAdbServer(t, "/android/file/push", `{"code":0,"data":{"results":[]}}`, 200)
	c := NewInstanceClient(srv.srv.URL, "", "")
	tmp := t.TempDir()
	file := filepath.Join(tmp, "a.bin")
	_ = os.WriteFile(file, []byte("x"), 0644)
	if _, err := c.AdbPush(context.Background(), []string{"cm-x"}, file, ""); err == nil {
		t.Fatal("空 results 应报错（实例不存在）而非静默成功")
	}
}

func TestAdbPushHTTPErrorWithMessage(t *testing.T) {
	srv := newAdbServer(t, "/android/file/push", `{"code":400,"message":"instance not running"}`, 400)
	c := NewInstanceClient(srv.srv.URL, "", "")
	tmp := t.TempDir()
	file := filepath.Join(tmp, "a.bin")
	_ = os.WriteFile(file, []byte("x"), 0644)
	_, err := c.AdbPush(context.Background(), []string{"cm-1"}, file, "")
	if err == nil || !strings.Contains(err.Error(), "instance not running") {
		t.Fatalf("want message 透出, got %v", err)
	}
}

func TestAdbInstallFlags(t *testing.T) {
	srv := newAdbServer(t, "/android/apk/install", `{"code":0,"data":{"results":[{"instance_id":"cm-1","ok":true,"detail":"Success"}]}}`, 200)
	c := NewInstanceClient(srv.srv.URL, "", "")
	tmp := t.TempDir()
	apk := filepath.Join(tmp, "app.apk")
	_ = os.WriteFile(apk, []byte("apk"), 0644)
	results, err := c.AdbInstall(context.Background(), []string{"cm-1"}, apk, true, false)
	if err != nil {
		t.Fatalf("AdbInstall: %v", err)
	}
	if !results[0].OK {
		t.Fatalf("results = %+v", results)
	}
	if srv.fields["grant_permissions"] != "true" {
		t.Errorf("grant_permissions = %q", srv.fields["grant_permissions"])
	}
	// grant_permissions 隐含 reinstall（对齐 V3 pm install -r -t -g 语义）
	if srv.fields["reinstall"] != "true" {
		t.Errorf("reinstall = %q, want true（-g 隐含 -r）", srv.fields["reinstall"])
	}
}

func TestAdbPushDirRejected(t *testing.T) {
	c := NewInstanceClient("127.0.0.1:9000", "", "")
	if _, err := c.AdbPush(context.Background(), []string{"cm-1"}, t.TempDir(), ""); err == nil {
		t.Fatal("目录应被拒绝")
	}
}

// newHTTPServer httptest 包装（与 v4Server 无关的轻量版）
func newHTTPServer(t *testing.T, h http.HandlerFunc) *httptest.Server {
	t.Helper()
	s := httptest.NewServer(h)
	t.Cleanup(s.Close)
	return s
}

// 防御性确认 multipart 边界字段顺序无关（instance_ids 先于 file 也能解析）
func TestAdbPushMultipartFieldOrder(t *testing.T) {
	var gotIDs string
	var gotFile string
	srv := newHTTPServer(t, func(w http.ResponseWriter, r *http.Request) {
		_ = r.ParseMultipartForm(1 << 20)
		gotIDs = r.FormValue("instance_ids")
		f, _, _ := r.FormFile("file")
		if f != nil {
			raw, _ := io.ReadAll(f)
			gotFile = string(raw)
			_ = f.Close()
		}
		w.Write([]byte(`{"code":0,"data":{"results":[{"instance_id":"cm-1","ok":true}]}}`))
	})
	c := NewInstanceClient(srv.URL, "", "")
	tmp := t.TempDir()
	file := filepath.Join(tmp, "z.bin")
	_ = os.WriteFile(file, []byte("payload"), 0644)
	if _, err := c.AdbPush(context.Background(), []string{"cm-1"}, file, ""); err != nil {
		t.Fatalf("AdbPush: %v", err)
	}
	if gotIDs != `["cm-1"]` || gotFile != "payload" {
		t.Errorf("ids=%q file=%q", gotIDs, gotFile)
	}
}
