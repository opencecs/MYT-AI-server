import { registerCancelHandler } from './useTaskQueue'
import * as SdkApiService from '../../../bindings/github.com/moyunteng/myt/services/sdkapi/sdkapiservicewrapper'
import * as ImageService from '../../../bindings/github.com/moyunteng/myt/services/mirrorimg/imageservicewrapper'
import * as FileService from '../../../bindings/github.com/moyunteng/myt/services/sdkapi/file/fileservice'
import type { TaskQueueItem } from './types'

// 注册安卓长任务（copy/import/export/move）的取消处理器，调后端 CancelTaskOp 真正中断执行
// 后端这些方法接收 taskID，内部用可取消的 context，CancelTaskOp 调 cancelFn 中断
registerCancelHandler('copy', (taskId) => {
  SdkApiService.CancelTaskOp(taskId).catch(() => {})
})
registerCancelHandler('importAndroid', (taskId) => {
  SdkApiService.CancelTaskOp(taskId).catch(() => {})
})
registerCancelHandler('exportAndroid', (taskId) => {
  SdkApiService.CancelTaskOp(taskId).catch(() => {})
})
registerCancelHandler('moveAndroid', (taskId) => {
  SdkApiService.CancelTaskOp(taskId).catch(() => {})
})

// 创建云机 / 更新镜像取消：双通道中断
// 1) CancelTaskOp 断 deviceFetch / PullImageCancelable 在途 HTTP
// 2) 若推本地镜像阶段，CancelAllUploads 断上传 HTTP
registerCancelHandler('create', (taskId, task: TaskQueueItem) => {
  SdkApiService.CancelTaskOp(taskId).catch(() => {})
  const mirrorId = task.mirrorId
  if (mirrorId) ImageService.CancelAllUploads(mirrorId).catch(() => {})
})
registerCancelHandler('updateImage', (taskId, task: TaskQueueItem) => {
  SdkApiService.CancelTaskOp(taskId).catch(() => {})
  const mirrorId = task.mirrorId
  if (mirrorId) ImageService.CancelAllUploads(mirrorId).catch(() => {})
})

// 文件上传取消：双通道中断（后端编排ac.abort只停在文件循环边界，在途HTTP断不了）
// 1) ac.abort()：useTaskQueue.cancelTask 通用逻辑，停后续文件循环
// 2) CancelUpload(taskId)：断 Go 侧在途上传 HTTP（UploadToCloud 登记的 ctx）
registerCancelHandler('uploadFile', (taskId) => {
  FileService.CancelUpload(taskId).catch(() => {})
})

// 镜像下载 / 文件管理器下载取消（全局注册，不依赖镜像管理页是否挂载过）：
// 文件管理器下载（fileManagerDownload=true）复用 downloadImage 类型，走 FileService.CancelUpload(taskId) 断在途下载；
// 镜像下载走 ImageService.CancelDownload(mirrorId) 清理 .downloading 并停下载 goroutine。
registerCancelHandler('downloadImage', (taskId, task: TaskQueueItem) => {
  if (task.fileManagerDownload) {
    FileService.CancelUpload(taskId).catch(() => {})
    return
  }
  const mid = task?.mirrorId || taskId
  ImageService.CancelDownload(mid).catch(() => {})
})

// 镜像推送取消（全局注册）：中断全部设备的本地镜像推送 goroutine
registerCancelHandler('uploadImage', (taskId, task: TaskQueueItem) => {
  ImageService.CancelAllUploads(task?.mirrorId || taskId).catch(() => {})
})
