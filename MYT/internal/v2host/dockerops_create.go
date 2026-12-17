package v2host

import (
	"context"
	"encoding/json"
	"fmt"
	"log"
	"math/rand"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"
)

// dockerops_create.go — 创建云机容器（直连 2375）。
// 对齐 super_sdk SDK_Create_container :789-1161 与 www LG.js
// createContainer :2366-2599 / createContainerIndependentIp :2607-2856：
// bridge 共享 IP（端口映射公式）与 myt macvlan 网络（NetworkingConfig
// EndpointsConfig + IPAMConfig.IPv4Address，先查网络存在）两种形态。

// MytNetwork 独立 IP 专用 macvlan 网络名（super_sdk dockerApi.py _NETWORK）
const MytNetwork = "myt"

// CreateContainerRequest 创建云机容器参数（前端 /androidV2 body 透传语义）。
type CreateContainerRequest struct {
	Name          string
	Index         int
	ImageURL      string
	BoardType     string // 宿主板型（如 "q1"/"c1"/"p1"/"p1_10"/"a1"；空按 RK3588 默认）
	DNS           string
	SandboxSize   string // "16"（GB），空 = 目录模式
	Width         string
	Height        string
	DPI           string
	Enforce       bool   // 严格模式（true = 不加 selinux=permissive）
	MytBridge     string // 私有网卡网络名（myt_bridge_N）；非空按名接入
	MacVlanIP     string // 独立 IP（myt macvlan 网络）；非空走 macvlan 形态
	MacVlanGW     string // macvlan 网关（建网络用）
	MacVlanSubnet string // macvlan 子网（建网络用）
}

// CreateContainerDirect 创建容器云机。创建后容器保持 stopped
// （「创建后开机」由前端显式调 /android/start，壳子同款）。
func (c *Client) CreateContainerDirect(ctx context.Context, ip string, req CreateContainerRequest) (string, error) {
	if req.Name == "" || req.Index <= 0 || req.ImageURL == "" {
		return "", fmt.Errorf("创建参数缺失（name/indexNum/imageUrl 必填）")
	}
	if err := validateV2ContainerName(req.Name); err != nil {
		return "", err
	}
	if err := c.ensureCreateImage(ctx, ip, req.ImageURL); err != nil {
		return "", err
	}
	dataBind, baseDir, err := c.prepareDataDisk(ctx, ip, req.Index, req.Name, req.SandboxSize)
	if err != nil {
		return "", err
	}
	cleanupDataDir := func() {
		if safeBase, vErr := validateV2DataPath(baseDir); vErr == nil {
			rmCtx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
			defer cancel()
			_, _ = c.execHostCmd(rmCtx, ip, "rm -rf "+posixShellQuote(safeBase))
		}
	}

	payload, err := c.buildCreatePayload(ctx, ip, req, dataBind)
	if err != nil {
		cleanupDataDir()
		return "", err
	}
	body, _ := json.Marshal(payload)
	createURL := fmt.Sprintf("%s/containers/create?name=%s", c.baseURL(ip), url.QueryEscape(req.Name))
	createResp, code, err := c.doOpsReq(ctx, http.MethodPost, createURL, body, http.StatusCreated)
	if err != nil {
		cleanupDataDir()
		if code == http.StatusConflict {
			return "", fmt.Errorf("v2code=0: %s实例已存在", req.Name)
		}
		return "", fmt.Errorf("创建容器失败: %w", err)
	}
	var created struct {
		ID string `json:"Id"`
	}
	_ = json.Unmarshal(createResp, &created)
	return created.ID, nil
}

// ensureCreateImage 镜像不存在时先拉取（stream 等完成，super_sdk
// create_android:960-962 同语义）。
func (c *Client) ensureCreateImage(ctx context.Context, ip, imageURL string) error {
	exists, err := c.imageExistsOnHost(ctx, ip, imageURL)
	if err != nil {
		return fmt.Errorf("查询镜像失败: %w", err)
	}
	if exists {
		return nil
	}
	log.Printf("[v2host] 镜像不存在，先拉取: %s", imageURL)
	if err := c.PullImageDirect(ctx, ip, imageURL); err != nil {
		return fmt.Errorf("拉取镜像失败: %w", err)
	}
	return nil
}

// imageExistsOnHost 镜像 RepoTags 是否包含目标镜像。
func (c *Client) imageExistsOnHost(ctx context.Context, ip, imageURL string) (bool, error) {
	images, err := c.ListHostImages(ctx, ip)
	if err != nil {
		return false, err
	}
	for _, img := range images {
		for _, tag := range img.RepoTags {
			if tag == imageURL {
				return true, nil
			}
		}
	}
	return false, nil
}

// prepareDataDisk 数据盘准备（super_sdk:846-864 / LG.js checkIsCreateSHContainerImage）：
// 沙盒模式 = mkdir + dd 稀疏 img + mkfs.ext4；目录模式 = mkdir 数据目录（避免
// bind mount 报路径不存在）。返回 (bind 表达式, 宿主数据根目录, error)。
func (c *Client) prepareDataDisk(ctx context.Context, ip string, index int, name, sandboxSize string) (string, string, error) {
	if err := validateV2ContainerName(name); err != nil {
		return "", "", err
	}
	strTime := time.Now().Format("20060102150405")
	strTime = fmt.Sprintf("%s_%03d", strTime, rand.Intn(1000))
	base, err := validateV2DataPath(fmt.Sprintf("/mmc/data/data%d_%s_%s", index, name, strTime))
	if err != nil {
		return "", "", err
	}
	if sandboxSize == "" {
		dataDir := base + "/data"
		if _, err := c.execHostCmd(ctx, ip, "mkdir -p "+posixShellQuote(dataDir)); err != nil {
			return "", "", fmt.Errorf("创建数据目录失败: %w", err)
		}
		return dataDir + ":/data", base, nil
	}
	rawSize := strings.TrimSpace(sandboxSize)
	for _, suf := range []string{"GB", "gb", "Gb", "gB", "G", "g"} {
		if strings.HasSuffix(rawSize, suf) {
			rawSize = strings.TrimSpace(strings.TrimSuffix(rawSize, suf))
			break
		}
	}
	n, err := strconv.Atoi(rawSize)
	if err != nil {
		return "", "", fmt.Errorf("非法的沙盒空间大小: %q", sandboxSize)
	}
	if n > 128 {
		n = 128
	}
	if n < 3 {
		n = 3
	}
	size := strconv.Itoa(n)
	imgFile := base + "/data.img"
	cmd := fmt.Sprintf("mkdir -p %s && dd if=/dev/zero of=%s bs=1G seek=%s count=1 && mkfs.ext4 -F -O project,quota %s",
		posixShellQuote(base), posixShellQuote(imgFile), size, posixShellQuote(imgFile))
	if _, err := c.execHostCmd(ctx, ip, cmd); err != nil {
		// 建盘失败及时清理半成品目录，避免残留 GB 级孤儿文件占满 eMMC
		rmCtx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		_, _ = c.execHostCmd(rmCtx, ip, "rm -rf "+posixShellQuote(base))
		cancel()
		return "", "", fmt.Errorf("创建沙盒镜像失败: %w", err)
	}
	return imgFile + ":/userdata.img", base, nil
}

// normalizeBoardKind 归一宿主板型（对齐 LG.js:2436-2524）：
// "a1" → 高通 A1；"p1*" → 魔云腾 P1；其余（q1/c1/rk 等）→ 默认 RK3588。
func normalizeBoardKind(boardType string) string {
	b := strings.ToLower(strings.TrimSpace(boardType))
	switch {
	case b == "a1" || strings.HasPrefix(b, "a1_"):
		return "a1"
	case strings.HasPrefix(b, "p1"):
		return "p1"
	default:
		return "rk"
	}
}

// buildCreatePayload 组装 POST /containers/create 的 payload（两网络形态 + 多板型）。
func (c *Client) buildCreatePayload(ctx context.Context, ip string, req CreateContainerRequest, dataBind string) (map[string]any, error) {
	dns := req.DNS
	if dns == "" {
		dns = "223.5.5.5"
	}
	width, height, dpi := req.Width, req.Height, req.DPI
	if width == "" || height == "" || dpi == "" {
		width, height, dpi = "720", "1280", "320"
	}
	board := normalizeBoardKind(req.BoardType)
	hardwareArg := "androidboot.hardware=rk30board"
	binds := []string{
		"/dev/net/tun:/dev/tun",
		"/dev/mali0:/dev/mali0",
		dataBind,
		"/proc/1/ns/net:/dev/mnetns",
	}
	cgroupRules := []string{"c 10:* rmw", "b 253:* rmw", "b 7:* rmw"}
	sysctls := map[string]string{"net.ipv4.conf.eth0.rp_filter": "2"}
	switch board {
	case "a1":
		hardwareArg = "androidboot.hardware=qcom_a1"
		binds = []string{dataBind, "/dev/net/tun:/dev/tun", "/proc/1/ns/net:/dev/mnetns"}
		cgroupRules = []string{"c 10:* rmw", "b 253:* rmw", "b 7:* rmw", "c 240:* rmw", "b 254:* rmw"}
		sysctls = map[string]string{"net.ipv4.conf.all.rp_filter": "2"}
	case "p1":
		hardwareArg = "androidboot.hardware=myt_p1"
		binds = []string{dataBind, "/dev/net/tun:/dev/tun", "/proc/1/ns/net:/dev/mnetns"}
		cgroupRules = []string{"c 10:* rmw", "b 252:* rmw", "b 7:* rmw"}
	}
	cmd := []string{
		hardwareArg,
		"androidboot.dobox_fps=24",
		"qemu=1",
		"androidboot.ro.kernel.syfToken=" + req.Name,
		"androidboot.dobox_tag=" + req.Name,
		"androidboot.ro.kernel.syfHost=" + ip,
		"androidboot.dobox_net_ndns=1",
		"androidboot.dobox_net_dns1=" + dns,
		"androidboot.dobox_width=" + width,
		"androidboot.dobox_height=" + height,
		"androidboot.dobox_dpi=" + dpi,
		"androidboot.offset=" + randomTimeOffset(),
		"androidboot.ro.rpa=" + strconv.Itoa(7100+req.Index),
	}
	if !req.Enforce {
		cmd = append(cmd, "androidboot.selinux=permissive")
	}
	mac := randomMac()
	shType, shSize := "no", ""
	if strings.TrimSpace(req.SandboxSize) != "" {
		shType = "yes"
		shSize = strings.TrimSpace(req.SandboxSize)
	}
	labels := map[string]string{
		"idx":        strconv.Itoa(req.Index),
		"index":      fmt.Sprintf("%s_%d", req.Name, req.Index),
		"mytsdk_dns": dns,
		"shType":     shType,
		"shSize":     shSize,
	}
	hostConfig := map[string]any{
		"Binds":             binds,
		"CapAdd":            []string{"SYSLOG", "AUDIT_CONTROL", "SETGID", "DAC_READ_SEARCH", "SYS_ADMIN", "NET_ADMIN", "SYS_MODULE", "SYS_NICE", "SYS_TIME", "SYS_TTY_CONFIG", "NET_BROADCAST", "IPC_LOCK", "SYS_RESOURCE", "SYS_PTRACE", "WAKE_ALARM", "BLOCK_SUSPEND", "MKNOD"},
		"DeviceCgroupRules": cgroupRules,
		"Devices":           dockerPhoneDevicesForBoard(board, req.Index),
		"NetworkMode":       "bridge",
		"SecurityOpt":       []string{"seccomp=unconfined"},
		"RestartPolicy":     map[string]any{"Name": "unless-stopped", "MaximumRetryCount": 0},
		"Sysctls":           sysctls,
	}
	payload := map[string]any{
		"Image":      req.ImageURL,
		"Cmd":        cmd,
		"Labels":     labels,
		"HostConfig": hostConfig,
	}

	// 网络形态：独立 IP → myt macvlan（NetworkingConfig.EndpointsConfig +
	// IPAMConfig.IPv4Address，先确保网络存在，super_sdk:1165-1212）；私有网卡
	// → myt_bridge_N；共享 IP → bridge + 端口映射公式（super_sdk:1082-1161）
	switch {
	case req.MacVlanIP != "":
		networkID, err := c.ensureMytNetwork(ctx, ip, board, req.MacVlanGW, req.MacVlanSubnet)
		if err != nil {
			return nil, err
		}
		payload["Cmd"] = append(payload["Cmd"].([]string), "androidboot.ro.kernel.and_ip="+req.MacVlanIP)
		labels["mytsdk_network"] = MytNetwork
		labels["mytsdk_ip"] = req.MacVlanIP
		hostConfig["NetworkMode"] = MytNetwork
		payload["NetworkingConfig"] = map[string]any{
			"EndpointsConfig": map[string]any{
				MytNetwork: map[string]any{
					"IPAMConfig": map[string]string{"IPv4Address": req.MacVlanIP},
					"NetworkID":  networkID,
					"MacAddress": mac,
				},
			},
		}
	case req.MytBridge != "":
		labels["mytsdk_network"] = req.MytBridge
		hostConfig["NetworkMode"] = req.MytBridge
		payload["NetworkingConfig"] = map[string]any{
			"EndpointsConfig": map[string]any{
				req.MytBridge: map[string]any{
					"MacAddress": mac,
				},
			},
		}
		applyBridgePorts(payload, req.Index)
	default:
		labels["mytsdk_network"] = "bridge"
		payload["MacAddress"] = mac
		applyBridgePorts(payload, req.Index)
	}
	return payload, nil
}

// applyBridgePorts bridge 共享 IP 的端口映射公式（super_sdk:1091-1115）。
func applyBridgePorts(payload map[string]any, index int) {
	tcpPort := 10000 + index*3
	udpPort := tcpPort + 1
	webPort := tcpPort + 2
	adbPort := 5000 + index
	portOf := func(base, n int) string { return strconv.Itoa(base + (n-1)*10) }
	portBindings := map[string]any{
		"5555/tcp":  []map[string]string{{"HostPort": strconv.Itoa(adbPort)}},
		"9082/tcp":  []map[string]string{{"HostPort": strconv.Itoa(webPort)}},
		"9083/tcp":  []map[string]string{{"HostPort": portOf(11010, index)}},
		"10000/tcp": []map[string]string{{"HostPort": strconv.Itoa(tcpPort)}},
		"10001/udp": []map[string]string{{"HostPort": strconv.Itoa(udpPort)}},
		"10006/tcp": []map[string]string{{"HostPort": portOf(11011, index)}},
		"10007/udp": []map[string]string{{"HostPort": portOf(11012, index)}},
		"10002/tcp": []map[string]string{{"HostPort": portOf(11013, index)}},
		"10003/udp": []map[string]string{{"HostPort": portOf(11014, index)}},
		"10008/tcp": []map[string]string{{"HostPort": portOf(11015, index)}},
		"10008/udp": []map[string]string{{"HostPort": portOf(11015, index)}},
	}
	exposed := map[string]any{}
	for k := range portBindings {
		exposed[k] = struct{}{}
	}
	payload["HostConfig"].(map[string]any)["PortBindings"] = portBindings
	// Docker Engine API POST /containers/create 中 ExposedPorts 是顶层字段（不是嵌套在 Config 下）；
	// 放进 Config 会被 Docker 忽略，导致 HostConfig.PortBindings 全部不生效（容器运行但 Ports 为空）。
	payload["ExposedPorts"] = exposed
}

// MytNetworkIPAM 读取 myt macvlan 网络的 IPAM 配置（gw/subnet）。网络不存在
// 时报错（独立 IP 创建要求网络已由前端建好——V2 Web 先 checkNetwork 再 create）。
func (c *Client) MytNetworkIPAM(ctx context.Context, ip string) (gw, subnet string, err error) {
	body, _, err := c.doOpsReq(ctx, http.MethodGet, fmt.Sprintf("%s/networks", c.baseURL(ip)), nil)
	if err != nil {
		return "", "", fmt.Errorf("查询网络列表失败: %w", err)
	}
	var nets []struct {
		Name string `json:"Name"`
		IPAM struct {
			Config []struct {
				Gateway string `json:"Gateway"`
				Subnet  string `json:"Subnet"`
			} `json:"Config"`
		} `json:"IPAM"`
	}
	if json.Unmarshal(body, &nets) != nil {
		return "", "", fmt.Errorf("解析网络列表失败")
	}
	for _, n := range nets {
		if n.Name == MytNetwork {
			if len(n.IPAM.Config) == 0 {
				return "", "", fmt.Errorf("myt 网络无 IPAM 配置")
			}
			return n.IPAM.Config[0].Gateway, n.IPAM.Config[0].Subnet, nil
		}
	}
	return "", "", fmt.Errorf("myt 网络不存在，请先在私有/公有网卡设置中创建")
}

// ensureMytNetwork 确保 myt macvlan 网络存在（super_sdk check_network:1930-1938
// / LG.js checkNetwork:3028-3065：查 /networks 无 myt 则按 gw/subnet 创建，a1 主机 parent=enp1s0）。
// 返回网络 ID。
func (c *Client) ensureMytNetwork(ctx context.Context, ip, board, gw, subnet string) (string, error) {
	type netEntry struct {
		ID   string `json:"Id"`
		Name string `json:"Name"`
	}
	listURL := fmt.Sprintf("%s/networks", c.baseURL(ip))
	body, _, err := c.doOpsReq(ctx, http.MethodGet, listURL, nil)
	if err != nil {
		return "", fmt.Errorf("查询网络列表失败: %w", err)
	}
	var nets []netEntry
	if err := json.Unmarshal(body, &nets); err != nil {
		return "", fmt.Errorf("解析网络列表失败: %w", err)
	}
	for _, n := range nets {
		if n.Name == MytNetwork {
			return n.ID, nil
		}
	}
	if gw == "" || subnet == "" {
		return "", fmt.Errorf("myt 网络不存在且缺少 gw/subnet 参数")
	}
	parentNic := "eth0"
	if board == "a1" {
		parentNic = "enp1s0"
	}
	createBody, _ := json.Marshal(map[string]any{
		"Name":       MytNetwork,
		"Driver":     "macvlan",
		"EnableIPv6": false,
		"IPAM":       map[string]any{"Driver": "default", "Config": []map[string]string{{"Subnet": subnet, "Gateway": gw}}},
		"Options":    map[string]string{"parent": parentNic},
	})
	createURL := fmt.Sprintf("%s/networks/create", c.baseURL(ip))
	createResp, _, err := c.doOpsReq(ctx, http.MethodPost, createURL, createBody, http.StatusCreated)
	if err != nil {
		return "", fmt.Errorf("创建 myt 网络失败: %w", err)
	}
	var created struct {
		ID string `json:"Id"`
	}
	if json.Unmarshal(createResp, &created) != nil || created.ID == "" {
		return "", fmt.Errorf("创建 myt 网络响应异常: %s", truncErr(createResp))
	}
	return created.ID, nil
}

// randomMac 随机生成 mac（预置合法 OUI 前缀 + 3 字节真随机尾段，杜绝批量建机碰撞）。
func randomMac() string {
	prefixes := []string{
		"58:CB:52", "7C:D9:5C", "3C:8D:20", "88:3D:24", "98:D2:93", "3C:5A:B4",
		"F4:F5:E8", "94:EB:2C", "D4:F5:47", "F0:72:EA", "B0:E4:D5", "60:B7:6E",
	}
	return fmt.Sprintf("%s:%02x:%02x:%02x",
		prefixes[rand.Intn(len(prefixes))],
		rand.Intn(256), rand.Intn(256), rand.Intn(256))
}

// randomTimeOffset 开机时间偏移秒数（6~30 天随机，super_sdk/LG.js 同款规则）。
func randomTimeOffset() string {
	return strconv.Itoa(rand.Intn(86400*24) + 86400*6)
}

// dockerPhoneDevicesForBoard 按宿主板型组装云机容器设备映射（对齐 LG.js:2444-2522）。
func dockerPhoneDevicesForBoard(board string, index int) []map[string]string {
	binder := (index-1)*3 + 1
	dev := func(host, ctr string) map[string]string {
		return map[string]string{"PathOnHost": host, "PathInContainer": ctr, "CgroupPermissions": "rwm"}
	}
	baseBinders := []map[string]string{
		dev("/dev/binder"+strconv.Itoa(binder), "/dev/binder"),
		dev("/dev/binder"+strconv.Itoa(binder+1), "/dev/hwbinder"),
		dev("/dev/binder"+strconv.Itoa(binder+2), "/dev/vndbinder"),
	}
	switch board {
	case "a1":
		return append(baseBinders,
			dev("/dev/dri", "/dev/dri"),
			dev("/dev/fuse", "/dev/fuse"),
			dev("/dev/input/event0", "/dev/input/event0"),
			dev("/dev/dma_heap/system", "/dev/dma_heap/system"),
			dev("/dev/ashmem", "/dev/ashmem"),
			dev("/dev/smcinvoke", "/dev/smcinvoke"),
			dev("/dev/dma_heap/qcom,system", "/dev/dma_heap/qcom,system"),
			dev("/dev/dma_heap/qcom,qseecom", "/dev/dma_heap/qcom,qseecom"),
			dev("/dev/dma_heap/qcom,qseecom-ta", "/dev/dma_heap/qcom,qseecom-ta"),
			dev("/dev/video32", "/dev/video32"),
			dev("/dev/video33", "/dev/video33"),
			dev("/dev/kgsl-3d0", "/dev/kgsl-3d0"),
			dev("/dev/qseecom", "/dev/qseecom"),
		)
	case "p1":
		return append(baseBinders,
			dev("/dev/dri", "/dev/dri"),
			dev("/dev/fuse", "/dev/fuse"),
			dev("/dev/null", "/dev/null"),
			dev("/dev/dma_heap/system", "/dev/dma_heap/system"),
			dev("/dev/ashmem", "/dev/ashmem"),
			dev("/dev/mali0", "/dev/mali0"),
			dev("/dev/tee0", "/dev/tee0"),
			dev("/dev/teepriv0", "/dev/teepriv0"),
			dev("/dev/video0", "/dev/video0"),
			dev("/dev/video1", "/dev/video1"),
			dev("/dev/dma_heap/system-uncached", "/dev/dma_heap/system-uncached"),
		)
	default:
		return append(baseBinders,
			dev("/dev/tee0", "/dev/tee0"),
			dev("/dev/teepriv0", "/dev/teepriv0"),
			dev("/dev/crypto", "/dev/crypto"),
			dev("/dev/mali0", "/dev/mali0"),
			dev("/dev/rga", "/dev/rga"),
			dev("/dev/dri", "/dev/dri"),
			dev("/dev/mpp_service", "/dev/mpp_service"),
			dev("/dev/fuse", "/dev/fuse"),
			dev("/dev/input/event0", "/dev/input/event0"),
			dev("/dev/dma_heap/cma", "/dev/dma_heap/cma"),
			dev("/dev/dma_heap/cma-uncached", "/dev/dma_heap/cma-uncached"),
			dev("/dev/dma_heap/system", "/dev/dma_heap/system"),
			dev("/dev/dma_heap/system-dma32", "/dev/dma_heap/system-dma32"),
			dev("/dev/dma_heap/system-uncached", "/dev/dma_heap/system-uncached"),
			dev("/dev/dma_heap/system-uncached-dma32", "/dev/dma_heap/system-uncached-dma32"),
			dev("/dev/ashmem", "/dev/ashmem"),
		)
	}
}
