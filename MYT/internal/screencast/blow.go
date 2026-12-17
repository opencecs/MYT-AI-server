package screencast

// blow.go — 「自动吹一吹」：把指令经播放器本地控制 HTTP 接口（POST /mic_blow）
// 下发给 go_legacy，由播放器起一次纯音频短会话，注入合成吹气 PCM 到云机
// fkcam 虚拟麦克风。与 MCP winshot screenshot/close 同通道（127.0.0.1 控制口）。

import (
	"bytes"
	"fmt"
	"io"
	"net/http"
	"time"
)

// blowHTTPClient 吹一吹指令 HTTP 客户端（会话 0.9s + 握手余量）。
var blowHTTPClient = &http.Client{Timeout: 10 * time.Second}

// BlowToPlayer 对指定投屏的播放器发一次吹一吹指令。
// 未在投屏（含 tebox 无控制口的会话）返回错误，调用方提示先开投屏。
func (s *Service) BlowToPlayer(ref SlotRef) error {
	key := ref.String()
	s.mu.Lock()
	p, ok := s.projections[key]
	s.mu.Unlock()
	if !ok {
		return fmt.Errorf("projection not running: %s", key)
	}
	port := p.ControlPort()
	if port <= 0 {
		return fmt.Errorf("projection %s has no control port", key)
	}
	url := fmt.Sprintf("http://127.0.0.1:%d/mic_blow", port)
	resp, err := blowHTTPClient.Post(url, "application/json", bytes.NewReader(nil))
	if err != nil {
		return fmt.Errorf("player control request failed: %w", err)
	}
	defer resp.Body.Close()
	body, _ := io.ReadAll(io.LimitReader(resp.Body, 4096))
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("player mic_blow %d: %s", resp.StatusCode, string(body))
	}
	return nil
}
