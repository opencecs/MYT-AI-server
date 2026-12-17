package container

// client.go — 容器 MYTOS 客户端薄层：传输组装 + 差异方法。
// 公共方法本体在 internal/mytos/clientcore（两端 51 接口方法中 50 个相同），
// 本包保留真实差异：DisguiseApp 走 V3 路径（POST fakeapps 表单优先，fallback
// GET data）+ InstallApks 严格响应校验（variant 开关，两端已统一）。

import (
	"encoding/json"
	"fmt"
	"log"
	"net/url"

	"github.com/moyunteng/myt/internal/mytos/clientcore"
)

// Client 容器安卓实例 HTTP 客户端。
//
// 与模拟器客户端的差异收敛为 variant 配置 + DisguiseApp V3 路径；其余方法
// 由 clientcore.Transport 承载（两端同源，改一处两端生效）。
// 注意：即使 URL 与模拟器相同，参数和返回字段也可能有差异——差异点集中在
// DisguiseApp/RandomizeDeviceInfo 这类走 V3 协议的端点。
type Client struct {
	clientcore.Transport
}

// NewClient 创建容器客户端（local 模式直连设备）
func NewClient(ip string, port int) *Client {
	return &Client{Transport: *clientcore.NewTransport(ip, port, clientcore.Variant{
		Tag:               "container",
		DevWord:           "容器",
		StrictInstallApks: true,
	})}
}

// NewPublicClient 创建容器客户端（public 模式走网关透传）
func NewPublicClient(deviceID, token string, indexNum, bridge int) *Client {
	return &Client{Transport: *clientcore.NewPublicTransport(deviceID, token, indexNum, bridge, clientcore.Variant{
		Tag:               "container",
		DevWord:           "容器",
		StrictInstallApks: true,
	})}
}

// DisguiseApp 伪装应用（V3: POST /modifydev cmd=24, fakeapps=JSON）
// dataJSON 为伪装信息 JSON 数组字符串，V3 使用 fakeapps 参数 + POST 表单方式。
func (c *Client) DisguiseApp(dataJSON string) error {
	if dataJSON == "" {
		dataJSON = "[]"
	}
	var arr []map[string]interface{}
	if err := json.Unmarshal([]byte(dataJSON), &arr); err != nil {
		return fmt.Errorf("伪装应用参数格式错误: %w", err)
	}
	// 补全 action 字段并清理 null 值，避免服务端 String.length() NPE
	for i := range arr {
		if _, ok := arr[i]["action"]; !ok {
			arr[i]["action"] = "append"
		}
		for k, v := range arr[i] {
			if v == nil {
				delete(arr[i], k)
			}
		}
	}
	cleaned, _ := json.Marshal(arr)
	dataJSON = string(cleaned)

	log.Printf("[container] DisguiseApp cmd=24 fakeapps=%s", dataJSON)

	// 优先 POST fakeapps（V3 新接口），失败时 fallback 到 GET data（兼容旧固件）
	form := url.Values{}
	form.Set("cmd", "24")
	form.Set("fakeapps", dataJSON)
	result, err := c.PostForm("/modifydev", form)
	if err == nil && clientcore.IsSuccess(result) {
		return nil
	}

	// POST 失败，尝试 GET data 方式（兼容不支持 fakeapps 的固件）
	log.Printf("[container] DisguiseApp POST failed, falling back to GET data: %v", err)
	encoded := url.QueryEscape(dataJSON)
	path := fmt.Sprintf("/modifydev?cmd=24&data=%s", encoded)
	result2, err2 := c.Get(path)
	if err2 != nil {
		return err2
	}
	if !clientcore.IsSuccess(result2) {
		return fmt.Errorf("伪装应用失败: %v", result2)
	}
	return nil
}
