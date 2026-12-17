// Package v4host V4 主机（tebox 栈）客户端：主机扫描/探测、实例增删改查、
// 截图与 ROM 管理，走 8088 REST（Basic Auth）。
package v4host

// --- V4 媒体端口（tebox 投屏连接参数）---
//
// 「云机」实例的投屏端口由 GET /android 的 host_ports 下发（创建即定、重启不变、
// 删除回收），不再需要客户端推导；非云机实例 host_ports=null，按固定端口 9901/9904/9905
// 连接（上游 v0.9.0 起单套 tebox 栈，/backend/list 已删除，旧的「后端 gRPC 端口
// 偏移推导媒体端口」公式随之作废——backend 字段语义固化为 "default"）。

// CastPorts 一组 tebox 全局媒体端口（播放器直连，与实例内部 cast_port 无关）。
type CastPorts struct {
	Video int // 视频 TCP（握手 TEBOX-CAST/1）
	Audio int // 音频 TCP（握手 TEBOX-AUDIO/1）
	Ctrl  int // 控制 TCP+UDP（UDP 无握手，事件自带 id/seq）
}

// 默认后端（gRPC 50051）的媒体端口，即上游 tebox 的全局端口。
const (
	DefaultCastVideoPort = 9901
	DefaultCastAudioPort = 9904
	DefaultCastCtrlPort  = 9905
)

// HostPorts 一组 host 侧映射端口（GET /android 的 host_ports 字段，云机实例才有：
// 非云机 host_ports=null，播放器回落固定端口 9901/9904/9905）。
//
// 握手协议不因端口来源变化：cast/audio TCP 握手行仍必须带实例 id，control 的
// UDP 每包仍带 id+seq。
type HostPorts struct {
	// Adb 宿主侧 adb 映射端口（容器内固定 5555）；0 = 旧 SDK 未下发
	Adb int `json:"adb"`
	// Grpc 宿主侧 tebox-api gRPC 映射端口（容器内 50051）
	Grpc int `json:"grpc"`
	Cast    int `json:"cast"`
	Audio   int `json:"audio"`
	Control int `json:"control"`
}

// CastPortsByInstance 由实例的 host_ports 解析投屏端口：非云机（null）或字段缺失
// 时回落固定默认端口。返回 HostPorts 的字段序与 CastPorts 对齐（cast→Video）。
func CastPortsByInstance(hp *HostPorts) CastPorts {
	if hp == nil {
		return CastPorts{Video: DefaultCastVideoPort, Audio: DefaultCastAudioPort, Ctrl: DefaultCastCtrlPort}
	}
	return CastPorts{Video: hp.Cast, Audio: hp.Audio, Ctrl: hp.Control}
}
