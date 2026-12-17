package taskqueue

// ports.go — 模式域能力注入（对齐 containerdomain 的「包级函数变量 + setup 显式
// 赋值 + 使用处 nil 检查」纪律）。共享包 taskqueue 不 import v4host/v2host 实现，
// 依赖方向：setup（main 包，已 import 两边）在装配时赋值。
//
// 注入 nil 时对应任务直接失败并报「未装配」（不静默降级——吞错在掩盖漏装）。

import (
	"context"
)

// SuperSDKInstaller V2 超级 SDK 安装所需的窄能力（v2host.Client 的子集）。
type SuperSDKInstaller interface {
	// EnsureSuperSdk 检测并部署超级 SDK（分钟级长任务，进度经回调推送）。
	EnsureSuperSdk(ctx context.Context, ip string, onProgress func(stage, message string)) (*SuperSDKEnsureResult, error)
}

// SuperSDKEnsureResult EnsureSuperSdk 的结果载荷（taskqueue 不消费字段，
// 仅为签名完整性保留）。
type SuperSDKEnsureResult struct{}

// superSDKInstaller V2 超级 SDK 安装器（setup 注入；nil = 未装配）。
var superSDKInstaller SuperSDKInstaller

// SetSuperSDKInstaller 注入 V2 超级 SDK 安装器（setup 装配调用）。
func SetSuperSDKInstaller(i SuperSDKInstaller) {
	superSDKInstaller = i
}

// SuperSDKInstallerFor 返回超级 SDK 安装器；未装配返回 nil。
func SuperSDKInstallerFor() SuperSDKInstaller {
	return superSDKInstaller
}

// onSuperSdkReady 超级 SDK 安装任务终态通知（setup 注入 v2Svc 的落库+广播：
// UpdateDeviceSuperSdkReady + devicelist:updated emit）。ready=true=安装成功，
// false=安装失败。nil = 未装配（taskqueue 不感知就绪状态，行为与注入前一致）。
// 任务路径的落库不受探测冷却约束——任务终态是权威信号（P1-1）。
var onSuperSdkReady func(deviceIP string, ready bool)

// SetSuperSdkReadyNotifier 注入就绪通知回调（setup 装配调用）。
func SetSuperSdkReadyNotifier(fn func(deviceIP string, ready bool)) {
	onSuperSdkReady = fn
}

// notifySuperSdkReady 安装任务成功/失败终态时通知（nil 安全）。
func notifySuperSdkReady(deviceIP string, ready bool) {
	if onSuperSdkReady != nil {
		onSuperSdkReady(deviceIP, ready)
	}
}
