package v2host

import (
	"context"
	"net"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/moyunteng/myt/internal/util"
)

// --- 主机心跳（对齐 V2 壳子：常驻 UDP 单播测活）---
// 与设备发现同协议（UDP 7678 + lgcloud 魔术字节），单机一个包、有回复即在线。
// 不走 2375——心跳不依赖 Docker 端口，防火墙只放行 7678 也能判活。

const (
	heartbeatTimeout = 1500 * time.Millisecond // 单机测活超时
	heartbeatWorkers = 16                      // 并发测活数
	heartbeatPort    = 7678                    // 设备发现/心跳端口（util.LgCloudPort，避免引依赖直书）
)

// HeartbeatBatch 并发 UDP 单播测活。返回 ip → 心跳结果（在线状态 + 回复中的序列号）。
func (c *Client) HeartbeatBatch(ctx context.Context, ips []string) map[string]HeartbeatResult {
	result := make(map[string]HeartbeatResult, len(ips))
	var mu sync.Mutex
	var wg sync.WaitGroup
	sem := make(chan struct{}, heartbeatWorkers)

	for _, ip := range ips {
		wg.Add(1)
		go func(addr string) {
			defer wg.Done()
			sem <- struct{}{}
			defer func() { <-sem }()
			online, serial, model := c.heartbeatOne(ctx, addr)
			mu.Lock()
			result[addr] = HeartbeatResult{Online: online, DeviceID: serial, Model: model}
			mu.Unlock()
		}(ip)
	}
	wg.Wait()
	return result
}

// HeartbeatResult 单机心跳结果：在线状态 + UDP 回复里的设备序列号
// （lgcloudpro:{serial}:{model}，用于回填旧数据里缺失的 DeviceID）。
// Model 为 UDP 回复原文的型号段（parts[2]，如 q1_v2/q1/c1_10），供心跳链路
// 解析代际（ParseVersion）比对缓存——跨模式刷写后型号随回复变化，缓存需跟随。
type HeartbeatResult struct {
	Online   bool
	DeviceID string
	Model    string
}

// heartbeatOne 单机测活：UDP 单播 lgcloud 魔术字节，收到回复即在线，
// 并从回复解析设备序列号（lgcloudpro:{serial}:{model}）。
// Connected UDP socket：Read 只收对端回包，无串包问题。
// 单轮最多 2 次尝试（间隔 300ms）：UDP 单发单收丢包率高（无重传时 1.5s 窗口内
// 单包丢失并不罕见），重传一轮把「抖动误判离线」压到迟滞阈值几乎永远够不到；
// 2 次都失败才判定本轮失败（P2-1）。
func (c *Client) heartbeatOne(ctx context.Context, ip string) (bool, string, string) {
	var online bool
	var serial, model string
	for attempt := 0; attempt < 2; attempt++ {
		if attempt > 0 {
			select {
			case <-time.After(300 * time.Millisecond):
			case <-ctx.Done():
				return false, "", ""
			}
		}
		online, serial, model = c.heartbeatOnce(ctx, ip)
		if online {
			return online, serial, model
		}
	}
	return online, serial, model
}

// heartbeatOnce 单次 UDP 探测（原 heartbeatOne 的单发单收实现）。
func (c *Client) heartbeatOnce(ctx context.Context, ip string) (bool, string, string) {
	dialer := net.Dialer{Timeout: time.Second}
	conn, err := dialer.DialContext(ctx, "udp", net.JoinHostPort(ip, strconv.Itoa(heartbeatPort)))
	if err != nil {
		return false, "", ""
	}
	defer conn.Close()
	if _, err := conn.Write([]byte(util.LgCloudMagic)); err != nil {
		return false, "", ""
	}
	conn.SetReadDeadline(time.Now().Add(heartbeatTimeout))
	buf := make([]byte, 512)
	n, err := conn.Read(buf)
	if err != nil || n <= 0 {
		return false, "", ""
	}
	reply := string(buf[:n])
	return true, parseHeartbeatSerial(reply), parseHeartbeatModel(reply)
}

// parseHeartbeatSerial 从 UDP 回复解析设备序列号（lgcloudpro:{serial}:{model}）。
func parseHeartbeatSerial(reply string) string {
	s := strings.TrimSpace(reply)
	if !strings.HasPrefix(s, "lgcloudpro:") {
		return ""
	}
	parts := strings.Split(s, ":")
	if len(parts) >= 2 {
		return strings.TrimSpace(parts[1])
	}
	return ""
}

// parseHeartbeatModel 从 UDP 回复解析型号段原文（parts[2]）。
// 免费版/专业版前缀（lgcloud / lgcloudpro）都接受；格式不符或型号段为空返回 ""。
func parseHeartbeatModel(reply string) string {
	s := strings.TrimSpace(reply)
	if !strings.HasPrefix(s, "lgcloud:") && !strings.HasPrefix(s, "lgcloudpro:") {
		return ""
	}
	parts := strings.Split(s, ":")
	if len(parts) < 3 {
		return ""
	}
	return strings.TrimSpace(parts[2])
}
