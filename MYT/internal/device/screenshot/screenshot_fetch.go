package screenshot

import (
	"bytes"
	"context"
	"fmt"
	"hash/fnv"
	"io"
	"log"
	"net/http"
	"strings"
	"time"

	"github.com/moyunteng/myt/internal/ports"
	"github.com/moyunteng/myt/internal/util"
)

func hashBytes64(b []byte) uint64 {
	h := fnv.New64a()
	_, _ = h.Write(b)
	return h.Sum64()
}

// fetchSingle 抓取单个容器截图，失败时保留旧数据。
//
// 三条抓图通道（按优先级）：
//  1. 公网模式：publicSnap 网关透传（DeviceIP 为 device_id，无法直连）
//  2. 自定义抓图：targetFetcher（V4 走 8088 截图接口，由 setup 注入）
//  3. 本地模式：直连容器 9082 /task=snap
//
// force=true 透传给 storeImage：跳过字节比对强制翻版本（刷新按钮语义）。
func (s *Service) fetchSingle(target ContainerTarget, key string, force bool) {
	s.fetchSingleForGeneration(target, key, force, 0)
}

// fetchSingleForGeneration 只提交仍属于当前选择代际与槽位失效代际的成功/失败结果。
// generation==0 用于 GetScreenshot 同步抓图，不受后台轮询选择切换影响（但仍受槽位失效保护）。
// 返回本轮实际提交的缓存项；过期代际或失效期间的在途抓图返回 (before, before, nil)，统计与通知一并跳过。
func (s *Service) fetchSingleForGeneration(target ContainerTarget, key string, force bool, generation uint64) (int64, int64, *CacheItem) {
	before := s.getItemVersion(key)
	ep := s.captureEpoch(target.DeviceIP, key)
	s.fetchSingleResult(target, key, force, generation, ep)
	s.mu.RLock()
	defer s.mu.RUnlock()
	if !s.epochMatchLocked(target.DeviceIP, key, ep) {
		return before, before, nil
	}
	item := s.cache[key]
	if item == nil {
		return before, before, nil
	}
	return before, item.Version, item
}

func (s *Service) fetchSingleResult(target ContainerTarget, key string, force bool, generation uint64, ep slotEpoch) {
	// 公网模式：走网关透传截图（DeviceIP 为 device_id，无法直连）
	// 注：公网通道（sdkapi_service_public.go PublicSnap 网关侧）固定 level=1，
	// 首期不跟随「截图设置」的清晰度配置（仅本地 9082 通道跟随）。
	if target.DeviceIP != "" && s.publicSnap != nil && isDeviceID(target.DeviceIP) {
		imgData, err := s.publicSnap(target.DeviceIP, target.IndexNum)
		if err != nil || len(imgData) == 0 {
			log.Printf("[screenshot] public fetchSingle 失败 key=%s deviceID=%s index=%d err=%v len=%d",
				key, target.DeviceIP, target.IndexNum, err, len(imgData))
			s.updateErrorForGeneration(target.DeviceIP, key, "error", generation, &ep)
			return
		}
		contentType := http.DetectContentType(imgData)
		if !strings.HasPrefix(contentType, "image/") {
			log.Printf("[screenshot] public fetchSingle 非图片 key=%s contentType=%s len=%d preview=%s",
				key, contentType, len(imgData), truncatePreview(imgData))
		}
		s.storeImageForGeneration(target.DeviceIP, key, imgData, contentType, "公网", force, generation, ep)
		return
	}

	// 自定义抓图通道（V4：8088 GET /android/:id/screenshot，超时/并发由注入方控制）
	if target.InstanceID != "" {
		fn := s.getTargetFetcher()
		if fn == nil {
			// 未注入却收到 V4 目标：绝不能回落到 9082（V4 主机上没有该端口，必然超时刷日志）
			s.updateErrorForGeneration(target.DeviceIP, key, "error", generation, &ep)
			return
		}
		imgData, contentType, err := fn(s.getContext(), target)
		if err != nil || len(imgData) == 0 {
			s.updateErrorWithReasonForGeneration(target.DeviceIP, key, "error", fmt.Sprintf("v4 抓图失败 instance=%s/%s err=%v",
				target.Backend, target.InstanceID, err), generation, &ep)
			return
		}
		s.storeImageForGeneration(target.DeviceIP, key, imgData, contentType, "V4", force, generation, ep)
		return
	}

	var addr ports.Addr
	if ports.IsMacvlanDirect(target.NetworkName, target.PortBindings) && target.ContainerIP != "" {
		addr = ports.Addr{Host: target.ContainerIP, Port: ports.PortMYTOS}
	} else {
		addr = ports.MappedPort(target.PortBindings, "9082", target.IndexNum, ports.OffsetMYTOS, target.DeviceIP)
	}
	url := fmt.Sprintf("http://%s:%d/task=snap&level=%d", addr.Host, addr.Port, s.snapLevel.Load())

	if util.DebugEnabled && target.DeviceIP == "192.0.2.46" {
		log.Printf("[screenshot:DEBUG] fetchSingle: key=%s networkName=%s isMacvlan=%v url=%s",
			key, target.NetworkName, ports.IsMacvlanDirect(target.NetworkName, target.PortBindings), url)
	}

	ctx, cancel := context.WithTimeout(s.getContext(), fetchTimeout)
	defer cancel()

	req, err := http.NewRequestWithContext(ctx, "GET", url, nil)
	if err != nil {
		s.updateErrorForGeneration(target.DeviceIP, key, "error", generation, &ep)
		return
	}

	resp, err := httpClient.Do(req)
	if err != nil {
		s.updateErrorForGeneration(target.DeviceIP, key, "error", generation, &ep)
		return
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		s.updateErrorForGeneration(target.DeviceIP, key, "error", generation, &ep)
		return
	}

	imgData, err := io.ReadAll(io.LimitReader(resp.Body, 5*1024*1024))
	if err != nil {
		s.updateErrorForGeneration(target.DeviceIP, key, "error", generation, &ep)
		return
	}

	contentType := resp.Header.Get("Content-Type")
	if contentType == "" {
		contentType = "image/jpeg"
	}
	s.storeImageForGeneration(target.DeviceIP, key, imgData, contentType, "", force, generation, ep)
}

// storeImage 写入截图缓存：内容未变化时只更新比较基线，不产生新版本。
//
// 三条抓图通道共用（原先各写一份几乎相同的比较/退避/日志代码，易演化分叉）。
// label 仅用于首次成功日志的前缀（如「公网」「V4」）。
// force=true：跳过字节比对直接翻新版本号（刷新按钮的「强制替换」语义——
// 即使画面内容与缓存一致也翻版本强推前端，用户看到「截图确实刷新了」）。
//
// 入口先做重压缩（recompressImage）：三条通道唯一汇聚点，PNG→JPEG q75 /
// 大 JPEG 重编码，把 IPC 与缓存的字节量压到 1/5~1/8（见 screenshot_recompress.go）。
// storeImageForGeneration 写入截图缓存：
//  1. 原始字节哈希前置比对：静止画面在进入 recompressImage 解码/重编码之前直接命中返回，
//     省掉 70%~90% 静止态图片编解码 CPU 开销；
//  2. 仅存压缩后的原始字节 rawData（不再预编码 DataURL 常驻内存），按需 base64 供兼容/MCP 消费；
//  3. 版本号严格单调递增（防止同毫秒 force=true 或快连抓漏推前端）。
func (s *Service) storeImageForGeneration(deviceIP, key string, imgData []byte, contentType, label string, force bool, generation uint64, ep slotEpoch) {
	srcLen := len(imgData)
	srcHash := hashBytes64(imgData)

	// 快路径：原始字节与上次抓取完全一致（静止画面）→ 直接跳过重压缩与内存分配
	if !force {
		s.mu.Lock()
		if (generation != 0 && s.selectionSeq != generation) || !s.epochMatchLocked(deviceIP, key, ep) {
			s.mu.Unlock()
			return
		}
		if existing := s.cache[key]; existing != nil && existing.rawData != nil && existing.srcLen == srcLen && existing.srcHash == srcHash {
			existing.UpdatedAt = time.Now()
			s.mu.Unlock()
			return
		}
		s.mu.Unlock()
	}

	if compressed, newType := recompressImage(imgData); newType != "" {
		imgData = compressed
		contentType = newType
	}
	if contentType == "" {
		contentType = http.DetectContentType(imgData)
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	// 抓图可能很慢；只有持写锁时仍匹配原选择代际且未发生槽位/设备/全量失效才允许提交。
	if (generation != 0 && s.selectionSeq != generation) || !s.epochMatchLocked(deviceIP, key, ep) {
		return
	}
	existing := s.cache[key]
	// 兜底字节比对：原始帧可能仅有无关元数据差异但重编码后像素完全一致；
	// 内容相等时不覆写 existing.rawData，避免与锁外 EncodedDataURL() 读取 slice header 产生数据竞争。
	if !force && existing != nil && existing.rawData != nil && bytes.Equal(existing.rawData, imgData) {
		existing.srcHash = srcHash
		existing.srcLen = srcLen
		existing.UpdatedAt = time.Now()
		return
	}
	isFirst := existing == nil || !existing.hasImage()
	ver := time.Now().UnixMilli()
	if existing != nil && ver <= existing.Version {
		ver = existing.Version + 1
	}
	s.cache[key] = &CacheItem{
		rawData:     imgData,
		contentType: contentType,
		srcHash:     srcHash,
		srcLen:      srcLen,
		Version:     ver,
		Status:      "ok",
		FailCount:   0,
		UpdatedAt:   time.Now(),
	}
	if isFirst {
		log.Printf("[screenshot] ★ %s首次截图成功: key=%s len=%d", label, key, len(imgData))
	}
}

// truncatePreview 截取前 200 字节用于日志预览
func truncatePreview(data []byte) string {
	n := len(data)
	if n > 200 {
		n = 200
	}
	return string(data[:n])
}
