package containerdomain

import (
	"github.com/moyunteng/myt/internal/config"
	"github.com/moyunteng/myt/internal/device/screenshot"
)

// ownerScreenshotTargets 薄委托到 helper.go 的 ScreenshotTargets
// （shared 截图目标构建逻辑收敛一处；ScreenshotTargetSource 定义在 helper.go）。
func ownerScreenshotTargets(cm *config.Manager, source ScreenshotTargetSource) []screenshot.ContainerTarget {
	return ScreenshotTargets(cm, source)
}

// ownerScreenshotTargetsByMode 保留旧文件入口签名（V4 分支由 helper 统一处理）。
var _ = config.Manager{}
