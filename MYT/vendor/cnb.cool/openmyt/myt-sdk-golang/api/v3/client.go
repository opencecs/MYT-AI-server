package v3

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"time"
)

// Controller 设备 V3 控制器
type Controller struct {
	IP        string
	port      int          // 设备 API 端口（默认 8000，可经 WithPort 调整，映射端口场景用）
	username  string       // Basic Auth 用户名
	password  string       // Basic Auth 密码
	client    *http.Client // 常规请求（300s 超时，可经 WithTimeout/WithHTTPClient 调整）
	sseClient *http.Client // SSE 流式请求（无超时，拉取大镜像用）
}

// New 创建设备 V3 控制器
func New(ip string, opts ...Option) DeviceV3 {
	c := &Controller{
		IP:        ip,
		port:      8000,
		client:    &http.Client{Timeout: 300 * time.Second},
		sseClient: &http.Client{}, // 无超时，SSE 流持续时间取决于镜像大小
	}
	for _, opt := range opts {
		opt(c)
	}
	return c
}

// Option 控制器选项
type Option func(*Controller)

// WithAuth 设置 Basic Auth 认证
func WithAuth(username, password string) Option {
	return func(c *Controller) {
		c.username = username
		c.password = password
	}
}

// WithTimeout 设置常规请求的总超时（默认 300s），传 0 或负值忽略。
// 注意：不作用于 sseClient（拉镜像无总超时，按流持续）。
func WithTimeout(d time.Duration) Option {
	return func(c *Controller) {
		if d > 0 {
			c.client.Timeout = d
		}
	}
}

// WithHTTPClient 替换常规请求的 http.Client（SSE 客户端不受影响）。
func WithHTTPClient(hc *http.Client) Option {
	return func(c *Controller) {
		if hc != nil {
			c.client = hc
		}
	}
}

// WithPort 设置设备 API 端口（默认 8000）。映射端口/非默认端口部署时使用。
func WithPort(p int) Option {
	return func(c *Controller) {
		if p > 0 {
			c.port = p
		}
	}
}

// url 拼接请求地址：http://{IP}:{port}{path}。
func (c *Controller) url(path string) string {
	return fmt.Sprintf("http://%s:%d%s", c.IP, c.port, path)
}

// setAuth 设置认证头（Basic Auth）
func (c *Controller) setAuth(req *http.Request) {
	if c.username != "" && c.password != "" {
		auth := c.username + ":" + c.password
		encoded := base64.StdEncoding.EncodeToString([]byte(auth))
		req.Header.Set("Authorization", "Basic "+encoded)
	}
}

// doRequest 发送 HTTP 请求（由 doPost/doGet/doDelete 调用）
func (c *Controller) doRequest(req *http.Request) (*http.Response, error) {
	c.setAuth(req)
	return c.client.Do(req)
}

// doSSERequest 发送 SSE 流式请求（无超时限制，拉取大镜像可能需要很长时间）
func (c *Controller) doSSERequest(req *http.Request) (*http.Response, error) {
	c.setAuth(req)
	return c.sseClient.Do(req)
}

// doPost 发送POST请求并解析响应
func (c *Controller) doPost(ctx context.Context, path string, req interface{}, resCode *int, resMsg *string, resData interface{}) error {
	reqURL := c.url(path)

	jsonData, err := json.Marshal(req)
	if err != nil {
		return fmt.Errorf("failed to marshal request: %v", err)
	}

	httpReq, err := http.NewRequestWithContext(ctx, "POST", reqURL, bytes.NewBuffer(jsonData))
	if err != nil {
		return fmt.Errorf("failed to create request: %v", err)
	}
	httpReq.Header.Set("Content-Type", "application/json")

	httpRes, err := c.doRequest(httpReq)
	if err != nil {
		return fmt.Errorf("failed to send request: %v", err)
	}
	defer httpRes.Body.Close()

	body, err := io.ReadAll(httpRes.Body)
	if err != nil {
		return fmt.Errorf("failed to read response body: %v", err)
	}

	var result struct {
		Code int             `json:"code"`
		Msg  string          `json:"message"`
		Data json.RawMessage `json:"data"`
	}

	if err = json.Unmarshal(body, &result); err != nil {
		return fmt.Errorf("failed to unmarshal response: %v", err)
	}

	if resCode != nil {
		*resCode = result.Code
	}
	if resMsg != nil {
		*resMsg = result.Msg
	}

	if result.Code != 0 {
		return fmt.Errorf("API returned error code: %d, msg: %s", result.Code, result.Msg)
	}

	if resData != nil && len(result.Data) > 0 {
		if err = json.Unmarshal(result.Data, resData); err != nil {
			return fmt.Errorf("failed to unmarshal data: %v", err)
		}
	}

	return nil
}

// doGet 发送GET请求并解析响应
func (c *Controller) doGet(ctx context.Context, path string, query map[string]string, resData interface{}) error {
	reqURL := c.url(path)

	httpReq, err := http.NewRequestWithContext(ctx, "GET", reqURL, nil)
	if err != nil {
		return fmt.Errorf("failed to create request: %v", err)
	}

	if len(query) > 0 {
		q := httpReq.URL.Query()
		for k, v := range query {
			if v != "" {
				q.Add(k, v)
			}
		}
		httpReq.URL.RawQuery = q.Encode()
	}

	httpRes, err := c.doRequest(httpReq)
	if err != nil {
		return fmt.Errorf("failed to send request: %v", err)
	}
	defer httpRes.Body.Close()

	body, err := io.ReadAll(httpRes.Body)
	if err != nil {
		return fmt.Errorf("failed to read response body: %v", err)
	}

	var result struct {
		Code int             `json:"code"`
		Msg  string          `json:"message"`
		Data json.RawMessage `json:"data"`
	}

	if err = json.Unmarshal(body, &result); err != nil {
		return fmt.Errorf("failed to unmarshal response: %v", err)
	}

	if result.Code != 0 {
		return fmt.Errorf("API returned error code: %d, msg: %s", result.Code, result.Msg)
	}

	if resData != nil && len(result.Data) > 0 {
		if err = json.Unmarshal(result.Data, resData); err != nil {
			return fmt.Errorf("failed to unmarshal data: %v", err)
		}
	}

	return nil
}

// doPut 发送PUT请求并解析响应
func (c *Controller) doPut(ctx context.Context, path string, req interface{}, resCode *int, resMsg *string, resData interface{}) error {
	reqURL := c.url(path)

	jsonData, err := json.Marshal(req)
	if err != nil {
		return fmt.Errorf("failed to marshal request: %v", err)
	}

	httpReq, err := http.NewRequestWithContext(ctx, "PUT", reqURL, bytes.NewBuffer(jsonData))
	if err != nil {
		return fmt.Errorf("failed to create request: %v", err)
	}
	httpReq.Header.Set("Content-Type", "application/json")

	httpRes, err := c.doRequest(httpReq)
	if err != nil {
		return fmt.Errorf("failed to send request: %v", err)
	}
	defer httpRes.Body.Close()

	body, err := io.ReadAll(httpRes.Body)
	if err != nil {
		return fmt.Errorf("failed to read response body: %v", err)
	}

	var result struct {
		Code int             `json:"code"`
		Msg  string          `json:"message"`
		Data json.RawMessage `json:"data"`
	}

	if err = json.Unmarshal(body, &result); err != nil {
		return fmt.Errorf("failed to unmarshal response: %v", err)
	}

	if resCode != nil {
		*resCode = result.Code
	}
	if resMsg != nil {
		*resMsg = result.Msg
	}

	if result.Code != 0 {
		return fmt.Errorf("API returned error code: %d, msg: %s", result.Code, result.Msg)
	}

	if resData != nil && len(result.Data) > 0 {
		if err = json.Unmarshal(result.Data, resData); err != nil {
			return fmt.Errorf("failed to unmarshal data: %v", err)
		}
	}

	return nil
}

// doDelete 发送DELETE请求并解析响应
func (c *Controller) doDelete(ctx context.Context, path string, resCode *int, resMsg *string) error {
	reqURL := c.url(path)

	httpReq, err := http.NewRequestWithContext(ctx, "DELETE", reqURL, nil)
	if err != nil {
		return fmt.Errorf("failed to create request: %v", err)
	}

	httpRes, err := c.doRequest(httpReq)
	if err != nil {
		return fmt.Errorf("failed to send request: %v", err)
	}
	defer httpRes.Body.Close()

	body, err := io.ReadAll(httpRes.Body)
	if err != nil {
		return fmt.Errorf("failed to read response body: %v", err)
	}

	var result struct {
		Code int    `json:"code"`
		Msg  string `json:"message"`
	}

	if err = json.Unmarshal(body, &result); err != nil {
		return fmt.Errorf("failed to unmarshal response: %v", err)
	}

	if resCode != nil {
		*resCode = result.Code
	}
	if resMsg != nil {
		*resMsg = result.Msg
	}

	if result.Code != 0 {
		return fmt.Errorf("API returned error code: %d, msg: %s", result.Code, result.Msg)
	}

	return nil
}
