// Package firmware 固件列表查询（doc.opencecs.com 发布接口）。
//
// 数据源：GET https://doc.opencecs.com/api/firmwares?subcategory_id=24&include_disabled=1
// （参数严格按发布侧给定 URL——带 include_disabled=1，不删）。前端直连有 CORS
// 风险，统一经 Go 侧代理查询。
package firmware

import (
	"encoding/json"
	"fmt"
	"io"
	"log"
	"net/http"
	"time"
)

// Firmware 固件条目（与发布接口返回字段一一对应，强类型）。
type Firmware struct {
	ID             int64  `json:"id"`
	DeviceModel    string `json:"device_model"`    // 硬件机型 base，如 "r1q"（仅 24 类目有值）
	AndroidVersion string `json:"android_version"` // 固件版本代："v2" | "v3"（仅 24 类目有值）
	Name           string `json:"name"`
	Version        string `json:"version"`
	Changelog      string `json:"changelog"`
	BuildTime      string `json:"build_time"`
	FileSize       int64  `json:"file_size"` // 字节
	MirrorURL      string `json:"mirror_url"`
	// OriginalFilename 服务器原始文件名（Content-Disposition 同名），本地缓存文件名用
	OriginalFilename string `json:"original_filename"`
	Enabled          bool   `json:"enabled"`
	// SubcategoryID 来源类目——机型代际主要从 name 解析（name 是跨类目都有的
	// 字段），此字段用于区分兜底字段可用性。客户端自造回填字段（接口不返回），
	// json:"-" 不参与解析——接口侧同名字段是 number，string tag 会让 Unmarshal
	// 在回填前就整条失败。
	SubcategoryID string `json:"-"`
}

// apiResponse 发布接口响应壳。
type apiResponse struct {
	Firmwares []Firmware `json:"firmwares"`
}

// firmwareListURL 固件列表请求 URL（严格按发布侧给定，参数不增不减）
const firmwareListURL = "https://doc.opencecs.com/api/firmwares?subcategory_id=24&include_disabled=1"

const fetchTimeout = 15 * time.Second

// httpClient 独立客户端（不走全局 transport 配置，超时自持）。
var httpClient = &http.Client{Timeout: fetchTimeout}

// FetchFirmwares 拉取固件列表。结果不落缓存——列表页每次进入/手动刷新时直查，
// 接口本身轻量。成败均留一行日志（列表空时前端无提示，日志是唯一可观测点）。
func FetchFirmwares() ([]Firmware, error) {
	resp, err := httpClient.Get(firmwareListURL)
	if err != nil {
		log.Printf("[firmware] 固件列表请求失败: %v", err)
		return nil, fmt.Errorf("固件列表请求失败: %w", err)
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		log.Printf("[firmware] 固件列表接口返回状态码: %d", resp.StatusCode)
		return nil, fmt.Errorf("固件列表接口返回状态码: %d", resp.StatusCode)
	}
	body, err := io.ReadAll(resp.Body)
	if err != nil {
		log.Printf("[firmware] 读取固件响应失败: %v", err)
		return nil, fmt.Errorf("读取固件响应失败: %w", err)
	}

	var parsed apiResponse
	if err := json.Unmarshal(body, &parsed); err != nil {
		log.Printf("[firmware] 解析固件响应失败: %v (body 前 200 字节: %.200s)", err, string(body))
		return nil, fmt.Errorf("解析固件响应失败: %w", err)
	}
	// 回填来源类目（接口本身不返回该字段）
	for i := range parsed.Firmwares {
		parsed.Firmwares[i].SubcategoryID = "24"
	}
	if parsed.Firmwares == nil {
		parsed.Firmwares = []Firmware{}
	}
	log.Printf("[firmware] 固件列表获取成功: %d 条", len(parsed.Firmwares))
	return parsed.Firmwares, nil
}
