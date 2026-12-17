//go:build darwin

package main

import (
	"crypto/sha256"
	_ "embed"
	"io"
	"log"
	"os"
	"path/filepath"
	"sync"
)

//go:embed embedded/go_legacy
var goLegacyBin []byte

var (
	goLegacyOnce  sync.Once
	goLegacyPath  string
	goLegacyReady bool
)

// fileSHA256 流式计算文件 SHA256（不整文件读入内存）。
func fileSHA256(path string) ([sha256.Size]byte, error) {
	f, err := os.Open(path)
	if err != nil {
		return [sha256.Size]byte{}, err
	}
	defer f.Close()
	h := sha256.New()
	if _, err := io.Copy(h, f); err != nil {
		return [sha256.Size]byte{}, err
	}
	var sum [sha256.Size]byte
	copy(sum[:], h.Sum(nil))
	return sum, nil
}

// ExtractGoLegacy 从主程序中提取 go_legacy 到数据目录，返回完整路径
func ExtractGoLegacy() string {
	goLegacyOnce.Do(func() {
		// 优先写到数据目录（~/Library/Application Support/），避免只读位置写入失败
		dir := getDarwinDataDir()
		if dir == "" {
			exe, err := os.Executable()
			if err != nil {
				log.Printf("[go_legacy] 获取可执行文件路径失败: %v", err)
				return
			}
			dir = filepath.Dir(exe)
		}
		target := filepath.Join(dir, "go_legacy")

		log.Printf("[go_legacy] target=%s embeddedSize=%d", target, len(goLegacyBin))

		// 已存在且内容一致则跳过。不能只比较大小，避免新版 player 大小相同但内容不同。
		// 与 embed_go_legacy_windows.go 行为一致（流式 hash，不整文件读入内存）。
		if sum, err := fileSHA256(target); err == nil && sum == sha256.Sum256(goLegacyBin) {
			log.Printf("[go_legacy] 已存在且内容一致，跳过提取: %s", target)
			goLegacyPath = target
			goLegacyReady = true
			return
		}

		if err := os.WriteFile(target, goLegacyBin, 0755); err != nil {
			log.Printf("[go_legacy] 写入失败: %v", err)
			return
		}

		log.Printf("[go_legacy] 提取成功: %s (%d bytes)", target, len(goLegacyBin))
		goLegacyPath = target
		goLegacyReady = true
	})
	return goLegacyPath
}
