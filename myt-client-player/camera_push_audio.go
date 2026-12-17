//go:build windows

package main

import (
	"bufio"
	"encoding/binary"
	"io"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"time"
)

// audioOnlyLoop 纯音频路子循环：不推视频，独立 TCP 连设备 + 握手等 ack + 推音频。
// 非主动断开时按 1s→2s→4s 指数退避自动重连（连续失败上限 3 次）；h.stop 关闭即立即退出。
func (cp *CameraPusher) audioOnlyLoop(h *runHandle, micName string) {
	isBlow := micName == blowMicSentinel
	defer func() {
		h.cmd = nil
		pushStats.EndSession()
		close(h.done)
		cp.reapAudio(h)
		if isBlow {
			// 吹气会话收尾：清期望态，否则下次吹一吹被 apply 幂等短路吞掉
			go cp.clearBlowTarget()
		}
	}()
	if micName == "" {
		return
	}

	const maxConsecFails = 3
	backoff := time.Second
	consecFails := 0

	for {
		select {
		case <-h.stop:
			return
		default:
		}
		startAt := time.Now()
		cp.audioOnlyLoopOnce(h.stop, micName)

		// 吹气会话是短会话：执行完一次发样即收尾，不重连（重连会立刻 EOF 循环）。
		if isBlow {
			return
		}

		select {
		case <-h.stop:
			return
		default:
		}
		// 稳定推流超过 5s 视为偶发闪断，重置退避与失败计数
		if time.Since(startAt) >= 5*time.Second {
			consecFails = 0
			backoff = time.Second
		} else {
			consecFails++
			if consecFails >= maxConsecFails {
				logf("[mic] audio-only reconnect failed %d times, stopping", consecFails)
				return
			}
		}
		pushStats.Reconnects.Add(1)
		logf("[mic] audio-only reconnecting in %v (attempt %d/%d)", backoff, consecFails+1, maxConsecFails)
		t := time.NewTimer(backoff)
		select {
		case <-h.stop:
			t.Stop()
			return
		case <-t.C:
		}
		if backoff < 4*time.Second {
			backoff *= 2
		}
	}
}

func (cp *CameraPusher) audioOnlyLoopOnce(parentStop <-chan struct{}, micName string) {
	pushStats.BeginSession("audioOnly", "")
	remote, err := net.DialTimeout("tcp", net.JoinHostPort(cp.deviceIP, strconv.Itoa(cp.tcpPort)), 5*time.Second)
	if err != nil {
		logf("[mic] device connect failed: %v", err)
		pushStats.AudioErrors.Add(1)
		pushStats.SetError("mic connect: " + err.Error())
		return
	}
	defer remote.Close()
	if tcp, ok := remote.(*net.TCPConn); ok {
		tcp.SetNoDelay(true)
	}

	sessionStop := make(chan struct{})
	var stopOnce sync.Once
	stopSession := func() {
		stopOnce.Do(func() { close(sessionStop) })
	}
	defer stopSession()

	go func() {
		select {
		case <-parentStop:
			stopSession()
			_ = remote.Close()
		case <-sessionStop:
		}
	}()

	var writeMu sync.Mutex
	helloCh := make(chan struct{})
	var helloOnce sync.Once
	markHello := func() { helloOnce.Do(func() { close(helloCh) }) }

	br := bufio.NewReaderSize(remote, 4096)
	go cp.serveDeviceRPC(br, remote, &writeMu, sessionStop, markHello, stopSession)

	if err := cp.sendHandshake(remote); err != nil {
		logf("[mic] handshake failed: %v", err)
		pushStats.AudioErrors.Add(1)
		pushStats.SetError("mic handshake: " + err.Error())
		return
	}
	// 等 hello ack 再开麦推流（防对端握手未完成时 PCM 帧被丢/错乱）
	select {
	case <-helloCh:
	case <-sessionStop:
		return
	case <-time.After(5 * time.Second):
		logf("[mic] hello ack timeout")
		pushStats.AudioErrors.Add(1)
		pushStats.SetError("mic hello ack timeout")
		return
	}

	var seq int32 = 1 // hello 占 1，音频帧从 2 起递增
	nextSeq := func() uint32 { return uint32(atomic.AddInt32(&seq, 1)) }
	cp.injectAudio(remote, &writeMu, nextSeq, micName, sessionStop)
}

// serveDeviceRPC 持续读取设备发来的 TLV 帧，处理 hello ack 与请求帧(field1==1)应答。
// 修正：n==0 为设备空心跳，必须 continue 而不是当成坏帧退出读协程（否则设备端 RPC103 无限阻塞）。
func (cp *CameraPusher) serveDeviceRPC(br *bufio.Reader, remote net.Conn, writeMu *sync.Mutex,
	stop <-chan struct{}, onHelloAck func(), onAbort func()) {
	var hdr [4]byte
	for {
		select {
		case <-stop:
			return
		default:
		}
		if _, err := io.ReadFull(br, hdr[:]); err != nil {
			if onAbort != nil {
				onAbort()
			}
			return // 连接关闭/出错，联动本路退出
		}
		n := binary.BigEndian.Uint32(hdr[:])
		if n == 0 {
			continue // 空心跳
		}
		if n > 65536 {
			logf("[mic] rpc bad frame len=%d, abort reader", n)
			if onAbort != nil {
				onAbort()
			}
			return
		}
		payload := make([]byte, n)
		if _, err := io.ReadFull(br, payload); err != nil {
			if onAbort != nil {
				onAbort()
			}
			return
		}
		field1, seq, method, ok := parseTLVFields(payload)
		if !ok {
			continue
		}
		if field1 == 2 && method == 2 {
			if j := extractJSON(payload); j != "" && j[0] == 'f' {
				logf("[mic] hello ack ok")
				if onHelloAck != nil {
					onHelloAck()
				}
			}
			continue
		}
		// 仅对请求帧(field1==1)且已知 method 应答
		if field1 == 1 && (method == 100 || method == 101 || method == 102 || method == 103) {
			resp := buildTLVResponse(seq, method)
			writeMu.Lock()
			// 写前设超时，防对端失联时 Write 无限阻塞卡死读协程
			remote.SetWriteDeadline(time.Now().Add(2 * time.Second))
			_, werr := remote.Write(resp)
			writeMu.Unlock()
			if werr != nil {
				if onAbort != nil {
					onAbort()
				}
				return
			}
			logf("[mic] replied method=%d seq=%d", method, seq)
		}
	}
}

// parseTLVFields/extractJSON/buildTLVResponse → 已拆至 camera_push_tlv.go（平台共享）

// reapAudio → 已上提至 camera_push_state.go（平台共享）

// injectAudio 启动 ffmpeg 采集麦克风 PCM 并注入到 TCP 流。
// 关键修复：
//   - stop 关闭时立即 Kill ffmpeg（打断阻塞中的 io.ReadFull，消除停推卡死 3s 与僵尸占麦）；
//   - 用 StderrPipe 流式消费 stderr 并只保留有界末尾错误（消除 bytes.Buffer 无限增长与 data race）；
//   - 使用 nextSeq 与同连接视频路共享递增 seq（消除 seq 冲突）。
// 吹一吹哨兵分支：micName==__blow__ 时不走 ffmpeg，用合成 PCM 源
// （blowPCMSource，io.Reader 同形）进同一读取/发送循环，发完即回。
func (cp *CameraPusher) injectAudio(remote net.Conn, writeMu *sync.Mutex, nextSeq func() uint32, micName string, stop <-chan struct{}) {
	if micName == blowMicSentinel {
		cp.injectBlowAudio(remote, writeMu, nextSeq, stop)
		return
	}
	ffmpegPath := cp.ffmpegExe()
	if _, err := os.Stat(ffmpegPath); err != nil {
		logf("[cam] no ffmpeg for audio: %v", err)
		pushStats.AudioErrors.Add(1)
		pushStats.SetError("audio no ffmpeg: " + err.Error())
		return
	}

	args := []string{
		"-hide_banner", "-loglevel", "info", "-nostats",
		"-rtbufsize", "2M",
		"-y", "-f", "dshow",
		"-i", "audio=" + micName,
		"-vn",
		"-acodec", "pcm_s16le",
		"-ar", "44100", "-ac", "1",
		"-f", "s16le", "pipe:1",
	}
	cmd := exec.Command(ffmpegPath, args...)
	cmd.Dir = filepath.Dir(ffmpegPath)
	cmd.SysProcAttr = &syscall.SysProcAttr{HideWindow: true}
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		logf("[cam] audio pipe failed: %v", err)
		pushStats.AudioErrors.Add(1)
		return
	}
	stderrPipe, err := cmd.StderrPipe()
	if err != nil {
		logf("[cam] audio stderr pipe failed: %v", err)
		pushStats.AudioErrors.Add(1)
		return
	}
	if err := cmd.Start(); err != nil {
		logf("[cam] audio ffmpeg start failed: %v", err)
		pushStats.AudioErrors.Add(1)
		pushStats.SetError("audio ffmpeg start: " + err.Error())
		return
	}

	// 独立流式消费 stderr，有界保留最近错误行（无内存增长、无并发读写竞争）
	var errMu sync.Mutex
	var lastErrLine string
	stderrDone := make(chan struct{})
	go func() {
		defer close(stderrDone)
		sc := bufio.NewScanner(stderrPipe)
		sc.Buffer(make([]byte, 64*1024), 64*1024)
		for sc.Scan() {
			line := strings.TrimSpace(sc.Text())
			if line == "" {
				continue
			}
			if strings.Contains(line, "Error") || strings.Contains(line, "error") || strings.Contains(line, "I/O") {
				errMu.Lock()
				lastErrLine = line
				errMu.Unlock()
			}
		}
	}()

	// 监听 stop 立即杀掉音频 ffmpeg，打断阻塞在 stdout 的 io.ReadFull（防卡死 3s + 僵尸进程）
	doneCh := make(chan struct{})
	go func() {
		select {
		case <-stop:
			_ = cmd.Process.Kill()
		case <-doneCh:
		}
	}()

	defer func() {
		close(doneCh)
		_ = cmd.Process.Kill()
		_ = cmd.Wait()
		<-stderrDone
	}()

	logf("[cam] audio injection started (mic=%s pid=%d)", micName, cmd.Process.Pid)

	// 读取循环（哨兵合成源与 ffmpeg stdout 共用 io.Reader 抽象）
	tailErr := func() string {
		errMu.Lock()
		defer errMu.Unlock()
		tail := lastErrLine
		if len(tail) > 200 {
			tail = tail[len(tail)-200:]
		}
		return tail
	}
	cp.pumpAudioStream(remote, writeMu, nextSeq, stdout, "", tailErr, stop)
}

// injectBlowAudio 吹一吹：合成 PCM 源进同一读取/发送循环（无 ffmpeg）。
// 样本（0.9s）按实时速率发完即返回；连接收尾由 audioOnlyLoopOnce 的 defer 处理。
func (cp *CameraPusher) injectBlowAudio(remote net.Conn, writeMu *sync.Mutex, nextSeq func() uint32, stop <-chan struct{}) {
	logf("[cam] blow audio injection started")
	cp.pumpAudioStream(remote, writeMu, nextSeq, newBlowPCMSource(), blowMicSentinel, nil, stop)
	logf("[cam] blow audio injection finished")
}
