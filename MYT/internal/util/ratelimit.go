package util

import (
	"context"
	"sync"
	"time"
)

// MaxDeviceHTTPConcurrency 业务池并发上限：设备 HTTP 业务请求（容器列表查询、
// 批量操作等）共享的全局并发槽位。
const MaxDeviceHTTPConcurrency = 16

// MaxDeviceProbeConcurrency 探测池并发上限（2a 双池）：离线复核/对账类后台探测
// 独立小池。探测洪峰（大量死设备同时被 30s 兜底转发复核）最多占用 4 个槽，
// 永远挤不掉业务池——业务请求不再被死设备探测的 8s 超时阻塞排队。
const MaxDeviceProbeConcurrency = 4

// minHTTPInterval 两个 HTTP 请求之间的最小间隔
// 限制每秒新建 TCP 连接数，防止脉冲式并发压垮嵌入式设备 TCP listen backlog
const minHTTPInterval = 20 * time.Millisecond

// acquireTimeout 抢槽限时（1b）：超过此时长拿不到槽位即报错返回。
// 语义 = 设备不可达类（槽位被占满说明设备侧请求积压），调用方按失败处理。
const acquireTimeout = 10 * time.Second

var (
	deviceHTTPSem    = make(chan struct{}, MaxDeviceHTTPConcurrency)  // 业务池
	deviceProbeSem   = make(chan struct{}, MaxDeviceProbeConcurrency) // 探测池（2a）
	httpRateMu       sync.Mutex
	lastHTTPAcquire  time.Time
	probeRateMu      sync.Mutex
	lastProbeAcquire time.Time
)

// AcquireDeviceHTTP 获取一个设备 HTTP 业务槽位（限时，1b）。
// 同时限制请求发起速率，避免瞬间建立大量 TCP 连接。
// 超过 acquireTimeout 仍拿不到槽位返回错误（调用方按设备不可达处理）。
func AcquireDeviceHTTP() error {
	return acquireSlot(deviceHTTPSem, &httpRateMu, &lastHTTPAcquire)
}

// AcquireDeviceHTTPProbe 获取一个探测槽位（2a 双池）：离线复核/对账专用。
// 与业务池隔离——探测洪峰最多占满探测池，不影响业务请求并发。
func AcquireDeviceHTTPProbe() error {
	return acquireSlot(deviceProbeSem, &probeRateMu, &lastProbeAcquire)
}

// ReleaseDeviceHTTP 释放设备 HTTP 业务槽位
func ReleaseDeviceHTTP() {
	<-deviceHTTPSem
}

// ReleaseDeviceHTTPProbe 释放探测槽位（2a）
func ReleaseDeviceHTTPProbe() {
	<-deviceProbeSem
}

// acquireSlot 限时抢槽（照 v4_screenshot.go 的 ctx 模式）：
// select 双路（槽位/超时），拿到槽位后统一做 20ms 速率限流；超时返回错误。
// 限流等待发生在已占槽之后——速率窗最长多等 20ms，占槽时间可忽略。
func acquireSlot(sem chan struct{}, rateMu *sync.Mutex, last *time.Time) error {
	deadline := time.NewTimer(acquireTimeout)
	defer deadline.Stop()
	select {
	case sem <- struct{}{}:
	case <-deadline.C:
		return context.DeadlineExceeded
	}
	rateMu.Lock()
	now := time.Now()
	if !last.IsZero() {
		wait := minHTTPInterval - now.Sub(*last)
		if wait > 0 {
			time.Sleep(wait)
		}
	}
	*last = time.Now()
	rateMu.Unlock()
	return nil
}
