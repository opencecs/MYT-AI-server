package config

import (
	"os"
	"path/filepath"
	"testing"
)

// 旧配置兼容映射：screenshot_realtime_off(bool) → screenshot_interval_sec(int)。
//   1. 新装无 config.json：默认 2s；
//   2. 缺失 screenshot_interval_sec 且 screenshot_realtime_off=true：保留老用户 1s 实时设置（迁为 1）；
//   3. 缺失 screenshot_interval_sec 且 screenshot_realtime_off=false（或空 {}）：保持新默认 2s；
//   4. 显式写入 screenshot_interval_sec=0（无论是否残留旧字段）：保持 0（关闭）；
//   5. 显式写入新档位（如 3）：保持新档位。
func TestScreenshotIntervalMigrate(t *testing.T) {
	t.Run("fresh install without config.json → default 2s", func(t *testing.T) {
		m := NewManager(t.TempDir())
		if err := m.Load(); err != nil {
			t.Fatalf("Load: %v", err)
		}
		if got := m.GetScreenshotIntervalSec(); got != DefaultScreenshotIntervalSec {
			t.Fatalf("got %d, want %d", got, DefaultScreenshotIntervalSec)
		}
	})

	cases := []struct {
		name string
		json string
		want int
	}{
		{"empty config → default 2s", `{}`, DefaultScreenshotIntervalSec},
		{"legacy realtime on without new field → migrate 1s", `{"screenshot_realtime_off": true}`, 1},
		{"legacy realtime off without new field → default 2s", `{"screenshot_realtime_off": false}`, DefaultScreenshotIntervalSec},
		{"explicit 0 → keep 0", `{"screenshot_interval_sec": 0}`, 0},
		{"explicit 0 with legacy realtime on → keep 0", `{"screenshot_interval_sec": 0, "screenshot_realtime_off": true}`, 0},
		{"explicit new interval wins", `{"screenshot_interval_sec": 3, "screenshot_realtime_off": true}`, 3},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			cfgDir := filepath.Join(dir, "config")
			if err := os.MkdirAll(cfgDir, 0755); err != nil {
				t.Fatalf("MkdirAll: %v", err)
			}
			if err := os.WriteFile(filepath.Join(cfgDir, "config.json"), []byte(tc.json), 0644); err != nil {
				t.Fatalf("WriteFile: %v", err)
			}

			m := NewManager(dir)
			if err := m.Load(); err != nil {
				t.Fatalf("Load: %v", err)
			}
			if got := m.GetScreenshotIntervalSec(); got != tc.want {
				t.Fatalf("got %d, want %d", got, tc.want)
			}
			if m.config.ScreenshotRealtimeOff {
				t.Fatal("old bool field should be cleared after migration")
			}
		})
	}
}

// 验证显式保存 0（关闭）后落盘 JSON 含 screenshot_interval_sec:0，重新加载不会被默认值 2 覆盖。
func TestScreenshotIntervalExplicitOffRoundTrip(t *testing.T) {
	dir := t.TempDir()
	m := NewManager(dir)
	if err := m.InitDirs(); err != nil {
		t.Fatalf("InitDirs: %v", err)
	}
	if got := m.GetScreenshotIntervalSec(); got != DefaultScreenshotIntervalSec {
		t.Fatalf("initial default got %d, want %d", got, DefaultScreenshotIntervalSec)
	}
	if err := m.SetScreenshotIntervalSec(0); err != nil {
		t.Fatalf("SetScreenshotIntervalSec(0): %v", err)
	}

	m2 := NewManager(dir)
	if err := m2.Load(); err != nil {
		t.Fatalf("Load: %v", err)
	}
	if got := m2.GetScreenshotIntervalSec(); got != 0 {
		t.Fatalf("after reload got %d, want 0", got)
	}
}
