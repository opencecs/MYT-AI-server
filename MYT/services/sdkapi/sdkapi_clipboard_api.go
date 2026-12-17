package sdkapi

import (
	"log"

	"github.com/moyunteng/myt/internal/config"
	"github.com/moyunteng/myt/internal/v4host"
)

// v4_clipboard_api.go — 云机剪贴板/档案/配置的 Wails 入口（V4 分支）。
// 从 v4hostsvc 域拆入：这些是 SdkApiServiceWrapper 方法（Wails 绑定层），
// V4 分支的实现（setAndroidClipboardV4 等）在 sdkapi_service_droid_v4.go。

// SetAndroidClipboard 设置云机剪贴板（前端右键「粘贴本机剪贴板」调用）。
// V4 分支见 sdkapi_service_droid_v4.go；V3/local/public/v2 走设备端 mytos API
// （历史行为保持不变）。
func (s *SdkApiServiceWrapper) SetAndroidClipboard(deviceIP, androidName, text string, paste bool) error {
	if s.isV4Mode() {
		return s.setAndroidClipboardV4(deviceIP, androidName, text, paste)
	}
	// V3 等模式：设备端 SetClipboard（/clipboard?cmd=2，无 paste 语义，仅落剪贴板）
	client, err := s.getMytosClientForAndroid(deviceIP, androidName)
	if err != nil {
		return err
	}
	if err := client.SetClipboard(text); err != nil {
		return err
	}
	log.Printf("[sdkapi] 设置云机剪贴板成功: %s@%s %d 字符", androidName, deviceIP, len([]rune(text)))
	return nil
}

// GetAndroidProfile 读云机设备档案（弹窗预填）。V4：WS snapshot 落缓存的
// config.AndroidInfo.Profile；其他模式无此概念（nil）。
func (s *SdkApiServiceWrapper) GetAndroidProfile(deviceIP, androidName string) (*config.AndroidProfile, error) {
	if s.isV4Mode() {
		return s.getAndroidProfileV4(deviceIP, androidName)
	}
	return nil, nil
}

// ConfigureAndroidProfile 设置云机设备档案（V4 POST /android/configure）。
func (s *SdkApiServiceWrapper) ConfigureAndroidProfile(deviceIP, androidName string, profile *config.AndroidProfile) error {
	if s.isV4Mode() {
		return s.configureAndroidProfileV4(deviceIP, androidName, profile)
	}
	return v4NotSupported("设备档案")
}

// UpdateAndroid 修改云机配置（V4 专属，POST /android/update）。
//
// 三态语义（对应服务端 optional / StringList）：
//   - 标量（name/cpu/mem/disk）：nil 指针 = 不变
//   - 覆盖项标量（gpu/kernel/三件套）：nil = 不变；指向 "" = 清除（回退 variant 默认）；
//     指向非空 = 替换
//   - cmdline/append：nil = 不变；指向 "[]" = 清空（回退 variant 默认）；
//     指向 `["a","b"]` = 整体替换（cmdline）/追加（append）——wire 形态的
//     JSON 字符串包数组，token→JSON 的转换在前端做（见 UpdateAndroidArgs 注释）
//
// 字段多且语义分三态，平铺参数已不可读，改用参数结构体（V4CreateInstanceParams 同风格）。
func (s *SdkApiServiceWrapper) UpdateAndroid(deviceIP, androidName string, args UpdateAndroidArgs) error {
	if s.isV4Mode() {
		req := v4host.UpdateRequest{}
		if args.Name != nil {
			req.Name = *args.Name
		}
		if args.CPUCores != nil {
			req.CPUCores = *args.CPUCores
		}
		if args.MemoryMB != nil {
			req.MemoryMB = *args.MemoryMB
		}
		if args.DiskMB != nil {
			req.DiskMB = *args.DiskMB
		}
		req.SystemImage = args.SystemImage
		req.VendorImage = args.VendorImage
		req.InitramfsImage = args.InitramfsImage
		req.GPU = args.GPU
		req.Kernel = args.Kernel
		req.Cmdline = args.Cmdline
		req.Append = args.Append
		return s.updateAndroidV4(deviceIP, androidName, req)
	}
	return v4NotSupported("修改配置")
}

// UpdateAndroidArgs 修改实例配置参数（前端 → UpdateAndroid）。
//
// cmdline/append 由前端传 wire 形态（JSON 字符串包数组，如 "[\"a\",\"b\"]"）：
// 前端把 token 列表序列化后区分三态——不传（undefined）=不变、传 "[]"=清空、
// 传非空数组=替换。指针字段由 Wails bindings 以 null 表达 nil。
type UpdateAndroidArgs struct {
	Name     *string `json:"name"`
	CPUCores *int32  `json:"cpuCores"`
	MemoryMB *int32  `json:"memoryMB"`
	DiskMB   *int32  `json:"diskMB"`

	SystemImage    *string `json:"systemImage"`
	VendorImage    *string `json:"vendorImage"`
	InitramfsImage *string `json:"initramfsImage"`
	GPU            *string `json:"gpu"`
	Kernel         *string `json:"kernel"`
	// Cmdline wire 形态 JSON token 数组；nil = 不变，"[]" = 清空，非空 = 替换
	Cmdline *string `json:"cmdline"`
	// Append wire 形态 JSON token 数组；nil = 不变，"[]" = 清空，非空 = 追加
	Append *string `json:"append"`
}
