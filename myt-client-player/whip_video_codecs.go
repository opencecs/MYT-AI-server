//go:build windows

package main

// whip_video_codecs.go — WHIP 路 MediaEngine 的视频编解码注册表。
//
// 逐字复刻自 pion webrtc v4 默认注册表
// (vendor/github.com/pion/webrtc/v4/mediaengine.go RegisterDefaultCodecs)：
// pion 没有提供「裁剪单一编码」的 setter（MediaEngine 的 codec 列表为私有字段），
// 要让 offer 音频 m-line 只含 PCMU 就必须整体替换 MediaEngine，视频侧原样保留
// 以保证视频协商行为与默认（TLV 时代验证过的）完全一致。升级 vendor 时此表
// 需对照上游 diff。

import (
	"github.com/pion/rtp"
	"github.com/pion/webrtc/v4"
)

// whipVideoRTCPFeedback 与上游 videoRTCPFeedback 一致。
var whipVideoRTCPFeedback = []webrtc.RTCPFeedback{
	{Type: "goog-remb"}, {Type: "ccm", Parameter: "fir"}, {Type: "nack"}, {Type: "nack", Parameter: "pli"},
}

// whipVideoCodecs 与上游默认视频编解码表逐字一致（含 RTX apt 关联与 PT 分配）。
var whipVideoCodecs = []webrtc.RTPCodecParameters{
	{
		RTPCodecCapability: webrtc.RTPCodecCapability{MimeType: webrtc.MimeTypeVP8, ClockRate: 90000, RTCPFeedback: whipVideoRTCPFeedback},
		PayloadType:        96,
	},
	{
		RTPCodecCapability: webrtc.RTPCodecCapability{MimeType: webrtc.MimeTypeRTX, ClockRate: 90000, SDPFmtpLine: "apt=96"},
		PayloadType:        97,
	},
	{
		RTPCodecCapability: webrtc.RTPCodecCapability{
			MimeType: webrtc.MimeTypeH264, ClockRate: 90000,
			SDPFmtpLine:   "level-asymmetry-allowed=1;packetization-mode=1;profile-level-id=42001f",
			RTCPFeedback: whipVideoRTCPFeedback,
		},
		PayloadType: 102,
	},
	{
		RTPCodecCapability: webrtc.RTPCodecCapability{MimeType: webrtc.MimeTypeRTX, ClockRate: 90000, SDPFmtpLine: "apt=102"},
		PayloadType:        103,
	},
	{
		RTPCodecCapability: webrtc.RTPCodecCapability{
			MimeType: webrtc.MimeTypeH264, ClockRate: 90000,
			SDPFmtpLine:   "level-asymmetry-allowed=1;packetization-mode=0;profile-level-id=42001f",
			RTCPFeedback: whipVideoRTCPFeedback,
		},
		PayloadType: 104,
	},
	{
		RTPCodecCapability: webrtc.RTPCodecCapability{MimeType: webrtc.MimeTypeRTX, ClockRate: 90000, SDPFmtpLine: "apt=104"},
		PayloadType:        105,
	},
	{
		RTPCodecCapability: webrtc.RTPCodecCapability{
			MimeType: webrtc.MimeTypeH264, ClockRate: 90000,
			SDPFmtpLine:   "level-asymmetry-allowed=1;packetization-mode=1;profile-level-id=42e01f",
			RTCPFeedback: whipVideoRTCPFeedback,
		},
		PayloadType: 106,
	},
	{
		RTPCodecCapability: webrtc.RTPCodecCapability{MimeType: webrtc.MimeTypeRTX, ClockRate: 90000, SDPFmtpLine: "apt=106"},
		PayloadType:        107,
	},
	{
		RTPCodecCapability: webrtc.RTPCodecCapability{
			MimeType: webrtc.MimeTypeH264, ClockRate: 90000,
			SDPFmtpLine:   "level-asymmetry-allowed=1;packetization-mode=0;profile-level-id=42e01f",
			RTCPFeedback: whipVideoRTCPFeedback,
		},
		PayloadType: 108,
	},
	{
		RTPCodecCapability: webrtc.RTPCodecCapability{MimeType: webrtc.MimeTypeRTX, ClockRate: 90000, SDPFmtpLine: "apt=108"},
		PayloadType:        109,
	},
	{
		RTPCodecCapability: webrtc.RTPCodecCapability{
			MimeType: webrtc.MimeTypeH264, ClockRate: 90000,
			SDPFmtpLine:   "level-asymmetry-allowed=1;packetization-mode=1;profile-level-id=4d001f",
			RTCPFeedback: whipVideoRTCPFeedback,
		},
		PayloadType: 127,
	},
	{
		RTPCodecCapability: webrtc.RTPCodecCapability{MimeType: webrtc.MimeTypeRTX, ClockRate: 90000, SDPFmtpLine: "apt=127"},
		PayloadType:        125,
	},
	{
		RTPCodecCapability: webrtc.RTPCodecCapability{
			MimeType: webrtc.MimeTypeH264, ClockRate: 90000,
			SDPFmtpLine:   "level-asymmetry-allowed=1;packetization-mode=0;profile-level-id=4d001f",
			RTCPFeedback: whipVideoRTCPFeedback,
		},
		PayloadType: 39,
	},
	{
		RTPCodecCapability: webrtc.RTPCodecCapability{MimeType: webrtc.MimeTypeRTX, ClockRate: 90000, SDPFmtpLine: "apt=39"},
		PayloadType:        40,
	},
	{
		RTPCodecCapability: webrtc.RTPCodecCapability{MimeType: webrtc.MimeTypeH265, ClockRate: 90000, RTCPFeedback: whipVideoRTCPFeedback},
		PayloadType:        116,
	},
	{
		RTPCodecCapability: webrtc.RTPCodecCapability{MimeType: webrtc.MimeTypeRTX, ClockRate: 90000, SDPFmtpLine: "apt=116"},
		PayloadType:        117,
	},
	{
		RTPCodecCapability: webrtc.RTPCodecCapability{MimeType: webrtc.MimeTypeAV1, ClockRate: 90000, RTCPFeedback: whipVideoRTCPFeedback},
		PayloadType:        45,
	},
	{
		RTPCodecCapability: webrtc.RTPCodecCapability{MimeType: webrtc.MimeTypeRTX, ClockRate: 90000, SDPFmtpLine: "apt=45"},
		PayloadType:        46,
	},
	{
		RTPCodecCapability: webrtc.RTPCodecCapability{MimeType: webrtc.MimeTypeVP9, ClockRate: 90000, SDPFmtpLine: "profile-id=0", RTCPFeedback: whipVideoRTCPFeedback},
		PayloadType:        98,
	},
	{
		RTPCodecCapability: webrtc.RTPCodecCapability{MimeType: webrtc.MimeTypeRTX, ClockRate: 90000, SDPFmtpLine: "apt=98"},
		PayloadType:        99,
	},
	{
		RTPCodecCapability: webrtc.RTPCodecCapability{MimeType: webrtc.MimeTypeVP9, ClockRate: 90000, SDPFmtpLine: "profile-id=2", RTCPFeedback: whipVideoRTCPFeedback},
		PayloadType:        100,
	},
	{
		RTPCodecCapability: webrtc.RTPCodecCapability{MimeType: webrtc.MimeTypeRTX, ClockRate: 90000, SDPFmtpLine: "apt=100"},
		PayloadType:        101,
	},
	{
		RTPCodecCapability: webrtc.RTPCodecCapability{
			MimeType: webrtc.MimeTypeH264, ClockRate: 90000,
			SDPFmtpLine:   "level-asymmetry-allowed=1;packetization-mode=1;profile-level-id=64001f",
			RTCPFeedback: whipVideoRTCPFeedback,
		},
		PayloadType: 112,
	},
	{
		RTPCodecCapability: webrtc.RTPCodecCapability{MimeType: webrtc.MimeTypeRTX, ClockRate: 90000, SDPFmtpLine: "apt=112"},
		PayloadType:        113,
	},
}

// buildWhipMediaEngine 自定义 MediaEngine：视频=默认注册表，音频=仅 PCMU。
// 音频只注册 PCMU（PT 0）是硬约束：fkcam（libwebrtc）作为 answerer 优先选
// offer 中的首个音频编码，若带 opus 会选 opus 造成编解码错配。
func buildWhipMediaEngine() (*webrtc.MediaEngine, error) {
	m := &webrtc.MediaEngine{}
	for _, c := range whipVideoCodecs {
		if err := m.RegisterCodec(c, webrtc.RTPCodecTypeVideo); err != nil {
			return nil, err
		}
	}
	pcmu := webrtc.RTPCodecParameters{
		RTPCodecCapability: webrtc.RTPCodecCapability{MimeType: webrtc.MimeTypePCMU, ClockRate: 8000},
		PayloadType:        rtp.PayloadTypePCMU,
	}
	if err := m.RegisterCodec(pcmu, webrtc.RTPCodecTypeAudio); err != nil {
		return nil, err
	}
	return m, nil
}
