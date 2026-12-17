//go:build !linux

package main

// camera_push_tlv.go — 摄像头推流 TLV 协议原语（纯字节处理，无平台依赖）。
// 从 camera_push.go / camera_push_audio.go 拆出，windows 与 darwin 推流共用。

import (
	"bytes"
	"encoding/binary"
	"net"
	"sync"
	"time"
)

const tlvPoolMaxCap = 512 * 1024

var camMagic = []byte{0x89, 0x87, 0x67, 0x65}

func le32(b []byte) uint32 { return binary.LittleEndian.Uint32(b) }

func appendTLVInt(buf []byte, v uint32) []byte {
	buf = append(buf, 4, 0, 0, 0)
	return append(buf, byte(v), byte(v>>8), byte(v>>16), byte(v>>24))
}

func appendTLVData(buf []byte, data []byte) []byte {
	n := len(data)
	buf = append(buf, byte(n), byte(n>>8), byte(n>>16), byte(n>>24))
	return append(buf, data...)
}

var tlvBufPool = sync.Pool{
	New: func() any {
		b := make([]byte, 0, 8192)
		return &b
	},
}

func getTLVBuf(need int) []byte {
	if bp, ok := tlvBufPool.Get().(*[]byte); ok && bp != nil && cap(*bp) >= need {
		return (*bp)[:0]
	}
	return make([]byte, 0, need)
}

func putTLVBuf(b []byte) {
	if b == nil || cap(b) > tlvPoolMaxCap {
		return
	}
	s := b[:0]
	tlvBufPool.Put(&s)
}

// buildAudioTLVInto 将 PCM/AAC 音频块一次性拼装为完整 TLV 帧（[4B BE len]+outer+inner+data），
// 字节布局与原 sendAudioFrame 逐字节一致，消除原先每包 3 次独立切片分配。
func buildAudioTLVInto(dst, data []byte, seq uint32) []byte {
	innerLen := 24 + len(data)
	outerLen := 40 + innerLen
	total := 4 + outerLen
	if cap(dst) < total {
		dst = make([]byte, 0, total)
	} else {
		dst = dst[:0]
	}
	dst = append(dst, byte(outerLen>>24), byte(outerLen>>16), byte(outerLen>>8), byte(outerLen))
	dst = append(dst, camMagic...)
	dst = appendTLVInt(dst, 1) // msgtype=1
	dst = appendTLVInt(dst, 0) // f2=0
	dst = appendTLVInt(dst, seq)
	dst = appendTLVInt(dst, 1) // f4=1
	dst = append(dst, byte(innerLen), byte(innerLen>>8), byte(innerLen>>16), byte(innerLen>>24))
	dst = append(dst, camMagic...)
	dst = appendTLVInt(dst, 2) // streamType=2 (AUDIO)
	dst = appendTLVInt(dst, 0) // flag=0
	dst = appendTLVData(dst, data)
	return dst
}

// sendAudioFrameSeq 发送音频帧到设备（使用调用方指定的统一 seq，避免与视频帧 seq 冲突）。
func (cp *CameraPusher) sendAudioFrameSeq(conn net.Conn, data []byte, seq uint32) error {
	buf := getTLVBuf(68 + len(data))
	defer putTLVBuf(buf)
	pkt := buildAudioTLVInto(buf, data, seq)
	// 写前设超时，防设备失联时 Write 无限阻塞；错误上抛由调用方退出采集循环
	conn.SetWriteDeadline(time.Now().Add(2 * time.Second))
	_, err := conn.Write(pkt)
	return err
}

// sendAudioFrame 发送音频帧到设备（保留原签名供 darwin 共用，底层走单缓冲零拷贝拼装）。
func (cp *CameraPusher) sendAudioFrame(conn net.Conn, data []byte, seq *uint32) error {
	s := *seq
	*seq = s + 1
	return cp.sendAudioFrameSeq(conn, data, s)
}

// sendHandshake 发送设备握手包
func (cp *CameraPusher) sendHandshake(conn net.Conn) error {
	hs := make([]byte, 0, 64)
	hs = append(hs, 0x89, 0x87, 0x67, 0x65) // inner magic
	hs = appendTLVInt(hs, 1)
	hs = appendTLVInt(hs, 1)
	hs = appendTLVInt(hs, 1)
	hs = appendTLVInt(hs, 2)
	hs = appendTLVData(hs, []byte("hello"))

	var hdr [4]byte
	binary.BigEndian.PutUint32(hdr[:], uint32(len(hs)))
	pkt := append([]byte{0x89, 0x87, 0x67, 0x65}, hdr[:]...)
	pkt = append(pkt, hs...)
	_, err := conn.Write(pkt)
	return err
}

// parseTLVFields 解析 payload = magic(4) + 4×[len4][val4 LE]，返回 field1/seq/field3/field4。
// seq=第3个字段(偏移24)，method=第4个字段(偏移32)。
func parseTLVFields(p []byte) (field1, seq, method uint32, ok bool) {
	if len(p) < 40 || !bytes.Equal(p[:4], camMagic) {
		return 0, 0, 0, false
	}
	field1 = le32(p[8:12])
	seq = le32(p[24:28])
	method = le32(p[32:36])
	return field1, seq, method, true
}

// extractJSON 取 payload 中 data 段（偏移40 起，data 长度在偏移36）用于日志。
func extractJSON(p []byte) string {
	if len(p) < 40 {
		return ""
	}
	dl := int(le32(p[36:40]))
	if dl < 0 || 40+dl > len(p) {
		return ""
	}
	return string(p[40 : 40+dl])
}

// buildTLVResponse 构造对 method 请求的应答帧：[4B BE len] + magic + [2,1,seq,method] + JSON。
func buildTLVResponse(seq, method uint32) []byte {
	json := []byte(`{"code":200}`)
	if method == 100 {
		json = []byte(`{"code":200,"w":1280,"h":720,"rot":0}`)
	}
	payload := make([]byte, 0, 64+len(json))
	payload = append(payload, camMagic...)
	payload = appendTLVInt(payload, 2) // field1=2 → 应答
	payload = appendTLVInt(payload, 1)
	payload = appendTLVInt(payload, seq)
	payload = appendTLVInt(payload, method)
	payload = appendTLVData(payload, json)

	out := make([]byte, 4+len(payload))
	binary.BigEndian.PutUint32(out[:4], uint32(len(payload)))
	copy(out[4:], payload)
	return out
}
