//go:build darwin

package main

import (
	"os"
	"sync"
	"time"
)

// darwinCloseOnce 幂等保护：红点关闭（EV_WIN_CLOSE）与 OnSignalShutdown
// （主程序 Stop 的 SIGKILL 兜底）两条关闭入口都会走到这里，收尾只启动一次。
var darwinCloseOnce sync.Once

// darwinCloseTimeout 关闭清理整体超时：Disconnect 内部各 Close 有自己的
// 上限（rtsp doneCh ≤3s、decode ≤2s、audio ≤2s、control 最坏 5s），串行
// 最坏可达 ~12s——为不拖慢「红点点击→进程退出」，后台清理最多等这么久，
// 超时直接退出进程（主程序对 darwin 本就有 SIGKILL 兜底，卡住也能死）。
const darwinCloseTimeout = 3 * time.Second

// beginCloseCleanup 关闭收尾：等价于 App.Shutdown（close shutdownCh +
// CamPusher.Stop）+ Disconnect，收尾内容与 Shutdown 全量对齐（两条关闭路径
// ——红点 EV_WIN_CLOSE 与信号 OnSignalShutdown——因此行为一致）。整体在后台
// goroutine 执行，幂等（darwinCloseOnce + Disconnect 的 disconnected CAS +
// shutdownOnce，重复进入是 no-op）；正常清理完成后立即 os.Exit(0) 不等兜底，
// 整体超过 darwinCloseTimeout 也直接 os.Exit。调用方（renderLoop /
// OnSignalShutdown）立即返回，不阻塞事件循环与信号处理线程。
func (ui *DarwinUI) beginCloseCleanup() {
	darwinCloseOnce.Do(func() {
		go func() {
			done := make(chan struct{})
			go func() {
				// 与 App.Shutdown 对齐的清理序列：先 close(shutdownCh)
				// （停 reconnect/watchdog/clipboard/tebox 等依赖方），再停
				// 摄像头推流（避免窗口关闭后推流进程残留），最后 Disconnect
				// 停流/解码/音频/控制（App.Shutdown 的最后一步也是 Disconnect）。
				ui.app.shutdownOnce.Do(func() {
					close(ui.app.shutdownCh)
				})
				if ui.app.CamPusher != nil {
					ui.app.CamPusher.Stop()
				}
				ui.app.Disconnect()
				close(done)
			}()
			select {
			case <-done:
				logf("[close] cleanup done, exiting\n")
			case <-time.After(darwinCloseTimeout):
				logf("[close] cleanup timeout (%v), exiting\n", darwinCloseTimeout)
			}
			os.Exit(0)
		}()
	})
}
