package v2host

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"path"
	"strings"
	"sync/atomic"
	"time"
)

var toolContainerSeq atomic.Uint64

// dockerops.go — V2 云机容器操作直连 2375 Docker API 的基础原语
// （inspect/exec/nsenter 工具容器/启停/等待）。操作编排见 dockerops_remove.go
// 与 dockerops_create.go。弃用 81 dc_api 中转，对齐 V2 Web 端 www LG.js 的
// 直连调用方式与 super_sdk common/dockerApi.py 的操作语义，无 81 fallback。

// alpineToolImage nsenter 工具容器镜像（super_sdk dockerApi.py _ALPINE /
// LG.js createContainerImage 同款）
const alpineToolImage = "registry.cn-hangzhou.aliyuncs.com/whsyf/dobox:alpine"

// dockerContainerInspect GET /containers/{name}/json 返回的子集
type dockerContainerInspect struct {
	ID    string `json:"Id"`
	Name  string `json:"Name"`
	State struct {
		Status  string `json:"Status"` // running / exited ...
		Running bool   `json:"Running"`
	} `json:"State"`
	Mounts []struct {
		Source      string `json:"Source"`
		Destination string `json:"Destination"`
	} `json:"Mounts"`
	HostConfig struct {
		NetworkMode string `json:"NetworkMode"`
	} `json:"HostConfig"`
	Config struct {
		Labels map[string]string `json:"Labels"`
	} `json:"Config"`
}

// doOpsReq 执行一次 2375 请求（opsHC 150s 超时），返回 body 与状态码。
// expectCode 为期望状态码集合（空 = 仅 <400 判定）。
func (c *Client) doOpsReq(ctx context.Context, method, rawURL string, body []byte, expectCode ...int) ([]byte, int, error) {
	var rd io.Reader
	if body != nil {
		rd = strings.NewReader(string(body))
	}
	req, err := http.NewRequestWithContext(ctx, method, rawURL, rd)
	if err != nil {
		return nil, 0, err
	}
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	resp, err := c.opsHC.Do(req)
	if err != nil {
		return nil, 0, err
	}
	defer resp.Body.Close()
	respBody, err := io.ReadAll(io.LimitReader(resp.Body, 4*1024*1024))
	if err != nil {
		return nil, resp.StatusCode, err
	}
	if len(expectCode) > 0 {
		ok := false
		for _, code := range expectCode {
			if resp.StatusCode == code {
				ok = true
				break
			}
		}
		if !ok {
			return respBody, resp.StatusCode, fmt.Errorf("http %d %s", resp.StatusCode, truncErr(respBody))
		}
	} else if resp.StatusCode >= 400 {
		return respBody, resp.StatusCode, fmt.Errorf("http %d %s", resp.StatusCode, truncErr(respBody))
	}
	return respBody, resp.StatusCode, nil
}

func truncErr(b []byte) string {
	s := strings.TrimSpace(string(b))
	if len(s) > 300 {
		s = s[:300]
	}
	return s
}

// InspectContainer inspect 容器（GET /containers/{name}/json）。
func (c *Client) InspectContainer(ctx context.Context, ip, name string) (*dockerContainerInspect, error) {
	u := fmt.Sprintf("%s/containers/%s/json", c.baseURL(ip), url.PathEscape(name))
	body, _, err := c.doOpsReq(ctx, http.MethodGet, u, nil)
	if err != nil {
		return nil, err
	}
	var ins dockerContainerInspect
	if err := json.Unmarshal(body, &ins); err != nil {
		return nil, fmt.Errorf("解析容器信息失败: %w", err)
	}
	return &ins, nil
}

// ContainerExists 容器是否存在（404 = 不存在，与 dc_api code=2 语义对齐）。
func (c *Client) ContainerExists(ctx context.Context, ip, name string) (bool, error) {
	_, err := c.InspectContainer(ctx, ip, name)
	if err == nil {
		return true, nil
	}
	if strings.Contains(err.Error(), "http 404") {
		return false, nil
	}
	return false, err
}

// StartContainerDirect 启动容器：POST /containers/{name}/start（LG.js start，204 成功）。
func (c *Client) StartContainerDirect(ctx context.Context, ip, name string) error {
	u := fmt.Sprintf("%s/containers/%s/start", c.baseURL(ip), url.PathEscape(name))
	_, _, err := c.doOpsReq(ctx, http.MethodPost, u, nil, http.StatusNoContent, http.StatusNotModified)
	return err
}

// StopContainerDirect 停止容器：POST /containers/{name}/stop?t=10
// （Docker Engine API 使用 t 参数而非 timeout；304 = 已停止）。
func (c *Client) StopContainerDirect(ctx context.Context, ip, name string) error {
	u := fmt.Sprintf("%s/containers/%s/stop?t=10", c.baseURL(ip), url.PathEscape(name))
	_, _, err := c.doOpsReq(ctx, http.MethodPost, u, nil, http.StatusNoContent, http.StatusNotModified)
	return err
}

// RestartContainerDirect 重启容器：POST /containers/{name}/restart（LG.js restart）。
func (c *Client) RestartContainerDirect(ctx context.Context, ip, name string) error {
	u := fmt.Sprintf("%s/containers/%s/restart", c.baseURL(ip), url.PathEscape(name))
	_, _, err := c.doOpsReq(ctx, http.MethodPost, u, nil, http.StatusNoContent)
	return err
}

// WaitContainer 等待容器退出：POST /containers/{name}/wait（LG.js waitForContainer；
// super_sdk SDK_wait_continer 同语义）。
func (c *Client) WaitContainer(ctx context.Context, ip, name string) error {
	u := fmt.Sprintf("%s/containers/%s/wait", c.baseURL(ip), url.PathEscape(name))
	_, _, err := c.doOpsReq(ctx, http.MethodPost, u, nil)
	return err
}

// ExecResult Docker 两段式 exec 结果
type ExecResult struct {
	ExitCode int
	Output   string
}

// ExecContainer 两段式 exec：优先用 ["sd", "-c", cmd] 进入安卓运行环境
// （u:r:su:s0、system/inet 组、ANDROID_ROOT/BOOTCLASSPATH 等环境变量），
// 对齐 V3 8000 /android/exec 与 V2 81 /and_api/v1/shell：Android 10（如
// P10_base）容器下裸 sh -c 停在 kernel 上下文导致 pm/cmd 找不到 package 服务
// （exitCode=20: cmd: Can't find service: package）。若目标容器不含 sd
// 可执行文件（OCI runtime exec failed: ... "sd": executable file not found），
// 自动回退一次 ["sh", "-c", cmd]。
func (c *Client) ExecContainer(ctx context.Context, ip, name, cmd string) (*ExecResult, error) {
	result, err := c.ExecContainerArgv(ctx, ip, name, []string{"sd", "-c", cmd})
	if isMissingExecBinary(result, err, "sd") {
		return c.ExecContainerArgv(ctx, ip, name, []string{"sh", "-c", cmd})
	}
	return result, err
}

// ExecContainerArgv 两段式 exec（原始 argv）：POST /containers/{name}/exec 创建 →
// POST /exec/{id}/start（tty=true，super_sdk SDK_contianer_exec detach=False
// 同款），读到流关闭取 stdout，退出码经 /exec/{id}/json 轮询。
// 当 ctx 自带 deadline（如大 APK pm install 传 5 分钟超时）时使用无固定上限的
// pullHC，避免被 opsHC 150s 硬超时提前截断。
func (c *Client) ExecContainerArgv(ctx context.Context, ip, name string, argv []string) (*ExecResult, error) {
	if len(argv) == 0 {
		return nil, fmt.Errorf("exec 命令为空")
	}
	createBody, _ := json.Marshal(map[string]any{
		"AttachStdout": true,
		"AttachStderr": true,
		"Tty":          true,
		"Cmd":          argv,
	})
	createURL := fmt.Sprintf("%s/containers/%s/exec", c.baseURL(ip), url.PathEscape(name))
	createResp, _, err := c.doOpsReq(ctx, http.MethodPost, createURL, createBody, http.StatusCreated)
	if err != nil {
		return nil, fmt.Errorf("创建 exec 失败: %w", err)
	}
	var created struct {
		ID string `json:"Id"`
	}
	if err := json.Unmarshal(createResp, &created); err != nil || created.ID == "" {
		return nil, fmt.Errorf("exec 创建响应异常: %s", truncErr(createResp))
	}

	startBody, _ := json.Marshal(map[string]any{"Detach": false, "Tty": true})
	startURL := fmt.Sprintf("%s/exec/%s/start", c.baseURL(ip), created.ID)
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, startURL, strings.NewReader(string(startBody)))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", "application/json")
	hc := c.opsHC
	if _, hasDeadline := ctx.Deadline(); hasDeadline && c.pullHC != nil {
		hc = c.pullHC
	}
	resp, err := hc.Do(req)
	if err != nil {
		return nil, fmt.Errorf("执行 exec 失败: %w", err)
	}
	out, readErr := io.ReadAll(io.LimitReader(resp.Body, 1024*1024))
	resp.Body.Close()
	if resp.StatusCode >= 400 {
		return nil, fmt.Errorf("执行 exec 失败: http %d %s", resp.StatusCode, truncErr(out))
	}
	if readErr != nil {
		return nil, fmt.Errorf("读取 exec 输出失败: %w", readErr)
	}

	normalized := strings.ReplaceAll(string(out), "\r\n", "\n")
	result := &ExecResult{Output: strings.TrimRight(normalized, "\r\n")}
	// 退出码轮询：exec 进程结束流即关闭，但码要另查 /exec/{id}/json；
	// 刚关流就查可能还 Running=true，短轮询几次拿终值；未拿到终值必须报错，绝不静默当 ExitCode=0。
	var lastInsErr error
	gotExit := false
	for i := 0; i < 10; i++ {
		insURL := fmt.Sprintf("%s/exec/%s/json", c.baseURL(ip), created.ID)
		insBody, _, err := c.doOpsReq(ctx, http.MethodGet, insURL, nil)
		if err != nil {
			lastInsErr = err
		} else {
			var ins struct {
				ExitCode int  `json:"ExitCode"`
				Running  bool `json:"Running"`
			}
			if uErr := json.Unmarshal(insBody, &ins); uErr != nil {
				lastInsErr = uErr
			} else if !ins.Running {
				result.ExitCode = ins.ExitCode
				gotExit = true
				break
			}
		}
		select {
		case <-ctx.Done():
			return nil, fmt.Errorf("等待 exec 退出被取消或超时: %w", ctx.Err())
		case <-time.After(200 * time.Millisecond):
		}
	}
	if !gotExit {
		if lastInsErr != nil {
			return nil, fmt.Errorf("查询 exec 退出码失败: %w", lastInsErr)
		}
		return nil, fmt.Errorf("exec 命令尚未退出（可能输出超限或进程未结束）")
	}
	return result, nil
}

// isMissingExecBinary 判断 2375 exec 失败是否因目标容器缺少指定入口二进制（如 sd）
// 导致 OCI runtime 启动进程失败。仅匹配容器运行时未找到入口程序的特征，避免把
// 容器内命令自身的 "No such file or directory" 误判为 sd 缺失而重复执行。
func isMissingExecBinary(result *ExecResult, err error, bin string) bool {
	if bin == "" {
		return false
	}
	var text string
	if err != nil {
		text = err.Error()
	} else if result != nil && (result.ExitCode == 126 || result.ExitCode == 127) {
		text = result.Output
	} else {
		return false
	}
	lower := strings.ToLower(text)
	binQuoted := fmt.Sprintf("%q", strings.ToLower(bin))
	hasNotFound := strings.Contains(lower, "executable file not found") ||
		strings.Contains(lower, "no such file or directory")
	hasRuntimeErr := strings.Contains(lower, "oci runtime exec failed") ||
		strings.Contains(lower, "exec: "+binQuoted+":") ||
		strings.Contains(lower, "stat "+strings.ToLower(bin)+":")
	return hasNotFound && hasRuntimeErr
}

// containerDataMountSource 定位容器数据的完整宿主挂载源路径（重置用，对齐 super_sdk bfull=True）：
// Destination=/data 返回完整 Source（不剥离 "/data"，兼容不以 "/data" 结尾的挂载源）；
// Destination=/userdata.img 返回 img 文件本身。
func containerDataMountSource(ins *dockerContainerInspect) string {
	for _, m := range ins.Mounts {
		if m.Destination == "/data" || m.Destination == "/userdata.img" {
			return m.Source
		}
	}
	return ""
}

// containerDataDir 定位容器数据路径（删除用，super_sdk get_data_dir）：
// Mounts Destination=/data 取 Source 去掉 "/data" 后缀（宿主父目录）；
// Destination=/userdata.img 取整个 Source（img 文件本身）。
func containerDataDir(ins *dockerContainerInspect) string {
	for _, m := range ins.Mounts {
		switch m.Destination {
		case "/data":
			return strings.TrimSuffix(m.Source, "/data")
		case "/userdata.img":
			return m.Source
		}
	}
	return ""
}

// posixShellQuote 将字符串包裹为安全的 POSIX shell 单引号字面量，防命令注入与空格分词。
func posixShellQuote(s string) string {
	return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'"
}

// validateV2ContainerName 校验 V2 容器名：首字符须为字母或数字（对齐 Docker 规范并防 -flag 注入），其余只允许字母/数字/下划线/短横线/点。
func validateV2ContainerName(name string) error {
	if name == "" || name == "." || name == ".." || strings.Contains(name, "..") {
		return fmt.Errorf("非法的容器名称: %q", name)
	}
	first := name[0]
	if !((first >= 'a' && first <= 'z') || (first >= 'A' && first <= 'Z') || (first >= '0' && first <= '9')) {
		return fmt.Errorf("容器名称首字符非法: %q", name)
	}
	for i := 0; i < len(name); i++ {
		c := name[i]
		ok := (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') || (c >= '0' && c <= '9') || c == '_' || c == '-' || c == '.'
		if !ok {
			return fmt.Errorf("容器名称包含非法字符: %q", name)
		}
	}
	return nil
}

// validateV2DataPath 强制校验宿主机数据路径严格位于 /mmc/data/ 白名单子目录内，且仅含安全路径字符，防止特权 rm -rf 误删或注入。
func validateV2DataPath(p string) (string, error) {
	if p == "" || strings.ContainsRune(p, 0) {
		return "", fmt.Errorf("宿主数据路径为空或含非法字符")
	}
	cleaned := path.Clean(p)
	if !strings.HasPrefix(cleaned, "/mmc/data/") || cleaned == "/mmc/data" {
		return "", fmt.Errorf("拒绝操作白名单目录之外的宿主路径: %q", p)
	}
	for i := 0; i < len(cleaned); i++ {
		c := cleaned[i]
		ok := (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') || (c >= '0' && c <= '9') || c == '/' || c == '_' || c == '-' || c == '.'
		if !ok {
			return "", fmt.Errorf("宿主路径包含非法字符: %q", p)
		}
	}
	return cleaned, nil
}

// isImgPath 数据路径是否 img 沙盒文件（super_sdk is_img_dir：以 .img 结尾）。
func isImgPath(p string) bool {
	return strings.HasSuffix(p, ".img")
}

// execHostCmd 用 nsenter 工具容器在宿主执行命令（super_sdk SDK_SHELL_COMMAD
// :2005-2031 / LG.js createContainerImage:1908-1939 同款：alpine + "/"→/host
// rw 挂载 + privileged + pid_mode=host）。返回 stdout；非零退出码报错。
func (c *Client) execHostCmd(ctx context.Context, ip, cmd string) (string, error) {
	payload := map[string]any{
		"Image": alpineToolImage,
		"Labels": map[string]string{
			"myt-client-tool": "nsenter",
		},
		"Cmd": []string{"nsenter", "--mount=/host/proc/1/ns/mnt", "bash", "-c", cmd},
		"HostConfig": map[string]any{
			"Binds":      []string{"/:/host/"},
			"Privileged": true,
			"PidMode":    "host",
		},
	}
	body, _ := json.Marshal(payload)
	// 用 "-" 拼原子序号避免 Windows 时间戳粒度碰撞导致 409，同时避开 nameSuffixSlot("_<数字>_") 误判
	toolName := fmt.Sprintf("myt_tool_%d-%d", time.Now().UnixNano(), toolContainerSeq.Add(1))
	createURL := fmt.Sprintf("%s/containers/create?name=%s", c.baseURL(ip), url.QueryEscape(toolName))
	createResp, _, err := c.doOpsReq(ctx, http.MethodPost, createURL, body, http.StatusCreated)
	if err != nil {
		// 镜像不存在（404）先拉取再重试一次（super_sdk check_alpine_img 同语义）
		if !strings.Contains(err.Error(), "http 404") {
			return "", fmt.Errorf("创建工具容器失败: %w", err)
		}
		if pullErr := c.PullImageDirect(ctx, ip, alpineToolImage); pullErr != nil {
			return "", fmt.Errorf("拉取工具镜像失败: %w", pullErr)
		}
		createResp, _, err = c.doOpsReq(ctx, http.MethodPost, createURL, body, http.StatusCreated)
		if err != nil {
			return "", fmt.Errorf("创建工具容器失败: %w", err)
		}
	}
	var created struct {
		ID string `json:"Id"`
	}
	if err := json.Unmarshal(createResp, &created); err != nil || created.ID == "" {
		return "", fmt.Errorf("工具容器创建响应异常: %s", truncErr(createResp))
	}
	toolRef := created.ID

	cleanup := func() {
		rmCtx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cancel()
		u := fmt.Sprintf("%s/containers/%s?force=1", c.baseURL(ip), url.PathEscape(toolRef))
		_, _, _ = c.doOpsReq(rmCtx, http.MethodDelete, u, nil, http.StatusNoContent, http.StatusNotFound)
	}
	defer cleanup()

	if err := c.StartContainerDirect(ctx, ip, toolRef); err != nil {
		return "", fmt.Errorf("启动工具容器失败: %w", err)
	}
	if waitErr := c.WaitContainer(ctx, ip, toolRef); waitErr != nil {
		return "", fmt.Errorf("等待宿主命令完成失败: %w", waitErr)
	}
	logsURL := fmt.Sprintf("%s/containers/%s/logs?stdout=1&stderr=1", c.baseURL(ip), url.PathEscape(toolRef))
	logsBody, _, logErr := c.doOpsReq(ctx, http.MethodGet, logsURL, nil)
	// 先在工具容器删除前检查 State.ExitCode，避免先删后查 404 静默吞掉宿主命令失败
	out := ""
	if logErr == nil {
		out = stripDockerLogFrames(logsBody)
	}
	exitErr := c.toolExitCode(ctx, ip, toolRef, out)
	if logErr != nil {
		if exitErr != nil {
			return "", exitErr
		}
		return "", fmt.Errorf("读取工具容器输出失败: %w", logErr)
	}
	if exitErr != nil {
		return out, exitErr
	}
	return out, nil
}

// toolExitCode 用 inspect 的 State.ExitCode 判定工具容器命令成败。
func (c *Client) toolExitCode(ctx context.Context, ip, toolRef, out string) error {
	insURL := fmt.Sprintf("%s/containers/%s/json", c.baseURL(ip), url.PathEscape(toolRef))
	insBody, _, err := c.doOpsReq(ctx, http.MethodGet, insURL, nil)
	if err != nil {
		return fmt.Errorf("读取宿主命令退出码失败: %w", err)
	}
	var ins struct {
		State struct {
			Running  bool   `json:"Running"`
			Status   string `json:"Status"`
			ExitCode int    `json:"ExitCode"`
		} `json:"State"`
	}
	if err := json.Unmarshal(insBody, &ins); err != nil {
		return fmt.Errorf("解析宿主命令退出码失败: %w", err)
	}
	if ins.State.Running || (ins.State.Status != "" && ins.State.Status != "exited") {
		return fmt.Errorf("宿主命令尚未退出(status=%s): %s", ins.State.Status, truncErr([]byte(out)))
	}
	if ins.State.ExitCode != 0 {
		return fmt.Errorf("宿主命令执行失败(exit=%d): %s", ins.State.ExitCode, truncErr([]byte(out)))
	}
	return nil
}

// stripDockerLogFrames 剥离 Docker logs 多路复用帧头（8 字节：STREAM_TYPE,0,0,0,
// SIZE1..4）。识别不了帧头时原样返回。
func stripDockerLogFrames(b []byte) string {
	if len(b) < 8 {
		return string(b)
	}
	if b[0] > 2 || b[1] != 0 || b[2] != 0 || b[3] != 0 {
		return string(b)
	}
	var out strings.Builder
	for i := 0; i+8 <= len(b); {
		if b[i] > 2 || b[i+1] != 0 || b[i+2] != 0 || b[i+3] != 0 {
			out.Write(b[i:])
			break
		}
		size := int(b[i+4])<<24 | int(b[i+5])<<16 | int(b[i+6])<<8 | int(b[i+7])
		i += 8
		if size < 0 || i+size > len(b) {
			out.Write(b[i:])
			break
		}
		out.Write(b[i : i+size])
		i += size
	}
	return out.String()
}
