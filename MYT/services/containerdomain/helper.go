package containerdomain

// ContainerDomainMutator 容器写入口 + 统一通知出口（NotifyUpdated）。
// 各域 wrapper（sdkapi/discover/app/v2/v4/device 状态上报）持有此接口：
// 生产装配注入 *ContainerDomains，单元测试未装配时回退 shared config.Manager
// （*config.Manager 同样实现该接口，见文件尾断言）。
import (
	"fmt"
	"github.com/moyunteng/myt/internal/config"
	"github.com/moyunteng/myt/internal/device/screenshot"
	"github.com/moyunteng/myt/internal/ports"
	"github.com/moyunteng/myt/internal/util"
)

type ContainerDomainMutator interface {
	ContainerMutationStore
	NotifyUpdated()
}

// ScreenshotTargets 构建指定容器来源的截图目标集（shared 与 owner 共用逻辑，
// v4 模式走 V4 目标通道）。原 root 包 ownerScreenshotTargets 迁移版。
// v4TargetBuilderr 由装配方注入（v4host 域的 v4ScreenshotTargets 实现），
// 避免本包反向依赖 v4 域。
type ScreenshotTargetSource interface {
	GetRunningAndroids() []config.AndroidInfo
}

// NewScreenshotTargetsFn 注入的 v4 目标集构建函数（可 nil：非 v4 装配无此依赖）。
var V4TargetsBuilder func(source ScreenshotTargetSource) []screenshot.ContainerTarget

// ScreenshotTargets 构建 V4/常规截图目标集；online 过滤在线状态。
//
// 标识符形态判定复用 screenshot.IsDeviceID（全仓唯一实现，勿写 ParseIP 副本）。
// DeviceIP 字段三种形态（历史约定：public 模式装的是 deviceID，见
// services/sdkapi/sdkapi_service.go NewClient 的语义注释——「public 模式：
// deviceIP 实际为 device_id，前端公网模式以 device_id 为标识，走网关透传」）：
//   - 真局域网 IP（local）：GetDeviceByIP 查设备表在线态
//   - deviceID（public）：设备表条目 IP 恒为 ""，GetDeviceByIP 永远查不到——
//     必须走 GetDeviceState(deviceID)；旧逻辑在此把全部 public 目标剔除导致无截图
//   - v4 边界：AndroidInfo.DeviceID 装的是主机 IP（v4 域约定），DeviceIP 可能
//     为空 → 走 GetDeviceState(t.DeviceID)，DeviceState 按 IP 键查（同值）
//
// shortID 诊断日志用：长序列号截断（保持前 8 位可辨识）。
func shortID(id string) string {
	if len(id) <= 8 {
		return id
	}
	return id[:8] + "…"
}

func ScreenshotTargets(cm *config.Manager, source ScreenshotTargetSource) []screenshot.ContainerTarget {
	online := func(t screenshot.ContainerTarget) bool {
		isIP := t.DeviceIP != "" && !screenshot.IsDeviceID(t.DeviceIP)
		if isIP {
			if dev := cm.GetDeviceByIP(t.DeviceIP); dev != nil {
				return dev.State == 0
			}
		}
		// 非真 IP（deviceID 形态或 DeviceIP 为空）按 deviceID 查；查不到（-1）
		// 时若 DeviceIP 是合法 IP 再兜底一次——两形态都查不到才判离线。
		if st := cm.GetDeviceState(t.DeviceID); st != -1 {
			return st == 0
		}
		return isIP && func() bool {
			dev := cm.GetDeviceByIP(t.DeviceIP)
			return dev != nil && dev.State == 0
		}()
	}
	if cm.GetDeployMode() == "v4" && V4TargetsBuilder != nil {
		return screenshot.FilterOnline(V4TargetsBuilder(source), online)
	}
	targets := make([]screenshot.ContainerTarget, 0)
	for _, a := range source.GetRunningAndroids() {
		if cm.GetDeployMode() == "v2" && len(a.PortBindings) == 0 && !(ports.IsMacvlanDirect(a.NetworkName, a.PortBindings) && a.ContainerIP != "") {
			util.Debugf("[screenshot] v2 跳过无端口映射且非直连容器: %s_%d", a.IP, a.IndexNum)
			continue
		}
		targets = append(targets, screenshot.ContainerTarget{
			DeviceID: a.DeviceID, DeviceIP: a.IP, IndexNum: a.IndexNum,
			ContainerIP: a.ContainerIP, NetworkName: a.NetworkName, PortBindings: a.PortBindings,
		})
	}
	screenshot.SortTargets(targets)
	kept := screenshot.FilterOnline(targets, online)
	// [shot-diag] 目标集采样：owner store 容器条目的 DeviceID/DeviceIP 形态与
	// online 过滤前后数量——与 SetSelectedDevices 的 ids 口径直接比对。
	// 按设备聚合（每台设备一行：序列号+容器数+首容器 IP），能直接看出
	// 「某设备容器缺失」或「DeviceID 口径漂移」。
	if len(targets) > 0 {
		byDev := map[string]int{}
		firstIP := map[string]string{}
		for _, t := range kept {
			byDev[t.DeviceID]++
			if firstIP[t.DeviceID] == "" {
				firstIP[t.DeviceID] = t.DeviceIP
			}
		}
		summary := ""
		for id, n := range byDev {
			summary += fmt.Sprintf("%s(%d@%s) ", shortID(id), n, firstIP[id])
		}
		util.Debugf("[shot-diag] targets mode=%s raw=%d kept=%d devs: %s",
			cm.GetDeployMode(), len(targets), len(kept), summary)
	}
	return kept
}

// TargetFetcherFactory 构造 V4 抓图回调（由 v4host 域注入，避免反向依赖）。
var TargetFetcherFactory func(cm *config.Manager) screenshot.TargetFetcher
