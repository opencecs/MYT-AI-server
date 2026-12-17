package v4host

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
)

// --- Create 高级字段（gpu/kernel/cmdline/append/三件套）---

// Create 高级字段全量透传：cmdline/append 转为 JSON 字符串包数组，
// 未指定的字段（含空 token 数组）不下发（omitempty）
func TestInstanceClientCreateAdvanced(t *testing.T) {
	srv := newV4Server(t, func(_, _ string) (int, string) {
		return 200, `{"code":0,"message":"ok","data":{"instance":{"backend":"be","id":"x","state":"stopped"}}}`
	})
	c := NewInstanceClient(srv.host(), "", "")
	_, err := c.Create(context.Background(), CreateRequest{
		Name:           "adv",
		Backend:        "be",
		Variant:        "V1",
		GPU:            "virgl",
		Kernel:         "/opt/tebox/kernels/Image",
		Cmdline:        []string{"androidboot.x=1", "quiet"},
		Append:         []string{"loglevel=7"},
		SystemImage:    "/images/v1/system.img",
		VendorImage:    "/images/v1/vendor.img",
		InitramfsImage: "/images/v1/initramfs.img",
	})
	if err != nil {
		t.Fatalf("Create 失败: %v", err)
	}
	var body map[string]any
	if err := json.Unmarshal([]byte(srv.bodies[0]), &body); err != nil {
		t.Fatalf("body 非法 JSON: %v", err)
	}
	if body["gpu"] != "virgl" || body["kernel"] != "/opt/tebox/kernels/Image" {
		t.Errorf("gpu/kernel 不符: %v", body)
	}
	if body["system_image"] != "/images/v1/system.img" || body["vendor_image"] != "/images/v1/vendor.img" || body["initramfs_image"] != "/images/v1/initramfs.img" {
		t.Errorf("三件套不符: %v", body)
	}
	// wire 形态：JSON 字符串包数组（服务端 CreateInstanceReq 协议）
	if got, want := body["cmdline"], `["androidboot.x=1","quiet"]`; got != want {
		t.Errorf("cmdline wire = %v, want %q", got, want)
	}
	if got, want := body["append"], `["loglevel=7"]`; got != want {
		t.Errorf("append wire = %v, want %q", got, want)
	}
}

// 高级字段全部为零值：cmdline/append/gpu/kernel/三件套均不出现在 body
func TestInstanceClientCreateAdvancedOmitted(t *testing.T) {
	srv := newV4Server(t, func(_, _ string) (int, string) {
		return 200, `{"code":0,"message":"ok","data":{"instance":{"id":"x"}}}`
	})
	if _, err := NewInstanceClient(srv.host(), "", "").Create(context.Background(), CreateRequest{
		Name: "plain", Cmdline: []string{}, Append: nil,
	}); err != nil {
		t.Fatalf("Create 失败: %v", err)
	}
	var body map[string]any
	if err := json.Unmarshal([]byte(srv.bodies[0]), &body); err != nil {
		t.Fatalf("body 非法 JSON: %v", err)
	}
	for _, k := range []string{"gpu", "kernel", "cmdline", "append", "system_image", "vendor_image", "initramfs_image"} {
		if _, ok := body[k]; ok {
			t.Errorf("零值高级字段 %q 不应出现在 body: %v", k, body)
		}
	}
}

// stringListJSON：token 数组 → JSON 字符串；含引号/空格的 token 正确转义
func TestStringListJSON(t *testing.T) {
	if got, want := stringListJSON([]string{"a", "b c"}), `["a","b c"]`; got != want {
		t.Errorf("stringListJSON = %q, want %q", got, want)
	}
	if got := stringListJSON([]string{}); got != "[]" {
		t.Errorf("空数组 = %q, want []", got)
	}
	if got, want := stringListJSON([]string{`q"x`}), `["q\"x"]`; got != want {
		t.Errorf("转义不符: got %q, want %q", got, want)
	}
}

// --- Update 高级字段（指针三态：nil=不变 / 空串=清除 / 非空=替换）---

func TestInstanceClientUpdateAdvanced(t *testing.T) {
	srv := newV4Server(t, func(_, _ string) (int, string) {
		return 200, `{"code":0,"message":"ok","data":{"instance":{"id":"i1"}}}`
	})
	c := NewInstanceClient(srv.host(), "", "")
	gpu := "mali"
	kernel := "" // 显式清除 → 回退内置内核
	cmdline := `["androidboot.new=1"]`
	append := "[]" // 显式清空追加项
	sys := "/n/system.img"
	if _, err := c.Update(context.Background(), InstanceRef{ID: "i1", Backend: "be"}, UpdateRequest{
		CPUCores:    6,
		GPU:         &gpu,
		Kernel:      &kernel,
		Cmdline:     &cmdline,
		Append:      &append,
		SystemImage: &sys,
	}); err != nil {
		t.Fatalf("Update 失败: %v", err)
	}
	var body map[string]any
	if err := json.Unmarshal([]byte(srv.bodies[0]), &body); err != nil {
		t.Fatalf("body 非法 JSON: %v", err)
	}
	if body["cpu_cores"] != float64(6) {
		t.Errorf("cpu_cores 不符: %v", body)
	}
	if body["gpu"] != "mali" {
		t.Errorf("gpu 不符: %v", body)
	}
	// 显式空串也要下发（清除语义）——不能被 omitempty 吞掉
	k, ok := body["kernel"]
	if !ok || k != "" {
		t.Errorf("kernel 显式清除应下发空串: %v", body)
	}
	if body["cmdline"] != `["androidboot.new=1"]` {
		t.Errorf("cmdline 不符: %v", body)
	}
	if body["append"] != "[]" {
		t.Errorf("append 清空应为 \"[]\": %v", body)
	}
	if body["system_image"] != "/n/system.img" {
		t.Errorf("system_image 不符: %v", body)
	}
	// 未设置的指针字段（vendor/initramfs）不下发
	for _, k := range []string{"vendor_image", "initramfs_image", "name", "memory_mb", "disk_mb"} {
		if _, ok := body[k]; ok {
			t.Errorf("未设置字段 %q 不应出现在 body: %v", k, body)
		}
	}
}

// 只改指针字段（标量全零值）：不再是「无操作」，正常发请求
func TestInstanceClientUpdatePointerOnly(t *testing.T) {
	srv := newV4Server(t, func(_, _ string) (int, string) {
		return 200, `{"code":0,"message":"ok","data":null}`
	})
	c := NewInstanceClient(srv.host(), "", "")
	cmdline := "[]"
	if _, err := c.Update(context.Background(), InstanceRef{ID: "i1"}, UpdateRequest{Cmdline: &cmdline}); err != nil {
		t.Fatalf("Update 失败: %v", err)
	}
	if len(srv.bodies) != 1 || !strings.Contains(srv.bodies[0], `"cmdline":"[]"`) {
		t.Errorf("仅指针字段也应有请求: %v", srv.bodies)
	}
}
