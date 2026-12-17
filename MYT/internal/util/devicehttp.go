package util

// 设备 HTTP 辅助：流媒体/摄像头推流域共用的设备 API 访问工具。
// （原 MYT 根目录 rtmp_server.go / stream_helpers.go 中的重复逻辑，迁移时收敛。）

import (
	"fmt"
	"io"
	"net"
	"net/http"
	"strconv"
	"time"

	"github.com/moyunteng/myt/internal/consts"
)

// DeviceHTTPClient 业务用设备 HTTP 客户端（10s 超时，设备 API 兜底延迟）。
var DeviceHTTPClient = &http.Client{Timeout: 10 * time.Second}

// HTTPGetToDevice 对设备发送 HTTP GET 请求（fire-and-forget：只记日志不回传 body）。
func HTTPGetToDevice(url string) {
	resp, err := DeviceHTTPClient.Get(url)
	if err != nil {
		fmt.Printf("[stream] GET %s failed: %v\n", url, err)
		return
	}
	defer resp.Body.Close()
	_, _ = io.ReadAll(resp.Body)
}

// DeviceAddr 补全设备地址（裸 IP 补设备 API 端口）。
func DeviceAddr(deviceIP string) string {
	if net.ParseIP(deviceIP) != nil {
		return deviceIP + ":" + strconv.Itoa(consts.DevicePort)
	}
	return deviceIP
}

// LocalIP 获取本机局域网 IP（通用回退）。
// 注意：在 TUN 代理（fake-ip）机器上 dial 8.8.8.8 会返回 198.18.x；网卡遍历
// 也可能命中 WSL/Hyper-V 虚拟网卡（172.17.x）。面向设备的分发地址必须用
// LocalIPForDevice（按目标设备路由取源地址），本函数仅做显示/兜底。
func LocalIP() string {
	if conn, err := net.Dial("udp", "8.8.8.8:80"); err == nil {
		localAddr := conn.LocalAddr().(*net.UDPAddr)
		conn.Close()
		if ip := localAddr.IP.To4(); ip != nil && !isTunOrReserved(ip) {
			return ip.String()
		}
		// dial 命中代理网段：回退到网卡遍历
	}
	addrs, err := net.InterfaceAddrs()
	if err != nil {
		return ""
	}
	for _, address := range addrs {
		ipnet, ok := address.(*net.IPNet)
		if !ok || ipnet.IP.IsLoopback() {
			continue
		}
		ip := ipnet.IP.To4()
		if ip == nil || isTunOrReserved(ip) {
			continue
		}
		// 优先返回私网地址（RFC1918）——设备在同一局域网
		if isPrivateLAN(ip) {
			return ip.String()
		}
	}
	// 没有私网地址时兜底：任意非保留 IPv4
	for _, address := range addrs {
		ipnet, ok := address.(*net.IPNet)
		if !ok || ipnet.IP.IsLoopback() {
			continue
		}
		ip := ipnet.IP.To4()
		if ip != nil && !isTunOrReserved(ip) {
			return ip.String()
		}
	}
	return ""
}

// LocalIPForDevice 返回面向目标设备的本机源地址（UDP dial 不发包、只查路由表）。
// 推流分发（modifydev path / P2P srt 地址）必须用它：设备要能路由回来。
// 路由失败或结果异常（TUN 段）时回退 LocalIP。
func LocalIPForDevice(deviceIP string) string {
	if deviceIP == "" {
		return LocalIP()
	}
	if ip := net.ParseIP(deviceIP); ip == nil {
		return LocalIP()
	}
	if conn, err := net.Dial("udp", net.JoinHostPort(deviceIP, "554")); err == nil {
		localAddr := conn.LocalAddr().(*net.UDPAddr)
		conn.Close()
		if ip := localAddr.IP.To4(); ip != nil && !isTunOrReserved(ip) && !ip.IsLoopback() {
			return ip.String()
		}
	}
	return LocalIP()
}

// isTunOrReserved 判断是否 TUN 代理网段（198.18.0.0/15，IANA benchmark 段，
// Clash 等代理的 fake-ip 默认网段）或链路本地/组播等不可路由地址。
func isTunOrReserved(ip net.IP) bool {
	if ip.IsLinkLocalUnicast() || ip.IsLinkLocalMulticast() || ip.IsMulticast() || ip.IsUnspecified() {
		return true
	}
	// 198.18.0.0/15 = 198.18.0.0 - 198.19.255.255
	return ip[0] == 198 && (ip[1] == 18 || ip[1] == 19)
}

// isPrivateLAN 判断 RFC1918 私网地址
func isPrivateLAN(ip net.IP) bool {
	if ip[0] == 10 {
		return true
	}
	if ip[0] == 172 && ip[1] >= 16 && ip[1] <= 31 {
		return true
	}
	if ip[0] == 192 && ip[1] == 168 {
		return true
	}
	return false
}
