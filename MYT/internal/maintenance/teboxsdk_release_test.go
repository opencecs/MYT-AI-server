package maintenance

// tebox 安装架构改造（发布站一体化链路）的纯逻辑单测。
//
// 覆盖三点（均为无网络/无 SSH 的纯函数验证）：
//  1. 发布站 version 解析：fetchLatestTeboxHost 对统一响应壳的解析与空值拒绝
//     （TeboxSdkStatus / TeboxSdkVersionCheck 的 version 来源，D-2）
//  2. 安装编排 stage 顺序：InstallTeboxSdk 的 progress 阶段流固定为
//     prepare → pull → base → verify（handlers_extension.go 的 teboxStagePct/
//     teboxStageLabel 按 stage 映射，新增阶段会静默落 default=50%，用例防漂移）
//  3. 宿主残留清理（clean-tebox.sh step 6）：crontab grep 过滤的锚定路径 /
//     pkill 锚定模式与 teboxsdk_uninstall.go 的做法同款且幂等

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

// releaseServerMock 发布站测试替身：按 httptest 服务地址回统一响应壳
// （releaseAPICall 以 teboxReleaseBase + path 拼接，SetTeboxReleaseBase 注入）。
func releaseServerMock(t *testing.T, code int, data string) *httptest.Server {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]interface{}{"code": code, "message": "mock", "data": json.RawMessage(data)})
	}))
	t.Cleanup(srv.Close)
	return srv
}

// TestFetchLatestTeboxHostVersion 发布站 /hosts/latest 的 version 解析
// （TeboxSdkStatus 的 version 来源；image/version 独立解析）。
func TestFetchLatestTeboxHostVersion(t *testing.T) {
	srv := releaseServerMock(t, 0, `{"image":"registry.example.com/mytos/dobox:tebox_v2.0.0","version":"2"}`)
	prev := teboxReleaseBase
	SetTeboxReleaseBase(srv.URL)
	t.Cleanup(func() { teboxReleaseBase = prev })

	image, version, err := fetchLatestTeboxHost(teboxReleaseSlug)
	if err != nil {
		t.Fatalf("fetchLatestTeboxHost 报错: %v", err)
	}
	if image != "registry.example.com/mytos/dobox:tebox_v2.0.0" {
		t.Errorf("image = %q, want 发布站镜像引用", image)
	}
	if version != "2" {
		t.Errorf("version = %q, want \"2\"（发布站版本号字符串原样）", version)
	}
}

// TestFetchLatestTeboxHostEmptyVersionRejected 发布站 version 为空时原样返回
// 空串（不猜值）——TeboxSdkVersionCheck 侧 parseIntSafe 空串→0 → 报「版本号异常」。
func TestFetchLatestTeboxHostEmptyVersionRejected(t *testing.T) {
	srv := releaseServerMock(t, 0, `{"image":"registry.example.com/mytos/dobox:tebox_v2.0.0","version":""}`)
	prev := teboxReleaseBase
	SetTeboxReleaseBase(srv.URL)
	t.Cleanup(func() { teboxReleaseBase = prev })

	_, version, err := fetchLatestTeboxHost(teboxReleaseSlug)
	if err != nil {
		t.Fatalf("fetchLatestTeboxHost 报错: %v", err)
	}
	if version != "" {
		t.Errorf("version = %q, want 空串（发布站未回 version 不编造）", version)
	}
}

// TestInstallTeboxSdkStageOrder 安装编排 stage 顺序（不触网：发布站未配置时
// 在 SSH 连接前即失败，阶段流为 pull——发布站解析是拉取阶段的子步骤且
// fail-fast 在 SSH 之前；正常链路 stage 流 = pull → base → verify）。
func TestInstallTeboxSdkStageOrder(t *testing.T) {
	prev := teboxReleaseBase
	SetTeboxReleaseBase("") // 未配置发布站：resolveTeboxBaseSourceImage 报配置缺失
	t.Cleanup(func() { teboxReleaseBase = prev })

	var stages []string
	err := InstallTeboxSdk("203.0.113.99", func(stage, _ string) { stages = append(stages, stage) })
	if err == nil {
		t.Fatalf("发布站未配置应报错终止")
	}
	if !strings.Contains(err.Error(), "发布站未配置") {
		t.Errorf("错误应指向发布站未配置（无内置兜底）: %v", err)
	}
	if len(stages) != 1 || stages[0] != "pull" {
		t.Errorf("配置缺失应在 pull 阶段即失败: %v", stages)
	}
	for _, s := range stages {
		switch s {
		case "prepare", "pull", "base", "verify":
		default:
			t.Errorf("出现未知 stage %q（teboxStagePct/Label 映射会落 default）", s)
		}
	}
}

// TestCleanTeboxHostResidueCommands 宿主残留清理（clean-tebox.sh step 6）的
// 三条命令锚定正确：目录路径、crontab 过滤锚定 run.sh 全路径、pkill 锚定
// tobox_player 结尾（与 teboxsdk_uninstall.go 同款，防误杀）。
func TestCleanTeboxHostResidueCommands(t *testing.T) {
	script := teboxCleanScript
	text := string(script)
	for _, want := range []string{
		`rm -rf /home/user/tobox_player`,
		`grep -Fv '/home/user/tobox_player/run.sh'`,
		`pkill -f '(^|/)tobox_player$'`,
		`pkill -f '/home/user/tobox_player/run.sh$'`,
	} {
		if !strings.Contains(text, want) {
			t.Errorf("clean-tebox.sh 缺少宿主残留清理命令片段: %s", want)
		}
	}
	if !strings.Contains(text, "step 6") || !strings.Contains(text, "step 7") {
		t.Errorf("clean-tebox.sh 步骤标记应为 [N/7]（step 6 宿主残留 + step 7 校验）")
	}
}

// TestTeboxCleanStepPctSequences handlers_teboxclean.go 在 taskqueue 包，
// 这里只校验 maintenance 侧前置：embed 脚本含完成标记（TeboxClean 成败判定
// 依赖「全量根除完成」行）。
func TestTeboxCleanScriptCompletionMarker(t *testing.T) {
	if !strings.Contains(string(teboxCleanScript), "全量根除完成") {
		t.Errorf("clean-tebox.sh 缺少完成标记行（TeboxClean 依赖它判定成功）")
	}
}
