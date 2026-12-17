//go:build windows || darwin

package main

import (
	"io"
	"net"
	"sync"
)

// pumpAudioStream 音频注入公共循环（Windows/macOS 共用）：从 src 按 2048B 块读 PCM，逐帧 TLV 发送。
// micTag 仅用于错误日志标识（"" = ffmpeg/avfoundation 路，__blow__ = 吹一吹合成路）；
// tailErr 读错误时取附加诊断（ffmpeg stderr 尾行，合成源传 nil）。
func (cp *CameraPusher) pumpAudioStream(remote net.Conn, writeMu *sync.Mutex, nextSeq func() uint32, src io.Reader, micTag string, tailErr func() string, stop <-chan struct{}) {
	chunk := make([]byte, 2048)
	for {
		select {
		case <-stop:
			return
		default:
		}
		n, err := io.ReadFull(src, chunk)
		if err != nil {
			// 合成源发完即正常收尾（EOF / 尾块不足的 UnexpectedEOF）
			if micTag == blowMicSentinel && (err == io.EOF || err == io.ErrUnexpectedEOF) {
				if n > 0 {
					cp.sendAudioChunk(remote, writeMu, nextSeq, chunk[:n])
				}
				return
			}
			select {
			case <-stop:
				return // 主动停止引起的管道关闭不记错误
			default:
			}
			if micTag == blowMicSentinel {
				logf("[cam] blow read: %v", err)
			} else {
				var tail string
				if tailErr != nil {
					tail = tailErr()
				}
				logf("[cam] audio read: %v stderr=%s", err, tail)
				pushStats.AudioErrors.Add(1)
				pushStats.SetError("audio read: " + err.Error())
			}
			return
		}
		if n > 0 && !cp.sendAudioChunk(remote, writeMu, nextSeq, chunk[:n]) {
			return
		}
	}
}

// sendAudioChunk 发送一块音频帧；失败时记录（ffmpeg 路记 pushStats）并返回 false。
func (cp *CameraPusher) sendAudioChunk(remote net.Conn, writeMu *sync.Mutex, nextSeq func() uint32, data []byte) bool {
	seqVal := nextSeq()
	writeMu.Lock()
	serr := cp.sendAudioFrameSeq(remote, data, seqVal)
	writeMu.Unlock()
	if serr != nil {
		logf("[cam] audio send: %v", serr)
		pushStats.AudioErrors.Add(1)
		pushStats.SetError("audio send: " + serr.Error())
		return false
	}
	pushStats.AudioPacketsSent.Add(1)
	pushStats.AudioBytesSent.Add(int64(len(data)))
	return true
}
