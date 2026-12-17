package mirrorimg

import (
	"testing"

	"github.com/moyunteng/myt/internal/firmware"
)

// TestTargetModeOf 回归测试：验证固件名（含带空格/非 ASCII 后缀的 R1QV3 固件等）可准确识别目标代际。
func TestTargetModeOf(t *testing.T) {
	cases := []struct {
		name string
		fw   *firmware.Firmware
		want string
	}{
		{"nil firmware", nil, ""},
		{"v3 chinese suffix", &firmware.Firmware{Name: "R1QV3 固件"}, "v3"},
		{"v2 hyphen", &firmware.Firmware{Name: "Q1-V2-202609"}, "v2"},
		{"v3 version fallback", &firmware.Firmware{Name: "R1Q", AndroidVersion: "v3"}, "v3"},
		{"v2 lowercase", &firmware.Firmware{Name: "q1n_v2_release"}, "v2"},
		{"unknown", &firmware.Firmware{Name: "generic-image"}, ""},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := targetModeOf(tc.fw); got != tc.want {
				t.Fatalf("targetModeOf(%+v) = %q, want %q", tc.fw, got, tc.want)
			}
		})
	}
}
