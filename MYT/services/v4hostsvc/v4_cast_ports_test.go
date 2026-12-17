package v4hostsvc

import (
	"context"
	"strings"
	"testing"
)

// v4_cast_ports_test.go — InstanceCastPorts 端口来源：
// host_ports 非空 → 用 host_ports；host_ports=null / 实例未找到 / List 失败 → 固定默认端口。
func TestInstanceCastPortsFromHostPorts(t *testing.T) {
	srv := newV4TestServer(t, `{"code":0,"message":"ok","data":{"total":1,"instances":[
		{"backend":"default","id":"origin-1","state":"running",
		 "host_ports":{"cast":12101,"audio":12104,"control":12105}}]}}`)
	ports, err := InstanceCastPorts(context.Background(), srv, "origin-1")
	if err != nil {
		t.Fatalf("InstanceCastPorts 失败: %v", err)
	}
	if ports.Video != 12101 || ports.Audio != 12104 || ports.Ctrl != 12105 {
		t.Errorf("云机实例应使用 host_ports, got %+v", ports)
	}
}

func TestInstanceCastPortsFallbacks(t *testing.T) {
	// 非云机：host_ports=null
	srvNull := newV4TestServer(t, `{"code":0,"message":"ok","data":{"total":1,"instances":[
		{"backend":"default","id":"origin-1","state":"running","host_ports":null}]}}`)
	ports, err := InstanceCastPorts(context.Background(), srvNull, "origin-1")
	if err != nil {
		t.Fatalf("host_ports=null 不应报错: %v", err)
	}
	if ports.Video != 9901 || ports.Audio != 9904 || ports.Ctrl != 9905 {
		t.Errorf("非云机实例应回落默认端口, got %+v", ports)
	}

	// 实例不在列表里（缓存滞后等）：回落默认端口，不报错
	srvMissing := newV4TestServer(t, `{"code":0,"message":"ok","data":{"total":0,"instances":[]}}`)
	ports, err = InstanceCastPorts(context.Background(), srvMissing, "ghost-1")
	if err != nil {
		t.Fatalf("实例未找到不应报错: %v", err)
	}
	if ports.Video != 9901 {
		t.Errorf("实例未找到应回落默认端口, got %+v", ports)
	}

	// List 请求失败（主机不可达）：回落默认端口，不报错
	ports, err = InstanceCastPorts(context.Background(), "127.0.0.1:1", "origin-1")
	if err != nil {
		t.Fatalf("List 失败不应报错（回落默认端口）: %v", err)
	}
	if ports.Video != 9901 {
		t.Errorf("List 失败应回落默认端口, got %+v", ports)
	}
}

// TestInstanceCastPortsCloudMachineStrict — 云机实例（cm- 前缀）查不到 host_ports
// 一律报错，绝不回落默认端口 9901/9904/9905（默认端口是容器内侧口径，连错
// 轻则被拒重则连到别的云机）。非云机同场景仍回落，见 TestInstanceCastPortsFallbacks。
func TestInstanceCastPortsCloudMachineStrict(t *testing.T) {
	wantErr := "实例端口查询失败，请刷新后重试"

	// List 失败（主机不可达）→ 报错
	ports, err := InstanceCastPorts(context.Background(), "127.0.0.1:1", "cm-cm01")
	if err == nil {
		t.Fatalf("云机 List 失败应报错, got ports %+v", ports)
	}
	if !strings.Contains(err.Error(), wantErr) {
		t.Errorf("错误文案应含 %q, got %q", wantErr, err.Error())
	}

	// 实例未找到 → 报错
	srvMissing := newV4TestServer(t, `{"code":0,"message":"ok","data":{"total":0,"instances":[]}}`)
	if _, err = InstanceCastPorts(context.Background(), srvMissing, "cm-cm01"); err == nil {
		t.Fatal("云机实例未找到应报错")
	}
	if !strings.Contains(err.Error(), wantErr) {
		t.Errorf("错误文案应含 %q, got %q", wantErr, err.Error())
	}

	// host_ports=null（旧 SDK 未下发）→ 报错
	srvNull := newV4TestServer(t, `{"code":0,"message":"ok","data":{"total":1,"instances":[
		{"backend":"default","id":"cm-cm01","state":"running","host_ports":null}]}}`)
	if _, err = InstanceCastPorts(context.Background(), srvNull, "cm-cm01"); err == nil {
		t.Fatal("云机实例 host_ports=null 应报错")
	}
	if !strings.Contains(err.Error(), wantErr) {
		t.Errorf("错误文案应含 %q, got %q", wantErr, err.Error())
	}
}
