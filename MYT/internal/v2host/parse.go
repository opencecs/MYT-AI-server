package v2host

import (
	"sort"
	"strconv"
	"strings"

	"github.com/moyunteng/myt/internal/config"
)

// IsCloudPhone 是否云机容器（区别于 myt_sdk 等宿主机附属容器）：
// 云机创建时必带 idx label（坑位号），V2 Web 的解析器不过滤，
// 但 myt_sdk 混进云机列表会成为无法操作的脏卡片，这里按 idx 严格过滤。
func IsCloudPhone(c ContainerInfo) bool {
	if c.Labels != nil {
		// 显式排除插件/系统附属/工具容器（对齐 LG.js:2192）
		if strings.TrimSpace(c.Labels["myt_plugin_id"]) != "" ||
			strings.TrimSpace(c.Labels["myt_plugin_name"]) != "" ||
			strings.TrimSpace(c.Labels["myt-client-tool"]) != "" {
			return false
		}
		if strings.TrimSpace(c.Labels["idx"]) != "" {
			return true
		}
	}
	// 兜底：81 dc_api/v1/create 建的容器可能不带 idx label（与 V2 Web 手工建容器的
	// label 体系不同），但命名约定一致——{主机序列号}_{坑位}_{序号}-{端口}，
	// 名称含 "_<数字>_" 段的 dobox 容器视为云机（排除 myt_sdk/mytsdk 等系统容器）
	name := ""
	if len(c.Names) > 0 {
		name = strings.TrimPrefix(c.Names[0], "/")
	}
	return strings.Contains(name, "dobox") || nameSuffixSlot(name) > 0
}

// nameSuffixSlot 从容器名末段提取坑位号（"xxx_4_2" → 4 不成立——末段是序号；
// 这里只识别名称中含 "_<数字>_" 中段的云机命名，返回中段数字，非云机命名返回 0）。
func nameSuffixSlot(name string) int {
	parts := strings.Split(name, "_")
	if len(parts) < 3 {
		return 0
	}
	for i := 1; i < len(parts)-1; i++ {
		if n, err := strconv.Atoi(parts[i]); err == nil && n > 0 {
			return n
		}
	}
	return 0
}

// ToAndroidInfo 把 Docker 容器条目映射为客户端通用的 AndroidInfo（云机）。
// 映射口径与 V2 Web 端 analysisDeviceList 一致：
//   - 名称取 Names[0]（去掉前导 "/"）
//   - 状态取 Docker State（running/exited/...，与坑位表 a.status === 'running' 口径一致）
//   - 坑位号优先取容器 label "idx"，其次取 3 段命名中段（{sn}_{slot}_{seq}[-{port}]），再退回末段 "_<数字>"，取不到为 0
//   - IP 填主机 IP；若容器挂在 macvlan（myt）等网络，同时填充 NetworkName / ContainerIP
func ToAndroidInfo(c ContainerInfo, hostDeviceID string, hostIP string) config.AndroidInfo {
	netName, containerIP := extractNetwork(c)
	a := config.AndroidInfo{
		ID:          c.ID,
		Name:        containerName(c),
		Status:      c.State,
		Image:       c.Image,
		IndexNum:    slotIndex(c),
		DeviceID:    hostDeviceID,
		IP:          hostIP,
		NetworkName: netName,
		ContainerIP: containerIP,
	}
	if len(c.Ports) > 0 {
		a.PortBindings = make(map[string][]config.PortBinding, len(c.Ports))
		for _, p := range c.Ports {
			if p.PublicPort == 0 {
				continue // 未发布端口（仅容器内部监听）不进映射
			}
			key := strconv.Itoa(p.PrivatePort) + "/" + p.Type
			a.PortBindings[key] = append(a.PortBindings[key], config.PortBinding{
				HostIP:   p.IP,
				HostPort: strconv.Itoa(p.PublicPort),
			})
		}
	}
	return a
}

// extractNetwork 从 Docker NetworkSettings.Networks 提取网络名与容器 IP。
// 优先选名称含 "myt"（macvlan 直连网络）且有 IP 的条目；其次选任意有 IP 的条目；
// 均无 IP 时退回首个网络名（仍优先 "myt"），按网络名字典序保证确定性。
func extractNetwork(c ContainerInfo) (networkName string, containerIP string) {
	if c.NetworkSettings == nil || len(c.NetworkSettings.Networks) == 0 {
		return "", ""
	}
	names := make([]string, 0, len(c.NetworkSettings.Networks))
	for k := range c.NetworkSettings.Networks {
		names = append(names, k)
	}
	sort.Strings(names)

	var fallbackName, fallbackIP string
	var emptyMytName, emptyFirstName string
	for _, name := range names {
		ep := c.NetworkSettings.Networks[name]
		ip := strings.TrimSpace(ep.IPAddress)
		if ip == "" && ep.IPAMConfig != nil {
			// macvlan 容器关机时 Docker 清空 IPAddress，静态 IP 保留在 IPAMConfig.IPv4Address（LG.js:2261）
			ip = strings.TrimSpace(ep.IPAMConfig.IPv4Address)
		}
		lower := strings.ToLower(name)
		// 精确识别 macvlan（"myt" 或 "macvlan*"），不把私有网卡 "myt_bridge_*" 误判为 macvlan
		isMyt := (lower == "myt" || strings.HasPrefix(lower, "macvlan")) && !strings.HasPrefix(lower, "myt_bridge")
		if ip != "" {
			if isMyt {
				return name, ip
			}
			if fallbackName == "" {
				fallbackName, fallbackIP = name, ip
			}
		} else {
			if isMyt && emptyMytName == "" {
				emptyMytName = name
			}
			if emptyFirstName == "" {
				emptyFirstName = name
			}
		}
	}
	if fallbackName != "" {
		return fallbackName, fallbackIP
	}
	if emptyMytName != "" {
		return emptyMytName, ""
	}
	return emptyFirstName, ""
}

// containerName 容器名：Names[0] 去掉前导 "/"（Docker 命名惯例）
func containerName(c ContainerInfo) string {
	if len(c.Names) == 0 {
		return ""
	}
	return strings.TrimPrefix(c.Names[0], "/")
}

// slotIndex 坑位号：label "idx" 优先；其次 3 段及以上命名的中段（如 {sn}_4_2-30001 / {sn}_4_1 → 4）；
// 再退回名称末段 "_<数字>"（如 myt_3 → 3），均无则 0。
func slotIndex(c ContainerInfo) int {
	if c.Labels != nil {
		if v, ok := c.Labels["idx"]; ok {
			if n, err := strconv.Atoi(strings.TrimSpace(v)); err == nil {
				return n
			}
		}
	}
	name := containerName(c)
	if n := nameSuffixSlot(name); n > 0 {
		return n
	}
	if i := strings.LastIndex(name, "_"); i >= 0 && i+1 < len(name) {
		if n, err := strconv.Atoi(name[i+1:]); err == nil {
			return n
		}
	}
	return 0
}
