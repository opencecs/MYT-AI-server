package mirrorimg

import (
	"fmt"
	"log"
	"strings"

	"github.com/moyunteng/myt/internal/firmware"
	"github.com/moyunteng/myt/internal/taskqueue"
)

// 固件刷写任务提交入口：刷写全走任务队列（用户决策，替代旧即时刷写链）。
// 执行体见 internal/taskqueue/handlers_firmware.go（worker 池 5 并发、五阶段
// 进度、无超时兜底）；本文件只做提交前校验 + 防重 + 创建任务。

// FlashTargetDevice 单台刷写目标（deviceGen = 设备当前运行代际，identity.gen
// 主判定源——非空时 internal 侧不再 SSH 兜底查询）。
type FlashTargetDevice struct {
	DeviceIP  string `json:"deviceIp"`
	Name      string `json:"name,omitempty"`
	DeviceGen string `json:"deviceGen,omitempty"`
}

// targetModeOf 固件条目 → 目标模式（target_mode）：优先结构化代际
// android_version（"v2" | "v3"，24 类目）；通用固件按 name 解析机型+代际
// （与前端 parseFirmwareName 同口径——name 形如 "R1QV3 固件"）。
func targetModeOf(fw *firmware.Firmware) string {
	if fw == nil {
		return ""
	}
	if g := strings.TrimSpace(fw.AndroidVersion); g != "" {
		return g
	}
	// name 代际解析：兼容 "R1QV3 固件"、"r1q-v2" 等带后缀名称，取最后一个 v 后紧跟的连续数字前缀
	lower := strings.ToLower(fw.Name)
	for pos := len(lower); pos > 0; {
		i := strings.LastIndex(lower[:pos], "v")
		if i < 0 {
			break
		}
		j := i + 1
		for j < len(lower) && lower[j] >= '0' && lower[j] <= '9' {
			j++
		}
		if j > i+1 {
			return "v" + lower[i+1:j]
		}
		pos = i
	}
	return ""
}

// SubmitFlashTask 提交固件刷写任务（单任务多台，worker 池 5 并发）。
// 返回任务 ID；校验失败返回错误（缓存缺失/同设备已在刷写队列中）。
func (s *FirmwareServiceWrapper) SubmitFlashTask(fw firmware.Firmware, devices []FlashTargetDevice) (string, error) {
	if s.taskSvc == nil {
		return "", fmt.Errorf("任务队列服务未就绪，请稍后再试")
	}
	if len(devices) == 0 {
		return "", fmt.Errorf("未选择设备")
	}
	localPath := firmware.CachedFirmwarePath(fwDir(), &fw)
	if localPath == "" {
		return "", fmt.Errorf("固件 %s 未下载（请先下载再刷写）", fw.Name)
	}
	// 目标模式：固件包自身代际（target_mode，跨模式判定与确认轮询同源）
	mode := targetModeOf(&fw)
	if mode == "" {
		return "", fmt.Errorf("固件 %s 无版本代信息（无法确定目标模式）", fw.Name)
	}

	// 同设备防重：running/queued 的 firmwareFlash 任务已含相同 deviceIp 则拒绝
	// （受理后设备必然重启生效，重复刷写浪费且危险）。扁平化的任务 map 顶层
	// deviceIps 直接可比。防重检查与创建必须整体处于 submitMu 临界区——
	// List 是快照，检查完再 Create 之间存在竞态窗口，并发提交同 IP 会双过。
	s.submitMu.Lock()
	defer s.submitMu.Unlock()
	ips := make([]string, 0, len(devices))
	for _, d := range devices {
		if d.DeviceIP != "" {
			ips = append(ips, d.DeviceIP)
		}
	}
	if dupIP := s.taskSvc.HasActiveTaskForDevices("firmwareFlash", ips); dupIP != "" {
		return "", fmt.Errorf("设备 %s 已在刷写队列中，请勿重复提交", dupIP)
	}

	list := make([]taskqueue.FirmwareFlashDevice, 0, len(devices))
	for _, d := range devices {
		list = append(list, taskqueue.FirmwareFlashDevice{DeviceIP: d.DeviceIP, Name: d.Name, DeviceGen: d.DeviceGen})
	}
	taskID := s.taskSvc.CreateFirmwareFlashTask(fw.ID, fw.Name, fw.Version, mode, localPath, list)
	log.Printf("[firmware] 已提交刷写任务: fw=%s(%s) mode=%s devices=%d task=%s", fw.Name, fw.Version, mode, len(devices), taskID)
	return taskID, nil
}

// findFlashingDeviceIP 在任务列表里找 running/queued 的 firmwareFlash 任务与
// 本次目标的重复设备 IP；命中返回该 IP（防重拒绝文案用）。
func findFlashingDeviceIP(tasks []map[string]any, devices []FlashTargetDevice) string {
	want := make(map[string]bool, len(devices))
	for _, d := range devices {
		if d.DeviceIP != "" {
			want[d.DeviceIP] = true
		}
	}
	for _, task := range tasks {
		if typ, _ := task["type"].(string); typ != "firmwareFlash" {
			continue
		}
		switch status, _ := task["status"].(string); status {
		case "running", "queued":
		default:
			continue
		}
		switch rawIPs := task["deviceIps"].(type) {
		case []string:
			for _, ip := range rawIPs {
				if want[ip] {
					return ip
				}
			}
		case []any:
			for _, raw := range rawIPs {
				if ip, ok := raw.(string); ok && want[ip] {
					return ip
				}
			}
		}
	}
	return ""
}
