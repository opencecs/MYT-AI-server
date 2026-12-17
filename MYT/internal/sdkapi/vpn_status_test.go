package sdkapi

import (
	"encoding/json"
	"testing"
)

// 验证设备端实测响应（current 为空串）能正确解析出「无版本号 → 0」
func TestVpnStatusParseEmptyCurrent(t *testing.T) {
	body := []byte(`{"code":0,"message":"OK","data":{"current":"","latest":"4","installed":true,"running":true,"enabled":true}}`)
	resp, err := parseAPIResponse(body)
	if err != nil {
		t.Fatalf("parseAPIResponse: %v", err)
	}
	var s VpnStatus
	if err := json.Unmarshal(resp.Data, &s); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}
	if !s.Installed || !s.Running || !s.Enabled {
		t.Fatalf("bools wrong: %+v", s)
	}
	if s.Current != 0 {
		t.Fatalf("current 应为 0（空串），got %d", s.Current)
	}
	if s.Latest != 4 {
		t.Fatalf("latest 应为 4（字符串\"4\"），got %d", s.Latest)
	}
}
