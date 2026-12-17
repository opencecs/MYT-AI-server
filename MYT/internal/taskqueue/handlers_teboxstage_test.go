package taskqueue

// tebox 安装编排 stage 映射测试（handlers_extension.go 的 teboxStagePct/
// teboxStageLabel，teboxInstall 与 teboxSdkUpgrade 共用）。

import "testing"

// TestTeboxStagePctMonotonic stage → 百分比映射单调递增（任务面板进度条不回跳），
// 且未知 stage 落 default（新流程 stage 集合 = prepare/pull/base/verify）。
func TestTeboxStagePctMonotonic(t *testing.T) {
	stages := []string{"prepare", "pull", "base", "verify"}
	prev := 0
	for _, s := range stages {
		pct := teboxStagePct(s)
		if pct <= prev {
			t.Errorf("stage %q pct=%d 未单调递增（prev=%d）", s, pct, prev)
		}
		prev = pct
	}
	if teboxStagePct("prepare") != 5 {
		t.Errorf("prepare pct = %d, want 5", teboxStagePct("prepare"))
	}
	if teboxStagePct("verify") != 95 {
		t.Errorf("verify pct = %d, want 95", teboxStagePct("verify"))
	}
	if teboxStagePct("upload") == 40 {
		t.Errorf("退役 stage upload 仍保留旧映射（应为 default 50）")
	}
}

// TestTeboxStageLabelAllMapped 全部 stage 有非默认中文标签（任务面板可读）。
func TestTeboxStageLabelAllMapped(t *testing.T) {
	for _, s := range []string{"prepare", "pull", "base", "verify"} {
		if got := teboxStageLabel(s); got == s || got == "" {
			t.Errorf("stage %q 缺少中文标签映射（got=%q）", s, got)
		}
	}
	if got := teboxStageLabel("nonsuch"); got != "nonsuch" {
		t.Errorf("未知 stage 应原样回显（got=%q）", got)
	}
}
