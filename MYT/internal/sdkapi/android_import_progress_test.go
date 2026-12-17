package sdkapi

import (
	"archive/tar"
	"compress/gzip"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestSSEResultFlexibleProgress(t *testing.T) {
	cases := []struct {
		name string
		raw  string
		want int
	}{
		{"int", `{"stage":"restore","progress":42,"msg":"ok"}`, 42},
		{"float", `{"stage":"restore","progress":37.6,"msg":"ok"}`, 38},
		{"string", `{"stage":"upload","progress":"65","current":"1024","total":"2048"}`, 65},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			var ev SSEResult
			if err := json.Unmarshal([]byte(tc.raw), &ev); err != nil {
				t.Fatalf("unmarshal failed: %v", err)
			}
			if ev.Progress != tc.want {
				t.Fatalf("got progress=%d, want %d", ev.Progress, tc.want)
			}
		})
	}
}

func makeTestBackupTarGz(t *testing.T, vLabel string, payloadBytes int) string {
	t.Helper()
	p := filepath.Join(t.TempDir(), "backup.tar.gz")
	f, err := os.Create(p)
	if err != nil {
		t.Fatalf("create temp archive: %v", err)
	}
	gw := gzip.NewWriter(f)
	tw := tar.NewWriter(gw)

	meta := fmt.Sprintf(`{"config":{"Labels":{"v":%q}}}`, vLabel)
	if err := tw.WriteHeader(&tar.Header{Name: "myt.json", Mode: 0644, Size: int64(len(meta))}); err != nil {
		t.Fatal(err)
	}
	if _, err := tw.Write([]byte(meta)); err != nil {
		t.Fatal(err)
	}
	if payloadBytes > 0 {
		blob := []byte(strings.Repeat("a", payloadBytes))
		if err := tw.WriteHeader(&tar.Header{Name: "data.bin", Mode: 0644, Size: int64(len(blob))}); err != nil {
			t.Fatal(err)
		}
		if _, err := tw.Write(blob); err != nil {
			t.Fatal(err)
		}
	}
	if err := tw.Close(); err != nil {
		t.Fatal(err)
	}
	if err := gw.Close(); err != nil {
		t.Fatal(err)
	}
	if err := f.Close(); err != nil {
		t.Fatal(err)
	}
	return p
}

func TestImportAndroidFromFileEmitsMonotonicProgress(t *testing.T) {
	archivePath := makeTestBackupTarGz(t, "3", 256*1024)

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.Copy(io.Discard, r.Body)
		w.Header().Set("Content-Type", "text/event-stream")
		flusher, _ := w.(http.Flusher)
		events := []string{
			`{"stage":"verify","progress":3.5,"msg":"校验中"}`,
			`{"stage":"extract","progress":15.2,"msg":"解压中"}`,
			`{"stage":"restore","progress":60,"msg":"还原中"}`,
			`{"stage":"start","progress":95,"msg":"启动中"}`,
			`{"stage":"complete","progress":100,"name":"imported_box"}`,
		}
		for _, e := range events {
			_, _ = fmt.Fprintf(w, "data: %s\n\n", e)
			if flusher != nil {
				flusher.Flush()
			}
		}
	}))
	defer srv.Close()

	c := &Client{BaseURL: srv.URL}
	var stages []string
	var pcts []int
	var sawUploadBytes bool
	name, err := c.ImportAndroidFromFileWithType(archivePath, "orig", "", 1, true, false, false, "auto", func(ev SSEResult) {
		stages = append(stages, ev.Stage)
		pcts = append(pcts, ev.Progress)
		if ev.Stage == "upload" && ev.Total > 0 && ev.Current > 0 {
			sawUploadBytes = true
		}
	})
	if err != nil {
		t.Fatalf("ImportAndroidFromFileWithType failed: %v", err)
	}
	if name != "imported_box" {
		t.Fatalf("got name=%q, want imported_box", name)
	}
	if !sawUploadBytes {
		t.Fatalf("expected upload progress event with Current>0 and Total>0; stages=%v pcts=%v", stages, pcts)
	}
	if len(pcts) < 4 {
		t.Fatalf("expected multiple progress events, got %v", pcts)
	}
	// 验证单调不回退且中间有真实中间百分比（非 0 直接跳完成）
	hasMid := false
	for i := 1; i < len(pcts); i++ {
		if pcts[i] < pcts[i-1] {
			t.Fatalf("progress went backwards: %v (stages=%v)", pcts, stages)
		}
		if pcts[i] > 10 && pcts[i] < 99 {
			hasMid = true
		}
	}
	if !hasMid {
		t.Fatalf("expected intermediate progress values between 10 and 99, got %v", pcts)
	}
}

func TestImportAndroidFromFileCompatSyncJSON(t *testing.T) {
	archivePath := makeTestBackupTarGz(t, "2", 64*1024)

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.Copy(io.Discard, r.Body)
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"code":0,"message":"ok","data":{"name":"v2_legacy_box"}}`))
	}))
	defer srv.Close()

	c := &Client{BaseURL: srv.URL}
	var gotEvents int
	name, err := c.ImportAndroidFromFileWithType(archivePath, "orig", "", 2, false, false, false, "V2", func(ev SSEResult) {
		gotEvents++
	})
	if err != nil {
		t.Fatalf("sync JSON import failed: %v", err)
	}
	if name != "v2_legacy_box" {
		t.Fatalf("got name=%q, want v2_legacy_box", name)
	}
	if gotEvents == 0 {
		t.Fatalf("expected progress events even for legacy sync JSON device")
	}
}

func TestImportAndroidWithTypeEmitsProgressWithFloatSSE(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		events := []string{
			`{"stage":"extract","progress":22.4,"msg":"解压"}`,
			`{"stage":"restore","progress":68.7,"msg":"还原"}`,
			`{"stage":"complete","progress":100,"name":"restored_dev"}`,
		}
		for _, e := range events {
			_, _ = fmt.Fprintf(w, "data: %s\n\n", e)
		}
	}))
	defer srv.Close()

	c := &Client{BaseURL: srv.URL}
	var pcts []int
	name, err := c.ImportAndroidWithType("backup.tar.gz", 1, "", true, false, "", func(ev SSEResult) {
		pcts = append(pcts, ev.Progress)
	})
	if err != nil {
		t.Fatalf("ImportAndroidWithType failed: %v", err)
	}
	if name != "restored_dev" {
		t.Fatalf("got name=%q, want restored_dev", name)
	}
	// 应包含初始 prepare(5) + extract(22) + restore(69) + complete(100)
	if len(pcts) < 3 {
		t.Fatalf("expected >=3 progress events, got %v", pcts)
	}
	for i := 1; i < len(pcts); i++ {
		if pcts[i] < pcts[i-1] {
			t.Fatalf("progress went backwards: %v", pcts)
		}
	}
}
