package maintenance

// tebox_player SDK 版本检查（v4 模式）。
//
// v4 语义澄清：V4 主机自身即 tobox_player，直接管理容器，没有「独立基座容器」
// 概念（发布站也只有 local 基座的 slug=qemu 条目，无 v4 基座 hosts）——所以 v4
// 不做基座检查，SDK 自身就是「基座」这一层的更新载体。
//
// 对比两端（D-2：设备侧不做版本裁决，最新版本只看发布站 version）：
//   - 设备当前：8088 /info version（Basic Auth admin/myt，v4host.InstanceClient
//     ——v4 模式无 SSH，当前版本只能从设备侧读；/info 不可达 → Current=0）
//   - 发布站 latest：fetchLatestTeboxHost（/api/v1/hosts/latest?slug=qemu）的
//     version 字段——与升级链路（拉发布站新镜像重建基座）同源同版本载体
//
// 判定 hasUpdate：current < latest（整型递增版本号）。设备不可达/发布站不可达
// 都不报错中断——返回结构内带 message 说明（与 TeboxBaseCheckResult 同口径，
// 检查能力「尽量给出答案」）。未配置发布站：NotConfigured=true + message 引导
// （前端跳设置页，与基座检查同型）。

import (
	"fmt"
	"strconv"

	"github.com/moyunteng/myt/internal/v4host"
)

// TeboxSdkCheckResult v4 主机 tobox_player SDK 版本检查结果（前端展示字段，
// 与 TeboxBaseCheckResult 同型，前端可共用渲染结构）。
type TeboxSdkCheckResult struct {
	// Current 设备 SDK 当前版本号（/info 不可达时为 0）
	Current int `json:"current"`
	// Latest 发布站最新版本号（查询失败时为 0）
	Latest int `json:"latest"`
	// HasUpdate current < latest（有更新）；两侧任一未知时为 false
	HasUpdate bool `json:"hasUpdate"`
	// Message 面向用户的状态说明（不可达/已是最新/有更新）
	Message string `json:"message"`
	// NotConfigured 发布站未配置（配置缺失）——前端据此展示设置页跳转引导
	NotConfigured bool `json:"notConfigured"`
}

// TeboxSdkVersionCheck 检查一台 v4 主机的 tobox_player SDK 是否有更新
// （发布站 version 比对，D-2/D-5）。
func TeboxSdkVersionCheck(deviceIP string) *TeboxSdkCheckResult {
	ip := extractPureIP(deviceIP)
	res := &TeboxSdkCheckResult{}

	// 1) 设备当前版本：8088 /info（Basic Auth admin/myt，与实例操作同凭据）
	info, err := v4host.NewInstanceClient(ip, v4host.DefaultUser, v4host.DefaultPassword).GetInfo(nil)
	if err != nil {
		res.Message = fmt.Sprintf("SDK 版本查询失败（8088 /info）: %v", err)
		return res
	}
	res.Current = info.Version

	// 2) 发布站最新版本（未配置发布站 = 配置缺失，明确提示引导配置；不可达
	// = 明确报错终止，不静默降级——与基座镜像链路同口径）
	if !TeboxReleaseConfigured() {
		res.NotConfigured = true
		res.Message = teboxReleaseNotConfiguredErr
		return res
	}
	_, latestStr, err := fetchLatestTeboxHost(teboxReleaseSlug)
	if err != nil {
		res.Message = fmt.Sprintf("最新版本查询失败（发布站）: %v", err)
		return res
	}
	latest := parseIntSafe(latestStr)
	if latest <= 0 {
		res.Message = fmt.Sprintf("发布站返回版本号异常: %q", latestStr)
		return res
	}
	res.Latest = latest

	if res.Current < latest {
		res.HasUpdate = true
		res.Message = fmt.Sprintf("SDK 有更新：v%d → v%d", res.Current, latest)
	} else {
		res.Message = fmt.Sprintf("SDK 已是最新（v%d）", res.Current)
	}
	return res
}

// parseIntSafe 整型解析（非数字/空串返回 0）。
func parseIntSafe(s string) int {
	n, err := strconv.Atoi(s)
	if err != nil {
		return 0
	}
	return n
}
