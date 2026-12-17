package sdkapi

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/moyunteng/myt/internal/v2host"
)

// --- V2 路由派发层 ---
// V2 模式下设备语义由主机承接：容器操作（start/stop/restart/remove/reset/
// create/exec）直连 2375 Docker API（v2host dockerops 实现，注入于 setup，
// 对齐 V2 Web 端 www LG.js 的直连方式），响应归一为 8000 风格 {code:0} 信封
// ——调用方（taskqueue 批量操作 / 前端 deviceFetch / wrapper 各方法）零改动。
//
// 主机级数据面（systeminfo / get_host_ver / get_key_value / install_plugin /
// del_plugin / reboot_host / dc list 查 adb 端口）不经本层：它们由
// services/v2hostsvc 直接走 v2host.Client 的 81 通道（myt_sdk 容器 Web API），
// 见 hostops.go / client.go。81 仅保留 super_sdk 独有数据面。

// v2EnvelopeOk 8000 风格成功信封（mutation 响应：parseMutationResponse /
// parseAPIResponse 均按 code 0 判成功）。
func v2EnvelopeOk(data any) []byte {
	if data == nil {
		return []byte(`{"code":0,"message":"success"}`)
	}
	b, _ := json.Marshal(map[string]any{"code": 0, "message": "success", "data": data})
	return b
}

// v2RequireOps 断言 v2 docker 操作通道已注入（未注入即报错，不静默退化 81）。
func (c *Client) v2RequireOps() (*v2host.Client, error) {
	if c.v2Ops == nil {
		return nil, fmt.Errorf("v2 docker 操作通道未注入（v2Ops）")
	}
	return c.v2Ops, nil
}

// v2PassthroughVpc 反向白名单通道：v2 主机设备端 8000（myt-sdk-go-v2）自带与
// V3 同构的完整 /mytVpc/* 接口（实测 192.0.2.5 全通），不经派发表，把请求改写
// 到 http://{v2HostIP}:8000 原样透传——超时体系（requestContext+httpClient）、
// 响应解析（parseAPIResponse/parseListData 的 {count,list} 包裹）与 V3 完全一致。
// 鉴权：实测 v2 设备 8000 无鉴权（裸 curl 全通），故不带设备密码（setAuth 无
// 密码时不发 Basic 头）；若设备端后续开启鉴权，需在此补 setAuth。
func (c *Client) v2PassthroughVpc(method, path, body string) ([]byte, error) {
	url := fmt.Sprintf("http://%s:%d%s", c.v2HostIP, DevicePort, path)
	req, err := http.NewRequestWithContext(c.requestContext(), method, url, strings.NewReader(body))
	if err != nil {
		return nil, err
	}
	if body != "" || method == http.MethodPost || method == http.MethodPut || method == http.MethodPatch {
		req.Header.Set("Content-Type", "application/json")
	}
	// 无密码时不发 Authorization 头；设备 8000 开启鉴权时自动携带 Basic Auth
	c.setAuth(req)
	resp, err := c.doLogged(req)
	if err != nil {
		return nil, fmt.Errorf("%s %s 失败: %s", method, path, friendlyNetError(err))
	}
	defer resp.Body.Close()
	respBody, err := io.ReadAll(resp.Body)
	if err != nil {
		return nil, fmt.Errorf("%s %s 读取响应失败: %w", method, path, err)
	}
	if resp.StatusCode >= 400 {
		// v2 通道不带设备密码（默认无鉴权，见函数注释）；401 说明设备端开启了
		// 鉴权——给前端可读提示而不是裸 HTTP 401（2026-12 review fix）。
		if resp.StatusCode == http.StatusUnauthorized {
			log.Printf("[v2route] %s %s 返回 401（v2 设备 8000 已开启鉴权，需在 v2route 补 setAuth）",
				method, path)
			return nil, fmt.Errorf("%s 失败: HTTP 401（v2 设备 8000 已开启鉴权，需在 v2route 补 setAuth）", path)
		}
		return nil, httpError(path, resp.StatusCode, respBody)
	}
	return respBody, nil
}

// v2Dispatch v2 模式统一入口：把 8000 风格容器操作请求派发到 2375 直连实现，
// 成功响应归一为 {code:0} 信封。未识别的 8000 路径返回明确错误（该操作暂不
// 支持 V2 模式，避免对 81/2375 产生 404 噪音）。
func (c *Client) v2Dispatch(method, path string, body []byte) ([]byte, error) {
	// 反向白名单：/mytVpc/* 与 /auth/* 直连设备 8000 透传（myt-sdk-go-v2 自带与 V3 同构的 VPC 与认证接口）
	if base, _, _ := strings.Cut(path, "?"); strings.HasPrefix(base, "/mytVpc") || base == "/auth/password" || base == "/auth/close" {
		return c.v2PassthroughVpc(method, path, string(body))
	}
	ops, err := c.v2RequireOps()
	if err != nil {
		return nil, err
	}
	hostIP := c.v2HostIP
	ctx := c.requestContext()

	base, query, _ := strings.Cut(path, "?")
	q := mustParseQuery(query)
	nameOf := func() string {
		var m struct {
			Name string `json:"name"`
		}
		_ = json.Unmarshal(body, &m)
		if m.Name == "" {
			m.Name = q.Get("name")
		}
		return m.Name
	}

	switch {
	case base == "/android/start" && method == "POST":
		name := nameOf()
		if name == "" {
			return nil, fmt.Errorf("缺少容器名")
		}
		if err := ops.StartContainerDirect(ctx, hostIP, name); err != nil {
			return nil, err
		}
		log.Printf("[v2route] 2375 start %s@%s", name, hostIP)
		return v2EnvelopeOk(nil), nil

	case base == "/android/stop" && method == "POST":
		name := nameOf()
		if name == "" {
			return nil, fmt.Errorf("缺少容器名")
		}
		if err := ops.StopContainerDirect(ctx, hostIP, name); err != nil {
			return nil, err
		}
		log.Printf("[v2route] 2375 stop %s@%s", name, hostIP)
		return v2EnvelopeOk(nil), nil

	case base == "/android/restart" && method == "POST":
		name := nameOf()
		if name == "" {
			return nil, fmt.Errorf("缺少容器名")
		}
		if err := ops.RestartContainerDirect(ctx, hostIP, name); err != nil {
			return nil, err
		}
		log.Printf("[v2route] 2375 restart %s@%s", name, hostIP)
		return v2EnvelopeOk(nil), nil

	case base == "/android" && method == "DELETE":
		name := q.Get("name")
		if name == "" {
			return nil, fmt.Errorf("缺少容器名")
		}
		if err := ops.RemoveContainerDirect(ctx, hostIP, name); err != nil {
			return nil, err
		}
		log.Printf("[v2route] 2375 remove %s@%s", name, hostIP)
		return v2EnvelopeOk(nil), nil

	case (base == "/android" || base == "/androidV2") && method == "PUT":
		// 重置容器（恢复出厂）：支持前端显式传 start（true=重置并开机 / false=仅重置不开机）；
		// 未传 start 字段时回落为记忆原状态（wasRunning）。
		var resetReq struct {
			Name  string `json:"name"`
			Start *bool  `json:"start"`
		}
		_ = json.Unmarshal(body, &resetReq)
		name := resetReq.Name
		if name == "" {
			name = q.Get("name")
		}
		if name == "" {
			return nil, fmt.Errorf("缺少容器名")
		}
		var resetErr error
		if resetReq.Start != nil {
			resetErr = ops.ResetContainerDirect(ctx, hostIP, name, *resetReq.Start)
		} else {
			resetErr = ops.ResetContainerDirect(ctx, hostIP, name)
		}
		if resetErr != nil {
			return nil, resetErr
		}
		log.Printf("[v2route] 2375 reset %s@%s start=%v", name, hostIP, resetReq.Start)
		return v2EnvelopeOk(nil), nil

	case (base == "/androidV2" || base == "/android") && method == "POST":
		return c.v2DispatchCreate(ctx, ops, hostIP, body)

	case base == "/android/exec" && method == "POST":
		var req struct {
			Name    string   `json:"name"`
			Command []string `json:"command"`
		}
		if err := json.Unmarshal(body, &req); err != nil || req.Name == "" || len(req.Command) == 0 {
			return nil, fmt.Errorf("exec 参数缺失（name/command）")
		}
		execCtx := ctx
		if _, hasDeadline := execCtx.Deadline(); !hasDeadline && c.httpClient != nil && c.httpClient.Timeout > 0 {
			timeout := c.httpClient.Timeout
			if timeout < 150*time.Second {
				timeout = 150 * time.Second
			}
			var cancel context.CancelFunc
			execCtx, cancel = context.WithTimeout(execCtx, timeout)
			defer cancel()
		}
		// 8000 通道标准形态 {"command":["sd","-c",cmd]}（或单串 [cmd]）：
		// 走 ops.ExecContainer（优先 sd -c 进入安卓 SELinux/env 上下文，缺失 sd 时回退 sh -c）。
		// 其他显式多段 argv 原样透传给 ExecContainerArgv。
		var (
			result *v2host.ExecResult
			err    error
		)
		switch {
		case len(req.Command) == 1:
			result, err = ops.ExecContainer(execCtx, hostIP, req.Name, req.Command[0])
		case len(req.Command) == 3 && req.Command[0] == "sd" && req.Command[1] == "-c":
			result, err = ops.ExecContainer(execCtx, hostIP, req.Name, req.Command[2])
		default:
			result, err = ops.ExecContainerArgv(execCtx, hostIP, req.Name, req.Command)
		}
		if err != nil {
			return nil, err
		}
		log.Printf("[v2route] 2375 exec %s@%s exit=%d outLen=%d", req.Name, hostIP, result.ExitCode, len(result.Output))
		if result.ExitCode != 0 {
			return nil, fmt.Errorf("容器命令执行失败(exitCode=%d): %s", result.ExitCode, result.Output)
		}
		return v2EnvelopeOk(map[string]any{"exitCode": result.ExitCode, "output": result.Output}), nil
	}
	return nil, fmt.Errorf("该操作暂不支持 V2 模式（%s %s）", method, path)
}

// v2DispatchCreate 创建容器云机（POST /androidV2）：参数解析自 8000 风格 body
// （与原 v2RewriteCreate 相同的字段），转为 v2host.CreateContainerRequest 派发。
func (c *Client) v2DispatchCreate(ctx context.Context, ops *v2host.Client, hostIP string, body []byte) ([]byte, error) {
	var req struct {
		Name          string `json:"name"`
		IndexNum      any    `json:"indexNum"`
		ImageURL      string `json:"imageUrl"`
		DNS           string `json:"dns"`
		SandboxSize   string `json:"sandboxSize"`
		DoboxWidth    any    `json:"doboxWidth"`
		DoboxHeight   any    `json:"doboxHeight"`
		DoboxDpi      any    `json:"doboxDpi"`
		Start         bool   `json:"start"`         // 不透传：创建后由前端显式调 /android/start（壳子同款）
		Enforce       bool   `json:"enforce"`       // 严格模式（V2 Web 表单"安全模式"的反向开关）
		MytBridgeName string `json:"mytBridgeName"` // 私有网卡网络名
		MacVlanIP     string `json:"macVlanIp"`     // 独立 IP
		MacVlanGW     string `json:"macVlanGw"`     // macvlan 网关
		MacVlanSubnet string `json:"macVlanSubnet"` // macvlan 子网
	}
	if err := json.Unmarshal(body, &req); err != nil {
		log.Printf("[v2route] 创建参数解析失败: bodyLen=%d body=%.200s err=%v", len(body), string(body), err)
		return nil, fmt.Errorf("创建参数解析失败: %w", err)
	}
	if req.Name == "" {
		log.Printf("[v2route] 创建参数缺失 name: bodyLen=%d body=%.200s", len(body), string(body))
		return nil, fmt.Errorf("创建参数缺失（name 必填）")
	}
	indexNum := anyToInt(req.IndexNum)
	if indexNum <= 0 {
		return nil, fmt.Errorf("创建参数缺失（indexNum 必填）")
	}
	createReq := v2host.CreateContainerRequest{
		Name:          req.Name,
		Index:         indexNum,
		ImageURL:      req.ImageURL,
		BoardType:     c.v2HostType,
		DNS:           req.DNS,
		SandboxSize:   req.SandboxSize,
		Width:         anyToString(req.DoboxWidth),
		Height:        anyToString(req.DoboxHeight),
		DPI:           anyToString(req.DoboxDpi),
		Enforce:       req.Enforce,
		MytBridge:     req.MytBridgeName,
		MacVlanIP:     req.MacVlanIP,
		MacVlanGW:     req.MacVlanGW,
		MacVlanSubnet: req.MacVlanSubnet,
	}
	// 继承客户端超时（如 15 分钟建机超时），避免缺镜像自动拉取走 pullHC（Timeout=0）时永久挂死
	createCtx := ctx
	if _, hasDeadline := createCtx.Deadline(); !hasDeadline {
		timeout := 15 * time.Minute
		if c.httpClient != nil && c.httpClient.Timeout > timeout {
			timeout = c.httpClient.Timeout
		}
		var cancel context.CancelFunc
		createCtx, cancel = context.WithTimeout(createCtx, timeout)
		defer cancel()
	}
	// 独立 IP 模式的 gw/subnet：前端 body 只带 macVlanIp；gw/subnet 从主机
	// macvlan 网络（2375 /networks 的 myt IPAM 配置）回读——与前端「先建
	// macvlan 网络再创建」的流程对齐
	if createReq.MacVlanIP != "" && (createReq.MacVlanGW == "" || createReq.MacVlanSubnet == "") {
		gw, subnet, err := ops.MytNetworkIPAM(createCtx, hostIP)
		if err != nil {
			return nil, fmt.Errorf("获取独立 IP 网络配置失败: %w", err)
		}
		createReq.MacVlanGW, createReq.MacVlanSubnet = gw, subnet
	}
	id, err := ops.CreateContainerDirect(createCtx, hostIP, createReq)
	if err != nil {
		return nil, err
	}
	log.Printf("[v2route] 2375 create %s@%s index=%d id=%s", req.Name, hostIP, indexNum, id)
	return v2EnvelopeOk(map[string]any{"id": id}), nil
}

// anyToString 宽松取字符串：分辨率字段前端可能是 number 或 string（derived.resW
// 是字符串），统一转字符串。
func anyToString(v any) string {
	switch x := v.(type) {
	case float64:
		return fmt.Sprintf("%d", int(x))
	case json.Number:
		return string(x)
	case string:
		return x
	default:
		return ""
	}
}

// anyToInt 宽松取整：前端传值可能是 number（indexNum）也可能是 string，
// 统一转 int，解析失败返回 0。
func anyToInt(v any) int {
	switch x := v.(type) {
	case float64:
		return int(x)
	case json.Number:
		n, _ := x.Int64()
		return int(n)
	case string:
		var n int
		fmt.Sscanf(strings.TrimSpace(x), "%d", &n)
		return n
	default:
		return 0
	}
}

func mustParseQuery(raw string) url.Values {
	v, err := url.ParseQuery(raw)
	if err != nil {
		return url.Values{}
	}
	return v
}
