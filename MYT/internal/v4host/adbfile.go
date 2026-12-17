package v4host

// adbfile.go — V4（tobox_player）实例文件传输 REST 客户端。
//
// 云机（tebox-cm-*）容器没有 MYTOS 9082 服务（只有 adb/grpc/cast/audio/control
// 五条端口映射），V3 的 /upload、/files 等文件接口在云机上拨不通（dial refused）。
// 文件传输改走 SDK 既有 adb 通道接口（契约见 tobox_player api_swagger.json）：
//
//	POST /android/file/push    multipart：instance_ids（JSON 数组或重复字段）+
//	                           file + remote_path（可选，默认 /data/local/tmp/）
//	POST /android/apk/install  multipart：instance_ids + file +
//	                           grant_permissions + reinstall（先 push 再 pm install）
//
// 响应统一 {"code":0,"data":{"results":[AdbOpResult]}}，逐实例结果：
//
//	AdbOpResult{instance_id, ok, error, detail}
//	部分失败不影响其他实例；HTTP 层仍按统一信封处理（401/4xx/5xx 走 do 的分类）。

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"mime/multipart"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"
)

// AdbOpResult /android/file/push 与 /android/apk/install 的逐实例结果
//（schema tobox_player.api.instance.v1.AdbOpResult）。
type AdbOpResult struct {
	InstanceID string `json:"instance_id"`
	OK         bool   `json:"ok"`
	// Error 失败原因（ok=true 时无值）
	Error string `json:"error,omitempty"`
	// Detail 命令输出摘要（成功或 pm install 的 stdout/stderr）
	Detail string `json:"detail,omitempty"`
}

// adbOpTimeout adb push/install 的同步超时：接口是「上传整个文件 + adb push」
// 一次性 multipart，大 APK（338MB 量级）在慢网络下可达数分钟，给 15min 余量
//（V3 UploadToCloud 的 HTTP 超时是 7200s，同量级偏保守）。
const adbOpTimeout = 15 * time.Minute

// AdbPush 推送本地文件到实例（POST /android/file/push）。
// instanceIDs：REST 实例 id（不含 backend 前缀；单实例传一个元素）。
// remotePath：云机上的目标目录或完整路径，空串走服务端默认 /data/local/tmp/。
// 返回逐实例结果（单实例时取 [0] 判 ok/error）。
func (c *InstanceClient) AdbPush(ctx context.Context, instanceIDs []string, filePath, remotePath string) ([]AdbOpResult, error) {
	if len(instanceIDs) == 0 {
		return nil, fmt.Errorf("实例 id 列表为空")
	}
	if strings.TrimSpace(filePath) == "" {
		return nil, fmt.Errorf("本地文件路径为空")
	}
	f, err := os.Open(filePath)
	if err != nil {
		return nil, fmt.Errorf("打开文件失败: %w", err)
	}
	defer f.Close()
	stat, err := f.Stat()
	if err != nil {
		return nil, fmt.Errorf("读取文件信息失败: %w", err)
	}
	if stat.IsDir() {
		return nil, fmt.Errorf("%s 是目录，adb push 仅支持文件", filePath)
	}

	fields := map[string]string{
		"instance_ids": mustJSONIDs(instanceIDs),
	}
	if remotePath != "" {
		fields["remote_path"] = remotePath
	}
	body, err := c.postMultipart(ctx, "/android/file/push", filepath.Base(filePath), f, fields, adbOpTimeout)
	if err != nil {
		return nil, err
	}
	return unwrapAdbResults(body, "/android/file/push")
}

// AdbInstall 上传 APK 并安装（POST /android/apk/install）：服务端先 adb push 到
// 实例 /data/local/tmp/ 再 adb shell pm install，完成后清理临时 APK。
// grantPermissions=true 时 pm install 追加 -g（自动授予运行时权限）；
// reinstall=true 时追加 -r（覆盖安装）。
func (c *InstanceClient) AdbInstall(ctx context.Context, instanceIDs []string, filePath string, grantPermissions, reinstall bool) ([]AdbOpResult, error) {
	if len(instanceIDs) == 0 {
		return nil, fmt.Errorf("实例 id 列表为空")
	}
	if strings.TrimSpace(filePath) == "" {
		return nil, fmt.Errorf("本地文件路径为空")
	}
	f, err := os.Open(filePath)
	if err != nil {
		return nil, fmt.Errorf("打开文件失败: %w", err)
	}
	defer f.Close()
	stat, err := f.Stat()
	if err != nil {
		return nil, fmt.Errorf("读取文件信息失败: %w", err)
	}
	if stat.IsDir() {
		return nil, fmt.Errorf("%s 是目录，请选择 APK 文件", filePath)
	}
	if grantPermissions && !reinstall {
		// 与 V3 pm install 链一致：自动授权隐含覆盖安装语义（-g 单独用对已装应用无效），
		// 服务端按布尔拼装参数，这里一并传 -r 保持行为对齐。
		reinstall = true
	}
	fields := map[string]string{
		"instance_ids": mustJSONIDs(instanceIDs),
	}
	if grantPermissions {
		fields["grant_permissions"] = "true"
	}
	if reinstall {
		fields["reinstall"] = "true"
	}
	body, err := c.postMultipart(ctx, "/android/apk/install", filepath.Base(filePath), f, fields, adbOpTimeout)
	if err != nil {
		return nil, err
	}
	return unwrapAdbResults(body, "/android/apk/install")
}

// postMultipart multipart POST 通用实现：file 字段 + 额外表单字段（写完后 Close，
// 否则结尾 boundary 缺失服务端解析失败）。响应处理与 do 同口径（401/4xx/5xx 分类），
// 但 body 走自定义 reader 不能复用 do（do 只收 JSON payload）。
func (c *InstanceClient) postMultipart(ctx context.Context, path, filename string, r io.Reader, fields map[string]string, timeout time.Duration) ([]byte, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	reqCtx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()

	pr, pw := io.Pipe()
	mw := multipart.NewWriter(pw)
	go func() {
		defer pw.Close()
		for k, v := range fields {
			if err := mw.WriteField(k, v); err != nil {
				pw.CloseWithError(err)
				return
			}
		}
		part, err := mw.CreateFormFile("file", filename)
		if err != nil {
			pw.CloseWithError(err)
			return
		}
		if _, err := io.Copy(part, r); err != nil {
			pw.CloseWithError(err)
			return
		}
		pw.CloseWithError(mw.Close())
	}()

	// 取消/超时监听：reqCtx 结束（父取消或 timeout 到期）时关闭写端，令 io.Copy 立刻退出防 goroutine 泄漏
	stopWatch := make(chan struct{})
	defer close(stopWatch)
	go func() {
		select {
		case <-reqCtx.Done():
			_ = pw.CloseWithError(reqCtx.Err())
		case <-stopWatch:
		}
	}()

	req, err := http.NewRequestWithContext(reqCtx, http.MethodPost, c.baseURL+path, pr)
	if err != nil {
		return nil, fmt.Errorf("构造请求失败: %w", err)
	}
	req.SetBasicAuth(c.user, c.password)
	req.Header.Set("Content-Type", mw.FormDataContentType())

	resp, err := c.http.Do(req)
	if err != nil {
		if errors.Is(reqCtx.Err(), context.Canceled) {
			return nil, fmt.Errorf("上传已取消")
		}
		if errors.Is(reqCtx.Err(), context.DeadlineExceeded) {
			return nil, fmt.Errorf("上传超时（超过 %v 未完成）", timeout)
		}
		return nil, fmt.Errorf("%s 失败: %w", path, err)
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(io.LimitReader(resp.Body, maxRespSize))
	if err != nil {
		return nil, fmt.Errorf("读取响应失败: %w", err)
	}
	if resp.StatusCode == http.StatusUnauthorized {
		return nil, fmt.Errorf("%s 认证失败（HTTP 401，检查 Basic Auth 凭据）", path)
	}
	if resp.StatusCode >= 400 {
		if msg := envelopeMessage(body); msg != "" {
			return nil, fmt.Errorf("%s 失败（HTTP %d）: %s", path, resp.StatusCode, msg)
		}
		if snip := strings.TrimSpace(string(body)); snip != "" {
			return nil, fmt.Errorf("%s 失败（HTTP %d）: %s", path, resp.StatusCode, truncateBody(body))
		}
		return nil, fmt.Errorf("%s 失败（HTTP %d）", path, resp.StatusCode)
	}
	return body, nil
}

// mustJSONIDs instance_ids 字段值：JSON 字符串数组（服务端契约：JSON 数组或重复字段）。
func mustJSONIDs(ids []string) string {
	buf, err := json.Marshal(ids)
	if err != nil {
		// []string 序列化不会失败，防御兜底
		return `["` + strings.Join(ids, `","`) + `"]`
	}
	return string(buf)
}

// unwrapAdbResults 解开 {"code":0,"data":{"results":[...]}} 信封并校验逐实例结果。
// 单实例调用结果 ok=false 时归一为 error（调用方按普通错误处理）。
func unwrapAdbResults(body []byte, path string) ([]AdbOpResult, error) {
	data, err := unwrapEnvelope(body)
	if err != nil {
		return nil, err
	}
	var res struct {
		Results []AdbOpResult `json:"results"`
	}
	if len(data) > 0 {
		if err := json.Unmarshal(data, &res); err != nil {
			return nil, fmt.Errorf("%s 响应解析失败: %w", path, err)
		}
	}
	if len(res.Results) == 0 {
		// 服务端对不存在的实例可能返回空 results——按明确失败处理，不静默成功
		log.Printf("[v4] %s 返回空 results（实例不存在或未运行？）body=%s", path, truncateBody(body))
		return nil, fmt.Errorf("%s 未返回实例结果（实例不存在或未运行）", path)
	}
	// 单实例调用：逐实例失败归一为 error（多实例时返回完整列表由调用方分流处理——
	// 当前调用方都只传一个 id，防御多 id 未来接入时误吞失败）
	if len(res.Results) == 1 && !res.Results[0].OK {
		r := res.Results[0]
		msg := r.Error
		if msg == "" {
			msg = r.Detail
		}
		if msg == "" {
			msg = "未知错误"
		}
		return nil, fmt.Errorf("%s: %s", path, msg)
	}
	return res.Results, nil
}
