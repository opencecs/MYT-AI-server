package iscsisvc

import (
	"fmt"
	"log"
	"math"
	"os"
	"path/filepath"
	"sync"

	"github.com/moyunteng/myt/internal/iscsitarget"
)

type IscsiTargetStatus struct {
	Running bool   `json:"running"`
	IQN     string `json:"iqn"`
	Portal  string `json:"portal"`
	APIAddr string `json:"apiAddr"`
}

type IscsiTargetServiceWrapper struct {
	mu       sync.RWMutex
	manager  *iscsitarget.Manager
	target   *iscsitarget.Target
	api      *iscsitarget.APIServer
	portal   string
	apiAddr  string
	started  bool
	iscsiSvc *IscsiServiceWrapper
}

// NewIscsiTargetServiceWrapper 创建 Target 配置服务。
// 存储目录创建/已有磁盘加载失败即返回错误（数据面服务不带病运行：目录建不出来
// 意味着后续 CreateDisk 全部失败，启动时失败好过首次建盘时炸）。加载失败的错误
// 含义是「部分映像不可用」（LoadExisting 内部逐盘容错，只有注册表整体损坏才报错）。
func NewIscsiTargetServiceWrapper(rootDir string) (*IscsiTargetServiceWrapper, error) {
	storageDir := filepath.Join(rootDir, "iscsi-storage")
	if err := os.MkdirAll(storageDir, 0755); err != nil {
		return nil, fmt.Errorf("创建 iSCSI 存储目录 %s 失败: %w", storageDir, err)
	}

	mgr := iscsitarget.NewManager(storageDir)
	if err := mgr.LoadExisting(); err != nil {
		return nil, fmt.Errorf("加载 iSCSI 已有磁盘映像失败: %w", err)
	}

	portal := "0.0.0.0:3260"
	apiAddr := "127.0.0.1:9000"

	return &IscsiTargetServiceWrapper{
		manager: mgr,
		portal:  portal,
		apiAddr: apiAddr,
	}, nil
}

// buildEntries 为已有磁盘构建 TargetEntry 列表
func (s *IscsiTargetServiceWrapper) buildEntries() []*iscsitarget.TargetEntry {
	luns := s.manager.List()
	entries := make([]*iscsitarget.TargetEntry, 0, len(luns))
	for _, l := range luns {
		iqn := iqnForDisk(l.Name)
		entries = append(entries, &iscsitarget.TargetEntry{
			IQN:  iqn,
			LUNs: &iscsitarget.SingleLUNProvider{Mgr: s.manager, LunID: l.ID},
		})
	}
	return entries
}

// iqnForDisk 根据 disk name 生成 per-disk IQN
func iqnForDisk(name string) string {
	return "iqn.2024.com.myt:disk." + name
}

// StartTarget 启动 iSCSI Target。
func (s *IscsiTargetServiceWrapper) StartTarget() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.started {
		return nil
	}

	entries := s.buildEntries()
	target := iscsitarget.NewTarget(s.portal, entries)
	if err := target.Start(); err != nil {
		return fmt.Errorf("启动 iSCSI Target 失败: %w", err)
	}
	s.target = target

	s.api = iscsitarget.NewAPIServer(s.manager, s.target)
	api := s.api
	apiAddr := s.apiAddr
	go func() {
		if err := api.Start(apiAddr); err != nil {
			log.Printf("[iSCSI Target] Management API 停止: %v", err)
		}
	}()

	s.started = true
	iqnCount := len(entries)
	log.Printf("[iSCSI Target] 已启动 - Portal: %s, IQNs: %d", s.portal, iqnCount)
	return nil
}

// StopTarget 停止 iSCSI Target（仅停止监听、断开会话并将 LUN 刷盘，不关闭后端文件句柄，
// 保证停止后点击「启动服务」或停机态管理磁盘时句柄仍然有效）。
func (s *IscsiTargetServiceWrapper) StopTarget() {
	s.mu.Lock()
	if !s.started {
		s.mu.Unlock()
		return
	}
	target := s.target
	api := s.api
	s.started = false
	s.mu.Unlock()

	if target != nil {
		target.Stop()
	}
	if api != nil {
		api.Stop()
	}
	if s.manager != nil {
		s.manager.SyncAll()
	}
	log.Printf("[iSCSI Target] 已停止")
}

// ShutdownTarget 进程退出时停止 iSCSI Target 并刷盘关闭全部 LUN 后端文件句柄。
//
//wails:ignore
func (s *IscsiTargetServiceWrapper) ShutdownTarget() {
	s.StopTarget()
	if s.manager != nil {
		s.manager.CloseAll()
	}
}

// GetTargetStatus 查询 Target 运行状态。
func (s *IscsiTargetServiceWrapper) GetTargetStatus() IscsiTargetStatus {
	s.mu.RLock()
	running := s.started && s.target != nil && s.target.IsRunning()
	target := s.target
	portal := s.portal
	apiAddr := s.apiAddr
	s.mu.RUnlock()

	iqn := ""
	if target != nil {
		entries := target.GetEntries()
		if len(entries) > 0 {
			iqn = entries[0].IQN
		}
	}
	return IscsiTargetStatus{
		Running: running,
		IQN:     iqn,
		Portal:  portal,
		APIAddr: apiAddr,
	}
}

// CreateDisk 创建 Target 磁盘（LUN 后端）。
func (s *IscsiTargetServiceWrapper) CreateDisk(name string, sizeGB int64, diskType string, storageDir string) (*iscsitarget.DiskResponse, error) {
	if name == "" || sizeGB <= 0 {
		return nil, fmt.Errorf("名称和大小不能为空")
	}

	lun, err := s.manager.CreateAutoID(name, sizeGB, diskType == "thin", storageDir)
	if err != nil {
		return nil, fmt.Errorf("创建磁盘失败: %w", err)
	}

	iqn := iqnForDisk(name)
	// 动态添加 IQN entry 到运行中的 Target
	s.mu.RLock()
	target := s.target
	s.mu.RUnlock()
	if target != nil {
		target.AddEntry(&iscsitarget.TargetEntry{
			IQN:  iqn,
			LUNs: &iscsitarget.SingleLUNProvider{Mgr: s.manager, LunID: lun.ID},
		})
	}

	return &iscsitarget.DiskResponse{
		IQN:     iqn,
		LUN:     lun.ID,
		Success: true,
		Message: "created",
	}, nil
}

// DeleteDisk 删除 Target 磁盘。
func (s *IscsiTargetServiceWrapper) DeleteDisk(name string, force bool) error {
	if name == "" {
		return fmt.Errorf("名称不能为空")
	}
	iqn := iqnForDisk(name)
	s.mu.RLock()
	target := s.target
	iscsiSvc := s.iscsiSvc
	s.mu.RUnlock()

	var lunID int
	hasLun := false
	for _, l := range s.manager.List() {
		if l.Name == name {
			lunID = l.ID
			hasLun = true
			break
		}
	}

	if !force && target != nil {
		for _, active := range target.GetActiveIQNs() {
			if active == iqn {
				return fmt.Errorf("磁盘 %s 正在被使用，请先卸载或使用强制删除", name)
			}
		}
	}

	// 先移除 Target entry 防止 5s 删文件窗口期 open-iscsi 自动重连，再关闭活跃 session
	if target != nil {
		target.RemoveEntry(iqn)
		if force {
			target.CloseSessionsByIQN(iqn)
		}
	}
	if err := s.manager.Delete(name); err != nil {
		if target != nil && hasLun {
			target.AddEntry(&iscsitarget.TargetEntry{
				IQN:  iqn,
				LUNs: &iscsitarget.SingleLUNProvider{Mgr: s.manager, LunID: lunID},
			})
		}
		return err
	}
	if iscsiSvc != nil {
		iscsiSvc.InvalidateIQNCache()
	}
	return nil
}

// ResizeDisk 扩容磁盘映像并联动设备端（rescan + growpart + resize2fs）
func (s *IscsiTargetServiceWrapper) ResizeDisk(deviceIP, name string, newSizeGB int64) (*IscsiResizeResponse, error) {
	if name == "" || newSizeGB <= 0 {
		return nil, fmt.Errorf("名称和新大小不能为空")
	}
	// 委托给 IscsiServiceWrapper，它包含完整的 Target + 设备端联动逻辑
	s.mu.RLock()
	iscsiSvc := s.iscsiSvc
	s.mu.RUnlock()
	if iscsiSvc != nil && deviceIP != "" {
		return iscsiSvc.ResizeDiskImage(deviceIP, "", name, newSizeGB)
	}
	// 无 iscsiSvc 或无设备 IP 时，只做 Target 端扩容
	if err := s.manager.Resize(name, newSizeGB); err != nil {
		return nil, fmt.Errorf("Target 端扩容失败: %w", err)
	}
	return &IscsiResizeResponse{Success: true}, nil
}

// ListDisks 列出 Target 磁盘。
func (s *IscsiTargetServiceWrapper) ListDisks() []iscsitarget.DiskInfo {
	luns := s.manager.List()

	// 构建 LUN ID -> IQN 映射
	lunIQN := map[int]string{}
	s.mu.RLock()
	target := s.target
	s.mu.RUnlock()
	if target != nil {
		for _, e := range target.GetEntries() {
			if sp, ok := e.LUNs.(*iscsitarget.SingleLUNProvider); ok {
				lunIQN[sp.LunID] = e.IQN
			}
		}
	}

	disks := make([]iscsitarget.DiskInfo, 0, len(luns))
	for _, l := range luns {
		iqn := lunIQN[l.ID]
		if iqn == "" {
			iqn = iqnForDisk(l.Name)
		}
		disks = append(disks, iscsitarget.DiskInfo{
			Name:        l.Name,
			LUN:         l.ID,
			SizeGB:      math.Round(float64(l.Backend.Size())/float64(1024*1024*1024)*10) / 10,
			Type:        l.Type(),
			IQN:         iqn,
			StoragePath: filepath.Dir(l.FilePath),
		})
	}
	return disks
}

// SetIscsiService 注入 iSCSI 服务（回写挂载状态）。
//
//wails:ignore
func (s *IscsiTargetServiceWrapper) SetIscsiService(svc *IscsiServiceWrapper) {
	s.mu.Lock()
	s.iscsiSvc = svc
	s.mu.Unlock()
}

// GetIscsiTargetManager 返回 Target 管理器。
//
//wails:ignore
func (s *IscsiTargetServiceWrapper) GetIscsiTargetManager() *iscsitarget.Manager {
	return s.manager
}

// GetIscsiTargetIQN 返回本机 IQN。
func (s *IscsiTargetServiceWrapper) GetIscsiTargetIQN() string {
	// 返回第一个 IQN（向后兼容）
	s.mu.RLock()
	target := s.target
	s.mu.RUnlock()
	if target != nil {
		entries := target.GetEntries()
		if len(entries) > 0 {
			return entries[0].IQN
		}
	}
	return ""
}

// GetStorageDir 返回 LUN 后端存储目录。
func (s *IscsiTargetServiceWrapper) GetStorageDir() string {
	return s.manager.Dir()
}
