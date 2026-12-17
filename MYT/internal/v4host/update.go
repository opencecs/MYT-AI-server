package v4host

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
)

// --- V4 修改实例配置（8088 REST）---
//
//	POST /android/update → {instance}
//
// 协议语义（Swagger/api.json + 上游 proto，见 UpdateRequest 各字段注释）：
//   - optional 字段只改请求里出现的字段，其余保持不变（部分更新）
//   - 改动 applied on the next StartInstance；对 running 实例提交时服务端
//     返回 409（是否放开到 running 由客户端决策，本层不校验状态）。
//   - 启动覆盖项全量透出：三件套（system/vendor/initramfs image）、gpu、
//     kernel、cmdline、append。
//
// 与 Create 同构：请求体整体 JSON 序列化 + omitempty 表达「未设置」，走统一
// Basic Auth / {code,message,data} 外壳（instance.go 的 do/unwrapEnvelope）。

// UpdateRequest 修改实例配置参数（POST /android/update）。
//
// 部分更新语义（对应 proto optional / StringList，见 tebox.proto 114-133 行）：
//   - 标量字段零值 = 不改该字段（Go 侧用 omitempty 序列化时自然省略）。
//     因此「清空 name」无法表达——协议里 name 也是 optional，服务端同样把
//     缺省当「保持不变」，不是客户端裁剪。
//   - 字符串覆盖项（三件套/GPU/Kernel）用 *string 表达三态：nil = 不变；
//     指向 "" = 显式清除（回退 variant 默认）；指向非空值 = 替换。
//   - Cmdline/Append（StringList）用 *string 装 wire 形态的 JSON 数组：
//     nil = 不变（unset）；指向 "[]" = 清空（回退 variant 默认）；
//     指向 `["a","b"]` = 整体替换（cmdline）/追加（append）。
//     Token 数组 → JSON 字符串由调用方用 stringListJSON 转换（create.go）。
type UpdateRequest struct {
	// Name 实例显示名；空 = 不改名
	Name string `json:"name,omitempty"`
	// CPUCores CPU 核数；0 = 不改
	CPUCores int32 `json:"cpu_cores,omitempty"`
	// MemoryMB 内存（MB）；0 = 不改
	MemoryMB int32 `json:"memory_mb,omitempty"`
	// DiskMB 磁盘（MB）；0 = 不改。
	// 注意：服务端 UpdateInstanceReq 没有 disk_mb 字段（tebox-api 无此端点参数），
	// 传了也会被忽略——保留字段是为与客户端既有调用兼容（历史上一直在发）。
	DiskMB int32 `json:"disk_mb,omitempty"`

	// 三件套绝对路径（宿主机）：nil = 不变；指向 "" = 清除（回退 variant 默认）
	SystemImage    *string `json:"system_image,omitempty"`
	VendorImage    *string `json:"vendor_image,omitempty"`
	InitramfsImage *string `json:"initramfs_image,omitempty"`

	// GPU 后端（gfxstream | virgl | mali）：nil = 不变；指向 "" = 清除（走 variant 默认）；
	// 非法值服务端 400
	GPU *string `json:"gpu,omitempty"`
	// Kernel 宿主机内核 Image 绝对路径：nil = 不变；指向 "" = 清除（使用内置内核）
	Kernel *string `json:"kernel,omitempty"`
	// Cmdline wire 形态 JSON token 数组（整体替换）：nil = 不变；"[]" = 清空；非空 = 替换
	Cmdline *string `json:"cmdline,omitempty"`
	// Append wire 形态 JSON token 数组（追加不替换）：nil = 不变；"[]" = 清空；非空 = 追加
	Append *string `json:"append,omitempty"`
}

// UpdateResult POST /android/update 的 data 结构
type UpdateResult struct {
	Instance *Instance `json:"instance"`
}

// updateHasPointers 指针覆盖项是否有任一非 nil（配合零值判断，避免把
// 「只清空 cmdline」这类合法改动误判为无操作）。
func updateHasPointers(req UpdateRequest) bool {
	return req.SystemImage != nil || req.VendorImage != nil || req.InitramfsImage != nil ||
		req.GPU != nil || req.Kernel != nil || req.Cmdline != nil || req.Append != nil
}

// Update 修改实例配置（POST /android/update）。
//
// 要求 ref.ID 非空；req 为零值时跳过请求直接报错——避免向服务端发一个
// 空 body 的「无操作」请求（也省一次 404 探测）。
// 注意：零值判断只覆盖标量字段；指针字段（三件套/GPU/Kernel/Cmdline/Append）
// 非 nil 即视为有改动。
func (c *InstanceClient) Update(ctx context.Context, ref InstanceRef, req UpdateRequest) (*UpdateResult, error) {
	if ref.ID == "" {
		return nil, fmt.Errorf("实例 id 为空")
	}
	if req == (UpdateRequest{}) && !updateHasPointers(req) {
		return nil, fmt.Errorf("没有要修改的字段")
	}
	payload := map[string]any{"id": ref.ID}
	if ref.Backend != "" {
		payload["backend"] = ref.Backend
	}
	if req.Name != "" {
		payload["name"] = req.Name
	}
	if req.CPUCores != 0 {
		payload["cpu_cores"] = req.CPUCores
	}
	if req.MemoryMB != 0 {
		payload["memory_mb"] = req.MemoryMB
	}
	if req.DiskMB != 0 {
		payload["disk_mb"] = req.DiskMB
	}
	if req.SystemImage != nil {
		payload["system_image"] = *req.SystemImage
	}
	if req.VendorImage != nil {
		payload["vendor_image"] = *req.VendorImage
	}
	if req.InitramfsImage != nil {
		payload["initramfs_image"] = *req.InitramfsImage
	}
	if req.GPU != nil {
		payload["gpu"] = *req.GPU
	}
	if req.Kernel != nil {
		payload["kernel"] = *req.Kernel
	}
	if req.Cmdline != nil {
		payload["cmdline"] = *req.Cmdline
	}
	if req.Append != nil {
		payload["append"] = *req.Append
	}
	body, err := c.do(ctx, http.MethodPost, "/android/update", payload, opTimeout)
	if err != nil {
		return nil, err
	}
	data, err := unwrapEnvelope(body)
	if err != nil {
		return nil, err
	}
	var res UpdateResult
	if len(data) > 0 {
		if err := json.Unmarshal(data, &res); err != nil {
			return nil, fmt.Errorf("/android/update 响应解析失败: %w", err)
		}
	}
	return &res, nil
}
