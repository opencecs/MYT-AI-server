package v2hostsvc

// v2_service_probe_bg.go — 超级 SDK 主动就绪探测（P2-2）。
//
// 低频定时探测 SuperSdkReady=false 的 v2 设备：容器刷新触发的被动探测
// （probeSuperSdkReadyAsync）依赖用户操作，装机完成后若用户不再刷新容器，
// 就绪状态永远停在 false——本探测作为兜底主动翻转。
// 任务通知路径（NotifySuperSdkReady）不受冷却约束，本探测复用同一冷却记账。

import (
	"time"

	"github.com/moyunteng/myt/internal/util"
)

// superSdkBgProbeInterval 主动探测周期。5min 覆盖装机后的就绪翻转窗口
// （EnsureSuperSdk 分钟级 + 81 回验），又不至于退化成高频 81 轮询——
// 只探 SuperSdkReady=false 的设备（已就绪的无需再探）。
const superSdkBgProbeInterval = 5 * time.Minute

// StartSuperSdkBgProbe 启动主动就绪探测循环（幂等，setup_background 挂载；
// 非 v2 模式 tick 自检空转——对齐 StartHeartbeat 的常驻语义，免模式切换启停联动）。
func (s *V2ServiceWrapper) StartSuperSdkBgProbe() {
	s.probeMu.Lock()
	if s.probeStarted {
		s.probeMu.Unlock()
		return
	}
	s.probeStarted = true
	stopCh := make(chan struct{})
	s.probeStopCh = stopCh
	s.probeMu.Unlock()

	util.GoSafe(func() {
		ticker := time.NewTicker(superSdkBgProbeInterval)
		defer ticker.Stop()
		for {
			select {
			case <-stopCh:
				return
			case <-ticker.C:
				s.superSdkBgProbeTick()
			}
		}
	})
}

// StopSuperSdkBgProbe 停止主动探测循环（进程退出时调用）。
func (s *V2ServiceWrapper) StopSuperSdkBgProbe() {
	s.probeMu.Lock()
	defer s.probeMu.Unlock()
	if !s.probeStarted {
		return
	}
	s.probeStarted = false
	close(s.probeStopCh)
}

// superSdkBgProbeTick 一轮探测：枚举 v2 设备表中 SuperSdkReady=false 且在线的
// 主机，逐台走 probeSuperSdkReadyAsync（15min 冷却 + 在途去重天然限流——
// 多设备同 tick 触发也只保留一轮在途/冷却窗口内的 81 请求）。
func (s *V2ServiceWrapper) superSdkBgProbeTick() {
	if s.configManager.GetDeployMode() != "v2" {
		return
	}
	for _, dev := range s.configManager.GetDeviceList() {
		// v2 模式下所有在线且未确认超级 SDK 就绪的设备均纳入巡检（含 q1/c1/p1 裸名与 v1 型号，
		// 此前写死 dev.Version != "v2" 会把裸名/v1 主机永久漏掉）
		if dev.State != 0 || dev.SuperSdkReady {
			continue
		}
		if dev.IP == "" {
			continue
		}
		s.probeSuperSdkReadyAsync(dev.DeviceID, dev.IP)
	}
}
