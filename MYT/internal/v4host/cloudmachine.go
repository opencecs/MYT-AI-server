package v4host

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"path"
	"strings"
)

// --- V4 云机创建 /cloudmachine/create + 三件套路径解析（8088 REST）---
//
//	POST /cloudmachine/create → {id, container_name, ports{adb,grpc,cast,audio,control}, portMappings?}
//	GET  /image/list          → {root, variants:[...]}（root 为镜像根目录绝对路径）
//
// 契约见 tobox_player/api/cloudmachine/v1/cloudmachine.go（字段名以 api 层 struct
// tag 为准）：
//   - name/cpu_cores/memory_mb/disk_mb/system_img/vendor_img/initramfs_img 必填；
//     cpu_cores 1-32、memory_mb 512-65536、disk_mb 512-262144（服务端校验，400 透传）
//   - adbPort（注意：JSON 字段名是驼峰 adbPort，不是 adb_port——服务端语义
//     「宿主侧 adb 映射端口」，0=自动块内分配，指定时冲突 +1 顺延）
//   - portMappings 元素 {containerPort, hostPort?, protocol?}（同样驼峰，
//     protocol 默认 tcp；hostPort 0=docker 随机分配）
//   - ports 可选端口块起点（5 对齐、30000-59995、整块须空闲；不给=自动分配）
//   - gpu/cmdline/kernel 可选启动覆盖项（cmdline 是单个字符串，透传 TEBOX_CMDLINE）
//   - variant 不被本接口接收：/cloudmachine/create 只收三件套宿主路径。
//     variant → 路径的解析：GET /image/list 拿镜像根目录 root，三件套约定为
//     <root>/<variant>/system.img|vendor.img|initramfs.img（tobox_player
//     logic/image ResolveVariant 的路径约定，Y4 web-admin 的 /image/resolve
//     返回值与此一致——该路由在 tobox_player 源码中不存在，客户端等价本地拼）。
//
// 创建即自启：服务端建容器即带 TEBOX_AUTOSTART 启动容器（一云机一容器），
// 没有独立的 start 步骤——与 /android/create（stopped + /android/start）语义不同。

// CloudMachinePortMapping 自定义端口映射（wire 形态与 tobox_player
// api/cloudmachine/v1.PortMapping 的 json tag 一致，驼峰）。
type CloudMachinePortMapping struct {
	// ContainerPort 容器内端口（必填，>0 才有效）
	ContainerPort int32 `json:"containerPort"`
	// HostPort 宿主端口；0 = docker 随机分配（响应回显 0）
	HostPort int32 `json:"hostPort,omitempty"`
	// HostIP 可选（如 0.0.0.0）；空 = 服务端默认
	HostIP string `json:"hostIP,omitempty"`
	// Protocol tcp/udp；空 = 服务端默认 tcp
	Protocol string `json:"protocol,omitempty"`
}

// CreateCloudMachineRequest POST /cloudmachine/create 的请求体
// （字段名严格对齐 tobox_player api/cloudmachine/v1.CreateReq）。
type CreateCloudMachineRequest struct {
	Name string `json:"name"`
	// CPUCores / MemoryMB / DiskMB 必填（服务端 required 校验）
	CPUCores int32 `json:"cpu_cores"`
	MemoryMB int32 `json:"memory_mb"`
	DiskMB   int32 `json:"disk_mb"`
	// 三件套宿主绝对路径（必填；来自 variant 解析或用户手填）
	SystemImg    string `json:"system_img"`
	VendorImg    string `json:"vendor_img"`
	InitramfsImg string `json:"initramfs_img"`

	// Image docker 镜像引用（可选；空 = 服务端缺省 tebox-api:latest）
	Image string `json:"image,omitempty"`
	// GPU 可选（透传 TEBOX_AUTOSTART_GPU）
	GPU string `json:"gpu,omitempty"`
	// Kernel 内核 Image 绝对路径（可选；空 = 镜像默认 gki 内核）
	Kernel string `json:"kernel,omitempty"`
	// Cmdline 内核命令行（可选，单个字符串透传 TEBOX_CMDLINE；空 = 镜像默认）
	Cmdline string `json:"cmdline,omitempty"`

	// Ports 可选端口块起点（5 对齐，30000-59995；0 = 自动分配）
	Ports int32 `json:"ports,omitempty"`
	// AdbPort 宿主侧 adb 映射端口（0 = 自动块内分配；指定冲突 +1 顺延）
	AdbPort int32 `json:"adbPort,omitempty"`
	// PortMappings 自定义端口映射（自动 5 端口块之外；空 = 无）
	PortMappings []CloudMachinePortMapping `json:"portMappings,omitempty"`
}

// CloudMachinePorts 宿主端口块（块内固定顺序 adb/grpc/cast/audio/control）
type CloudMachinePorts struct {
	ADB     int32 `json:"adb"`
	GRPC    int32 `json:"grpc"`
	Cast    int32 `json:"cast"`
	Audio   int32 `json:"audio"`
	Control int32 `json:"control"`
}

// CreateCloudMachineResult POST /cloudmachine/create 的 data 结构
type CreateCloudMachineResult struct {
	// ID 云机实例 ID（cm-<name>）
	ID string `json:"id"`
	// ContainerName docker 容器名（tebox-cm-<name>）
	ContainerName string `json:"container_name"`
	// Ports 宿主端口块（adb 为 adb connect 端口）
	Ports CloudMachinePorts `json:"ports"`
	// PortMappings 自定义端口映射回显（含 hostPort 冲突 +1 调整后的最终值）
	PortMappings []CloudMachinePortMapping `json:"portMappings"`
}

// CreateCloudMachine 创建云机（POST /cloudmachine/create）。
// 建容器即自启（TEBOX_AUTOSTART），无独立 start 步骤。
func (c *InstanceClient) CreateCloudMachine(ctx context.Context, req CreateCloudMachineRequest) (*CreateCloudMachineResult, error) {
	body, err := c.do(ctx, http.MethodPost, "/cloudmachine/create", req, opTimeout)
	if err != nil {
		return nil, err
	}
	data, err := unwrapEnvelope(body)
	if err != nil {
		return nil, err
	}
	var res CreateCloudMachineResult
	if len(data) > 0 {
		if err := json.Unmarshal(data, &res); err != nil {
			return nil, fmt.Errorf("/cloudmachine/create 响应解析失败: %w", err)
		}
	}
	if res.ID == "" {
		return nil, fmt.Errorf("/cloudmachine/create 未返回云机 ID")
	}
	return &res, nil
}

// CloudMachineImagePaths variant 对应的三件套宿主绝对路径。
//
// 路径约定 = tobox_player logic/image ResolveVariant：<image.root>/<variant>/
// 下的 system.img / vendor.img / initramfs.img。image.root 来自 GET /image/list
// 的 root 字段（服务端配置 image.root，默认 /mmc/tebox/images）。
func CloudMachineImagePaths(root, variant string) (system, vendor, initramfs string) {
	dir := path.Join(strings.TrimSuffix(root, "/"), variant)
	return path.Join(dir, "system.img"), path.Join(dir, "vendor.img"), path.Join(dir, "initramfs.img")
}

// ResolveVariantImages 解析 variant 的三件套宿主绝对路径与就绪状态
// （等价 Y4 的 GET /image/resolve/{variant}：该路由 tobox_player 未注册，
// 客户端用 /image/list 的 root + 约定文件名本地拼接，语义一致）。
//
// 返回的 Missing 为缺失/未就绪（不存在或 0 字节）的文件名列表（可空），
// Ready = len(Missing) == 0。
func (c *InstanceClient) ResolveVariantImages(ctx context.Context, variant string) (system, vendor, initramfs string, ready bool, missing []string, err error) {
	list, err := c.ListImages(ctx)
	if err != nil {
		return "", "", "", false, nil, err
	}
	if strings.TrimSpace(variant) == "" {
		return "", "", "", false, nil, fmt.Errorf("variant 为空，无法解析三件套路径")
	}
	for _, v := range list.Variants {
		if v.Variant != variant {
			continue
		}
		system, vendor, initramfs = CloudMachineImagePaths(list.Root, variant)
		for _, f := range v.Files {
			if !f.Ready {
				missing = append(missing, f.Name)
			}
		}
		return system, vendor, initramfs, len(missing) == 0, missing, nil
	}
	return "", "", "", false, nil, fmt.Errorf("镜像变体 %q 不存在（主机镜像列表中没有该变体）", variant)
}
