package firmware

import (
	"archive/zip"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// zipFixture 构造测试用 zip（entries: 文件名 → 内容）
func zipFixture(t *testing.T, entries map[string][]byte) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "fw.zip")
	f, err := os.Create(path)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	zw := zip.NewWriter(f)
	for name, data := range entries {
		w, err := zw.Create(name)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := w.Write(data); err != nil {
			t.Fatal(err)
		}
	}
	if err := zw.Close(); err != nil {
		t.Fatal(err)
	}
	return path
}

var (
	fitPayload = []byte{0xd0, 0x0d, 0xfe, 0xed, 0x00, 0x01, 0x02, 0x03} // FIT 头 + 尾巴
	nonFITImg  = []byte{0x50, 0x4b, 0x03, 0x04, 0x00, 0x01}             // PK 头（zip magic，非 FIT）
	notAnImage = []byte("plain text entry")
	ubootLike  = append([]byte{0xd0, 0x0d, 0xfe, 0xed}, []byte("uboot")...) // FIT 头但名含 uboot
)

// TestExtractFITFromZip 单 FIT（用户保证的常态，实测 208/209 缓存包同构）
func TestExtractFITFromZip(t *testing.T) {
	zipPath := zipFixture(t, map[string][]byte{
		"R1_R1QV3-2026.v0.9.1-boot.img": fitPayload,
	})
	fitPath, err := extractFITFromZip(zipPath, func(int64, int64) {})
	if err != nil {
		t.Fatalf("解包失败: %v", err)
	}
	defer os.Remove(fitPath)
	// 解到独立临时文件，并发互不干扰，且以 .extracted.img 结尾
	if !strings.HasSuffix(fitPath, ".extracted.img") || !strings.Contains(filepath.Base(fitPath), "myt-fw-fw-") {
		t.Errorf("路径不符合独占临时文件命名: %q", fitPath)
	}
	// 第二次并发解包应获得不同临时文件路径（互不截断）
	fitPath2, err := extractFITFromZip(zipPath, func(int64, int64) {})
	if err != nil {
		t.Fatalf("二次解包失败: %v", err)
	}
	defer os.Remove(fitPath2)
	if fitPath == fitPath2 {
		t.Errorf("并发解包应返回不同临时路径，实际均为 %q", fitPath)
	}
	data, err := os.ReadFile(fitPath)
	if err != nil {
		t.Fatalf("读解包产物: %v", err)
	}
	if string(data) != string(fitPayload) {
		t.Errorf("内容不符: got %x", data)
	}
}

// TestExtractFITFromZip_NonFITMagic img 头非 d00dfeed → 明确报错
func TestExtractFITFromZip_NonFITMagic(t *testing.T) {
	zipPath := zipFixture(t, map[string][]byte{"boot.img": nonFITImg})
	_, err := extractFITFromZip(zipPath, func(int64, int64) {})
	if err == nil || !strings.Contains(err.Error(), fitMagicText) {
		t.Errorf("应报 magic 异常, got %v", err)
	}
}

// TestExtractFITFromZip_NoImg 无 .img entry → 报错
func TestExtractFITFromZip_NoImg(t *testing.T) {
	zipPath := zipFixture(t, map[string][]byte{"readme.txt": notAnImage})
	_, err := extractFITFromZip(zipPath, func(int64, int64) {})
	if err == nil || !strings.Contains(err.Error(), "没有 .img") {
		t.Errorf("应报无 .img, got %v", err)
	}
}

// TestExtractFITFromZip_MultiImg 多 .img → 歧义报错（宁可不刷不猜）
func TestExtractFITFromZip_MultiImg(t *testing.T) {
	zipPath := zipFixture(t, map[string][]byte{
		"a.img": fitPayload,
		"b.img": fitPayload,
	})
	_, err := extractFITFromZip(zipPath, func(int64, int64) {})
	if err == nil || !strings.Contains(err.Error(), "多个 .img") {
		t.Errorf("应报多 img 歧义, got %v", err)
	}
}

// TestExtractFITFromZip_Overwrite 覆盖已有 .extracted.img（重复刷写场景）
func TestExtractFITFromZip_Overwrite(t *testing.T) {
	zipPath := zipFixture(t, map[string][]byte{"boot.img": fitPayload})
	for i := 0; i < 2; i++ {
		if _, err := extractFITFromZip(zipPath, func(int64, int64) {}); err != nil {
			t.Fatalf("第 %d 次解包失败: %v", i+1, err)
		}
	}
}

// TestDeviceFirmwarePath 设备端路径拼装（FIT 文件名）
func TestDeviceFirmwarePath(t *testing.T) {
	got := DeviceFirmwarePath(`C:\cache\208_boot.extracted.img`)
	want := deviceFwDir + "/208_boot.extracted.img"
	if got != want {
		t.Errorf("got %q, want %q", got, want)
	}
}

// TestFirmwareGen 版本串尾缀代际解析（跨模式判定用）
func TestFirmwareGen(t *testing.T) {
	cases := []struct{ in, want string }{
		{"QL-r1q-2026.v0.8.8.202608110721-v3", "v3"},
		{"QL-r1q-2026.v0.9.1.202611020224-v2", "v2"},
		{"QL-r1q-2026.v0.8.8", ""}, // 无尾缀
		{"QL-r1q-...-v3-dev", ""},  // 尾缀带非数字
		{"", ""},                   // 空串
	}
	for _, c := range cases {
		if got := firmwareGen(c.in); got != c.want {
			t.Errorf("firmwareGen(%q) = %q, want %q", c.in, got, c.want)
		}
	}
}
