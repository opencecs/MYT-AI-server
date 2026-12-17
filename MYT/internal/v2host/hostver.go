package v2host

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"
)

// hostVerTimeout 主机固件版本查询超时：设备信息弹窗/固件页打开时调用，
// 失败不阻塞 UI（用代际标记回退，见 DeviceInfoByIP 调用点）。
const hostVerTimeout = 3 * time.Second

// WithGenSuffix 版本串无 -vN 尾缀时追加代际标记（"QL-...0721" + "v2" →
// "QL-...0721-v2"）。有尾缀原样返回。gen 为空时若已无尾缀，返回空串（没有
// 可信代际就不编造）——调用方保持 dev.Version 现状。
// 用于 8000 /info 的 firmwareVersion（无 -vN 尾缀，见 FirmwareVersionViaSDK）。
func WithGenSuffix(version, gen string) string {
	version = strings.TrimSpace(version)
	if version == "" {
		return ""
	}
	// 已有尾缀（81 主通道串）不追加——复用 firmwareGen 同款判定（末尾 "-vN"）
	if i := strings.LastIndex(version, "-v"); i >= 0 {
		tail := version[i+2:]
		if tail != "" && strings.IndexFunc(tail, func(r rune) bool { return r < '0' || r > '9' }) < 0 {
			return version
		}
	}
	if gen == "" {
		return ""
	}
	return version + "-" + gen
}

// HostGenMarker 提取设备条目里可作代际标记的值：仅认 "v2"/"v3" 这类 UDP 代际
// 短标记（dev.Version 默认 "v2"），避免把 81 查到的真实固件串误当标记追加。
func HostGenMarker(version string) string {
	v := strings.TrimSpace(version)
	if len(v) > 1 && (v[0] == 'v' || v[0] == 'V') && strings.IndexFunc(v[1:], func(r rune) bool { return r < '0' || r > '9' }) < 0 {
		return strings.ToLower(v)
	}
	return ""
}

// FirmwareVersionViaSDK 查询主机固件版本串（8000 降级通道，myt_sdk 容器被清
// 后 81 全部不可达时兜底）：
// GET http://{ip}:8000/info（设备管理 API），响应信封 code/message/data：
// {"code":0,"message":"OK","data":{"status":"ok","currentVersion":"3",...
// "firmwareVersion":"QL-r1q-2026.v0.8.8.202608110721"}}。
// 注意 firmwareVersion 无 -vN 尾缀（81 get_host_ver 是 "QL-...-v2"），代际标记
// 由调用方用 WithGenSuffix 补齐。
// 任何失败返回空串不报错（同 GetHostFirmwareVersion 的静默约定）。
func (c *Client) FirmwareVersionViaSDK(ip string) string {
	ctx, cancel := context.WithTimeout(context.Background(), hostVerTimeout)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet,
		fmt.Sprintf("http://%s:8000/info", ip), nil)
	if err != nil {
		return ""
	}
	// 复用 sdkHC 的 15s 超时体系（总闸是上面的 hostVerTimeout 3s，与 81 同口径）
	resp, err := c.sdkHC.Do(req)
	if err != nil {
		return ""
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return ""
	}
	body, err := io.ReadAll(io.LimitReader(resp.Body, 4096))
	if err != nil {
		return ""
	}
	var r struct {
		Code int    `json:"code"`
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

// GetHostFirmwareVersion 查询主机固件版本串：
// GET http://{ip}:81/get_host_ver/{ip}
// 实测响应形如 {"code":200,"msg":"QL-r1q-2026.v0.8.9.202611020224-v2"}，
// 成功取 msg 字段（完整固件版本串）。
// 任何失败（请求错误/超时/非 2xx/code 异常/msg 为空）返回空串不报错——
// 调用方保持 dev.Version 现状（UDP 回复的代际标记 "v2"，前端归一为未知）。
func (c *Client) GetHostFirmwareVersion(ip string) string {
	ctx, cancel := context.WithTimeout(context.Background(), hostVerTimeout)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet,
		c.sdkBaseURL(ip)+"/get_host_ver/"+ip, nil)
	if err != nil {
		return ""
	}
	resp, err := c.sdkHC.Do(req)
	if err != nil {
		return ""
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(io.LimitReader(resp.Body, 4096))
	if err != nil {
		return ""
	}
	var r struct {
		Code int    `json:"code"`
		Msg  string `json:"msg"`
	}
	if err := json.Unmarshal(body, &r); err != nil {
		return ""
	}
	// code 校验与 81 端口其它接口一致（200/0 视为成功）；msg 为空视为取不到
	if (r.Code != 200 && r.Code != 0) || r.Msg == "" {
		return ""
	}
	return r.Msg
}
