package sdkapi

import (
	"context"
	"fmt"
	"log"

	"github.com/moyunteng/myt/internal/config"
	"github.com/moyunteng/myt/internal/v4host"
	"github.com/moyunteng/myt/internal/v4ws"
	"github.com/moyunteng/myt/services/v4hostsvc"
)

// --- V4 模式的实例操作分支（8088 REST）---
//
// V4 的 REST 主键是 (backend, id) 联合主键，与 V3 的「容器名 name」不同：
// 前端沿用既有签名（deviceIP + name），这里按 (DeviceID=主机IP, Name) 反查缓存
// 解析出 {id, backend}（见 v4hostsvc.ResolveRef）。
//
// 已接入：列表 / 启动 / 停止 / 删除 / 重置（重启语义）/ 剪贴板 / 设备档案
// 未接入（V4 SDK 无对应端点或语义待定，调用返回明确错误，见各方法 TODO）：
//   创建实例、改名、移动坑位、标签、机型列表、终端 exec、镜像操作
// （剪贴板与设备档案见 v4_clipboard.go + 本文件末尾三个 v4 方法，2026-10 接入）

// v4OpContext 操作上下文（统一超时）
func v4OpContext() context.Context { return context.Background() }

// v4DeviceIP 把前端传入的标识解析为 V4 主机纯 IP。
func (s *SdkApiServiceWrapper) v4DeviceIP(ident string) string {
	return v4hostsvc.HostIP(s.resolveDeviceIP(ident))
}

// listAndroidsV4 V4 列表分支：REST /android → config.AndroidInfo（含 indexNum 派生）。
func (s *SdkApiServiceWrapper) listAndroidsV4(deviceIP string) ([]config.AndroidInfo, error) {
	ip := s.v4DeviceIP(deviceIP)
	list, err := v4hostsvc.ListInstances(v4OpContext(), s.v4Idx, ip)
	if err != nil {
		return nil, err
	}
	return list, nil
}

// startAndroidV4 POST /android/start
func (s *SdkApiServiceWrapper) startAndroidV4(deviceIP, name string) error {
	ip := s.v4DeviceIP(deviceIP)
	ref, err := v4hostsvc.ResolveRef(s.cm, ip, name)
	if err != nil {
		return err
	}
	if err := v4hostsvc.NewInstanceClient(ip).Start(v4OpContext(), ref); err != nil {
		return err
	}
	s.notifyAndroidsChanged([]string{ip})
	return nil
}

// stopAndroidV4 POST /android/stop
func (s *SdkApiServiceWrapper) stopAndroidV4(deviceIP, name string) error {
	ip := s.v4DeviceIP(deviceIP)
	ref, err := v4hostsvc.ResolveRef(s.cm, ip, name)
	if err != nil {
		return err
	}
	if err := v4hostsvc.NewInstanceClient(ip).Stop(v4OpContext(), ref); err != nil {
		return err
	}
	s.notifyAndroidsChanged([]string{ip})
	return nil
}

// deleteAndroidV4 POST /android/delete（连数据一起删除，不可恢复）
func (s *SdkApiServiceWrapper) deleteAndroidV4(deviceIP, name string) error {
	ip := s.v4DeviceIP(deviceIP)
	ref, err := v4hostsvc.ResolveRef(s.cm, ip, name)
	if err != nil {
		return err
	}
	if err := v4hostsvc.NewInstanceClient(ip).Delete(v4OpContext(), ref); err != nil {
		return err
	}
	// 乐观移除缓存条目（WS 的 deleted 事件是权威源，但事件可能滞后/断连）
	if containerID := v4ws.InstanceKey(ref.Backend, ref.ID); containerID != "" && s.cm != nil {
		if s.containerStore().RemoveAndroidByContainer(ip, containerID) {
			s.notifyContainers()
		}
	}
	s.notifyAndroidsChanged([]string{ip})
	return nil
}

// restartAndroidV4 V4 无「容器 restart」端点，用 /android/reset（重启底层环境，
// wipe_data=false 不清数据）承接「重启」语义。
// TODO(v4): 若产品要求「关机再开机」语义，改为 Stop + Start 两段调用。
func (s *SdkApiServiceWrapper) restartAndroidV4(deviceIP, name string) error {
	ip := s.v4DeviceIP(deviceIP)
	ref, err := v4hostsvc.ResolveRef(s.cm, ip, name)
	if err != nil {
		return err
	}
	if err := v4hostsvc.NewInstanceClient(ip).Reset(v4OpContext(), ref, false); err != nil {
		return err
	}
	s.notifyAndroidsChanged([]string{ip})
	return nil
}

// resetAndroidV4 POST /android/reset（wipeData=true 时恢复出厂），start=true 时随后开机。
func (s *SdkApiServiceWrapper) resetAndroidV4(deviceIP, name string, wipeData, start bool) error {
	ip := s.v4DeviceIP(deviceIP)
	ref, err := v4hostsvc.ResolveRef(s.cm, ip, name)
	if err != nil {
		return err
	}
	if err := v4hostsvc.NewInstanceClient(ip).Reset(v4OpContext(), ref, wipeData); err != nil {
		return err
	}
	// V4 的 /android/reset 只重建环境，不负责开机：调用方要求 start 时补一次 start
	// （V3 的 ResetAndroid 语义是「重置后可选开机」，两端行为对齐）。
	if start {
		if err := v4hostsvc.NewInstanceClient(ip).Start(v4OpContext(), ref); err != nil {
			s.notifyAndroidsChanged([]string{ip})
			return err
		}
	}
	s.notifyAndroidsChanged([]string{ip})
	return nil
}

// updateAndroidV4 修改实例配置（POST /android/update，见 internal/v4host/update.go）。
//
// 状态放开（2026-10 产品决策）：SDK 语义是改动 applied on the next StartInstance，
// running 实例也允许提交（下次开机生效），不再强制 stopped 校验；仅保留实例
// 存在性校验（反查不存在的实例明确报错）。running 时如何提示用户由前端控制。
// 成功后 REST 补拉刷新列表（cpu/memory/disk 配额随列表回填缓存）。
func (s *SdkApiServiceWrapper) updateAndroidV4(deviceIP, name string, req v4host.UpdateRequest) error {
	ip := s.v4DeviceIP(deviceIP)
	ref, err := v4hostsvc.ResolveRef(s.cm, ip, name)
	if err != nil {
		return err
	}
	// 存在性校验：反查不到的实例明确报错（不依赖服务端 404 的消息口径）
	client := v4hostsvc.NewInstanceClient(ip)
	list, err := client.List(v4OpContext())
	if err != nil {
		return err
	}
	found := false
	for _, it := range list.Instances {
		if it.ID == ref.ID && (ref.Backend == "" || it.Backend == ref.Backend) {
			if ref.Backend == "" {
				ref.Backend = it.Backend
			}
			found = true
			break
		}
	}
	if !found {
		return fmt.Errorf("未找到云机 %s（可能已被删除，请刷新列表）", name)
	}
	if _, err := client.Update(v4OpContext(), ref, req); err != nil {
		return err
	}
	log.Printf("[sdkapi] V4 修改实例配置成功: 主机=%s 实例=%s/%s cpu=%d mem=%d disk=%d name=%q",
		ip, ref.Backend, ref.ID, req.CPUCores, req.MemoryMB, req.DiskMB, req.Name)
	s.notifyAndroidsChanged([]string{ip})
	return nil
}

// v4NotSupported V4 尚未接入的操作统一错误（前端 toast 可见，避免静默失败）。
func v4NotSupported(op string) error {
	log.Printf("[sdkapi] V4 模式不支持的操作: %s", op)
	return fmt.Errorf("tebox 模式暂不支持「%s」", op)
}

// GetAndroidDetail 查询容器详情（V4 真实数据）。
//
// V4（tobox_player 8088）没有 per-instance 详情端点，权威数据就是 GET /android
// 列表：按实例反查缓存定位 (backend,id)，再拉一次 REST 列表取该实例的最新字段
// （状态/资源配额/磁盘占用/adb 端口/宿主映射端口/三件套路径），转成与列表缓存
// 同构的条目返回（转换与 WS 快照/REST 补拉共用 v4CacheItem，字段口径一致）。
// V3 走 GetAndroidInfo（设备端 MYTOS 通道），非 V4 模式不支持。
func (s *SdkApiServiceWrapper) GetAndroidDetail(deviceIP, name string) (*config.AndroidInfo, error) {
	if !s.isV4Mode() {
		return nil, v4NotSupported("容器详情")
	}
	ip := s.v4DeviceIP(deviceIP)
	ref, err := v4hostsvc.ResolveRef(s.cm, ip, name)
	if err != nil {
		return nil, err
	}
	list, err := v4hostsvc.NewInstanceClient(ip).List(v4OpContext())
	if err != nil {
		return nil, err
	}
	for _, it := range list.Instances {
		if it.ID != ref.ID || (ref.Backend != "" && it.Backend != ref.Backend) {
			continue
		}
		info := v4hostsvc.CacheItemFromInstance(it, ip, s.v4Idx)
		return &info, nil
	}
	return nil, fmt.Errorf("未找到云机 %s@%s（可能已被删除，请刷新列表）", name, ip)
}

// --- V4 剪贴板与设备档案（POST /android/clipboard、/android/configure）---

// setAndroidClipboardV4 设置云机剪贴板（POST /android/clipboard）。
// paste=true 时云机把文本直接粘贴到当前焦点输入框。成功不推列表事件
// （剪贴板不影响实例列表/截图），只记日志。
func (s *SdkApiServiceWrapper) setAndroidClipboardV4(deviceIP, name, text string, paste bool) error {
	ip := s.v4DeviceIP(deviceIP)
	ref, err := v4hostsvc.ResolveRef(s.cm, ip, name)
	if err != nil {
		return err
	}
	if err := v4hostsvc.NewInstanceClient(ip).SetClipboard(v4OpContext(), ref, text, paste); err != nil {
		return err
	}
	// 记下主动设置的文本（按实例），供 WS 回灌路径做防回声比对
	if s.v4Clip != nil {
		s.v4Clip.Remember(ip, v4ws.InstanceKey(ref.Backend, ref.ID), text)
	}
	log.Printf("[sdkapi] V4 设置剪贴板成功: 主机=%s 实例=%s paste=%v %d 字符",
		ip, v4ws.InstanceKey(ref.Backend, ref.ID), paste, len([]rune(text)))
	return nil
}

// getAndroidProfileV4 读云机设备档案：WS snapshot 下发时已落缓存
// （config.AndroidInfo.Profile），直接反查，不额外打 REST。
func (s *SdkApiServiceWrapper) getAndroidProfileV4(deviceIP, name string) (*config.AndroidProfile, error) {
	ip := s.v4DeviceIP(deviceIP)
	if s.cm != nil {
		for _, a := range s.cm.GetAndroidsByDevice(ip) {
			if a.Name == name || a.ID == name {
				return a.Profile, nil
			}
		}
	}
	return nil, fmt.Errorf("未找到云机 %s@%s（档案随 WS 快照下发，请待设备连接后重试）", name, ip)
}

// configureAndroidProfileV4 设置云机设备档案（POST /android/configure，覆盖式写入）。
// 成功后把 profile 写回缓存条目（REST 列表不带 profile，WS 下一轮快照会再校准），
// 并触发列表推送让弹窗/预填拿到新值。
func (s *SdkApiServiceWrapper) configureAndroidProfileV4(deviceIP, name string, profile *config.AndroidProfile) error {
	if profile == nil {
		return fmt.Errorf("设备档案为空")
	}
	ip := s.v4DeviceIP(deviceIP)
	ref, err := v4hostsvc.ResolveRef(s.cm, ip, name)
	if err != nil {
		return err
	}
	if err := v4hostsvc.NewInstanceClient(ip).Configure(v4OpContext(), ref, *profile); err != nil {
		return err
	}
	// 写回缓存（乐观更新；WS 下一轮 snapshot 是权威校准）
	containerID := v4ws.InstanceKey(ref.Backend, ref.ID)
	if s.cm != nil && s.containerStore().PatchAndroidProfile(ip, containerID, profile) {
		s.notifyContainers()
	}
	s.notifyAndroidsChanged([]string{ip})
	log.Printf("[sdkapi] V4 设置设备档案成功: 主机=%s 实例=%s", ip, containerID)
	return nil
}
