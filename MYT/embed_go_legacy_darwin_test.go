//go:build darwin

package main

import (
	"crypto/sha256"
	"os"
	"path/filepath"
	"testing"
)

// TestFileSHA256EqualSizeDifferentContent 验证 ExtractGoLegacy 的跳过判定语义：
// 大小相同但内容不同的文件 hash 必须不同（即会重新提取，而不是像旧逻辑那样按大小跳过）。
func TestFileSHA256EqualSizeDifferentContent(t *testing.T) {
	dir := t.TempDir()

	// 同为 16 字节、内容不同的两个文件
	a := []byte("AAAAAAAAAAAAAAAA")
	b := []byte("AAAAAAAAAAAAAAAB")
	if len(a) != len(b) {
		t.Fatalf("前置失败：两个用例长度不同")
	}
	pathA := filepath.Join(dir, "a")
	pathB := filepath.Join(dir, "b")
	if err := os.WriteFile(pathA, a, 0644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(pathB, b, 0644); err != nil {
		t.Fatal(err)
	}

	sumA, err := fileSHA256(pathA)
	if err != nil {
		t.Fatalf("fileSHA256(a): %v", err)
	}
	sumB, err := fileSHA256(pathB)
	if err != nil {
		t.Fatalf("fileSHA256(b): %v", err)
	}

	// 等大不同内容 → hash 不同 → ExtractGoLegacy 不会跳过，会重新提取
	if sumA == sumB {
		t.Errorf("等大不同内容的文件 hash 不应相同")
	}

	// 与嵌入内容比较语义：sumA == sha256.Sum256(a) 时才跳过
	if sumA != sha256.Sum256(a) {
		t.Errorf("fileSHA256 结果与标准库 sha256 不一致")
	}

	// 相同内容 → hash 相同 → 跳过提取
	sumA2, err := fileSHA256(pathA)
	if err != nil {
		t.Fatal(err)
	}
	if sumA2 != sumA {
		t.Errorf("同一文件两次 hash 应一致")
	}

	// 文件不存在 → 返回错误 → ExtractGoLegacy 走提取分支
	if _, err := fileSHA256(filepath.Join(dir, "not-exist")); err == nil {
		t.Errorf("不存在的文件应返回错误")
	}
}
