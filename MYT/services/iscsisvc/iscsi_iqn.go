package iscsisvc

// iscsi_iqn.go — IQN→IP 映射缓存与占盘查询（从 iscsi_service.go 拆出）。

import (
	"github.com/moyunteng/myt/internal/config"
	"github.com/moyunteng/myt/internal/iscsitarget"
	"log"
	"sync"
	"time"
)

// addDiskEntry 动态添加 per-disk IQN entry 到运行中的 Target
func (s *IscsiServiceWrapper) addDiskEntry(iqn string, lunID int) {
	if s.targetSvc == nil || s.targetSvc.target == nil || s.targetMgr == nil {
		log.Printf("[iSCSI] addDiskEntry 跳过: targetSvc=%v target=%v targetMgr=%v", s.targetSvc != nil, s.targetSvc != nil && s.targetSvc.target != nil, s.targetMgr != nil)
		return
	}
	s.targetSvc.target.AddEntry(&iscsitarget.TargetEntry{
		IQN:  iqn,
		LUNs: &iscsitarget.SingleLUNProvider{Mgr: s.targetMgr, LunID: lunID},
	})
	log.Printf("[iSCSI] addDiskEntry 成功: iqn=%s lunID=%d", iqn, lunID)
}

// removeDiskEntry 从运行中的 Target 移除 per-disk IQN entry
func (s *IscsiServiceWrapper) removeDiskEntry(iqn string) {
	if s.targetSvc == nil || s.targetSvc.target == nil {
		return
	}
	s.targetSvc.target.RemoveEntry(iqn)
}

// iqnFromName 根据 disk name 生成 per-disk IQN
func iqnFromName(name string) string {
	return "iqn.2024.com.myt:disk." + name
}

// SetConfigManager 注入配置管理器。
//
//wails:ignore
func (s *IscsiServiceWrapper) SetConfigManager(cm *config.Manager) {
	s.configMgr = cm
}

// OccupiedDisk 已被占用的磁盘信息
type OccupiedDisk struct {
	IQN      string `json:"iqn"`
	DeviceIP string `json:"deviceIP"`
}

// GetOccupiedDisks 返回已被占用的磁盘 IQN 及对应设备 IP
// 优先查 Target 本地活跃连接（即使远程设备离线也能检测），再补充 IQN→IP 映射
func (s *IscsiServiceWrapper) GetOccupiedDisks() []OccupiedDisk {
	var result []OccupiedDisk
	seen := map[string]bool{}

	// 模式闸门：iSCSI 是 local 专属功能，非 local 直接返回空结果，并清掉
	// 跨模式残留的 IQN 映射缓存（防止缓存过期时触发全量 ListIscsi 洪峰）。
	if err := s.localOnly(); err != nil {
		s.invalidateIQNCache()
		return result
	}

	// Step 1: 从本地 Target 查询哪些 IQN 有活跃连接
	if s.targetSvc != nil && s.targetSvc.target != nil {
		activeSessions := s.targetSvc.target.GetActiveSessions()
		iqnToIP := s.buildIQNToIPMap() // 60s 缓存 + 单飞（无盘页 5s 轮询不再全量打设备）
		for iqn := range activeSessions {
			if seen[iqn] {
				continue
			}
			seen[iqn] = true
			ip := iqnToIP[iqn]
			result = append(result, OccupiedDisk{IQN: iqn, DeviceIP: ip})
		}
	}

	if len(result) > 0 {
		log.Printf("[iSCSI] GetOccupiedDisks: %d 个占用", len(result))
	}
	return result
}

// iqnCacheTTL IQN→IP 映射缓存时长：映射只在设备挂载/卸载时变化（变化点已接
// invalidateIQNCache 主动失效），TTL 只是兜底。
const iqnCacheTTL = 60 * time.Second

// invalidateIQNCache 挂载/卸载后主动失效 IQN 映射缓存（下一轮查询立即重建）。
func (s *IscsiServiceWrapper) invalidateIQNCache() {
	s.iqnCacheMu.Lock()
	s.iqnCache = nil
	s.iqnCacheMu.Unlock()
}

// buildIQNToIPMap 并行查询所有在线设备 iSCSI session（SDK-only，跳过 SSH fallback 加速）。
// 60s 缓存 + 单飞（查询进行中后来者等同一结果）：无盘页 5s 轮询不再每次打全部设备。
func (s *IscsiServiceWrapper) buildIQNToIPMap() map[string]string {
	// 模式闸门：非 local 不发起查询也不建缓存（GetOccupiedDisks 已挡住主要入口，
	// 此处兜底防其他调用方）。
	if err := s.localOnly(); err != nil {
		return map[string]string{}
	}
	s.iqnCacheMu.Lock()
	if s.iqnCache != nil && time.Since(s.iqnCacheAt) < iqnCacheTTL {
		cached := s.iqnCache
		s.iqnCacheMu.Unlock()
		return cached
	}
	if s.iqnCacheBusy { // 已有查询在飞：等它完成取共享结果（不重复发起）
		for s.iqnCacheBusy {
			s.iqnCacheMu.Unlock()
			time.Sleep(20 * time.Millisecond)
			s.iqnCacheMu.Lock()
		}
		cached := s.iqnCache
		s.iqnCacheMu.Unlock()
		return cached
	}
	s.iqnCacheBusy = true
	s.iqnCacheMu.Unlock()

	iqnToIP := map[string]string{}
	if s.configMgr != nil && s.sdkApiSvc != nil {
		devices := s.configMgr.GetOnlineDevices()
		var mu sync.Mutex
		var wg sync.WaitGroup
		for _, d := range devices {
			if d.IP == "" {
				continue
			}
			wg.Add(1)
			go func(ip string) {
				defer wg.Done()
				sessions, _ := s.sdkApiSvc.NewClient(ip).ListIscsi()
				if len(sessions) == 0 {
					return
				}
				mu.Lock()
				for _, ses := range sessions {
					if ses.IQN != "" {
						iqnToIP[ses.IQN] = ip
					}
				}
				mu.Unlock()
			}(d.IP)
		}
		wg.Wait()
	}

	s.iqnCacheMu.Lock()
	s.iqnCache = iqnToIP
	s.iqnCacheAt = time.Now()
	s.iqnCacheBusy = false
	s.iqnCacheMu.Unlock()
	return iqnToIP
}

// GetMountedDeviceIP 遍历在线设备查询哪台已挂载 iSCSI，没有则返回空
func (s *IscsiServiceWrapper) GetMountedDeviceIP() string {
	if err := s.localOnly(); err != nil {
		return ""
	}
	if s.configMgr == nil || s.sdkApiSvc == nil {
		return ""
	}
	devices := s.configMgr.GetOnlineDevices()
	for _, d := range devices {
		if d.IP == "" {
			continue
		}
		status, err := s.sdkApiSvc.NewClient(d.IP).GetIscsiStatus()
		if err == nil && status.IsMounted {
			return d.IP
		}
	}
	return ""
}
