package v2hostsvc

import (
	"context"
	"fmt"
	"log"
	"time"

	"github.com/moyunteng/myt/internal/taskqueue"
	"github.com/moyunteng/myt/internal/util"
	"github.com/moyunteng/myt/internal/v2host"
)

// --- 超级 SDK 一键安装（任务队列接入）---
//
// v2 准入放宽后（仅 UDP+2375 可达即可添加），81 缺失的主机进列表时标记
// SuperSdkReady=false；用户在设备详情/添加结果处点「安装超级 SDK」触发本文件
// 的 InstallSuperSdk——它只负责校验 + 提交 superSdkInstall 任务（执行体在
// internal/v2host/supersdk.go 的 EnsureSuperSdk，handler 见
// internal/taskqueue/handlers_supersdk.go）：持久化/恢复/进度推送/超时兜底
// 全由任务队列接管，前端在任务面板看阶段进度（dp.stage），完成后经
// devicelist:updated（就绪状态翻转广播）感知。

// SetTaskQueueService 注入任务队列服务（setup.go 装配，InstallSuperSdk 提交用）。
//
//wails:ignore
func (s *V2ServiceWrapper) SetTaskQueueService(svc *taskqueue.Service) {
	s.taskSvc = svc
}

// InstallSuperSdk 提交超级 SDK 安装任务（幂等：81 已就绪时 EnsureSuperSdk
// 直接短路返回已安装）。deviceID 兼容序列号与 IP（resolveDevice 兜底）。
// 返回任务 ID，立即返回不阻塞（镜像拉取分钟级由任务队列异步执行）。
//
// 前置就绪校验：提交任务前先读落库的就绪状态，ready=true 直接报错
// 「已安装，无需重复安装」——读的是缓存而非现场 81 探测（避免提交按钮
// 卡 20s 探测超时；缓存 false 但设备实际已装的场景由 EnsureSuperSdk 的
// 幂等短路兜底，白跑一次但不产生副作用）。
func (s *V2ServiceWrapper) InstallSuperSdk(deviceID string) (string, error) {
	if s.configManager.GetDeployMode() != "v2" {
		return "", fmt.Errorf("仅 v2 模式支持安装超级 SDK")
	}
	if s.taskSvc == nil {
		return "", fmt.Errorf("任务队列服务未就绪，请稍后再试")
	}
	dev, err := s.resolveDevice(deviceID)
	if err != nil {
		return "", err
	}
	if dev.IP == "" {
		return "", fmt.Errorf("设备 IP 未知，无法安装超级 SDK")
	}
	if dev.SuperSdkReady {
		return "", fmt.Errorf("超级 SDK 已安装，无需重复安装")
	}
	taskID := s.taskSvc.CreateSuperSdkInstallTask(dev.IP)
	log.Printf("[v2supersdk] 已提交安装任务: ip=%s task=%s image=%s", dev.IP, taskID, v2host.SuperSdkImage)
	return taskID, nil
}

// CheckSuperSdkReady 查询超级 SDK 就绪状态并落库（前端设备详情刷新用）。
// 通过 ProbeSuperSdkStatus 区分「2375 确证容器缺失/停止/缺端口段（definitive）」
// 与「网络瞬时超时（!definitive）」：
//   - definitive=true：权威落库（允许 true→false，确保删容器/缺端口段后能重新安装）；
//   - definitive=false 且缓存已是 true：保持现值防 UI 抖动。
func (s *V2ServiceWrapper) CheckSuperSdkReady(deviceID string) (bool, error) {
	dev, err := s.resolveDevice(deviceID)
	if err != nil {
		return false, err
	}
	if dev.IP == "" {
		return false, fmt.Errorf("设备 IP 未知")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	ready, definitive, _ := s.client.ProbeSuperSdkStatus(ctx, dev.IP)
	if !ready && !definitive && dev.SuperSdkReady {
		return dev.SuperSdkReady, nil
	}
	if definitive {
		s.configManager.SetDeviceSuperSdkReady(dev.DeviceID, ready)
	} else {
		s.configManager.UpdateDeviceSuperSdkReady(dev.DeviceID, ready)
	}
	s.emitDeviceList()
	return ready, nil
}

// NotifySuperSdkReady 超级 SDK 安装任务终态通知（taskqueue 经 setup 注入回调，
// P1-1）：权威写入就绪态并广播（ready=true/false 均可落库，绕过探测冷却）。
func (s *V2ServiceWrapper) NotifySuperSdkReady(deviceIP string, ready bool) {
	dev := s.configManager.GetDeviceByIP(deviceIP)
	if dev == nil {
		log.Printf("[v2supersdk] 任务终态通知但设备不存在: ip=%s ready=%v", deviceIP, ready)
		return
	}
	s.configManager.SetDeviceSuperSdkReady(dev.DeviceID, ready)
	s.emitDeviceList()
	log.Printf("[v2supersdk] 任务终态落库: ip=%s id=%s ready=%v", deviceIP, shortID(dev.DeviceID), ready)
}

// superSdkProbeInterval 低频 81 就绪探测的冷却窗口：同一主机只保留一轮在途探测，
// 冷却期内再次触发直接跳过（容器刷新高频触发点——手动刷新/添加/上线翻转——
// 若每次都发 81 探测会退回替换前的高频 81 请求量；15 分钟足够覆盖装机后的
// 就绪翻转窗口，装机路径本身有 EnsureSuperSdk 的 81 回验 + 任务事件广播）。
// 任务终态路径（NotifySuperSdkReady）不受本冷却约束——任务成功是权威信号。
const superSdkProbeInterval = 15 * time.Minute

// probeSuperSdkReadyAsync 低频异步 81 就绪探测：容器列表已改走 2375 直查（不再
// 顺带发 81 请求），原「81 拉取成功即落 SuperSdkReady=true」的信号消失——改由
// 本探测维护就绪状态：成功落 true（UpdateDeviceSuperSdkReady 内 false→true 快速
// 恢复），失败不写不广播（防抖规则同 UpdateDeviceSuperSdkReady 注释）。
// 每主机 15 分钟冷却 + 在途去重（不阻塞调用方，失败静默）。
func (s *V2ServiceWrapper) probeSuperSdkReadyAsync(deviceID, ip string) {
	now := time.Now()
	s.sdkProbeMu.Lock()
	if st := s.sdkProbe[ip]; st != nil {
		if st.inFlight || now.Sub(st.lastAt) < superSdkProbeInterval {
			s.sdkProbeMu.Unlock()
			return
		}
	}
	s.sdkProbe[ip] = &sdkProbeState{lastAt: now, inFlight: true}
	s.sdkProbeMu.Unlock()

	util.GoSafe(func() {
		defer func() {
			s.sdkProbeMu.Lock()
			st := s.sdkProbe[ip]
			if st != nil {
				st.inFlight = false
			}
			s.sdkProbeMu.Unlock()
		}()
		ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
		defer cancel()
		ready, definitive, _ := s.client.ProbeSuperSdkStatus(ctx, ip)
		changed := false
		if definitive {
			changed = s.configManager.SetDeviceSuperSdkReady(deviceID, ready)
		} else if ready {
			changed = s.configManager.UpdateDeviceSuperSdkReadyChecked(deviceID, true)
		}
		if changed {
			s.emitDeviceList()
		}
	})
}
