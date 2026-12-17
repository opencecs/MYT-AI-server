package devicesvc

import (
	"github.com/moyunteng/myt/internal/config"
)

// screenshot_settings.go — 截图设置（清晰度 + 截图时间）的 Get/Set：
// config 持久化 + 同步下发三实例（shared + owner host/maintenance）。
// 见 internal/device/screenshot SetSnapLevel/SetPollIntervalSec。

// GetScreenshotSettings 返回当前截图设置（level 1低质/2中/3原始；
// intervalSec 截图时间：1/2/3=轮询间隔秒数，0=关闭；默认 2）。
func (s *ScreenshotServiceWrapper) GetScreenshotSettings() (int, int) {
	if s.configManager == nil {
		return 1, config.DefaultScreenshotIntervalSec
	}
	return s.configManager.GetScreenshotLevel(), s.configManager.GetScreenshotIntervalSec()
}

// SetScreenshotSettings 保存并下发截图设置。
// level 即时生效（下一轮抓图 URL 拼新 level，字节比对自动翻版本）；
// intervalSec 由 0→非 0（重新开启）时对三实例 TriggerNow 补抓一轮
// （关闭期间画面停在最后一帧）。返回持久化错误，供前端回滚。
//
// shortcut: level 与 intervalSec 各调一次 Set* → writeConfigLocked 两次写盘，
// config.Manager 无合并设置 API；需合并时在 Manager 层加单次写盘的 SetScreenshotSettings。
func (s *ScreenshotServiceWrapper) SetScreenshotSettings(level int, intervalSec int) error {
	if s.configManager == nil {
		return nil
	}
	if err := s.configManager.SetScreenshotLevel(level); err != nil {
		return err
	}
	if err := s.configManager.SetScreenshotIntervalSec(intervalSec); err != nil {
		return err
	}
	s.applyScreenshotSettings(level, intervalSec)
	return nil
}

// ApplyStartupSettings 启动时把 config 持久化值下发到三实例（setup_core 装配调用）。
func (s *ScreenshotServiceWrapper) ApplyStartupSettings(cm *config.Manager) {
	if cm == nil {
		return
	}
	s.applyScreenshotSettings(cm.GetScreenshotLevel(), cm.GetScreenshotIntervalSec())
}

// applyScreenshotSettings 下发到 shared + owner 域实例；
// 恢复（was 关闭 → 非零间隔）时各 TriggerNow 补抓。
func (s *ScreenshotServiceWrapper) applyScreenshotSettings(level int, intervalSec int) {
	apply := func(svc interface {
		SetSnapLevel(int)
		SetPollIntervalSec(int, func())
		TriggerNow()
	}) {
		svc.SetSnapLevel(level)
		svc.SetPollIntervalSec(intervalSec, func() { svc.TriggerNow() })
	}
	apply(s.service)
	if s.ownerDataSvc != nil {
		s.ownerDataSvc.ApplyScreenshotSettings(level, intervalSec)
	}
}
