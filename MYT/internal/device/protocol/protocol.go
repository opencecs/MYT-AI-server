// Package protocol 设备管理协议：管理端口(81)发现验证与 dc_api 响应解析，
// 设备发现链路的协议层。
package protocol

import (
	"net"
	"strings"

	"github.com/moyunteng/myt/internal/util"
)

type DeviceReply struct {
	IP         string
	DeviceType string
	DeviceID   string
	DeviceName string
	// HostType UDP 回复前缀：lgcloud=免费版主机, lgcloudpro=专业版主机（v2
	// 镜像分类与配额校验依据）
	HostType string
}

// ParseReply 解析 dc_api JSON 应答（是否管理端口）。
func ParseReply(data []byte, remoteAddr net.Addr) *DeviceReply {
	text := strings.TrimSpace(string(data))
	parts := strings.Split(text, ":")
	if len(parts) < 3 {
		return nil
	}

	ip := ""
	if udpAddr, ok := remoteAddr.(*net.UDPAddr); ok {
		ip = udpAddr.IP.String()
	}
	if ip == "" {
		return nil
	}

	name := parts[2]

	// 发现层全量放行：_v3 / _v2 / 裸名（C1、q1_10 等旧设备）都构造 Device 返回，
	// 模式过滤由调用方按模式负责——local 只留 v3（discover.LocalDevices）；
	// v2 模式由扫描白名单把关（MYT/v2_service_scan.go 的 v2ScanModelWhitelist）。
	// 截断版本后缀后面的内容（如 r1s_v3_cecs → r1s_v3；裸名无后缀，原样返回）
	if idx := strings.Index(name, "_v3"); idx >= 0 {
		name = name[:idx+len("_v3")]
	} else if idx := strings.Index(name, "_v2"); idx >= 0 {
		name = name[:idx+len("_v2")]
	}

	return &DeviceReply{
		IP:         ip,
		DeviceType: strings.ToUpper(extractDeviceType(name)),
		DeviceID:   parts[1],
		DeviceName: name,
		HostType:   parts[0],
	}
}

// extractDeviceType 从设备名称中提取型号（如 q1_v3 → Q1, R1S_v3 → R1S）
func extractDeviceType(name string) string {
	if idx := strings.Index(name, "_"); idx > 0 {
		return name[:idx]
	}
	return name
}

// ParseVersion 解析设备 SDK 版本串。
func ParseVersion(name string) string {
	if strings.Contains(name, "_v3") {
		return "v3"
	}
	if strings.Contains(name, "_v2") {
		return "v2"
	}
	if strings.Contains(name, "_10") {
		return "v1"
	}
	return "v0"
}

// ScreenshotPort 设备截图服务端口
const ScreenshotPort = 30105

// MagicBytes 返回管理端口探测魔数（dc_api 握手）。
func MagicBytes() []byte {
	return []byte(util.LgCloudMagic)
}

// Port 返回设备管理端口号（81）。
func Port() int {
	return util.LgCloudPort
}
