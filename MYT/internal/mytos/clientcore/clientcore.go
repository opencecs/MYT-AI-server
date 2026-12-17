// Package clientcore 模拟器/容器 MYTOS 客户端的公共传输层。
//
// 两端 51 个接口方法有 48 个逐字节相同（仅日志标签/错误文案设备类型词不同），
// 真实差异只有 3 处：InstallApks 响应校验、DisguiseApp V3/V2 两条路径、
// 以及 container 独有的 postForm。本包承载公共的 URL 拼接/鉴权/请求/解析，
// 端点差异由 emulator/container 子包声明（见各子包 client.go 的 variant 配置）。
//
// 差异注入方式：子包定义 variant struct（含日志标签、错误文案设备类型词、
// InstallApks 校验开关），通过 clientcore.Transport 持有——方法实现本体在这里，
// 两端各留薄层组装。
package clientcore

import (
	"encoding/json"
	"fmt"
	"io"
	"log"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/moyunteng/myt/internal/consts"
	"github.com/moyunteng/myt/internal/util"
)

// CloudBaseURL 云端 MYTOS API 基址（public 模式网关透传）。
const CloudBaseURL = consts.CloudMytosAPI

// Transport 客户端传输状态（emulator/container 的 Client 内嵌字段同构部分）。
type Transport struct {
	IP   string
	Port int
	HTTP *http.Client

	// 公网模式
	IsPublic bool
	DeviceID string
	Token    string
	IndexNum int
	Bridge   int

	// Variant 端点差异声明（由子包赋值）。
	Variant Variant
}

// Variant 端点差异：日志标签与错误文案中的设备类型词、InstallApks 响应校验开关。
type Variant struct {
	// Tag 日志标签（"emulator"/"container"）。
	Tag string
	// DevWord 错误文案设备类型词（"模拟器"/"容器"）。
	DevWord string
	// StrictInstallApks true 时 InstallApks 用 installApksResponseError 严格校验
	// （container 行为）；false 为旧宽松行为（unmarshal 失败即成功）。
	StrictInstallApks bool
	// PostForm true 时启用 postForm（container V3 DisguiseApp 需要）。
	PostForm bool
}

// NewTransport 创建传输状态（local 模式）。
func NewTransport(ip string, port int, v Variant) *Transport {
	return &Transport{
		IP:      ip,
		Port:    port,
		Variant: v,
		HTTP:    newHTTPClient(),
	}
}

// NewPublicTransport 创建传输状态（public 模式走网关透传）。
// deviceID 为目标设备 ID；token 为网关 access_token；indexNum 为坑位号；
// bridge 为桥接模式标记（1=桥接，0=非桥接），网关据此路由到正确端口。
func NewPublicTransport(deviceID, token string, indexNum, bridge int, v Variant) *Transport {
	return &Transport{
		IsPublic: true,
		DeviceID: deviceID,
		Token:    token,
		IndexNum: indexNum,
		Bridge:   bridge,
		Variant:  v,
		HTTP:     newHTTPClient(),
	}
}

// newHTTPClient 设备直连/网关共用 HTTP 客户端（禁用 100-continue：部分设备不支持）。
func newHTTPClient() *http.Client {
	return &http.Client{
		Timeout: 15 * time.Second,
		Transport: &http.Transport{
			ExpectContinueTimeout: 0,
		},
	}
}

// BuildURL 按模式拼接请求 URL：
// public 走网关 /v1/devices/{deviceID}/android{path}?index={idx}&bridge={0|1}
// local 走设备 http://{ip}:{port}{path}
func (t *Transport) BuildURL(path string) string {
	if t.IsPublic {
		sep := "?"
		if strings.Contains(path, "?") {
			sep = "&"
		}
		return fmt.Sprintf("%s/v1/devices/%s/android%s%sindex=%d&bridge=%d",
			CloudBaseURL, t.DeviceID, path, sep, t.IndexNum, t.Bridge)
	}
	return fmt.Sprintf("http://%s:%d%s", t.IP, t.Port, path)
}

// SetAuth 按模式设置鉴权（public 加 Bearer）。
func (t *Transport) SetAuth(req *http.Request) {
	if t.IsPublic {
		req.Header.Set("Authorization", "Bearer "+t.Token)
		req.Header.Set("Accept", "*/*")
	}
}

// Get 发送 GET 请求并解析 JSON 响应。
func (t *Transport) Get(path string) (map[string]interface{}, error) {
	rawURL := t.BuildURL(path)
	log.Printf("[%s] GET rawURL=%s", t.Variant.Tag, rawURL)

	req, err := http.NewRequest("GET", rawURL, nil)
	if err != nil {
		return nil, fmt.Errorf("创建请求失败: %w", err)
	}
	t.SetAuth(req)

	resp, err := t.HTTP.Do(req)
	if err != nil {
		return nil, fmt.Errorf("%s请求失败: %s", t.Variant.DevWord, util.FriendlyNetError(err))
	}
	defer resp.Body.Close()

	log.Printf("[%s] GET actual=%s status=%d", t.Variant.Tag, resp.Request.URL.String(), resp.StatusCode)

	body, err := io.ReadAll(resp.Body)
	if err != nil {
		return nil, fmt.Errorf("读取%s响应失败: %w", t.Variant.DevWord, err)
	}
	return parseMap(body, t.Variant.DevWord)
}

// Post 发送 POST 请求（JSON body）并解析 JSON 响应。
func (t *Transport) Post(path string, body io.Reader) (map[string]interface{}, error) {
	rawURL := t.BuildURL(path)
	log.Printf("[%s] POST %s", t.Variant.Tag, rawURL)

	req, err := http.NewRequest("POST", rawURL, body)
	if err != nil {
		return nil, fmt.Errorf("创建请求失败: %w", err)
	}
	req.Header.Set("Content-Type", "application/json")
	t.SetAuth(req)

	resp, err := t.HTTP.Do(req)
	if err != nil {
		return nil, fmt.Errorf("%s请求失败: %s", t.Variant.DevWord, util.FriendlyNetError(err))
	}
	defer resp.Body.Close()

	respBody, err := io.ReadAll(resp.Body)
	if err != nil {
		return nil, fmt.Errorf("读取%s响应失败: %w", t.Variant.DevWord, err)
	}
	return parseMap(respBody, t.Variant.DevWord)
}

// PostForm 发送 POST 表单请求（application/x-www-form-urlencoded）。
// 仅 container 启用（V3 DisguiseApp 的 fakeapps 参数走表单）；emulator 不用。
func (t *Transport) PostForm(path string, form url.Values) (map[string]interface{}, error) {
	rawURL := t.BuildURL(path)
	log.Printf("[%s] POST_FORM %s body=%s", t.Variant.Tag, rawURL, form.Encode())

	req, err := http.NewRequest("POST", rawURL, strings.NewReader(form.Encode()))
	if err != nil {
		return nil, fmt.Errorf("创建请求失败: %w", err)
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	t.SetAuth(req)

	resp, err := t.HTTP.Do(req)
	if err != nil {
		return nil, fmt.Errorf("%s请求失败: %s", t.Variant.DevWord, util.FriendlyNetError(err))
	}
	defer resp.Body.Close()

	respBody, err := io.ReadAll(resp.Body)
	if err != nil {
		return nil, fmt.Errorf("读取%s响应失败: %w", t.Variant.DevWord, err)
	}
	return parseMap(respBody, t.Variant.DevWord)
}

// parseMap 解析 JSON 对象响应（CheckUnsupported 识别固件不支持提示）。
func parseMap(body []byte, devWord string) (map[string]interface{}, error) {
	var result map[string]interface{}
	if err := json.Unmarshal(body, &result); err != nil {
		if hint := util.CheckUnsupported(body); hint != "" {
			return nil, fmt.Errorf("%s", hint)
		}
		return nil, fmt.Errorf("解析%s响应失败: %w, 原始响应: %s", devWord, err, util.TruncateBody(body))
	}
	return result, nil
}

// IsSuccess 判断 map 响应是否成功（code==200）。
func IsSuccess(result map[string]interface{}) bool {
	code, _ := result["code"].(float64)
	return int(code) == 200
}

// ProgressReader 包装 io.Reader，在读取时回调上传进度（两端 InstallApks/Upload 共用）。
type ProgressReader struct {
	R        io.Reader
	Total    int64
	uploaded int64
	lastEmit int64
	OnProg   func(uploaded, total int64)
}

// Read 实现 io.Reader：读取时累计进度。
func (pr *ProgressReader) Read(p []byte) (int, error) {
	n, err := pr.R.Read(p)
	if n > 0 && pr.OnProg != nil {
		pr.uploaded += int64(n)
		threshold := pr.Total / 100
		if threshold < 512*1024 {
			threshold = 512 * 1024
		}
		// 读到 EOF 时终发一次，保证 uploaded==total 的回调可靠到达（调用方据此切换"安装中"阶段）
		if pr.uploaded-pr.lastEmit >= threshold || err == io.EOF {
			pr.lastEmit = pr.uploaded
			pr.OnProg(pr.uploaded, pr.Total)
		}
	}
	return n, err
}

// InstallApksResponseError /installapks 只在 HTTP 2xx 且设备未报告业务错误时成功。
// 2xx 的非 JSON/空响应保留成功兼容；其他响应必须明确报告设备文本，不能静默假成功。
func InstallApksResponseError(statusCode int, respBody []byte) error {
	var result map[string]interface{}
	jsonOK := json.Unmarshal(respBody, &result) == nil
	code, hasCode := result["code"].(float64)
	businessOK := !hasCode || int(code) == 0 || int(code) == 200
	if statusCode >= 200 && statusCode < 300 && (!jsonOK || businessOK) {
		return nil
	}

	message := strings.TrimSpace(string(respBody))
	if message == "" {
		message = http.StatusText(statusCode)
	}
	return fmt.Errorf("安装APK失败 (HTTP %d): %s", statusCode, util.TruncateBody([]byte(message)))
}
