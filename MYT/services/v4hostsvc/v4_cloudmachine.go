package v4hostsvc

import (
	"context"
	"fmt"
	"log"
	"strings"
	"time"

	"github.com/moyunteng/myt/internal/v4host"
)

// --- V4 云机创建（POST /cloudmachine/create，Wails 暴露）---
//
// 与 CreateInstance（/android/create）的差异：
//   - /cloudmachine/create 收三件套宿主绝对路径，不收 variant：服务端不解析
//     变体，客户端先经 /image/list 的 root 解析 variant → 路径再创建
//     （等价 Y4 web-admin 的 /image/resolve 流程；该路由 tobox_player 未注册，
//     客户端本地拼接，路径约定一致：<root>/<variant>/system.img|vendor.img|initramfs.img）。
//   - 端口参数仅此接口有：adbPort / portMappings / ports（端口块起点）。
//   - 创建即自启：服务端建容器即 TEBOX_AUTOSTART（一云机一容器），没有独立
//     start 步骤——因此本流程不发 /android/start，也没有 Start/StartError 语义。
//   - name 必填（服务端 v:"required"，空名 400 透传）；前端同样拦截。
//
// 刷新：创建后走一次 REST 全量补拉写缓存并推 androidlist:updated
// （与 CreateInstance 同一套 refreshAfterCreate）。

// CloudMachinePortMappingParam 前端提交的自定义端口映射（驼峰与 Wails params 一致）
type CloudMachinePortMappingParam struct {
	// ContainerPort 容器内端口（必填，1-65535；前端校验）
	ContainerPort int32 `json:"containerPort"`
	// HostPort 宿主端口；0 = docker 随机分配
	HostPort int32 `json:"hostPort"`
	// Protocol tcp/udp；空 = 服务端默认 tcp
	Protocol string `json:"protocol"`
}

// V4CreateCloudMachineParams 创建云机参数（前端 CreateInstanceV4Dialog 提交）
type V4CreateCloudMachineParams struct {
	// Host 主机 IP（可为 ip:8088；空则用设备列表里唯一的主机）
	Host string `json:"host"`
	// Name 云机名（可选；留空由服务层自动生成 cm-<时间戳>；服务端校验字符集/长度）
	Name string `json:"name"`
	// CPUCores / MemoryMB / DiskMB 资源配置（服务端 required，0 会被 400 拒绝）
	CPUCores int32 `json:"cpuCores"`
	MemoryMB int32 `json:"memoryMB"`
	DiskMB   int32 `json:"diskMB"`
	// Variant 镜像变体名（来自 ListImages；服务端解析成三件套路径后创建）
	Variant string `json:"variant"`

	// --- 启动覆盖项（高级选项，全部可选）---
	// GPU 后端（"" = 服务端默认；合法值 gfxstream | virgl | mali）
	GPU string `json:"gpu"`
	// Kernel 宿主机内核 Image 绝对路径（"" = 镜像默认 gki 内核）
	Kernel string `json:"kernel"`
	// Cmdline 内核命令行（单个字符串，透传 TEBOX_CMDLINE；"" = 镜像默认）
	Cmdline string `json:"cmdline"`

	// --- 端口（仅 /cloudmachine/create 支持）---
	// Ports 可选端口块起点（5 对齐，30000-59995；0 = 自动分配）
	Ports int32 `json:"ports"`
	// AdbPort 宿主侧 adb 映射端口（0 = 自动；指定冲突 +1 顺延）
	AdbPort int32 `json:"adbPort"`
	// PortMappings 自定义端口映射（自动 5 端口块之外；空 = 无）
	PortMappings []CloudMachinePortMappingParam `json:"portMappings"`
}

// V4CreatedCloudMachine 创建结果（回传前端展示用）
type V4CreatedCloudMachine struct {
	// ID 云机实例 ID（cm-<name>）
	ID string `json:"id"`
	// Name 创建时传入的云机名
	Name string `json:"name"`
	// ContainerName docker 容器名（tebox-cm-<name>）
	ContainerName string `json:"containerName"`
	// AdbPort 宿主 adb 端口（toast 展示 adb connect <ip>:<adbPort>）
	AdbPort int32 `json:"adbPort"`
	// Ports 完整端口块（grpc/cast/audio/control 顺延）
	GrpcPort    int32 `json:"grpcPort"`
	CastPort    int32 `json:"castPort"`
	AudioPort   int32 `json:"audioPort"`
	ControlPort int32 `json:"controlPort"`
	// PortMappings 自定义端口映射回显（含冲突 +1 调整后的最终值）
	PortMappings []CloudMachinePortMappingParam `json:"portMappings"`
}

// V4ResolvedVariant variant 三件套解析结果（前端创建前 resolve 展示用，
// 一般由 CreateCloudMachine 内部调用，不需要单独走一次）
type V4ResolvedVariant struct {
	Variant string `json:"variant"`
	SystemImage    string `json:"systemImage"`
	VendorImage    string `json:"vendorImage"`
	InitramfsImage string `json:"initramfsImage"`
	// Ready 三件套齐全可用
	Ready bool `json:"ready"`
	// Missing 缺失/未就绪的文件名列表
	Missing []string `json:"missing"`
}

// ResolveVariantImages 解析 variant 三件套宿主路径（GET /image/list → 本地拼接）。
// 供前端在提交前预检（灰项/缺文件提示）；创建流程内部也会再走一次。
func (s *V4ServiceWrapper) ResolveVariantImages(host string, variant string) (*V4ResolvedVariant, error) {
	if s.configManager.GetDeployMode() != "v4" {
		return nil, requireV4Mode("镜像解析")
	}
	ip := HostIP(host)
	if ip == "" {
		var err error
		if ip, err = s.defaultV4Host(); err != nil {
			return nil, err
		}
	}
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	sys, vendor, init, ready, missing, err := NewInstanceClient(ip).ResolveVariantImages(ctx, strings.TrimSpace(variant))
	if err != nil {
		return nil, err
	}
	return &V4ResolvedVariant{
		Variant:        strings.TrimSpace(variant),
		SystemImage:    sys,
		VendorImage:    vendor,
		InitramfsImage: init,
		Ready:          ready,
		Missing:        missing,
	}, nil
}

// CreateCloudMachine 创建云机（POST /cloudmachine/create）：
// variant → 三件套路径解析 → 创建（建容器即自启，无独立 start 步骤）。
//
// resolve 失败/未就绪（Missing 列表非空）直接报错不创建；三件套路径为空同样
// 报错——/cloudmachine/create 收宿主绝对路径，没有 variant 兜底。
func (s *V4ServiceWrapper) CreateCloudMachine(p V4CreateCloudMachineParams) (*V4CreatedCloudMachine, error) {
	if s.configManager.GetDeployMode() != "v4" {
		return nil, requireV4Mode("创建云机")
	}
	name := strings.TrimSpace(p.Name)
	if name == "" {
		// 名称可选：留空自动生成 cm-<紧凑时间戳>（如 cm-20261127094530），
		// 符合 /cloudmachine/create 的字符约束（字母/数字/中划线/下划线）；
		// 重名由服务端报错，前端提示用户改个名字即可，不做客户端去重。
		name = "cm-" + time.Now().Format("20060102150405")
	}
	ip := HostIP(p.Host)
	if ip == "" {
		var err error
		if ip, err = s.defaultV4Host(); err != nil {
			return nil, err
		}
	}
	client := NewInstanceClient(ip)
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Minute)
	defer cancel()

	// ① variant → 三件套宿主绝对路径（/image/list root + 约定文件名）
	variant := strings.TrimSpace(p.Variant)
	if variant == "" {
		return nil, fmt.Errorf("未选择镜像变体，无法创建云机")
	}
	sys, vendor, init, ready, missing, err := client.ResolveVariantImages(ctx, variant)
	if err != nil {
		return nil, fmt.Errorf("镜像变体 %s 解析失败: %w", variant, err)
	}
	if !ready || sys == "" || vendor == "" || init == "" {
		return nil, fmt.Errorf("镜像变体 %s 未就绪：缺少 %s", variant, strings.Join(missing, "、"))
	}

	// ② POST /cloudmachine/create（字段名以 tobox_player api 层 struct tag 为准）
	req := v4host.CreateCloudMachineRequest{
		Name:         name,
		CPUCores:     p.CPUCores,
		MemoryMB:     p.MemoryMB,
		DiskMB:       p.DiskMB,
		SystemImg:    sys,
		VendorImg:    vendor,
		InitramfsImg: init,
		GPU:          p.GPU,
		Kernel:       p.Kernel,
		Cmdline:      p.Cmdline,
		Ports:        p.Ports,
		AdbPort:      p.AdbPort,
	}
	for _, m := range p.PortMappings {
		if m.ContainerPort <= 0 {
			continue // 前端已过滤，防御性跳过无效行
		}
		req.PortMappings = append(req.PortMappings, v4host.CloudMachinePortMapping{
			ContainerPort: m.ContainerPort,
			HostPort:      m.HostPort,
			Protocol:      m.Protocol,
		})
	}
	created, err := client.CreateCloudMachine(ctx, req)
	if err != nil {
		return nil, err
	}
	log.Printf("[v4] 云机已创建(自启): host=%s id=%s container=%s adb=%d variant=%s",
		ip, created.ID, created.ContainerName, created.Ports.ADB, variant)

	result := &V4CreatedCloudMachine{
		ID:            created.ID,
		Name:          name,
		ContainerName: created.ContainerName,
		AdbPort:       created.Ports.ADB,
		GrpcPort:      created.Ports.GRPC,
		CastPort:      created.Ports.Cast,
		AudioPort:     created.Ports.Audio,
		ControlPort:   created.Ports.Control,
	}
	for _, m := range created.PortMappings {
		result.PortMappings = append(result.PortMappings, CloudMachinePortMappingParam{
			ContainerPort: m.ContainerPort, HostPort: m.HostPort, Protocol: m.Protocol,
		})
	}
	s.refreshAfterCreate(ip)
	return result, nil
}
