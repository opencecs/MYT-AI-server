package firmware

import (
	"encoding/json"
	"os"
	"testing"
)

// TestUnmarshalCapturedResponses 用 curl 抓取的实测响应验证解析（字段类型对照）。
// 测试文件路径由环境变量注入（CI 无文件时跳过）。
func TestUnmarshalCapturedResponses(t *testing.T) {
	for _, path := range []string{os.Getenv("FW14"), os.Getenv("FW24")} {
		if path == "" {
			continue
		}
		body, err := os.ReadFile(path)
		if err != nil {
			t.Fatalf("读取 %s: %v", path, err)
		}
		var parsed apiResponse
		if err := json.Unmarshal(body, &parsed); err != nil {
			t.Fatalf("解析 %s 失败: %v", path, err)
		}
		t.Logf("解析成功 %s: %d 条", path, len(parsed.Firmwares))
	}
}
