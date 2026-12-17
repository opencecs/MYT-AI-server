//go:build !linux

package main

import (
	"bufio"
	"bytes"
	"encoding/binary"
	"fmt"
	"io"
	"net"
	"sync"
	"sync/atomic"
	"time"
)

// camera_push_encoder_proto.go — camEncoder 与设备的协议交互层（平台共享）：
// 设备消息读循环、RPC 应答、我方消息/SPS/PPS/帧发送。
// windows 数据源 = ffmpeg h264 pipe；darwin 数据源 = VTCompressionSession 回调。

// camEncoder 自研推流器（推流唯一路径，WindowsPusher 已退役）。
// 数据流：ffmpeg(dshow MJPEG 1280x720 采集 → full-range 数值直通 → libx264)
//
//	→ Annex-B stdout → AU 拆分 → TLV 组帧 → 设备 camera TCP 口
//
// 协议时序按真实抓包复刻（2026-08-28 假设备 5MB dump）：
//
//	hello(seq=1, 等 ack 'f' 5s) → ffmpeg 启动 → SPS/PPS 消息(seq=2) →
//	设备 RPC100 应答(真实分辨率)+补发 SPS/PPS(seq=3) → 帧消息(seq≥4)
//
// 色彩（WP 复刻结论）：WP 的 sws_getContext(dst=yuv420p) 因 yuvj420p→yuv420p
// 同布局走直通、不压缩 range（高亮直铺到 255，直方图实证），输出 = full 数值
// + yuv420p 编码 + 无色彩 VUI；legacy 模式用 format=yuv420p 复刻同行为，
// 并在 Go 侧剥掉 x264 传播的 full-range VUI（stripSpsVui）。
type camEncoder struct {
	cp       *CameraPusher
	h        *runHandle // 本次会话专属 handle（断连/写失败时只停本会话，不无锁读 cp.video 误杀新路）
	conn     net.Conn
	writeMu  sync.Mutex
	writeBuf []byte // writeMu 保护的复用发送缓冲，消除每帧 3 次整帧分配
	seq      int32  // 我方消息 seq 计数器（hello 占 1，SPS/PPS/帧/同连接音频统一递增）

	helloCh   chan struct{} // hello ack 校验通过后 close
	helloOnce sync.Once     // 防设备重复回 hello ack 导致二次 close panic
	sizeCh    chan struct{} // 从 stderr 解析到摄像头真实分辨率后 close
	sizeOnce  sync.Once

	mu     sync.Mutex
	spsPPS []byte // 缓存最新 Annex-B SPS+PPS（RPC100 应答时补发）
	camW   int32
	camH   int32

	// chromaMode 色彩模式，默认 tv（真 limited BT.601，匹配设备端 TLV 解码管线）：
	// tv      = 真 limited（Y 16-235 + UV 16-240，匹配 Android MediaCodec 默认 limited 解释，修复偏黄发暗）；
	// legacy  = 1280x720 + full-range 数值直通（不压缩）+ 剥掉色彩 VUI；
	// full    = full-range 直通 + full VUI（读 VUI 的镜像按 full 解释）；
	// limited = 混合流（Y full + UV 压 16-240）——个别镜像的逃生门。
	// 可经 %TEMP%/myt-cam/chroma_<ip>_<port>.txt 按坑位覆盖，见 loadChromaMode。
	chromaMode string
}

// nextSeq 返回本次连接递增的唯一 TLV 序列号（视频帧与同连接音频共用，消除 seq 冲突）。
func (e *camEncoder) nextSeq() uint32 {
	return uint32(atomic.AddInt32(&e.seq, 1))
}

func (e *camEncoder) markHelloAck() {
	e.helloOnce.Do(func() {
		if e.helloCh != nil {
			close(e.helloCh)
		}
	})
}

func (e *camEncoder) markSizeReady() {
	e.sizeOnce.Do(func() {
		if e.sizeCh != nil {
			close(e.sizeCh)
		}
	})
}

// stopSession 仅中止本 camEncoder 所属的会话，绝不触碰 cp.video（防切源竞态误杀新路）。
func (e *camEncoder) stopSession() {
	if e.h != nil {
		e.h.requestStop()
	}
	if e.conn != nil {
		_ = e.conn.Close()
	}
}

// serveDevice 设备消息唯一读协程：hello ack 校验 + RPC 请求应答。
// 报文：[4B BE len][payload]，payload = magic + 4×TLVInt + TLVData。
// int1=2 是设备对我方同步消息的应答；int1=1 是设备主动 RPC 请求。
func (e *camEncoder) serveDevice(stopCh <-chan struct{}) {
	br := bufio.NewReaderSize(e.conn, 4096)
	var hdr [4]byte
	for {
		select {
		case <-stopCh:
			return
		default:
		}
		if _, err := io.ReadFull(br, hdr[:]); err != nil {
			select {
			case <-stopCh:
			default:
				logf("[enc] device reader closed: %v", err)
				pushStats.SetError("device read: " + err.Error())
				e.stopSession()
			}
			return
		}
		n := binary.BigEndian.Uint32(hdr[:])
		if n == 0 {
			continue // 空心跳
		}
		if n > 65536 {
			logf("[enc] rpc bad frame len=%d, abort reader", n)
			pushStats.SetError(fmt.Sprintf("bad rpc frame len=%d", n))
			e.stopSession()
			return
		}
		payload := make([]byte, n)
		if _, err := io.ReadFull(br, payload); err != nil {
			select {
			case <-stopCh:
			default:
				e.stopSession()
			}
			return
		}
		field1, seq, method, ok := parseTLVFields(payload)
		if !ok {
			continue
		}
		switch {
		case field1 == 2 && method == 2:
			// hello ack：只校验 data 首字节 'f'（原程序同款逻辑）；sync.Once 防重复 ack panic
			if j := extractJSON(payload); j != "" && j[0] == 'f' {
				logf("[enc] hello ack ok")
				e.markHelloAck()
			} else {
				logf("[enc] hello ack invalid: %q", j)
			}
		case field1 == 2 && method == 1:
			// SPS/PPS 消息的设备应答（原程序以 f2=1 同步等待此应答，设备必回）
			logf("[enc] sps/pps device ack seq=%d", seq)
		case field1 == 1:
			e.handleRPC(seq, method)
		}
	}
}

// handleRPC 应答设备 RPC 请求。
// 100=开摄像头：应答摄像头真实分辨率（rot 恒 0）+ 补发缓存 SPS/PPS
// （原程序行为，抓包中 seq=3 的 SPS/PPS 即来源于此）。
// 101/102：应答 {"code":200}。注：原程序 102 落空串分支不应答，
// 我方保留应答以 arm 设备音频注入通道（纯音频路既有修复，风险低）。
func (e *camEncoder) handleRPC(seq, method uint32) {
	logf("[enc] device rpc method=%d seq=%d", method, seq)
	switch method {
	case 100:
		e.waitForSize(2 * time.Second)
		e.mu.Lock()
		w, hh := e.camW, e.camH
		cached := make([]byte, len(e.spsPPS))
		copy(cached, e.spsPPS)
		e.mu.Unlock()
		if w <= 0 || hh <= 0 {
			w, hh = 1280, 720 // dshow 未回报时的兜底（请求值）
		}
		e.writeRPCReply(seq, method, fmt.Sprintf(`{"code":200,"w":%d,"h":%d,"rot":0}`, w, hh))
		if len(cached) > 8 {
			e.sendSPSPPS(cached)
		}
	// 103=虚拟麦克风全部关闭通知：fkcam SysCall timeout=-1 无限等待，
	// 必须应答否则设备端调用线程挂死（同 101/102 先例）。
	case 101, 102, 103:
		e.writeRPCReply(seq, method, `{"code":200}`)
	}
}

func (e *camEncoder) waitForSize(dur time.Duration) {
	select {
	case <-e.sizeCh:
	case <-time.After(dur):
	}
}

// writeRPCReply 构造 RPC 应答：[4B BE len] + magic + [2,1,seq,method] + JSON。
func (e *camEncoder) writeRPCReply(seq uint32, method uint32, jsonStr string) {
	payload := make([]byte, 0, 64+len(jsonStr))
	payload = append(payload, camMagic...)
	payload = appendTLVInt(payload, 2) // int1=2 → 应答
	payload = appendTLVInt(payload, 1)
	payload = appendTLVInt(payload, seq)
	payload = appendTLVInt(payload, method)
	payload = appendTLVData(payload, []byte(jsonStr))
	out := make([]byte, 4+len(payload))
	binary.BigEndian.PutUint32(out[:4], uint32(len(payload)))
	copy(out[4:], payload)
	e.writeMu.Lock()
	// 写前设超时防失联阻塞（写错误仅记日志：主循环下一次 sendMessage 会触发断连退出）
	e.conn.SetWriteDeadline(time.Now().Add(2 * time.Second))
	_, err := e.conn.Write(out)
	e.writeMu.Unlock()
	if err != nil {
		logf("[enc] rpc reply write: %v", err)
	}
}

// buildVideoTLVInto 在单块复用缓冲里一次性拼装完整视频 TLV 帧（[4B BE len]+outer+inner+block），
// 字节布局与旧 sendInner+sendMessage 逐字节一致，消除每帧 3 次整帧分配与拷贝。
func buildVideoTLVInto(dst []byte, f2, seq, f4, kind uint32, block []byte) []byte {
	innerLen := 24 + len(block)
	payloadLen := 40 + innerLen
	total := 4 + payloadLen
	if cap(dst) < total {
		dst = make([]byte, 0, total)
	} else {
		dst = dst[:0]
	}
	dst = append(dst, byte(payloadLen>>24), byte(payloadLen>>16), byte(payloadLen>>8), byte(payloadLen))
	dst = append(dst, camMagic...)
	dst = appendTLVInt(dst, 1)
	dst = appendTLVInt(dst, f2)
	dst = appendTLVInt(dst, seq)
	dst = appendTLVInt(dst, f4)
	dst = append(dst, byte(innerLen), byte(innerLen>>8), byte(innerLen>>16), byte(innerLen>>24))
	dst = append(dst, camMagic...)
	dst = appendTLVInt(dst, 1)
	dst = appendTLVInt(dst, kind)
	bl := len(block)
	dst = append(dst, byte(bl), byte(bl>>8), byte(bl>>16), byte(bl>>24))
	dst = append(dst, block...)
	return dst
}

// sendInner 构造 inner = magic + [1, kind] + blockLen(LE) + block 并直接写入复用发送缓冲。
// kind: 1=SPS/PPS 消息, 0=帧消息（与抓包一致）。
func (e *camEncoder) sendInner(kind uint32, block []byte) {
	seq := e.nextSeq()
	e.writeMu.Lock()
	e.writeBuf = buildVideoTLVInto(e.writeBuf, 0, seq, 1, kind, block)
	// 写前设超时防设备失联时 Write 无限阻塞、ffmpeg 产出积压
	e.conn.SetWriteDeadline(time.Now().Add(2 * time.Second))
	n, err := e.conn.Write(e.writeBuf)
	// 极端大帧后释放过大的复用缓冲，避免长占 GOMEMLIMIT
	if cap(e.writeBuf) > tlvPoolMaxCap {
		e.writeBuf = nil
	}
	e.writeMu.Unlock()
	if err != nil {
		logf("[enc] send seq=%d failed: %v", seq, err)
		pushStats.VideoErrors.Add(1)
		pushStats.SetError("video write: " + err.Error())
		e.stopSession()
		return
	}
	if kind == 0 {
		pushStats.VideoFramesSent.Add(1)
	}
	pushStats.VideoBytesSent.Add(int64(n))
}

func (e *camEncoder) sendSPSPPS(block []byte) {
	// 仅 legacy 模式剥掉 ffmpeg 7.1 wrapper 传播进来的 full-range VUI（复刻 WP 裸流）；
	// tv 模式已显式标齐 BT.601 Limited VUI，完整保留以兼容读 VUI 的解码管线。
	if e.chromaMode == "legacy" {
		if nb := stripSpsVuiBlock(block); len(nb) != 0 && !bytes.Equal(nb, block) {
			block = nb
		}
	}
	// 每次参数集变化均更新缓存（而非仅空时写一次），确保 RPC100 补发始终是最新 SPS/PPS
	e.mu.Lock()
	if !bytes.Equal(e.spsPPS, block) {
		e.spsPPS = append(e.spsPPS[:0], block...)
	}
	e.mu.Unlock()
	e.sendInner(1, block)
}

// stripSpsVuiBlock 把 SPS/PPS block 里 SPS NAL 的色彩 VUI 剥掉（其余原样）。
func stripSpsVuiBlock(block []byte) []byte {
	if len(block) < 8 {
		return block
	}
	sc := 3 // 000001
	if block[2] != 1 {
		if len(block) < 9 || block[3] != 1 {
			return block
		}
		sc = 4 // 00000001
	}
	if block[sc]&0x1f != 7 {
		return block
	}
	pos, _ := findStartCode(block, sc+1)
	if pos < 0 {
		return block
	}
	orig := block[sc+1 : pos]
	newSPS := stripSpsVui(orig)
	if len(newSPS) == 0 || bytes.Equal(newSPS, orig) {
		return block
	}
	out := make([]byte, 0, len(block)+8)
	out = append(out, block[:sc+1]...)
	out = append(out, newSPS...)
	out = append(out, block[pos:]...)
	return out
}

func (e *camEncoder) sendFrame(block []byte) {
	e.sendInner(0, block)
}
