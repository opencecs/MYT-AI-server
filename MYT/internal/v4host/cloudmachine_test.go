package v4host

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
)

// 创建云机：字段名对齐 tobox_player api 层（adbPort/portMappings 驼峰、
// system_img 等蛇形），响应解析出 id/container_name/ports.adb
func TestInstanceClientCreateCloudMachine(t *testing.T) {
	srv := newV4Server(t, func(path, _ string) (int, string) {
		if path != "/cloudmachine/create" {
			t.Errorf("path = %q, want /cloudmachine/create", path)
		}
		return 200, `{"code":0,"message":"ok","data":{
			"id":"cm-dbg","container_name":"tebox-cm-dbg",
			"ports":{"adb":30000,"grpc":30001,"cast":30002,"audio":30003,"control":30004},
			"portMappings":[{"containerPort":8080,"hostPort":31000,"protocol":"tcp"}]}}`
	})
	c := NewInstanceClient(srv.host(), "", "")
	res, err := c.CreateCloudMachine(context.Background(), CreateCloudMachineRequest{
		Name: "dbg", CPUCores: 4, MemoryMB: 4096, DiskMB: 8192,
		SystemImg: "/mmc/tebox/images/V1/system.img",
		VendorImg: "/mmc/tebox/images/V1/vendor.img",
		InitramfsImg: "/mmc/tebox/images/V1/initramfs.img",
		GPU:    "virgl",
		Ports:  30000,
		AdbPort: 5555,
		PortMappings: []CloudMachinePortMapping{
			{ContainerPort: 8080, Protocol: "tcp"},
		},
	})
	if err != nil {
		t.Fatalf("CreateCloudMachine 失败: %v", err)
	}
	if !srv.authOK {
		t.Error("未携带默认 Basic Auth")
	}
	if res.ID != "cm-dbg" || res.ContainerName != "tebox-cm-dbg" {
		t.Fatalf("创建结果不符: %+v", res)
	}
	if res.Ports.ADB != 30000 || res.Ports.GRPC != 30001 {
		t.Errorf("端口块解析不符: %+v", res.Ports)
	}
	if len(res.PortMappings) != 1 || res.PortMappings[0].HostPort != 31000 {
		t.Errorf("端口映射回显解析不符: %+v", res.PortMappings)
	}

	var body map[string]any
	if err := json.Unmarshal([]byte(srv.bodies[0]), &body); err != nil {
		t.Fatalf("body 非法 JSON: %v", err)
	}
	// 必填蛇形字段
	for _, k := range []string{"name", "cpu_cores", "memory_mb", "disk_mb", "system_img", "vendor_img", "initramfs_img"} {
		if _, ok := body[k]; !ok {
			t.Errorf("body 缺少字段 %q: %v", k, body)
		}
	}
	// 可选驼峰字段（以 tobox_player api struct tag 为准）
	for _, k := range []string{"gpu", "ports", "adbPort", "portMappings"} {
		if _, ok := body[k]; !ok {
			t.Errorf("body 缺少字段 %q: %v", k, body)
		}
	}
	// 未指定的可选字段不应出现（omitempty）
	for _, k := range []string{"image", "kernel", "cmdline"} {
		if _, ok := body[k]; ok {
			t.Errorf("未指定时不应带 %q: %v", k, body)
		}
	}
	// portMappings 元素：hostPort=0 不下发、protocol 默认值保留
	pm, ok := body["portMappings"].([]any)
	if !ok || len(pm) != 1 {
		t.Fatalf("portMappings 不符: %v", body["portMappings"])
	}
	m0, ok := pm[0].(map[string]any)
	if !ok || m0["containerPort"].(float64) != 8080 || m0["protocol"] != "tcp" {
		t.Errorf("portMappings[0] 不符: %v", pm[0])
	}
	if _, ok := m0["hostPort"]; ok {
		t.Errorf("hostPort=0 不应下发: %v", m0)
	}
}

// 服务端 400（如 name 为空）错误信息透传
func TestInstanceClientCreateCloudMachineBadRequest(t *testing.T) {
	srv := newV4Server(t, func(_, _ string) (int, string) {
		return 400, `{"code":400,"message":"name 不能为空","data":null}`
	})
	_, err := NewInstanceClient(srv.host(), "", "").CreateCloudMachine(context.Background(), CreateCloudMachineRequest{})
	if err == nil {
		t.Fatal("空请求应报错")
	}
	if !strings.Contains(err.Error(), "name 不能为空") {
		t.Errorf("服务端 message 应透传: %v", err)
	}
}

// variant → 三件套路径解析：/image/list 的 root + 约定文件名；Missing 列表
func TestResolveVariantImages(t *testing.T) {
	srv := newV4Server(t, func(path, _ string) (int, string) {
		if path != "/image/list" {
			t.Errorf("path = %q, want /image/list", path)
		}
		return 200, `{"code":0,"message":"ok","data":{"root":"/mmc/tebox/images","total":1,"variants":[{
			"variant":"V1","ready":false,
			"files":[{"name":"system.img","size":1,"ready":true},
			         {"name":"vendor.img","size":0,"ready":false},
			         {"name":"initramfs.img","size":1,"ready":true}]}]}}`
	})
	sys, vendor, init, ready, missing, err := NewInstanceClient(srv.host(), "", "").ResolveVariantImages(context.Background(), "V1")
	if err != nil {
		t.Fatalf("ResolveVariantImages 失败: %v", err)
	}
	if sys != "/mmc/tebox/images/V1/system.img" || vendor != "/mmc/tebox/images/V1/vendor.img" || init != "/mmc/tebox/images/V1/initramfs.img" {
		t.Errorf("三件套路径不符: %s %s %s", sys, vendor, init)
	}
	if ready {
		t.Error("vendor.img 未就绪，ready 应为 false")
	}
	if len(missing) != 1 || missing[0] != "vendor.img" {
		t.Errorf("Missing 列表不符: %v", missing)
	}
}

// variant 不存在：明确报错
func TestResolveVariantImagesNotFound(t *testing.T) {
	srv := newV4Server(t, func(_, _ string) (int, string) {
		return 200, `{"code":0,"message":"ok","data":{"root":"/mmc/tebox/images","total":0,"variants":[]}}`
	})
	_, _, _, _, _, err := NewInstanceClient(srv.host(), "", "").ResolveVariantImages(context.Background(), "nope")
	if err == nil || !strings.Contains(err.Error(), "nope") {
		t.Fatalf("variant 不存在应报错且含变体名: %v", err)
	}
}

// CloudMachineImagePaths 纯函数：root 带尾斜杠也归一
func TestCloudMachineImagePaths(t *testing.T) {
	s, v, i := CloudMachineImagePaths("/mmc/tebox/images/", "V1")
	if s != "/mmc/tebox/images/V1/system.img" || v != "/mmc/tebox/images/V1/vendor.img" || i != "/mmc/tebox/images/V1/initramfs.img" {
		t.Errorf("路径拼接不符: %s %s %s", s, v, i)
	}
}
