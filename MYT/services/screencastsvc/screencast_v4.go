package screencastsvc

// screencast_v4.go — V4（tobox）投屏通道，从 screencast_service.go 拆出。

import (
	"context"
	"fmt"
	"github.com/moyunteng/myt/internal/screencast"

	"github.com/moyunteng/myt/services/v4hostsvc"
)

// LaunchTeboxCast tebox 投屏手动测试入口（联调用，需自带全部参数）：
// 给定 tebox-api 主机、实例 id、视频 TCP 端口与控制 UDP 端口，拉起 go_legacy tebox 模式。
// 端口传 0 时用默认值（视频 9901 / 控制 9905）。
// audioPort 独立音频 TCP 端口：0=不连（旧部署，音频走 cast 流内 codec=16）；
// 新部署（上游 0360f5e 拆分后）传 9904（默认后端）/9914（第二套栈）等。
//
// 正常 UI 路径请用 LaunchV4Cast（自动从实例 host_ports 取端口 + 去重/置顶）。
func (s *ScreencastServiceWrapper) LaunchTeboxCast(host string, instanceID string, castPort, ctrlPort, audioPort int) error {
	return s.svc.StartTeboxCast(screencast.TeboxCastRequest{
		Host:       host,
		InstanceID: instanceID,
		CastPort:   castPort,
		CtrlPort:   ctrlPort,
		AudioPort:  audioPort,
	})
}

// LaunchV4Cast 拉起 V4（tobox_player）实例的投屏窗口——「云机」TAB 的投屏按钮走这里。
//
// host 为主机 IP（可为 ip:8088）；backend 为实例所属后端名（仅用于投屏去重 key，
// 上游 v0.9.0 起单套 tebox 栈、backend 固定 "default"，端口已不依赖它）；
// instanceID 为实例 id（GET /android 的 id）。
//
// 端口来源：GET /android 按 (host, id) 找实例，云机实例用其 host_ports
// （cast/audio/control，创建即定）；host_ports 为 null（非云机实例）时
// 回落固定端口 9901/9904/9905（见 v4host.CastPortsByInstance）。
// 云机实例（id 带 cm- 前缀）查不到 host_ports 时报错不回落（默认端口是容器内侧
// 口径，云机连错端口轻则被拒重则连到别的云机）。
// 实例的 cast_port/control_port 是宿主机 loopback 内部端口，外部播放器不能直连。
//
// 去重：同一实例重复点击不会开第二个窗口——已在投屏则置顶并返回。
func (s *ScreencastServiceWrapper) LaunchV4Cast(host string, backend string, instanceID string, title string) error {
	ip := v4hostsvc.HostIP(host)
	if ip == "" || instanceID == "" {
		return fmt.Errorf("投屏失败：主机或实例标识为空")
	}
	ports, err := v4hostsvc.InstanceCastPorts(context.Background(), ip, instanceID)
	if err != nil {
		return fmt.Errorf("投屏失败：查询实例端口: %w", err)
	}
	if err := s.svc.StartTeboxCast(screencast.TeboxCastRequest{
		Host:       ip,
		Backend:    backend,
		InstanceID: instanceID,
		CastPort:   ports.Video,
		CtrlPort:   ports.Ctrl,
		AudioPort:  ports.Audio,
		Title:      title,
	}); err != nil {
		return err
	}
	// 已在投屏（去重命中）时把窗口提到前台，避免用户以为「点了没反应」
	s.svc.BringTeboxCastToFront(ip, backend, instanceID)
	return nil
}

// IsV4CastRunning 该 V4 实例当前是否在投屏（前端按钮态用）
func (s *ScreencastServiceWrapper) IsV4CastRunning(host string, backend string, instanceID string) bool {
	return s.svc.IsTeboxCastRunning(v4hostsvc.HostIP(host), backend, instanceID)
}

// StopV4Cast 停止该 V4 实例的投屏窗口（未在投屏时无副作用）
func (s *ScreencastServiceWrapper) StopV4Cast(host string, backend string, instanceID string) {
	s.svc.StopTeboxCast(v4hostsvc.HostIP(host), backend, instanceID)
}
