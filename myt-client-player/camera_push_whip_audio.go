//go:build windows

package main

// camera_push_whip_audio.go — WHIP 推流的 PC 麦克风音频链路。
//
// PC 麦克风 → ffmpeg dshow（pcm_s16le 44100 mono，与 TLV 路 injectAudio 同参数）
// → 本文件流式：s16le → int16 → 重采样 44.1k→8k（最近邻，441/80 精确累积）
// → μ-law 量化 → 160B/20ms 分块 → WhipPusher.WriteAudio
// → pion TrackLocalStaticSample(audio/PCMU) → fkcam（libwebrtc G.711 解码 →
//   PCM 44.1k stereo → 虚拟麦克风 feedAudioData）。
//
// 音频失败不影响视频：所有错误只打日志（[enc] audio …），视频路照常。

import (
	"bufio"
	"encoding/binary"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"syscall"
	"time"
)

// pcm16ToMulaw 标准 G.711 μ-law 编码（Sun g711.c 经典分支法，与 libwebrtc
// WebRtcG711_EncodeUli 同表）：输入线性 PCM int16，输出每样本 1 字节。
// BIAS=0x84；14 位有效值按 2 的幂分段（7..0 段），尾数取段内高 4 位，最后取反。
func pcm16ToMulaw(samples []int16) []byte {
	out := make([]byte, len(samples))
	for i, pcm := range samples {
		out[i] = mulawEncodeOne(pcm)
	}
	return out
}

// mulawEncodeOne 单样本 μ-law 量化（int32 中间量，规避 MinInt16 取反溢出）。
func mulawEncodeOne(pcm int16) byte {
	v := int32(pcm)
	sign := byte(0)
	if v < 0 {
		sign = 0x80
		v = -v
	}
	if v > 32635 { // clamp 到 0x7F80-0x84，防止 +BIAS 溢出 14 位
		v = 32635
	}
	v += 0x84
	exponent := byte(7)
	for mask := int32(0x4000); v&mask == 0 && exponent > 0; mask >>= 1 {
		exponent--
	}
	mantissa := byte(v>>uint(exponent+3)) & 0x0F
	return ^(sign | exponent<<4 | mantissa)
}

// mulawToPcm 标准 G.711 μ-law 解码（Sun g711.c ulaw2linear，仅供测试往返校验）。
func mulawToPcm(u []byte) []int16 {
	out := make([]int16, len(u))
	for i, b := range u {
		b = ^b
		sign := b & 0x80
		exponent := (b >> 4) & 0x07
		mantissa := b & 0x0F
		t := (int16(mantissa)<<3 + 0x84) << exponent
		pcm := t - 0x84
		if sign != 0 {
			pcm = -pcm
		}
		out[i] = pcm
	}
	return out
}

// resample44k1To8k 44100Hz → 8000Hz 最近邻抽取（44100/8000 = 441/80 精确分数，
// 按 441 样本帧对齐处理时位置无累积漂移：每帧精确产出 80 样本）。
// 返回写入 out 的样本数（最多 len(out)）。
func resample44k1To8k(in []int16, out []int16) int {
	n := 0
	for n < len(out) {
		idx := n * 441 / 80
		if idx >= len(in) {
			break
		}
		out[n] = in[idx]
		n++
	}
	return n
}

// whipAudioFrameIn 44100/8000 = 441/80：每 441 个输入样本精确产出 80 个输出。
const (
	whipAudioFrameIn  = 441
	whipAudioFrameOut = 80
	// whipAudioChunkSamples 20ms @ 8kHz = 160 样本（μ-law 每样本 1B = 160B/RTP 包）。
	whipAudioChunkSamples = 160
)

// whipAudioFFmpegArgs 构造 WHIP 麦克风采集参数。
// -audio_buffer_size 20 必须置于 -f dshow 之后、-i 之前：Windows dshow 默认 500ms
// 音频采集缓冲，不仅自身滞后 0.5s，还会通过 WebRTC 同 streamID 音画同步把视频一并拖慢。
func whipAudioFFmpegArgs(micName string) []string {
	return []string{
		"-hide_banner", "-loglevel", "warning", "-nostats",
		"-y",
		"-fflags", "nobuffer",
		"-rtbufsize", "2M",
		"-f", "dshow",
		"-audio_buffer_size", "20",
		"-i", "audio=" + micName,
		"-vn",
		"-acodec", "pcm_s16le",
		"-ar", "44100", "-ac", "1",
		"-f", "s16le", "pipe:1",
	}
}

// startWhipAudioFFmpeg 启动麦克风采集（pcm_s16le 44100 mono s16le → stdout，20ms 低延迟缓冲）。
// 返回 cmd、stdout 与有界 stderr 尾行获取器。
func startWhipAudioFFmpeg(cp *CameraPusher, micName string) (*exec.Cmd, io.ReadCloser, func() string, error) {
	ffmpegPath := cp.ffmpegExe()
	if _, err := os.Stat(ffmpegPath); err != nil {
		return nil, nil, nil, err
	}
	args := whipAudioFFmpegArgs(micName)
	cmd := exec.Command(ffmpegPath, args...)
	cmd.Dir = filepath.Dir(ffmpegPath)
	cmd.SysProcAttr = &syscall.SysProcAttr{HideWindow: true}
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		return nil, nil, nil, err
	}
	stderr, err := cmd.StderrPipe()
	if err != nil {
		return nil, nil, nil, err
	}
	if err := cmd.Start(); err != nil {
		return nil, nil, nil, err
	}
	var errMu sync.Mutex
	var lastErrLine string
	go func() {
		sc := bufio.NewScanner(stderr)
		for sc.Scan() {
			line := strings.TrimSpace(sc.Text())
			if line != "" {
				errMu.Lock()
				lastErrLine = line
				errMu.Unlock()
			}
		}
	}()
	tailErr := func() string {
		errMu.Lock()
		tail := lastErrLine
		errMu.Unlock()
		if len(tail) > 200 {
			tail = tail[len(tail)-200:]
		}
		return tail
	}
	return cmd, stdout, tailErr, nil
}

// runWhipAudioLoop 音频采集转码主循环：ffmpeg stdout → int16 → 44.1k→8k →
// μ-law → 20ms 块 → whip.WriteAudio。stop 关闭即退出（杀 ffmpeg 并 Wait）。
// 错误一律只打日志，不影响视频路。
func runWhipAudioLoop(cp *CameraPusher, whip *WhipPusher, micName string, stop <-chan struct{}) {
	defer func() {
		whip.audioActive.Store(false)
		logf("[enc] audio loop exited")
	}()

	cmd, stdout, tailErr, err := startWhipAudioFFmpeg(cp, micName)
	if err != nil {
		logf("[enc] audio start failed: %v", err)
		return
	}
	logf("[enc] audio capture started (mic=%s pid=%d)", micName, cmd.Process.Pid)

	loopDone := make(chan struct{})
	go func() {
		select {
		case <-stop:
			_ = cmd.Process.Kill()
		case <-loopDone:
		}
	}()
	killAndWait := func() {
		close(loopDone)
		_ = cmd.Process.Kill()
		_ = cmd.Wait()
	}

	const readChunk = 1764 // bytes = 882 样本 @44.1k = 20ms（恰好 2 帧 441 → 160B 单个 20ms RTP 包）
	pcm := make([]byte, readChunk)
	var pendingByte []byte          // 上轮奇数字节残尾（保样本对齐）
	var carry44k []int16            // 不足一帧(441)的 44.1k 残尾
	var chunk [whipAudioChunkSamples]byte
	chunkN := 0
	out8k := make([]int16, whipAudioFrameOut)

	for {
		select {
		case <-stop:
			killAndWait()
			return
		default:
		}
		n, rerr := stdout.Read(pcm)
		if n > 0 {
			// 拼上奇数字节残尾，保证 s16le 样本边界对齐
			raw := pcm[:n]
			if len(pendingByte) > 0 {
				raw = append(pendingByte, raw...)
				pendingByte = pendingByte[:0]
			}
			if len(raw)%2 == 1 { // 奇数字节：留 1 字节到下轮
				pendingByte = append(pendingByte[:0], raw[len(raw)-1])
				raw = raw[:len(raw)-1]
			}
			for i := 0; i+1 < len(raw); i += 2 {
				carry44k = append(carry44k, int16(binary.LittleEndian.Uint16(raw[i:])))
			}
			// 整帧处理：441 → 80 → μ-law → 160B 块
			frames := len(carry44k) / whipAudioFrameIn
			for f := 0; f < frames; f++ {
				frame := carry44k[f*whipAudioFrameIn : (f+1)*whipAudioFrameIn]
				m := resample44k1To8k(frame, out8k)
				for _, s := range pcm16ToMulaw(out8k[:m]) {
					chunk[chunkN] = s
					chunkN++
					if chunkN == whipAudioChunkSamples {
						if err := whip.WriteAudio(chunk[:], 20*time.Millisecond); err != nil {
							logf("[enc] audio write: %v", err)
							killAndWait()
							return
						}
						chunkN = 0
					}
				}
			}
			// 保留整帧之外的残尾
			rest := copy(carry44k, carry44k[frames*whipAudioFrameIn:])
			carry44k = carry44k[:rest]
		}
		if rerr != nil {
			if rerr != io.EOF {
				logf("[enc] audio read: %v stderr=%s", rerr, tailErr())
			}
			killAndWait()
			return
		}
	}
}
