// cancel.go — 文件传输任务的可取消注册表。
//
// 前端编排（useFileManagerTransfer / BatchUploadModal）每个任务注册一个
// AbortController（cancelTask → abort），但 ac.abort() 只能打断「文件循环边界」
// 的 await——在途的 UploadToCloud（io.Pipe + 7200s HTTP）中断不了。
// 本注册表把前端 taskId 映射到 Go 侧 context cancel，前端取消时双通道：
// ac.abort()（编排层，停后续文件）+ FileService.CancelUpload(taskID)（传输层，
// 断在途 HTTP 与 pm install 前的等待）。
//
// 生命周期：UploadToCloud*/DownloadCloudFile 入口 registerUploadCancel 登记，
// defer 注销——任务正常结束/失败/取消后注册表必然干净，无泄漏。
package file

import (
	"context"
	"sync"
)

// uploadCancelEntry 单个任务的取消句柄。
type uploadCancelEntry struct {
	cancel context.CancelFunc
}

// uploadCancels taskId → 取消句柄（跨请求共享，sync.Map 免锁读多写少）。
var uploadCancels sync.Map // map[string]uploadCancelEntry

// registerUploadCancel 为任务登记取消句柄，返回派生的 ctx 与注销函数。
// 调用方 `defer done()` 保证任务结束时注销。
func registerUploadCancel(taskID string) (ctx context.Context, done func()) {
	if taskID == "" {
		// 未传 taskId（旧前端/降级路径）：给个永不取消的 ctx，行为与旧签名一致
		return context.Background(), func() {}
	}
	ctx, cancel := context.WithCancel(context.Background())
	uploadCancels.Store(taskID, uploadCancelEntry{cancel: cancel})
	var once sync.Once
	return ctx, func() {
		once.Do(func() {
			cancel()
			uploadCancels.Delete(taskID)
		})
	}
}

// CancelUpload 取消指定任务的所有在途传输（HTTP 上传/下载）。
// 由 Wails Service 方法 FileService.CancelUpload 调用（前端取消按钮双通道之一）。
func (f *FileService) CancelUpload(taskID string) {
	if taskID == "" {
		return
	}
	if e, ok := uploadCancels.Load(taskID); ok {
		e.(uploadCancelEntry).cancel()
	}
}

// firstString 变参取首个非空串（taskID 变参的语义封装）。
func firstString(ss []string) string {
	for _, s := range ss {
		if s != "" {
			return s
		}
	}
	return ""
}
