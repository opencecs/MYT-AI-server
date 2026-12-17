package sdkapi

import (
	"archive/tar"
	"compress/gzip"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func newTestClientForServer(ts *httptest.Server) *Client {
	c := NewClient("127.0.0.1")
	c.BaseURL = ts.URL
	c.httpClient = ts.Client()
	return c
}

// buildTestBackupTarGz 构造临时 .tar.gz 备份包；mytJSON 为空时不写入 myt.json。
func buildTestBackupTarGz(t *testing.T, name string, mytJSON string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), name)
	f, err := os.Create(path)
	if err != nil {
		t.Fatalf("create archive: %v", err)
	}
	gw := gzip.NewWriter(f)
	tw := tar.NewWriter(gw)

	if mytJSON != "" {
		hdr := &tar.Header{
			Name: "myt.json",
			Mode: 0o644,
			Size: int64(len(mytJSON)),
		}
		if err := tw.WriteHeader(hdr); err != nil {
			t.Fatalf("write tar header: %v", err)
		}
		if _, err := tw.Write([]byte(mytJSON)); err != nil {
			t.Fatalf("write tar body: %v", err)
		}
	}
	// 放一个普通数据文件模拟备份载荷
	payload := []byte("dummy-rootfs-payload")
	if err := tw.WriteHeader(&tar.Header{
		Name: "data/rootfs.bin",
		Mode: 0o644,
		Size: int64(len(payload)),
	}); err != nil {
		t.Fatalf("write payload header: %v", err)
	}
	if _, err := tw.Write(payload); err != nil {
		t.Fatalf("write payload body: %v", err)
	}

	if err := tw.Close(); err != nil {
		t.Fatalf("close tar: %v", err)
	}
	if err := gw.Close(); err != nil {
		t.Fatalf("close gzip: %v", err)
	}
	if err := f.Close(); err != nil {
		t.Fatalf("close file: %v", err)
	}
	return path
}

func TestV2Dispatch_BasicEndpoints(t *testing.T) {
	type captured struct {
		method string
		path   string
		query  string
		body   map[string]any
	}
	var last captured

	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		raw, _ := io.ReadAll(r.Body)
		var m map[string]any
		_ = json.Unmarshal(raw, &m)
		last = captured{
			method: r.Method,
			path:   r.URL.Path,
			query:  r.URL.RawQuery,
			body:   m,
		}
		switch r.URL.Path {
		case "/android/copy", "/androidV2/copy":
			w.Header().Set("Content-Type", "text/event-stream")
			_, _ = io.WriteString(w, "data: {\"status\":\"done\"}\n\n")
		case "/android/change-image", "/androidV2/change-image":
			_, _ = io.WriteString(w, `{"code":0,"data":{"taskId":"t-1","message":"ok"}}`)
		default:
			_, _ = io.WriteString(w, `{"code":0,"msg":"ok"}`)
		}
	}))
	defer ts.Close()

	// 1. ResetAndroid
	c1 := newTestClientForServer(ts)
	if err := c1.ResetAndroid("sim_1", true); err != nil {
		t.Fatalf("V1 ResetAndroid: %v", err)
	}
	if last.method != http.MethodPut || last.path != "/android" {
		t.Fatalf("V1 ResetAndroid got %s %s, want PUT /android", last.method, last.path)
	}

	c2 := newTestClientForServer(ts)
	c2.MarkV2Image()
	if err := c2.ResetAndroid("v2_1", false); err != nil {
		t.Fatalf("V2 ResetAndroid: %v", err)
	}
	if last.method != http.MethodPut || last.path != "/androidV2" {
		t.Fatalf("V2 ResetAndroid got %s %s, want PUT /androidV2", last.method, last.path)
	}

	// 2. MoveAndroid
	if err := c1.MoveAndroid("sim_1", 3); err != nil {
		t.Fatalf("V1 MoveAndroid: %v", err)
	}
	if last.path != "/android/move" {
		t.Fatalf("V1 MoveAndroid path = %s, want /android/move", last.path)
	}
	if err := c2.MoveAndroid("v2_1", 4); err != nil {
		t.Fatalf("V2 MoveAndroid: %v", err)
	}
	if last.path != "/androidV2/move" {
		t.Fatalf("V2 MoveAndroid path = %s, want /androidV2/move", last.path)
	}

	// 3. CopyAndroid
	if err := c1.CopyAndroid("sim_1", 2, 1); err != nil {
		t.Fatalf("V1 CopyAndroid: %v", err)
	}
	if last.path != "/android/copy" {
		t.Fatalf("V1 CopyAndroid path = %s, want /android/copy", last.path)
	}
	if err := c2.CopyAndroid("v2_1", 2, 1); err != nil {
		t.Fatalf("V2 CopyAndroid: %v", err)
	}
	if last.path != "/androidV2/copy" {
		t.Fatalf("V2 CopyAndroid path = %s, want /androidV2/copy", last.path)
	}

	// 4. ChangeImage
	if _, _, err := c1.ChangeImage([]string{"sim_1"}, "img:v3"); err != nil {
		t.Fatalf("V1 ChangeImage: %v", err)
	}
	if last.path != "/android/change-image" {
		t.Fatalf("V1 ChangeImage path = %s, want /android/change-image", last.path)
	}
	if _, _, err := c2.ChangeImage([]string{"v2_1"}, "img:v2"); err != nil {
		t.Fatalf("V2 ChangeImage: %v", err)
	}
	if last.path != "/androidV2/change-image" {
		t.Fatalf("V2 ChangeImage path = %s, want /androidV2/change-image", last.path)
	}
}

func TestV2Dispatch_SwitchImageSchema(t *testing.T) {
	var gotPath string
	var gotBody map[string]any

	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotPath = r.URL.Path
		raw, _ := io.ReadAll(r.Body)
		gotBody = nil
		_ = json.Unmarshal(raw, &gotBody)
		_, _ = io.WriteString(w, `{"code":0,"msg":"ok"}`)
	}))
	defer ts.Close()

	req := SwitchImageRequest{
		Name:          "box_1",
		ImageURL:      "registry/img:tag",
		ModelID:       "m-100",
		DNS:           "8.8.8.8",
		SandboxSize:   "32G",
		DoboxWidth:    "720",
		DoboxHeight:   "1280",
		DoboxDpi:      "320",
		Enforce:       true,
		Mgenable:      "1",
		Gmsenable:     "1",
		RandomFile:    true,
		MytBridgeName: "br0",
		MacVlanIp:     "10.0.0.9",
	}

	// V1：完整透传包括 sandboxSize/modelId/mgenable
	c1 := newTestClientForServer(ts)
	if err := c1.SwitchImage(req); err != nil {
		t.Fatalf("V1 SwitchImage: %v", err)
	}
	if gotPath != "/android/switchImage" {
		t.Fatalf("V1 path = %s, want /android/switchImage", gotPath)
	}
	for _, k := range []string{"modelId", "sandboxSize", "mgenable"} {
		if _, ok := gotBody[k]; !ok {
			t.Errorf("V1 SwitchImage missing expected field %q", k)
		}
	}

	// V2：走 /androidV2/switchImage 且剔除 V1 专属字段（含 sandboxSize）
	c2 := newTestClientForServer(ts)
	c2.MarkV2Image()
	if err := c2.SwitchImage(req); err != nil {
		t.Fatalf("V2 SwitchImage: %v", err)
	}
	if gotPath != "/androidV2/switchImage" {
		t.Fatalf("V2 path = %s, want /androidV2/switchImage", gotPath)
	}
	for _, forbidden := range []string{"sandboxSize", "modelId", "mgenable", "gmsenable", "randomFile"} {
		if _, exists := gotBody[forbidden]; exists {
			t.Errorf("V2 SwitchImage should not send V1-only field %q", forbidden)
		}
	}
	for _, required := range []string{"name", "imageUrl", "dns", "doboxWidth", "doboxHeight", "doboxDpi", "enforce", "mytBridgeName", "macVlanIp"} {
		if _, ok := gotBody[required]; !ok {
			t.Errorf("V2 SwitchImage missing field %q", required)
		}
	}
}

func TestInspectBackupArchiveAndImportDispatch(t *testing.T) {
	v3File := buildTestBackupTarGz(t, "sim_v3.tar.gz", `{"config":{"Labels":{"v":"3"}}}`)
	v2File := buildTestBackupTarGz(t, "container_v2.tar.gz", `{"config":{"Labels":{"v":"2"}}}`)
	v2EmptyLabelFile := buildTestBackupTarGz(t, "container_v2_nolabel.tar.gz", `{"config":{"Labels":{}}}`)
	noMetaFile := buildTestBackupTarGz(t, "legacy_nometa.tar.gz", "")

	corruptFile := filepath.Join(t.TempDir(), "corrupt.tar.gz")
	if err := os.WriteFile(corruptFile, []byte("not-a-valid-gzip-stream"), 0o644); err != nil {
		t.Fatalf("write corrupt file: %v", err)
	}

	// 直接单测 inspectBackupArchive
	if isV2, detected, err := inspectBackupArchive(v3File); err != nil || !detected || isV2 {
		t.Fatalf("v3 archive: got (isV2=%v, detected=%v, err=%v), want (false, true, nil)", isV2, detected, err)
	}
	if isV2, detected, err := inspectBackupArchive(v2File); err != nil || !detected || !isV2 {
		t.Fatalf("v2 archive: got (isV2=%v, detected=%v, err=%v), want (true, true, nil)", isV2, detected, err)
	}
	if isV2, detected, err := inspectBackupArchive(v2EmptyLabelFile); err != nil || !detected || !isV2 {
		t.Fatalf("v2 empty-label archive: got (isV2=%v, detected=%v, err=%v), want (true, true, nil)", isV2, detected, err)
	}
	if isV2, detected, err := inspectBackupArchive(noMetaFile); err != nil || detected || isV2 {
		t.Fatalf("no-meta archive: got (isV2=%v, detected=%v, err=%v), want (false, false, nil)", isV2, detected, err)
	}
	if _, _, err := inspectBackupArchive(corruptFile); err == nil {
		t.Fatalf("corrupt archive: expected error, got nil")
	}

	// 端到端验证 ImportAndroidFromFile 分派路径
	var hitPaths []string
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hitPaths = append(hitPaths, r.URL.Path)
		_, _ = io.Copy(io.Discard, r.Body)
		w.Header().Set("Content-Type", "text/event-stream")
		_, _ = io.WriteString(w, "event: complete\ndata: {\"stage\":\"complete\",\"name\":\"restored\"}\n\n")
	}))
	defer ts.Close()

	// V2 备份包导入新设备（未 MarkV2Image）→ 权威识别走 /androidV2/import
	cUnmarked := newTestClientForServer(ts)
	if _, err := cUnmarked.ImportAndroidFromFile(v2File, "box_v2", "", 0, true, false, false, nil); err != nil {
		t.Fatalf("import v2 archive: %v", err)
	}
	if got := hitPaths[len(hitPaths)-1]; got != "/androidV2/import" {
		t.Fatalf("v2 archive hit %s, want /androidV2/import", got)
	}

	// V3 模拟器备份包即使调用方误标 MarkV2Image → 权威识别走 /android/import
	cMarked := newTestClientForServer(ts)
	cMarked.MarkV2Image()
	if _, err := cMarked.ImportAndroidFromFile(v3File, "box_v3", "", 1, true, false, false, nil); err != nil {
		t.Fatalf("import v3 archive: %v", err)
	}
	if got := hitPaths[len(hitPaths)-1]; got != "/android/import" {
		t.Fatalf("v3 archive hit %s, want /android/import", got)
	}

	// 无 myt.json 时回退 client.isV2Image
	if _, err := cMarked.ImportAndroidFromFile(noMetaFile, "box_legacy", "", 0, true, false, false, nil); err != nil {
		t.Fatalf("import no-meta archive (marked): %v", err)
	}
	if got := hitPaths[len(hitPaths)-1]; got != "/androidV2/import" {
		t.Fatalf("no-meta archive (marked) hit %s, want /androidV2/import", got)
	}

	// 快速预检接口 InspectBackupArchiveType
	if got := InspectBackupArchiveType(v2File); got != "V2" {
		t.Fatalf("InspectBackupArchiveType(v2File) = %q, want V2", got)
	}
	if got := InspectBackupArchiveType(v3File); got != "V3" {
		t.Fatalf("InspectBackupArchiveType(v3File) = %q, want V3", got)
	}
	if got := InspectBackupArchiveType(noMetaFile); got != "" {
		t.Fatalf("InspectBackupArchiveType(noMetaFile) = %q, want empty", got)
	}

	// 显式手动指定优先于自动识别与 MarkV2Image：
	// 1. 无 myt.json 包（未 MarkV2Image）手动指定 "V2" → 强制走 /androidV2/import
	if _, err := cUnmarked.ImportAndroidFromFileWithType(noMetaFile, "box_legacy", "", 0, true, false, false, "V2", nil); err != nil {
		t.Fatalf("import no-meta with explicit V2: %v", err)
	}
	if got := hitPaths[len(hitPaths)-1]; got != "/androidV2/import" {
		t.Fatalf("explicit V2 hit %s, want /androidV2/import", got)
	}
	// 2. V2 包手动指定 "V3" → 强制走 /android/import
	if _, err := cMarked.ImportAndroidFromFileWithType(v2File, "box_v2", "", 1, true, false, false, "V3", nil); err != nil {
		t.Fatalf("import v2 with explicit V3: %v", err)
	}
	if got := hitPaths[len(hitPaths)-1]; got != "/android/import" {
		t.Fatalf("explicit V3 hit %s, want /android/import", got)
	}

	// 损坏 .gz 应在上传前拦截，不发 HTTP 请求
	beforeCount := len(hitPaths)
	if _, err := cUnmarked.ImportAndroidFromFile(corruptFile, "bad", "", 1, true, false, false, nil); err == nil || !strings.Contains(err.Error(), "本地文件损坏") {
		t.Fatalf("corrupt archive expected local verify error, got %v", err)
	}
	if len(hitPaths) != beforeCount {
		t.Fatalf("corrupt archive should not trigger HTTP upload, got %d extra requests", len(hitPaths)-beforeCount)
	}
}

func TestCrossDeviceMove_V2Dispatch(t *testing.T) {
	var srcPaths, dstPaths []string

	srcServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		srcPaths = append(srcPaths, r.Method+" "+r.URL.Path)
		switch r.URL.Path {
		case "/androidV2/export", "/android/export":
			w.Header().Set("Content-Type", "text/event-stream")
			_, _ = io.WriteString(w, "event: complete\ndata: {\"stage\":\"complete\",\"exportName\":\"mv.tar.gz\"}\n\n")
		case "/backup/download":
			_, _ = io.WriteString(w, "stream-archive-bytes")
		default:
			_, _ = io.WriteString(w, `{"code":0,"msg":"ok"}`)
		}
	}))
	defer srcServer.Close()

	dstServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		dstPaths = append(dstPaths, r.Method+" "+r.URL.Path)
		switch r.URL.Path {
		case "/android/image":
			_, _ = io.WriteString(w, `{"code":0,"data":[{"imageUrl":"reg/v2:1"}]}`)
		case "/androidV2/import", "/android/import":
			_, _ = io.Copy(io.Discard, r.Body)
			w.Header().Set("Content-Type", "text/event-stream")
			_, _ = io.WriteString(w, "event: complete\ndata: {\"stage\":\"complete\",\"name\":\"box_v2\"}\n\n")
		default:
			_, _ = io.WriteString(w, `{"code":0,"msg":"ok"}`)
		}
	}))
	defer dstServer.Close()

	srcClient := newTestClientForServer(srcServer)
	dstClient := newTestClientForServer(dstServer)
	srcClient.MarkV2Image()
	dstClient.MarkV2Image()

	if err := CrossDeviceMove(context.Background(), srcClient, dstClient, "box_v2", "reg/v2:1", 2, nil); err != nil {
		t.Fatalf("CrossDeviceMove V2 failed: %v", err)
	}

	assertContains := func(list []string, target, label string) {
		t.Helper()
		for _, item := range list {
			if item == target {
				return
			}
		}
		t.Fatalf("%s missing %q; got %v", label, target, list)
	}
	assertContains(srcPaths, "POST /androidV2/export", "srcPaths")
	assertContains(dstPaths, "POST /androidV2/import", "dstPaths")
}

func TestImportAndroidWithType_DeviceDispatch(t *testing.T) {
	var hits []string
	supportV2Local := true
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits = append(hits, r.URL.Path)
		if r.URL.Path == "/androidV2/importLocal" && !supportV2Local {
			w.WriteHeader(http.StatusNotFound)
			_, _ = io.WriteString(w, "404 page not found")
			return
		}
		w.Header().Set("Content-Type", "text/event-stream")
		_, _ = io.WriteString(w, "data: {\"stage\":\"complete\",\"name\":\"restored\"}\n\n")
	}))
	defer srv.Close()

	c := newTestClientForServer(srv)
	// 1. V2 支持 /androidV2/importLocal 时直达
	if name, err := c.ImportAndroidWithType("b.tar.gz", 1, "", true, false, "V2", nil); err != nil || name != "restored" {
		t.Fatalf("V2 importLocal failed: name=%q err=%v", name, err)
	}
	if hits[len(hits)-1] != "/androidV2/importLocal" {
		t.Fatalf("expected /androidV2/importLocal, got %v", hits)
	}
	// 2. 设备端返回 404 时自动回退 /android/importLocal
	hits = nil
	supportV2Local = false
	if name, err := c.ImportAndroidWithType("b.tar.gz", 1, "", true, false, "V2", nil); err != nil || name != "restored" {
		t.Fatalf("V2 fallback failed: name=%q err=%v", name, err)
	}
	if len(hits) != 2 || hits[0] != "/androidV2/importLocal" || hits[1] != "/android/importLocal" {
		t.Fatalf("expected V2 then fallback V1, got %v", hits)
	}
	// 3. V3 / auto 直接走 /android/importLocal
	hits = nil
	if _, err := c.ImportAndroidWithType("b.tar.gz", 1, "", true, false, "V3", nil); err != nil {
		t.Fatalf("V3 importLocal failed: %v", err)
	}
	if len(hits) != 1 || hits[0] != "/android/importLocal" {
		t.Fatalf("expected single /android/importLocal, got %v", hits)
	}
}
