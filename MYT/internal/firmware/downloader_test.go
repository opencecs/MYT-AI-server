package firmware

import (
	"crypto/rand"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
	"time"
)

// TestDownloadFirmware httptest 全流程：下载/秒回/取消/size 校验失败。
func TestDownloadFirmware(t *testing.T) {
	payload := make([]byte, 128*1024)
	_, _ = rand.Read(payload)

	// 记录请求头：验证空 Referer（CDN hotlink 修复点）
	var gotReferer string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotReferer = r.Referer()
		_, _ = w.Write(payload)
	}))
	defer srv.Close()

	fwDir := t.TempDir()
	fw := &Firmware{
		ID:               999,
		SubcategoryID:    "14",
		Name:             "test fw",
		FileSize:         int64(len(payload)),
		MirrorURL:        srv.URL + "/fw.zip",
		OriginalFilename: "fw_v3.zip",
	}

	// 1) 正常下载 + 进度回调 + 落位
	var lastDone, lastTotal int64
	path, err := DownloadFirmware(fwDir, fw, func(done, total int64) { lastDone, lastTotal = done, total }, nil)
	if err != nil {
		t.Fatalf("下载失败: %v", err)
	}
	if path != filepath.Join(fwDir, "14", "999_fw_v3.zip") {
		t.Errorf("路径错误: %s", path)
	}
	if st, err := os.Stat(path); err != nil || st.Size() != int64(len(payload)) {
		t.Errorf("文件大小错误: %v", err)
	}
	if lastDone != int64(len(payload)) || lastTotal != int64(len(payload)) {
		t.Errorf("最终进度回调错误: done=%d total=%d", lastDone, lastTotal)
	}
	if gotReferer != "" {
		t.Errorf("Referer 应为空（CDN hotlink 规避）, got %q", gotReferer)
	}

	// 2) 秒回：已缓存直接返回（不再发请求）
	requestCount := 0
	srv2 := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requestCount++
		_, _ = w.Write(payload)
	}))
	defer srv2.Close()
	fw2 := *fw
	fw2.MirrorURL = srv2.URL + "/fw.zip"
	path2, err := DownloadFirmware(fwDir, &fw2, func(int64, int64) {}, nil)
	if err != nil || path2 != path {
		t.Errorf("秒回失败: path=%s err=%v", path2, err)
	}
	if requestCount != 0 {
		t.Errorf("已缓存不应发请求, 发了 %d 次", requestCount)
	}

	// 3) size 不一致（服务器内容与声明不符）→ 报错且不留临时文件
	srv3 := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write(payload[:1024])
	}))
	defer srv3.Close()
	fw3 := *fw
	fw3.ID = 998
	fw3.MirrorURL = srv3.URL + "/fw.zip"
	_, err = DownloadFirmware(fwDir, &fw3, func(int64, int64) {}, nil)
	if err == nil {
		t.Errorf("size 不一致应报错")
	}
	if _, err := os.Stat(filepath.Join(fwDir, "14", "999_fw_v3.zip.downloading")); !os.IsNotExist(err) {
		t.Errorf("失败后应清理临时文件")
	}

	// 4) 取消：cancelCh 关闭 → 「下载已取消」
	slowSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		time.Sleep(5 * time.Second)
		_, _ = w.Write(payload)
	}))
	defer slowSrv.Close()
	fw4 := *fw
	fw4.ID = 997
	fw4.MirrorURL = slowSrv.URL + "/fw.zip"
	cancelCh := make(chan struct{})
	go func() {
		time.Sleep(100 * time.Millisecond)
		close(cancelCh)
	}()
	_, err = DownloadFirmware(fwDir, &fw4, func(int64, int64) {}, cancelCh)
	if err == nil || err.Error() != "下载已取消" {
		t.Errorf("取消应返回「下载已取消」, got %v", err)
	}
}
