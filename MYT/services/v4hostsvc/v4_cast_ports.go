package v4hostsvc

import (
	"context"
	"errors"
	"log"
	"strings"

	"github.com/moyunteng/myt/internal/v4host"
)

// v4_cast_ports.go — 投屏端口解析（Wails 服务层）。
//
// 上游 v0.9.0 起单套 tebox 栈（/backend/list 已删除），云机实例的投屏端口由
// GET /android 的 host_ports 下发；非云机实例 host_ports=null，回落固定端口
// 9901/9904/9905（internal/v4host/backend.go）。

// InstanceCastPorts 查询实例的投屏端口：GET /android 按 (ip, id) 找实例，
// 云机实例用 host_ports（cast/audio/control，创建即定、重启不变）；
// 非云机（host_ports=null）、旧 SDK 无该字段时，回落固定默认端口 9901/9904/9905。
//
// 云机实例（id 带 "cm-" 前缀）绝不回落默认端口：默认端口是容器内侧口径，
// 云机的对外端口是复用的宿主块端口，连错轻则被拒、重则连到别的云机
// （端口删除/重建后复用，见 tobox_player 对接指南）。凡 List 失败、实例
// 未找到、host_ports 缺失，一律报错让前端提示刷新重试。
func InstanceCastPorts(ctx context.Context, ip, instanceID string) (v4host.CastPorts, error) {
	cloudMachine := strings.HasPrefix(instanceID, "cm-")
	fail := func(why string, err error) (v4host.CastPorts, error) {
		if cloudMachine {
			log.Printf("[v4] 云机实例投屏端口查询失败，不回落默认端口: ip=%s id=%s %s err=%v", ip, instanceID, why, err)
			return v4host.CastPorts{}, errors.New("实例端口查询失败，请刷新后重试")
		}
		log.Printf("[v4] %s，回落默认端口: ip=%s id=%s err=%v", why, ip, instanceID, err)
		return v4host.CastPortsByInstance(nil), nil
	}
	res, err := NewInstanceClient(ip).List(ctx)
	if err != nil {
		return fail("投屏端口查询实例列表失败", err)
	}
	for _, it := range res.Instances {
		if it.ID != instanceID {
			continue
		}
		if it.HostPorts == nil {
			if cloudMachine {
				return fail("云机实例无 host_ports", errors.New("host_ports 缺失"))
			}
			log.Printf("[v4] 实例无 host_ports（非云机/旧 SDK），回落默认端口: ip=%s id=%s", ip, instanceID)
		}
		return v4host.CastPortsByInstance(it.HostPorts), nil
	}
	return fail("实例列表中未找到实例", errors.New("instance not found"))
}
