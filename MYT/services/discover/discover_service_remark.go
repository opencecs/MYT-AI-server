package discover

import (
	"errors"
	"fmt"
	"log"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/moyunteng/myt/internal/config"
	"github.com/moyunteng/myt/internal/sdkapi"
)

const (
	// remarkFetchTimeout 拉取设备 SDK 备注（GET /info/remark）的单台超时。
	remarkFetchTimeout = 4 * time.Second
	// remarkWriteTimeout 写入设备 SDK 备注（POST /info/remark）的超时。
	remarkWriteTimeout = 8 * time.Second
	// remarkSuccessTTL 拉取成功或明确不支持（404 老 SDK）的自动轮询冷却时长。
	remarkSuccessTTL = 5 * time.Minute
	// remarkErrorTTL 拉取遇到网络异常的退避重试时长。
	remarkErrorTTL = 1 * time.Minute
	// remarkSyncWorkers 并发拉取设备 SDK 备注的 worker 上限。
	remarkSyncWorkers = 6
)

func (s *DiscoverServiceWrapper) effectiveDeviceNote(deviceID string) string {
	if local := s.configManager.GetDeviceNote(deviceID); local != "" {
		return local
	}
	return s.configManager.GetSDKDeviceRemark(deviceID)
}

func (s *DiscoverServiceWrapper) allEffectiveDeviceNotes() map[string]string {
	result := s.configManager.GetAllSDKDeviceRemarks()
	for id, note := range s.configManager.GetAllDeviceNotes() {
		if note != "" {
			result[id] = note
		}
	}
	return result
}

func (s *DiscoverServiceWrapper) emitDeviceNoteUpdated(deviceID, note string) {
	if s.app != nil && s.app.Event != nil {
		s.app.Event.Emit("devicenote:updated", map[string]any{"deviceID": deviceID, "note": note})
	}
}

func (s *DiscoverServiceWrapper) bumpRemarkWriteSeq(deviceID string) uint64 {
	s.remarkSyncMu.Lock()
	if s.remarkWriteSeq == nil {
		s.remarkWriteSeq = make(map[string]uint64)
	}
	s.remarkWriteSeq[deviceID]++
	seq := s.remarkWriteSeq[deviceID]
	s.remarkSyncMu.Unlock()
	return seq
}

func (s *DiscoverServiceWrapper) getRemarkWriteSeq(deviceID string) uint64 {
	s.remarkSyncMu.Lock()
	seq := s.remarkWriteSeq[deviceID]
	s.remarkSyncMu.Unlock()
	return seq
}

func (s *DiscoverServiceWrapper) setDeviceNoteWithSDK(deviceID, note string) error {
	note = strings.TrimSpace(note)
	mode := s.configManager.GetDeployMode()
	// 写入前递增序号，使已发起的异步拉取在回写前识别为陈旧响应并丢弃。
	s.bumpRemarkWriteSeq(deviceID)

	// v2/v4 模式无 V3 SDK /info/remark 接口，或测试未装配 SDK 工厂：直接落客户端本地。
	if mode == "v2" || mode == "v4" || s.remarkClientFactory == nil {
		s.configManager.SetDeviceNote(deviceID, note)
		log.Printf("[discover] 设备备注已更新(本地): %s", deviceID)
		s.emitDeviceNoteUpdated(deviceID, note)
		return nil
	}

	var target string
	if mode == "public" {
		target = deviceID
	} else {
		dev := s.configManager.GetDevice(deviceID)
		if dev == nil || dev.IP == "" {
			return fmt.Errorf("未找到设备 IP，无法同步备注到设备")
		}
		target = dev.IP
	}

	client := s.remarkClientFactory(target, remarkWriteTimeout)
	saved, err := client.SetDeviceRemark(note)
	if err != nil {
		// 老版本 SDK 未提供 /info/remark（HTTP 404/405）：无缝回退到客户端本地保存，不破坏老设备体验。
		if errors.Is(err, sdkapi.ErrDeviceRemarkUnsupported) {
			s.remarkSyncMu.Lock()
			if s.remarkWriteSeq == nil {
				s.remarkWriteSeq = make(map[string]uint64)
			}
			s.remarkWriteSeq[deviceID]++
			if s.remarkNextSyncAt == nil {
				s.remarkNextSyncAt = make(map[string]time.Time)
			}
			s.remarkNextSyncAt[deviceID] = time.Now().Add(remarkSuccessTTL)
			s.configManager.SetDeviceNote(deviceID, note)
			s.remarkSyncMu.Unlock()
			log.Printf("[discover] 设备 %s SDK 不支持 /info/remark，已回退保存本地备注", deviceID)
			s.emitDeviceNoteUpdated(deviceID, note)
			return nil
		}
		log.Printf("[discover] 设备 %s 写入 SDK 备注失败: %v", deviceID, err)
		return err
	}

	// SDK 写入成功：持锁递增序号并原子更新 SDK 备注缓存、清旧本地备注与冷却时间，
	// 防止写入窗口期内发起的异步拉取在回写时覆盖刚保存的新备注。
	s.remarkSyncMu.Lock()
	if s.remarkWriteSeq == nil {
		s.remarkWriteSeq = make(map[string]uint64)
	}
	s.remarkWriteSeq[deviceID]++
	if s.remarkNextSyncAt == nil {
		s.remarkNextSyncAt = make(map[string]time.Time)
	}
	s.remarkNextSyncAt[deviceID] = time.Now().Add(remarkSuccessTTL)
	s.configManager.SetSDKDeviceRemark(deviceID, saved)
	s.configManager.SetDeviceNote(deviceID, "")
	s.remarkSyncMu.Unlock()
	log.Printf("[discover] 设备备注已写入 SDK: %s", deviceID)
	s.emitDeviceNoteUpdated(deviceID, saved)
	return nil
}

// SyncDeviceRemarksAsync 异步拉取当前设备列表的 SDK 备注（GET /info/remark，免鉴权）。
// force=false 时按设备冷却节流（成功/404 5min、失败 1min）；force=true（如手动刷新）立即重拉。
//
//wails:ignore
func (s *DiscoverServiceWrapper) SyncDeviceRemarksAsync(force bool) {
	if s == nil || s.configManager == nil {
		return
	}
	s.syncDeviceRemarksForList(s.configManager.GetDeviceList(), force)
}

func (s *DiscoverServiceWrapper) syncDeviceRemarksForIDs(deviceIDs []string, force bool) {
	if s == nil || s.configManager == nil || len(deviceIDs) == 0 {
		return
	}
	devices := make([]config.DeviceCache, 0, len(deviceIDs))
	for _, id := range deviceIDs {
		if dev := s.configManager.GetDevice(id); dev != nil {
			devices = append(devices, *dev)
		}
	}
	s.syncDeviceRemarksForList(devices, force)
}

type remarkSyncTask struct {
	deviceID string
	target   string
}

func (s *DiscoverServiceWrapper) syncDeviceRemarksForList(devices []config.DeviceCache, force bool) {
	if s.remarkClientFactory == nil || len(devices) == 0 {
		return
	}
	mode := s.configManager.GetDeployMode()
	if mode == "v2" || mode == "v4" {
		return
	}
	gen := atomic.LoadInt64(&s.generation)

	now := time.Now()
	tasks := make([]remarkSyncTask, 0, len(devices))
	s.remarkSyncMu.Lock()
	if s.remarkNextSyncAt == nil {
		s.remarkNextSyncAt = make(map[string]time.Time)
	}
	if s.remarkInFlight == nil {
		s.remarkInFlight = make(map[string]bool)
	}
	for _, dev := range devices {
		if dev.DeviceID == "" {
			continue
		}
		var target string
		if mode == "public" {
			if dev.GatewayOffline {
				continue
			}
			target = dev.DeviceID
		} else {
			if dev.IP == "" {
				continue
			}
			target = dev.IP
		}
		if s.remarkInFlight[dev.DeviceID] {
			continue
		}
		if !force {
			if nextAt, ok := s.remarkNextSyncAt[dev.DeviceID]; ok && now.Before(nextAt) {
				continue
			}
		}
		s.remarkInFlight[dev.DeviceID] = true
		tasks = append(tasks, remarkSyncTask{deviceID: dev.DeviceID, target: target})
	}
	s.remarkSyncMu.Unlock()

	if len(tasks) == 0 {
		return
	}

	go func(gen int64, mode string, tasks []remarkSyncTask) {
		defer func() {
			if r := recover(); r != nil {
				log.Printf("[PANIC] remark sync goroutine recovered: %v", r)
			}
			s.remarkSyncMu.Lock()
			for _, t := range tasks {
				delete(s.remarkInFlight, t.deviceID)
			}
			s.remarkSyncMu.Unlock()
		}()

		taskCh := make(chan remarkSyncTask, len(tasks))
		for _, t := range tasks {
			taskCh <- t
		}
		close(taskCh)

		workers := remarkSyncWorkers
		if len(tasks) < workers {
			workers = len(tasks)
		}
		var wg sync.WaitGroup
		for i := 0; i < workers; i++ {
			wg.Add(1)
			go func() {
				defer wg.Done()
				for t := range taskCh {
					if atomic.LoadInt64(&s.generation) != gen || s.configManager.GetDeployMode() != mode {
						return
					}
					seq := s.getRemarkWriteSeq(t.deviceID)
					remark, err := s.remarkClientFactory(t.target, remarkFetchTimeout).GetDeviceRemark()
					if atomic.LoadInt64(&s.generation) != gen || s.configManager.GetDeployMode() != mode {
						return
					}
					if err != nil {
						if errors.Is(err, sdkapi.ErrDeviceRemarkUnsupported) {
							s.setRemarkNextSync(t.deviceID, time.Now().Add(remarkSuccessTTL))
						} else {
							s.setRemarkNextSync(t.deviceID, time.Now().Add(remarkErrorTTL))
						}
						continue
					}
					s.remarkSyncMu.Lock()
					if s.remarkWriteSeq[t.deviceID] != seq {
						// 拉取期间发生了新的本地写入，丢弃陈旧响应防止回覆盖新备注
						s.remarkSyncMu.Unlock()
						continue
					}
					if s.remarkNextSyncAt == nil {
						s.remarkNextSyncAt = make(map[string]time.Time)
					}
					s.remarkNextSyncAt[t.deviceID] = time.Now().Add(remarkSuccessTTL)
					changed := s.configManager.SetSDKDeviceRemark(t.deviceID, remark)
					hasLocalNote := s.configManager.GetDeviceNote(t.deviceID) != ""
					s.remarkSyncMu.Unlock()
					// 仅当客户端本地未设置备注且 SDK 备注实际变化时，通知前端刷新展示（本地优先不被打断）。
					if changed && !hasLocalNote {
						s.emitDeviceNoteUpdated(t.deviceID, remark)
					}
				}
			}()
		}
		wg.Wait()
	}(gen, mode, tasks)
}

func (s *DiscoverServiceWrapper) setRemarkNextSync(deviceID string, nextAt time.Time) {
	s.remarkSyncMu.Lock()
	if s.remarkNextSyncAt == nil {
		s.remarkNextSyncAt = make(map[string]time.Time)
	}
	s.remarkNextSyncAt[deviceID] = nextAt
	s.remarkSyncMu.Unlock()
}

func (s *DiscoverServiceWrapper) clearRemarkSyncCooldown() {
	s.remarkSyncMu.Lock()
	clear(s.remarkNextSyncAt)
	s.remarkSyncMu.Unlock()
}

func (s *DiscoverServiceWrapper) forgetDeviceRemark(deviceID string) {
	s.remarkSyncMu.Lock()
	if s.remarkWriteSeq == nil {
		s.remarkWriteSeq = make(map[string]uint64)
	}
	s.remarkWriteSeq[deviceID]++
	delete(s.remarkNextSyncAt, deviceID)
	s.configManager.SetSDKDeviceRemark(deviceID, "")
	s.remarkSyncMu.Unlock()
}
