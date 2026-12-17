package emulator

// client.go — 模拟器 MYTOS 客户端薄层：传输组装 + 差异方法。
// 公共方法本体在 internal/mytos/clientcore（两端 51 接口方法中 50 个相同），
// 本包保留真实差异：DisguiseApp 走 V2 路径（GET data + 202 重试），与 container
// 的 V3 表单优先路径不同。

import (
	"fmt"
	"log"
	"net/url"
	"time"

	"github.com/moyunteng/myt/internal/mytos/clientcore"
)

// Client 模拟器安卓实例 HTTP 客户端。
//
// 与容器客户端的差异收敛为 variant 配置 + DisguiseApp V2 路径；其余方法
// 由 clientcore.Transport 承载（两端同源，改一处两端生效）。
type Client struct {
	clientcore.Transport
}

// NewClient 创建模拟器客户端（local 模式直连设备）
func NewClient(ip string, port int) *Client {
	return &Client{Transport: *clientcore.NewTransport(ip, port, clientcore.Variant{
		Tag:               "emulator",
		DevWord:           "模拟器",
		StrictInstallApks: false,
	})}
}

// NewPublicClient 创建模拟器客户端（public 模式走网关透传）
// deviceID 为目标设备 ID；token 为网关 access_token；indexNum 为坑位号；
// bridge 为桥接模式标记（1=桥接，0=非桥接），网关据此路由到正确端口。
func NewPublicClient(deviceID, token string, indexNum, bridge int) *Client {
	return &Client{Transport: *clientcore.NewPublicTransport(deviceID, token, indexNum, bridge, clientcore.Variant{
		Tag:               "emulator",
		DevWord:           "模拟器",
		StrictInstallApks: false,
	})}
}

// DisguiseApp 伪装应用（/modifydev?cmd=24&data=encoded）
// dataJSON 为伪装信息 JSON 数组字符串。V2 设备偶发返回 202，重试最多 3 次。
func (c *Client) DisguiseApp(dataJSON string) error {
	encoded := url.QueryEscape(dataJSON)
	path := fmt.Sprintf("/modifydev?cmd=24&data=%s", encoded)
	log.Printf("[emulator] DisguiseApp raw=%s encoded=%s", dataJSON, encoded)
	var lastErr error
	for i := 0; i < 3; i++ {
		result, err := c.Get(path)
		if err != nil {
			return err
		}
		if clientcore.IsSuccess(result) {
			return nil
		}
		lastErr = fmt.Errorf("伪装应用失败: %v", result)
		if i < 2 {
			time.Sleep(500 * time.Millisecond)
		}
	}
	return lastErr
}
