// Package firmware 固件刷写后的模式确认轮询（原 services/mirrorimg/
// firmware_flash_verify.go 搬入，固件刷写任务队列化后由 taskqueue handler 调用）。
//
// 跨模式刷写后的模式确认：刷写接口返回成功后设备会重启（停容器→清理 /mmc→重启，
// 耗时可能数分钟），轮询设备版本串尾缀直到变为 targetMode 才算「模式已切换生效」。
// 同模式刷写（crossMode=false）不轮询，直接终态。相比旧实现的改动：加 ctx 参数
// ——旧版 time.Sleep 轮询不响应取消（取消后空跑满 5 分钟），ctx 取消立即退出。
package firmware

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"strings"
	"time"

	"github.com/moyunteng/myt/internal/maintenance"
)

const (
	flashVerifyInterval = 5 * time.Second // 轮询间隔
	flashVerifyTimeout  = 5 * time.Minute // 上限（设备重启耗时）
)

// PollNewMode 轮询确认设备固件代际切到 targetMode；确认成功返回 true。
// 每轮独立 SSH 执行 get_host_ver（版本串尾缀 -vN），失败按「未确认」继续等下一轮
// （设备重启中 SSH 不可达是常态）。总超时 5 分钟；ctx 取消立即返回 false。
func PollNewMode(ctx context.Context, deviceIP, targetMode string) bool {
	deadline := time.Now().Add(flashVerifyTimeout)
	for {
		if gen := ProbeFirmwareGen(deviceIP); gen == targetMode {
			return true
		}
		if time.Now().After(deadline) {
			return false
		}
		select {
		case <-ctx.Done():
			return false
		case <-time.After(flashVerifyInterval):
		}
	}
}

// probeHTTPTimeout 单次 HTTP 探测超时（与 v2host.GetHostFirmwareVersion 的
// hostVerTimeout=3s 同口径）。
const probeHTTPTimeout = 3 * time.Second

// ProbeFirmwareGen 单次探测设备固件代际，三级通道任一命中即返回：
//  1. 81 HTTP：GET http://{ip}:81/get_host_ver/{ip} → 信封 msg 字段（完整
//     固件串，v2 主机 get_host_ver 是 81 HTTP 而非 SSH 命令，此为主通道）；
//  2. 8000 降级：GET http://{ip}:8000/info → data.firmwareVersion。该串无
//     -vN 尾缀（代际标记需主机自身信息才能补齐），仅在已带尾缀时参与匹配，
//     无尾缀串跳过不做比对；
//  3. SSH get_host_ver 兜底（v3 环境可能可用）。
//
// 设备重启中 HTTP/SSH 均会连接失败——各通道失败返回空串，调用方按「未确认」
// 继续等下一轮。解析口径参照 v2host.GetHostFirmwareVersion（不 import 该包
// ——其 Client 依赖注入分层不同）。
func ProbeFirmwareGen(deviceIP string) string {
	if v := probe81HostVer(deviceIP); v != "" {
		if g := FirmwareGen(v); g != "" {
			return g
		}
	}
	if v := probeSDKInfo(deviceIP); v != "" {
		if g := FirmwareGen(v); g != "" {
			return g
		}
		// 8000 /info 通常无 -vN 尾缀，绝不能短路跳过下方 SSH get_host_ver 兜底
	}
	out, err := maintenance.SSHExecWithTimeout(deviceIP, "get_host_ver 2>/dev/null", 5*time.Second)
	if err != nil {
		return ""
	}
	return FirmwareGen(strings.TrimSpace(strings.SplitN(out, "\n", 2)[0]))
}

// probe81HostVer 81 通道：GET http://{ip}:81/get_host_ver/{ip}，成功取 msg
// 字段（完整固件版本串）。code 200/0 视为成功；任何失败返回空串不报错。
func probe81HostVer(ip string) string {
	body, ok := httpGetBody("http://"+ip+":81/get_host_ver/"+ip, probeHTTPTimeout)
	if !ok {
		return ""
	}
	var r struct {
		Code int    `json:"code"`
		Msg  string `json:"msg"`
	}
	if err := json.Unmarshal(body, &r); err != nil {
		return ""
	}
	if (r.Code != 200 && r.Code != 0) || r.Msg == "" {
		return ""
	}
	return r.Msg
}

// probeSDKInfo 8000 降级通道：GET http://{ip}:8000/info，取 data.firmwareVersion。
// 该串通常无 -vN 尾缀（FirmwareGen 解析为空串，调用方跳过本轮），已带尾缀时
// 可直接参与代际匹配。任何失败返回空串不报错。
func probeSDKInfo(ip string) string {
	body, ok := httpGetBody("http://"+ip+":8000/info", probeHTTPTimeout)
	if !ok {
		return ""
	}
	var r struct {
		Code int `json:"code"`
		Data struct {
			FirmwareVersion string `json:"firmwareVersion"`
		} `json:"data"`
	}
	if err := json.Unmarshal(body, &r); err != nil {
		return ""
	}
	if r.Code != 0 || r.Data.FirmwareVersion == "" {
		return ""
	}
	return r.Data.FirmwareVersion
}

// httpGetBody 共用 GET：限制响应体 4KB，非 200/读失败返回 false。
func httpGetBody(url string, timeout time.Duration) ([]byte, bool) {
	ctx, cancel := context.WithTimeout(context.Background(), timeout)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return nil, false
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return nil, false
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, false
	}
	body, err := io.ReadAll(io.LimitReader(resp.Body, 4096))
	if err != nil {
		return nil, false
	}
	return body, true
}
