//go:build darwin

package main

// blow_darwin.go — 吹一吹 darwin 路径：独立 TCP 连设备 + 握手 + RPC 读协程
// （与 camera_push_darwin.go 的 audioOnlyLoop 同构，采集端换合成 PCM 源）。

import (
	"fmt"
	"net"
	"sync"
	"sync/atomic"
	"time"
)

// audioOnlyBlowLoop darwin 吹一吹：握手 + RPC 应答 + 合成 PCM 注入，发完即收尾。
func (cp *CameraPusher) audioOnlyBlowLoop(h *runHandle) {
	pushStats.BeginSession("audioBlow", "")
	defer pushStats.EndSession()
	remote, err := net.DialTimeout("tcp", net.JoinHostPort(cp.deviceIP, fmt.Sprint(cp.tcpPort)), 5*time.Second)
	if err != nil {
		logf("[mic] blow connect failed: %v", err)
		return
	}
	defer remote.Close()
	if tcp, ok := remote.(*net.TCPConn); ok {
		tcp.SetNoDelay(true)
	}
	if err := cp.sendHandshake(remote); err != nil {
		logf("[mic] blow handshake failed: %v", err)
		return
	}

	// 设备 RPC 应答（单一读协程），否则音频注入通道不会被 arm
	var writeMu sync.Mutex
	go cp.serveDeviceRPCOnly(remote, &writeMu, h.stop)

	var seq int32 = 1
	nextSeq := func() uint32 { return uint32(atomic.AddInt32(&seq, 1)) }
	logf("[cam] blow audio injection started")
	cp.pumpAudioStream(remote, &writeMu, nextSeq, newBlowPCMSource(), blowMicSentinel, nil, h.stop)
	logf("[cam] blow audio injection finished")
}
