// AndroidTypeAware 客户端变体注入：在 V3 部署模式（local/public）下按目标实例的
// androidType 给 sdkapi.Client 打形态标记，客户端层据此对 V2 专属接口分派 V1/V2 路径
// （见 internal/sdkapi/android_v2_dispatch.go）。
//
// 设备端 GET /android 的 androidType 真实口径（myt-sdk-go android_v1_get_android_container_list.go）：
//   - "V3"（镜像 label v=3）→ 模拟器容器，必须走 V1 /android/* 端点；
//   - "V2"（其他镜像）       → V2 容器镜像，必须走 /androidV2/* 端点；
//   - ""  （旧固件缺省）     → 按 V1 /android/* 处理。
//
// 注意：V2 部署模式（deployMode=="v2"）走超级 SDK/2375 翻译层，与本模块无关，直接跳过。
package sdkapi

import (
	"strings"

	sdkapi "github.com/moyunteng/myt/internal/sdkapi"
)

// isV2ImageType 判断设备端下发的 androidType 是否为 V2 容器镜像。
// 仅明确为 "V2"（大小写不敏感）时返回 true；"V3"（模拟器）与空串（老固件）均返回 false。
func isV2ImageType(androidType string) bool {
	return strings.EqualFold(strings.TrimSpace(androidType), "V2")
}

// isV2ImageInstance 查 configManager 缓存判定指定设备上的 name 实例是否为 V2 容器镜像。
func (s *SdkApiServiceWrapper) isV2ImageInstance(deviceIP, name string) bool {
	if s.cm == nil || name == "" || s.cm.GetDeployMode() == "v2" {
		return false
	}
	for _, a := range s.cm.GetAndroidsByDevice(s.deviceIDFor(deviceIP)) {
		if a.Name == name {
			return isV2ImageType(a.AndroidType)
		}
	}
	return false
}

// markV2ImageFor 查 configManager 缓存判定 name 实例是否为 V2 容器镜像，命中时标记客户端走 /androidV2/*。
func (s *SdkApiServiceWrapper) markV2ImageFor(client *sdkapi.Client, deviceIP, name string) {
	if s.isV2ImageInstance(deviceIP, name) {
		client.MarkV2Image()
	}
}

// deviceIDFor deviceIP（可能是 IP 也可能是 device_id）→ configManager 键（deviceID）。
// 优先 IP 反查设备表，失败时原样使用（public 模式 deviceIP 即 device_id，
// 且公网列表缓存条目的 DeviceID/IP 字段都存 device_id）。
func (s *SdkApiServiceWrapper) deviceIDFor(deviceIP string) string {
	if dev := s.cm.GetDeviceByIP(deviceIP); dev != nil && dev.DeviceID != "" {
		return dev.DeviceID
	}
	if dev := s.cm.GetDevice(deviceIP); dev != nil && dev.DeviceID != "" {
		return dev.DeviceID
	}
	return deviceIP
}
