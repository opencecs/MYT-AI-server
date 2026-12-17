package util

// apienvelope.go — HTTP API 响应信封解析的统一实现。
//
// 收敛前有 5 套解析（sdkapi parseAPIResponse / v4host unwrapEnvelope /
// v2host 内联 struct / mytos isSuccess / eventws·v4ws WS 帧）。
// 信封形态：{"code":..., "msg"/"message":..., "data":...}，code 可能是
// 数字或字符串（设备固件两代格式并存）。端点差异用 EnvelopeOpts 声明。
//
// eventws/v4ws 是 WS 帧协议（帧类型路由，非 code 信封），语义不同，未纳入。

import (
	"bytes"
	"encoding/json"
	"fmt"
)

// EnvelopeOpts 信封解析选项（各端点差异声明处）。
type EnvelopeOpts struct {
	// OKCodes 成功 code 集合（数字/字符串形态都按此判定）。
	// 如设备 SDK 用 {0, 200}，V4 tebox 用 {0}。nil 时默认 {0, 200}。
	OKCodes []int
	// NoCodeIsData 无 code 字段时把整个 body 当数据返回（V4 兼容非标准响应）。
	NoCodeIsData bool
	// EmptyBodyOK 空 body 视为成功（部分设备操作无响应体）。false 时空 body 报错。
	EmptyBodyOK bool
	// MessageField 无 err 时取的提示字段（默认兼容 msg/message）。
	// 保留字段以备固件新增字段名，当前统一兼容双字段。
	_ struct{}
}

// okCodeSet 把 opts.OKCodes 转判定集合（nil 默认 {0,200}）。
func (o EnvelopeOpts) okCodeSet() map[int]bool {
	if len(o.OKCodes) == 0 {
		return map[int]bool{0: true, 200: true}
	}
	m := make(map[int]bool, len(o.OKCodes))
	for _, c := range o.OKCodes {
		m[c] = true
	}
	return m
}

// Envelope 解析后的响应信封。
type Envelope struct {
	// Code 原始 code（数字/字符串/nil）。
	Code any `json:"-"`
	// Msg 错误/提示消息（msg/message 双字段兼容，message 优先——设备 SDK V3 用它）。
	Msg string `json:"-"`
	// Data 成功时的 data 字段原始 JSON（无 data 为 nil）。
	Data json.RawMessage `json:"-"`
	// HasCode body 是否带 code 字段（NoCodeIsData 判定用）。
	HasCode bool `json:"-"`
}

// envelopeWire 信封 wire 形态。
type envelopeWire struct {
	Code    json.RawMessage `json:"code"`
	Msg     string          `json:"msg"`
	Message string          `json:"message"` // 设备 SDK V3 使用 "message"
	Data    json.RawMessage `json:"data"`
}

// Msg 取错误提示：message 优先，fallback msg。
func (e *Envelope) Msg2() string {
	if e.Msg != "" {
		return e.Msg
	}
	return ""
}

// ParseEnvelope 解析 HTTP API 响应信封。
//
// 返回的 Envelope 供调用方按需取 data / 拼错误消息；判定失败返回 error，
// 错误消息含 code 与提示（各调用方错误文案原本不同，保持调用方自行包装——
// 这里只给"code=%v message=%s"标准片段以避免 5 套措辞漂移后无法 grep）。
func ParseEnvelope(body []byte, opts EnvelopeOpts) (*Envelope, error) {
	if len(bytes.TrimSpace(body)) == 0 {
		if opts.EmptyBodyOK {
			return &Envelope{}, nil
		}
		return nil, fmt.Errorf("响应体为空")
	}
	var w envelopeWire
	if err := json.Unmarshal(body, &w); err != nil {
		preview := string(body)
		if len(preview) > 200 {
			preview = preview[:200] + "..."
		}
		return nil, fmt.Errorf("解析API响应失败: %w (body: %s)", err, preview)
	}
	env := &Envelope{
		Msg:     w.Message,
		Data:    w.Data,
		HasCode: len(w.Code) > 0,
	}
	if env.Msg == "" {
		env.Msg = w.Msg
	}
	if len(w.Code) > 0 {
		var code any
		_ = json.Unmarshal(w.Code, &code)
		env.Code = code
	}
	// 无 code 字段：调用方声明 NoCodeIsData 时直接当数据体（V4 兼容非标准响应）
	if !env.HasCode {
		if opts.NoCodeIsData {
			env.Data = body
			return env, nil
		}
		return nil, fmt.Errorf("响应缺少 code 字段: %.200s", body)
	}
	if !opts.okCodeSet()[codeInt(env.Code)] {
		return env, fmt.Errorf("code=%v message=%s", env.Code, env.Msg)
	}
	return env, nil
}

// codeInt 把 code 归一为 int（数字/字符串/nil→0）；无法解析返回 -1（必不成功）。
func codeInt(code any) int {
	switch v := code.(type) {
	case float64:
		return int(v)
	case int:
		return v
	case string:
		var n int
		if _, err := fmt.Sscanf(v, "%d", &n); err == nil {
			return n
		}
		return -1
	case nil:
		return 0
	default:
		return -1
	}
}
