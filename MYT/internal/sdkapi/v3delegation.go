package sdkapi

// v3 委托层（首期仅重启）：local 直连形态下，容器操作转发到共享库
// myt-sdk-golang 的 api/v3 Controller。v2 主机重写（81 端口）与 public
// 线上透传有各自的路由语义，v3 库按 http://{ip}:{port} 直连固定拼接，
// 这两种形态不走委托；v4 在 wrapper 层已短路（8088 独立协议）。
// 后续 Start/Stop 等操作按同一模式追加（callV3 已预留扩展位）。

import (
	"context"
	"net/http"
	"time"

	apiv3 "cnb.cool/openmyt/myt-sdk-golang/api/v3"

	"github.com/moyunteng/myt/internal/util"
)

// AndroidOpTimeout 容器操作超时：设备端 docker restart 同步等待完成，
// 大容器可能耗时几十秒，过短会误报超时而设备端实际仍在执行。
// main 包的 androidOpTimeout 引用此常量保持单一来源。
const AndroidOpTimeout = 60 * time.Second

// v3Eligible 判断当前客户端形态是否可走 v3 委托。
// 错误客户端、v2 模式、public 模式均回退原路径。
func (c *Client) v3Eligible() bool {
	return c.deviceIP != "" && c.v2HostIP == "" && !c.isPublic && c.errorMsg == ""
}

// v3Controller 惰性创建 api/v3 控制器；凭据随 SetPassword 重建。
// 密码为空时 SDK 不发认证头，与原路径 setAuth 的空密码行为一致。
// 加锁：taskqueue 多 worker 会并发触发懒创建。
func (c *Client) v3Controller() apiv3.DeviceV3 {
	c.v3Mu.Lock()
	defer c.v3Mu.Unlock()
	if c.v3 == nil {
		c.v3 = apiv3.New(
			c.deviceIP,
			apiv3.WithAuth(c.Username, c.Password),
			apiv3.WithHTTPClient(&http.Client{Timeout: 300 * time.Second, Transport: deviceRoundTripper}),
		)
	}
	return c.v3
}

// callV3 统一包装 v3 调用：AndroidOpTimeout 期限兜底（v1.12.0 起 SDK
// 遵循 context，纯 ctx 即可，无需 goroutine），调用痕迹日志（Debugf
// 生产构建静默），错误原样透传。
func (c *Client) callV3(name string, fn func(ctx context.Context, dev apiv3.DeviceV3) error) error {
	ctx, cancel := context.WithTimeout(c.requestContext(), AndroidOpTimeout)
	defer cancel()
	start := time.Now()
	err := fn(ctx, c.v3Controller())
	util.Debugf("[api][v3] %s → ok=%v (%s)", name, err == nil, time.Since(start).Round(time.Millisecond))
	return err
}
