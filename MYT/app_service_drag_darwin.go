//go:build !windows

// 注：AppService 方法拆分文件，随宿主留守根目录（embed+ldflags 约束）；可迁 services/appsvc，取舍见 README.md。

package main

// StartWindowDrag 开始窗口拖拽（Frameless 自绘标题栏）。
func (s *AppService) StartWindowDrag() {
	// macOS: Wails handles frameless window drag natively
}
