package maintenance

// tebox_player SDK 安装状态查询（增强版，teboxsdk.go 的 TeboxSdkStatus 拆出）。
//
// 三项信息来源：
//   - installed：8088 /health 可达（唯一判定口径——已装但不可达视为安装损坏，
//     UI 提示重装；不引入 running/stopped 两态）
//   - version：发布站 /hosts/latest 的 version 字段（D-2 版本只看发布站——
//     SDK 本体由基座容器管理，设备侧 8088 /info version 是「打镜像时塞进去的
//     数」，不随发布站升版变化；未配置发布站时 version 空 + message 说明）
//   - instanceCount：8088 /info 的 instanceCount（「该 tebox 上的实例总数」，
//     SDK v7 起提供；真机 192.0.2.142 v7 实测返回 1）
//
// 一次 /info 只取 instanceCount（version 已切发布站，不消费 /info 的 version）。
//
// version / instanceCount 查询失败不降级为错误——状态查询「尽量给出答案」：
// installed 是硬判定，其余字段缺失时前端按未知处理（message 内带原因）。

import (
	"fmt"
	"log"

	"github.com/moyunteng/myt/internal/v4host"
)

// TeboxSdkStatus 设备 tebox_player SDK 安装状态查询（前端「tebox 安装/卸载」
// 菜单与确认弹窗展示）。installed = 8088 /health 就绪；version = 发布站最新
// 版本（D-2：版本只看发布站）。
func TeboxSdkStatus(deviceIP string) map[string]interface{} {
	ip := extractPureIP(deviceIP)
	installed := CheckTeboxSdkHealth(ip)
	res := map[string]interface{}{
		"installed":     installed,
		"port":          teboxHealthPort,
		"version":       "",
		"instanceCount": 0,
	}
	// version：发布站 /hosts/latest（未配置/不可达 → version 空 + message 说明，
	// 不影响 installed 判定与 instanceCount）
	if !TeboxReleaseConfigured() {
		res["message"] = "发布站未配置，无法获取最新版本（请在设置中配置发布站地址）"
	} else if _, ver, err := fetchLatestTeboxHost(teboxReleaseSlug); err != nil {
		log.Printf("[teboxsdk] %s 状态查询发布站 version 失败: %v", ip, err)
		res["message"] = fmt.Sprintf("发布站版本查询失败: %v", err)
	} else {
		res["version"] = ver
	}

	if !installed {
		if _, has := res["message"]; !has {
			res["message"] = "SDK 不可达（8088 /health 无响应）——未安装或安装损坏"
		}
		return res
	}

	// instanceCount：8088 /info（不查 /backend/list——真机 v7 的 /api.json
	// 契约无该端点，只有 /info 自带实例总数）
	info, err := v4host.NewInstanceClient(ip, v4host.DefaultUser, v4host.DefaultPassword).GetInfo(nil)
	if err != nil {
		log.Printf("[teboxsdk] %s 状态查询 /info 失败: %v", ip, err)
		msg := fmt.Sprintf("SDK 实例数查询失败: %v", err)
		if prev, _ := res["message"].(string); prev != "" {
			msg = prev + "；" + msg
		}
		res["message"] = msg
	} else {
		res["instanceCount"] = info.InstanceCount
	}
	return res
}
