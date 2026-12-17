package main

import (
	"archive/zip"
	"bytes"
	"io"
	"os"
	"strings"
	"testing"
)

func TestCreateInstallApksZip(t *testing.T) {
	content := bytes.Repeat([]byte("player-apks-"), 128*1024)
	zipPath, cleanup, err := createInstallApksZip("中文应用.xapk", bytes.NewReader(content))
	if err != nil {
		t.Fatal(err)
	}
	archive, err := zip.OpenReader(zipPath)
	if err != nil {
		cleanup()
		t.Fatal(err)
	}
	if len(archive.File) != 1 || archive.File[0].Name != "中文应用.xapk" {
		t.Fatalf("ZIP entries = %#v", archive.File)
	}
	entry := archive.File[0]
	if entry.Flags&0x800 == 0 {
		t.Error("中文文件名的 UTF-8 flag 未设置")
	}
	if entry.Method != zip.Store || entry.UncompressedSize64 != uint64(len(content)) {
		t.Errorf("method=%d size=%d, want Store/%d", entry.Method, entry.UncompressedSize64, len(content))
	}
	r, err := entry.Open()
	if err != nil {
		t.Fatal(err)
	}
	got, err := io.ReadAll(r)
	_ = r.Close()
	_ = archive.Close()
	if err != nil || !bytes.Equal(got, content) {
		t.Fatalf("ZIP content mismatch: %v", err)
	}
	cleanup()
	if _, err := os.Stat(zipPath); !os.IsNotExist(err) {
		t.Errorf("cleanup 后临时ZIP仍存在: %v", err)
	}
}

func TestInstallApksResponseError(t *testing.T) {
	tests := []struct {
		name    string
		status  int
		body    string
		wantErr string
	}{
		{name: "2xx无JSON成功", status: 200, body: "installed"},
		{name: "2xx业务成功", status: 200, body: `{"code":200}`},
		{name: "2xx空响应成功", status: 204},
		{name: "2xx业务失败", status: 200, body: `{"code":500,"msg":"invalid split"}`, wantErr: "invalid split"},
		{name: "HTTP失败", status: 500, body: `{"code":200,"msg":"upstream failed"}`, wantErr: "upstream failed"},
		{name: "非JSON失败保留文本", status: 400, body: "device rejected", wantErr: "device rejected"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			err := installApksResponseError(tt.status, []byte(tt.body))
			if tt.wantErr == "" && err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			if tt.wantErr != "" && (err == nil || !strings.Contains(err.Error(), tt.wantErr)) {
				t.Fatalf("error = %v, want contains %q", err, tt.wantErr)
			}
		})
	}
}

func TestUploadAndInstallPathRejectsDir(t *testing.T) {
	dir := t.TempDir()
	app := &App{}
	app.ApiPort = 9082
	app.RTSPURL = "rtsp://127.0.0.1:554/stream"

	var gotDetail string
	var gotDone bool
	var gotErr error
	app.UploadAndInstallPath(dir, func(text, detail string, pct int, done bool, err error) {
		gotDetail = detail
		gotDone = done
		gotErr = err
	})
	if !gotDone || gotErr == nil {
		t.Fatalf("expected done+err for directory, got done=%v err=%v", gotDone, gotErr)
	}
	if !strings.Contains(gotDetail, "文件夹") {
		t.Fatalf("detail = %q, want mention 文件夹", gotDetail)
	}
	// 验证上传互斥锁已释放，不会阻塞后续上传
	if !startUpload() {
		t.Fatal("upload lock not released after rejecting directory")
	}
	endUpload()
}
