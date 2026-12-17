package v4host

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
)

// 创建实例：body 只带显式传的字段（omitempty），响应解析出 instance
func TestInstanceClientCreate(t *testing.T) {
	srv := newV4Server(t, func(path, _ string) (int, string) {
		if path != "/android/create" {
			t.Errorf("path = %q, want /android/create", path)
		}
		return 200, `{"code":0,"message":"ok","data":{"instance":{
			"backend":"default","id":"tebox-2","name":"my-phone","variant":"V1","state":"stopped",
			"running":false,"cpu_cores":4,"memory_mb":4096,"disk_mb":8192,"disk_used_mb":0}}}`
	})
	c := NewInstanceClient(srv.host(), "", "")
	res, err := c.Create(context.Background(), CreateRequest{
		Name: "my-phone", CPUCores: 4, MemoryMB: 4096, DiskMB: 8192,
		Backend: "default", Variant: "V1",
	})
	if err != nil {
		t.Fatalf("Create 失败: %v", err)
	}
	if !srv.authOK {
		t.Error("未携带默认 Basic Auth")
	}
	if res.Instance == nil || res.Instance.ID != "tebox-2" || res.Instance.State != "stopped" {
		t.Fatalf("创建结果不符: %+v", res.Instance)
	}

	var body map[string]any
	if err := json.Unmarshal([]byte(srv.bodies[0]), &body); err != nil {
		t.Fatalf("create body 非法 JSON: %v", err)
	}
	for _, k := range []string{"name", "cpu_cores", "memory_mb", "disk_mb", "backend", "variant"} {
		if _, ok := body[k]; !ok {
			t.Errorf("body 缺少字段 %q: %v", k, body)
		}
	}
	// 未指定的三件套路径不应出现（omitempty）
	for _, k := range []string{"system_image", "vendor_image", "initramfs_image"} {
		if _, ok := body[k]; ok {
			t.Errorf("未指定镜像路径时不应带 %q: %v", k, body)
		}
	}
}

// 全默认参数：body 为空对象（服务端按 4核/4096/8192 处理）
func TestInstanceClientCreateDefaults(t *testing.T) {
	srv := newV4Server(t, func(_, _ string) (int, string) {
		return 200, `{"code":0,"message":"ok","data":{"instance":{"backend":"default","id":"x","state":"stopped"}}}`
	})
	if _, err := NewInstanceClient(srv.host(), "", "").Create(context.Background(), CreateRequest{}); err != nil {
		t.Fatalf("Create 失败: %v", err)
	}
	if got := strings.TrimSpace(srv.bodies[0]); got != "{}" {
		t.Errorf("全默认参数 body = %q, want {}", got)
	}
}

// 创建失败：HTTP 400 + message 要透出
func TestInstanceClientCreateError(t *testing.T) {
	srv := newV4Server(t, func(_, _ string) (int, string) {
		return 400, `{"code":400,"message":"backend \"zzz\" not found","data":null}`
	})
	_, err := NewInstanceClient(srv.host(), "", "").Create(context.Background(), CreateRequest{Backend: "zzz"})
	if err == nil {
		t.Fatal("HTTP 400 应返回错误")
	}
	if !strings.Contains(err.Error(), "not found") {
		t.Errorf("错误信息未透出 message: %v", err)
	}
}

// 未返回 instance 视为失败（避免前端拿到空对象当成功）
func TestInstanceClientCreateNoInstance(t *testing.T) {
	srv := newV4Server(t, func(_, _ string) (int, string) {
		return 200, `{"code":0,"message":"ok","data":{}}`
	})
	if _, err := NewInstanceClient(srv.host(), "", "").Create(context.Background(), CreateRequest{}); err == nil {
		t.Fatal("未返回 instance 应报错")
	}
}

// 镜像列表：解析 variants + files + ready
func TestInstanceClientListImages(t *testing.T) {
	srv := newV4Server(t, func(path, _ string) (int, string) {
		if path != "/image/list" {
			t.Errorf("path = %q, want /image/list", path)
		}
		return 200, `{"code":0,"message":"ok","data":{"root":"/mmc/tebox/user-images","total":1,
			"variants":[{"variant":"V1","ready":true,"files":[
				{"name":"system.img","size":1024,"ready":true},
				{"name":"vendor.img","size":512,"ready":true},
				{"name":"initramfs.img","size":64,"ready":true}]}]}}`
	})
	res, err := NewInstanceClient(srv.host(), "", "").ListImages(context.Background())
	if err != nil {
		t.Fatalf("ListImages 失败: %v", err)
	}
	if res.Total != 1 || len(res.Variants) != 1 {
		t.Fatalf("镜像列表不符: %+v", res)
	}
	v := res.Variants[0]
	if v.Variant != "V1" || !v.Ready || len(v.Files) != 3 {
		t.Errorf("变体字段不符: %+v", v)
	}
	if v.Files[0].Name != "system.img" || v.Files[0].Size != 1024 {
		t.Errorf("文件字段不符: %+v", v.Files[0])
	}
}

// 空镜像列表容错（variants 为 null）
func TestInstanceClientListImagesEmpty(t *testing.T) {
	srv := newV4Server(t, func(_, _ string) (int, string) {
		return 200, `{"code":0,"message":"ok","data":{"root":"/mmc/tebox/user-images","variants":[],"total":0}}`
	})
	res, err := NewInstanceClient(srv.host(), "", "").ListImages(context.Background())
	if err != nil {
		t.Fatalf("ListImages 失败: %v", err)
	}
	if res.Variants == nil || len(res.Variants) != 0 {
		t.Errorf("空列表应归一为非 nil 空切片: %+v", res.Variants)
	}
}

// 内核列表：按 /android/kernels 实测响应结构解析（192.0.2.10，2026-10）
func TestInstanceClientListKernels(t *testing.T) {
	srv := newV4Server(t, func(path, _ string) (int, string) {
		if path != "/android/kernels" {
			t.Errorf("path = %q, want /android/kernels", path)
		}
		return 200, `{"code":0,"data":{"kernels":[{"name":"gki-6.1-android14-gsi",
			"kernel_path":"/opt/tebox/src/kernel/gki-6.1-android14-gsi/gki/Image",
			"has_vendor_modules":true}],"default":""},"message":"ok"}`
	})
	res, err := NewInstanceClient(srv.host(), "", "").ListKernels(context.Background())
	if err != nil {
		t.Fatalf("ListKernels 失败: %v", err)
	}
	if !srv.authOK {
		t.Error("未携带默认 Basic Auth（admin/myt）")
	}
	if len(res.Kernels) != 1 || res.Default != "" {
		t.Fatalf("内核列表不符: %+v", res)
	}
	k := res.Kernels[0]
	if k.Name != "gki-6.1-android14-gsi" || k.KernelPath != "/opt/tebox/src/kernel/gki-6.1-android14-gsi/gki/Image" || !k.HasVendorModules {
		t.Errorf("内核字段不符: %+v", k)
	}
}

// 空内核列表容错（kernels 为 null）
func TestInstanceClientListKernelsEmpty(t *testing.T) {
	srv := newV4Server(t, func(_, _ string) (int, string) {
		return 200, `{"code":0,"message":"ok","data":{"kernels":null,"default":""}}`
	})
	res, err := NewInstanceClient(srv.host(), "", "").ListKernels(context.Background())
	if err != nil {
		t.Fatalf("ListKernels 失败: %v", err)
	}
	if res.Kernels == nil || len(res.Kernels) != 0 {
		t.Errorf("空列表应归一为非 nil 空切片: %+v", res.Kernels)
	}
}

// host_ports 解析：云机实例用 host_ports；host_ports=null（非云机）/缺失时回落
// 固定默认端口 9901/9904/9905
func TestCastPortsByInstance(t *testing.T) {
	if got := CastPortsByInstance(nil); got.Video != 9901 || got.Audio != 9904 || got.Ctrl != 9905 {
		t.Errorf("nil host_ports 应回落默认端口, got %+v", got)
	}
	if got := CastPortsByInstance(&HostPorts{Cast: 12001, Audio: 12004, Control: 12005}); got.Video != 12001 || got.Audio != 12004 || got.Ctrl != 12005 {
		t.Errorf("host_ports 应原样透出, got %+v", got)
	}
}
