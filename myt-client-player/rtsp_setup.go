package main

import (
	"bytes"
	"strings"
	"time"

	gortsplib "github.com/bluenviron/gortsplib/v5"
	"github.com/bluenviron/gortsplib/v5/pkg/description"
	"github.com/bluenviron/gortsplib/v5/pkg/format"
	"github.com/bluenviron/gortsplib/v5/pkg/format/rtph264"
	"github.com/pion/rtp"
)

// fixBadAACConfig replaces zero or near-zero AAC config values in an fmtp line.
// e.g. "config=0" or "config=0000" -> "config=1210"
func fixBadAACConfig(line string) string {
	const marker = "config="
	idx := strings.Index(line, marker)
	if idx < 0 {
		return line
	}
	start := idx + len(marker)
	end := start
	for end < len(line) && line[end] != ';' && line[end] != ' ' && line[end] != '\r' {
		end++
	}
	val := line[start:end]
	allZero := len(val) > 0
	for _, ch := range val {
		if ch != '0' {
			allZero = false
			break
		}
	}
	if allZero {
		return line[:start] + "1210" + line[end:]
	}
	return line
}

// sanitizeSDP modifies SDP media sections so gortsplib can parse them:
//  1. "lgcmd" media type -> renamed to "application" (gortsplib rejects unknown types)
//  2. Audio sections with bad AAC config (config=0) -> fixed to config=1210
func sanitizeSDP(sdp []byte) []byte {
	type section struct {
		lines     []string
		isAudio   bool
		isLgcmd   bool
		badConfig bool
		unknown   bool
	}

	var sections []section
	var cur *section
	var headerLines []string

	for line := range strings.SplitSeq(string(sdp), "\n") {
		trimmed := strings.TrimSpace(line)

		if strings.HasPrefix(trimmed, "m=") {
			sections = append(sections, section{})
			cur = &sections[len(sections)-1]

			fields := strings.Fields(strings.TrimPrefix(trimmed, "m="))
			if len(fields) > 0 {
				switch fields[0] {
				case "lgcmd":
					cur.isLgcmd = true
					cur.lines = append(cur.lines, "m=application "+strings.Join(fields[1:], " "))
				default:
					cur.unknown = true
					cur.lines = append(cur.lines, line)
				case "audio":
					cur.isAudio = true
					cur.lines = append(cur.lines, line)
				case "video", "application", "metadata", "text":
					cur.lines = append(cur.lines, line)
				}
			} else {
				cur.lines = append(cur.lines, line)
			}
		} else if cur != nil {
			if cur.isAudio && strings.HasPrefix(trimmed, "a=fmtp:") && strings.Contains(trimmed, "config=") {
				fixed := fixBadAACConfig(trimmed)
				if fixed != trimmed {
					cur.badConfig = true
					cur.lines = append(cur.lines, fixed)
					continue
				}
			}
			cur.lines = append(cur.lines, line)
		} else {
			headerLines = append(headerLines, line)
		}
	}

	out := make([]byte, 0, len(sdp)+64)
	for _, l := range headerLines {
		out = append(out, l...)
		out = append(out, '\n')
	}

	for i, s := range sections {
		if s.unknown && !s.isLgcmd {
			logf("[rtsp] sanitizeSDP: dropping unknown section %d\n", i)
			continue
		}
		for _, l := range s.lines {
			out = append(out, l...)
			out = append(out, '\n')
		}
	}

	return out
}

func (r *RTSPClient) setupH264(c *gortsplib.Client, desc *description.Session, medi *description.Media, forma *format.H264) error {
	rtpDec, err := forma.CreateDecoder()
	if err != nil {
		return err
	}

	if r.OnH264Frame != nil {
		var nalus [][]byte
		if forma.SPS != nil {
			nalus = append(nalus, forma.SPS)
		}
		if forma.PPS != nil {
			nalus = append(nalus, forma.PPS)
		}
		if len(nalus) > 0 {
			r.OnH264Frame(nalus, 0)
		}
	}

	_, err = c.Setup(desc.BaseURL, medi, 0, 0)
	if err != nil {
		return err
	}

	var seqTracker rtpSeqTracker
	c.OnPacketRTP(medi, forma, func(pkt *rtp.Packet) {
		// 仅追踪 H.264 视频轨 RTP 序号连续性，精准触发视频帧门控（不受音频/lgcmd 干扰）
		if lost := seqTracker.Observe(pkt.SequenceNumber); lost > 0 {
			gateOnPacketsLost(lost)
		}
		nalus, err := rtpDec.Decode(pkt)
		if err != nil {
			// 静默 return 原路径保留（ErrMorePacketsNeeded 是正常分片等待）；
			// 其余错误（分片重组失败等）意味着参考链数据缺口，计数进帧门控
			// 状态机（frame_gate.go），与丢包等价处理。
			if err != rtph264.ErrMorePacketsNeeded {
				gateOnDecodeError()
			}
			return
		}

		r.mu.Lock()
		client := r.c
		r.mu.Unlock()
		var pts time.Duration
		if client != nil {
			if ptsNanos, ok := client.PacketPTS(medi, pkt); ok {
				pts = time.Duration(ptsNanos)
			}
		}

		if r.OnH264Frame != nil {
			r.OnH264Frame(splitCompositeNALUs(nalus), pts)
		}
	})

	return nil
}

var annexBStart3 = []byte{0, 0, 1}

// splitCompositeNALUs 拆分可能包含多个 Annex-B 起始码的复合 NALU。
// 背景：采集端 MediaCodec 会将 SPS+PPS+IDR 合并在单个 buffer 输出，
// LGVideoSource::deliverFrame 仅剥离最开头的一个 start code 就交由 RTP 发出，
// 导致解出的单个 NALU 以 SPS(7) 开头、内部夹杂 00 00 00 01 + PPS + 00 00 00 01 + IDR。
// 若不拆分，下游 h264IsKeyFrame 只查 n[0]&0x1F 会把关键帧误判为非关键帧（触发门控误丢弃）
// 且 captureSpsPps 会把整帧 IDR 误当成 SPS 缓存。
// 快路径：绝大多数正常单 NALU 不含 0x000001，零内存分配原样返回。
func splitCompositeNALUs(nalus [][]byte) [][]byte {
	needSplit := false
	for _, n := range nalus {
		if len(n) >= 4 && bytes.Index(n[1:], annexBStart3) >= 0 {
			needSplit = true
			break
		}
	}
	if !needSplit {
		return nalus
	}
	out := make([][]byte, 0, len(nalus)+2)
	for _, n := range nalus {
		out = appendSplitAnnexB(out, n)
	}
	return out
}

// appendSplitAnnexB 按 3/4 字节 Annex-B 起始码拆分单个切片并追加所有非空子 NALU。
func appendSplitAnnexB(dst [][]byte, data []byte) [][]byte {
	// 剥掉可能残留的前导起始码
	for len(data) >= 3 {
		if len(data) >= 4 && data[0] == 0 && data[1] == 0 && data[2] == 0 && data[3] == 1 {
			data = data[4:]
			continue
		}
		if data[0] == 0 && data[1] == 0 && data[2] == 1 {
			data = data[3:]
			continue
		}
		break
	}
	for len(data) > 0 {
		idx := bytes.Index(data, annexBStart3)
		if idx < 0 {
			dst = append(dst, data)
			break
		}
		end := idx
		if end > 0 && data[end-1] == 0 {
			end-- // 4 字节起始码 00 00 00 01
		}
		if end > 0 {
			dst = append(dst, data[:end])
		}
		data = data[idx+3:]
	}
	return dst
}

func (r *RTSPClient) setupAAC(c *gortsplib.Client, desc *description.Session, medi *description.Media, forma *format.MPEG4Audio) error {
	_, err := c.Setup(desc.BaseURL, medi, 0, 0)
	if err != nil {
		return err
	}

	r.aacSampleRate = forma.ClockRate()
	r.aacChannels = 2
	if forma.Config != nil {
		r.aacChannels = forma.Config.ChannelCount
	}

	rtpDec, err := forma.CreateDecoder()
	if err != nil {
		return err
	}

	c.OnPacketRTP(medi, forma, func(pkt *rtp.Packet) {
		aus, err := rtpDec.Decode(pkt)
		if err != nil {
			return
		}
		for _, au := range aus {
			if r.OnAACFrame != nil {
				r.OnAACFrame(au)
			}
		}
	})

	return nil
}

func (r *RTSPClient) setupLgcmd(c *gortsplib.Client, desc *description.Session, medi *description.Media, forma *format.Generic) error {
	_, err := c.Setup(desc.BaseURL, medi, 0, 0)
	if err != nil {
		return err
	}

	c.OnPacketRTP(medi, forma, func(pkt *rtp.Packet) {
		if r.OnLgcmdData != nil && len(pkt.Payload) > 0 {
			r.OnLgcmdData(pkt.Payload)
		}
	})

	return nil
}
