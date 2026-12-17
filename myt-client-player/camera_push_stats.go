package main

import (
	"sync"
	"sync/atomic"
)

// camera_push_stats.go — 摄像头/麦克风推流轻量原子健康统计。
// 挂载到控制服务器 GET /stats，用于快速排查推流黑屏/无声/断连原因。

type CamPushStats struct {
	Active           atomic.Bool
	VideoFramesSent  atomic.Int64
	VideoBytesSent   atomic.Int64
	VideoErrors      atomic.Int64
	AudioPacketsSent atomic.Int64
	AudioBytesSent   atomic.Int64
	AudioErrors      atomic.Int64
	Reconnects       atomic.Int64
	CamW             atomic.Int32
	CamH             atomic.Int32

	mu         sync.RWMutex
	source     string
	chromaMode string
	lastError  string
}

type CamPushStatsSnapshot struct {
	Active           bool   `json:"active"`
	Source           string `json:"source"`
	ChromaMode       string `json:"chromaMode"`
	CamW             int32  `json:"camW"`
	CamH             int32  `json:"camH"`
	VideoFramesSent  int64  `json:"videoFramesSent"`
	VideoBytesSent   int64  `json:"videoBytesSent"`
	VideoErrors      int64  `json:"videoErrors"`
	AudioPacketsSent int64  `json:"audioPacketsSent"`
	AudioBytesSent   int64  `json:"audioBytesSent"`
	AudioErrors      int64  `json:"audioErrors"`
	Reconnects       int64  `json:"reconnects"`
	LastError        string `json:"lastError,omitempty"`
}

var pushStats CamPushStats

func (s *CamPushStats) BeginSession(src, chromaMode string) {
	s.Active.Store(true)
	s.VideoFramesSent.Store(0)
	s.VideoBytesSent.Store(0)
	s.VideoErrors.Store(0)
	s.AudioPacketsSent.Store(0)
	s.AudioBytesSent.Store(0)
	s.AudioErrors.Store(0)
	s.CamW.Store(0)
	s.CamH.Store(0)
	s.mu.Lock()
	s.source = src
	s.chromaMode = chromaMode
	s.lastError = ""
	s.mu.Unlock()
}

func (s *CamPushStats) EndSession() {
	s.Active.Store(false)
}

func (s *CamPushStats) SetError(msg string) {
	s.mu.Lock()
	s.lastError = msg
	s.mu.Unlock()
}

func (s *CamPushStats) Snapshot() CamPushStatsSnapshot {
	s.mu.RLock()
	src := s.source
	chroma := s.chromaMode
	lastErr := s.lastError
	s.mu.RUnlock()
	return CamPushStatsSnapshot{
		Active:           s.Active.Load(),
		Source:           src,
		ChromaMode:       chroma,
		CamW:             s.CamW.Load(),
		CamH:             s.CamH.Load(),
		VideoFramesSent:  s.VideoFramesSent.Load(),
		VideoBytesSent:   s.VideoBytesSent.Load(),
		VideoErrors:      s.VideoErrors.Load(),
		AudioPacketsSent: s.AudioPacketsSent.Load(),
		AudioBytesSent:   s.AudioBytesSent.Load(),
		AudioErrors:      s.AudioErrors.Load(),
		Reconnects:       s.Reconnects.Load(),
		LastError:        lastErr,
	}
}
