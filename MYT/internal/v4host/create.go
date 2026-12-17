package v4host

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
)

// --- V4 创建实例 / 镜像列表 / 内核列表（8088 REST）---
//
//	POST /android/create    → {instance}（创建后 state=stopped，需再 /android/start）
//	GET  /image/list        → {root, variants:[{variant,files,ready}], total}
//	GET  /android/kernels   → {kernels:[{name,kernel_path,has_vendor_modules}], default}
//
// 接口都走统一的 Basic Auth 与 {code,message,data} 外壳（见 instance.go 的 do/unwrapEnvelope）。
// /android/kernels 的实测响应（2026-10，192.0.2.10:8088）：
//
//	{"code":0,"data":{"kernels":[{"name":"gki-6.1-android14-gsi",
//	 "kernel_path":"/opt/tebox/src/kernel/gki-6.1-android14-gsi/gki/Image",
//	 "has_vendor_modules":true}],"default":""},"message":"ok"}

// CreateRequest 创建实例参数（POST /android/create）。
//
// 全部可选：name 缺省由服务端自动生成，资源配置缺省 4 核 / 4096MB 内存 / 8192MB 磁盘。
// 镜像两种指定方式（二选一，三件套路径优先级更高）：
//   - Variant：镜像管理里的变体名（GET /image/list 的 variants[].variant）；
//   - SystemImage/VendorImage/InitramfsImage：三件套绝对路径（宿主机路径）。
//
// 都不传 = 用 tebox-api 的默认系统镜像。
//
// 启动覆盖项（GPU/Kernel/Cmdline/Append）可选：Cmdline 整体替换 variant 默认，
// Append 追加不替换；GPU 取值 gfxstream | virgl | mali（空走 variant 默认，
// 非法值服务端 400）；Kernel 为宿主机内核 Image 绝对路径（空则内置内核）。
// 注意 REST 形态：服务端 cmdline/append 是「JSON 字符串包数组」（如
// "[\"a\",\"b\"]"，见 tobox_player api/instance/v1/instance.go 的 CreateInstanceReq），
// 由 Create() 内部做 []string → JSON 字符串转换，调用方只操作 token 数组。
type CreateRequest struct {
	Name     string `json:"name,omitempty"`
	CPUCores int32  `json:"cpu_cores,omitempty"`
	MemoryMB int32  `json:"memory_mb,omitempty"`
	DiskMB   int32  `json:"disk_mb,omitempty"`
	Backend  string `json:"backend,omitempty"`

	Variant        string `json:"variant,omitempty"`
	SystemImage    string `json:"system_image,omitempty"`
	VendorImage    string `json:"vendor_image,omitempty"`
	InitramfsImage string `json:"initramfs_image,omitempty"`

	GPU string `json:"gpu,omitempty"`
	// Kernel 宿主机内核 Image 绝对路径；空 = 使用内置内核
	Kernel string `json:"kernel,omitempty"`
	// Cmdline 内核命令行 token 数组（整体替换 variant 默认）；空 = 走 variant 默认
	Cmdline []string `json:"-"`
	// Append 追加内核命令行 token 数组（不替换）；空 = 无追加
	Append []string `json:"-"`
}

// wireCreateRequest REST wire 形态：与 CreateRequest 一一对应，唯一差异是
// cmdline/append 从 []string 转为 JSON 字符串包数组（服务端协议如此）。
type wireCreateRequest struct {
	Name     string `json:"name,omitempty"`
	CPUCores int32  `json:"cpu_cores,omitempty"`
	MemoryMB int32  `json:"memory_mb,omitempty"`
	DiskMB   int32  `json:"disk_mb,omitempty"`
	Backend  string `json:"backend,omitempty"`

	Variant        string `json:"variant,omitempty"`
	SystemImage    string `json:"system_image,omitempty"`
	VendorImage    string `json:"vendor_image,omitempty"`
	InitramfsImage string `json:"initramfs_image,omitempty"`

	GPU     string  `json:"gpu,omitempty"`
	Kernel  string  `json:"kernel,omitempty"`
	Cmdline *string `json:"cmdline,omitempty"`
	Append  *string `json:"append,omitempty"`
}

// toWire 转换为 wire 形态：cmdline/append 非空数组时序列化为 JSON 字符串
// （空数组/nil 不下发，走 variant 默认）。json.Marshal([]string) 不会失败。
func (r CreateRequest) toWire() *wireCreateRequest {
	w := &wireCreateRequest{
		Name:           r.Name,
		CPUCores:       r.CPUCores,
		MemoryMB:       r.MemoryMB,
		DiskMB:         r.DiskMB,
		Backend:        r.Backend,
		Variant:        r.Variant,
		SystemImage:    r.SystemImage,
		VendorImage:    r.VendorImage,
		InitramfsImage: r.InitramfsImage,
		GPU:            r.GPU,
		Kernel:         r.Kernel,
	}
	if len(r.Cmdline) > 0 {
		s := stringListJSON(r.Cmdline)
		w.Cmdline = &s
	}
	if len(r.Append) > 0 {
		s := stringListJSON(r.Append)
		w.Append = &s
	}
	return w
}

// CreateResult POST /android/create 的 data 结构
type CreateResult struct {
	Instance *Instance `json:"instance"`
}

// stringListJSON token 数组 → 服务端 wire 形态的 JSON 字符串包数组
// （如 ["a","b"] → `["a","b"]`；元素内的引号/反斜杠由 encoding/json 转义）。
func stringListJSON(tokens []string) string {
	b, err := json.Marshal(tokens)
	if err != nil {
		// []string 序列化不可能失败；防御性兜底取空数组
		return "[]"
	}
	return string(b)
}

// Create 创建实例（POST /android/create）。返回的实例处于 stopped，需再调 Start。
func (c *InstanceClient) Create(ctx context.Context, req CreateRequest) (*CreateResult, error) {
	body, err := c.do(ctx, http.MethodPost, "/android/create", req.toWire(), opTimeout)
	if err != nil {
		return nil, err
	}
	data, err := unwrapEnvelope(body)
	if err != nil {
		return nil, err
	}
	var res CreateResult
	if len(data) > 0 {
		if err := json.Unmarshal(data, &res); err != nil {
			return nil, fmt.Errorf("/android/create 响应解析失败: %w", err)
		}
	}
	if res.Instance == nil {
		return nil, fmt.Errorf("/android/create 未返回实例信息")
	}
	return &res, nil
}

// ImageFile 变体内单个镜像文件的状态
type ImageFile struct {
	Name  string `json:"name"`
	Size  int64  `json:"size"`
	Ready bool   `json:"ready"`
}

// ImageVariant 一个镜像变体（三件套就绪状态）
type ImageVariant struct {
	Variant string      `json:"variant"`
	Files   []ImageFile `json:"files"`
	// Ready 三件套齐全且均大于 0 字节（可用于创建该变体的实例）
	Ready bool `json:"ready"`
}

// ImageListResult GET /image/list 的 data 结构
type ImageListResult struct {
	Root     string         `json:"root"`
	Variants []ImageVariant `json:"variants"`
	Total    int            `json:"total"`
}

// ListImages 拉取镜像变体列表（GET /image/list）。
func (c *InstanceClient) ListImages(ctx context.Context) (*ImageListResult, error) {
	body, err := c.do(ctx, http.MethodGet, "/image/list", nil, listTimeout)
	if err != nil {
		return nil, err
	}
	data, err := unwrapEnvelope(body)
	if err != nil {
		return nil, err
	}
	var res ImageListResult
	if len(data) > 0 {
		if err := json.Unmarshal(data, &res); err != nil {
			return nil, fmt.Errorf("/image/list 响应解析失败: %w", err)
		}
	}
	if res.Variants == nil {
		res.Variants = []ImageVariant{}
	}
	return &res, nil
}

// KernelOption 内核列表里的单个内核（GET /android/kernels 的 kernels 元素）。
type KernelOption struct {
	// Name 内核名（如 gki-6.1-android14-gsi）；创建时 kernel 参数传 kernel_path
	Name string `json:"name"`
	// KernelPath 宿主机内核 Image 绝对路径（POST /android/create 的 kernel 参数值）
	KernelPath string `json:"kernel_path"`
	// HasVendorModules 该内核是否带 vendor 模块
	HasVendorModules bool `json:"has_vendor_modules"`
}

// KernelListResult GET /android/kernels 的 data 结构
type KernelListResult struct {
	Kernels []KernelOption `json:"kernels"`
	// Default 服务端默认内核名（实测多为空串；空 = 服务端未声明默认）
	Default string `json:"default"`
}

// ListKernels 拉取可用内核列表（GET /android/kernels），供创建弹窗下拉。
// 创建时 kernel 参数应传选中项的 KernelPath（不是 Name）。
func (c *InstanceClient) ListKernels(ctx context.Context) (*KernelListResult, error) {
	body, err := c.do(ctx, http.MethodGet, "/android/kernels", nil, listTimeout)
	if err != nil {
		return nil, err
	}
	data, err := unwrapEnvelope(body)
	if err != nil {
		return nil, err
	}
	var res KernelListResult
	if len(data) > 0 {
		if err := json.Unmarshal(data, &res); err != nil {
			return nil, fmt.Errorf("/android/kernels 响应解析失败: %w", err)
		}
	}
	if res.Kernels == nil {
		res.Kernels = []KernelOption{}
	}
	return &res, nil
}
