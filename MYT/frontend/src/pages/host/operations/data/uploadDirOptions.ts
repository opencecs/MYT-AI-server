// uploadDirOptions（data）：批量上传「目标目录」常用目录候选。
//
// 静态目录与投屏播放器侧（myt-client-player app_upload_dirs.go / side_api.js）
// 同一套手机常用目录；/sdcard/upload 为设备端默认目录（空值语义）。

/** 设备端默认目录（留空 targetDir 时的落点） */
export const UPLOAD_DEFAULT_DIR = '/sdcard/upload'

export interface UploadDirPreset {
  /** Android 设备完整路径 */
  path: string
  /** 是否为设备端默认目录（点击时回填为空串，走默认落点无需 mv） */
  isDefault?: boolean
  /** i18n key */
  labelKey: string
  /** 默认中文显示名 */
  defaultLabel: string
  /** 路径末段目录名 */
  shortDir: string
}

/** 常用目录候选（含默认目录，首位；其余与投屏播放器侧同套） */
export const UPLOAD_DIR_PRESETS: readonly UploadDirPreset[] = [
  { path: '/sdcard/upload', isDefault: true, labelKey: 'host:batchUpload.dirPresetUpload', defaultLabel: '默认', shortDir: 'upload' },
  { path: '/sdcard/Download', labelKey: 'host:batchUpload.dirPresetDownload', defaultLabel: '下载', shortDir: 'Download' },
  { path: '/sdcard/DCIM', labelKey: 'host:batchUpload.dirPresetDcim', defaultLabel: '相册', shortDir: 'DCIM' },
  { path: '/sdcard/Pictures', labelKey: 'host:batchUpload.dirPresetPictures', defaultLabel: '图片', shortDir: 'Pictures' },
  { path: '/sdcard/Movies', labelKey: 'host:batchUpload.dirPresetMovies', defaultLabel: '视频', shortDir: 'Movies' },
  { path: '/sdcard/Music', labelKey: 'host:batchUpload.dirPresetMusic', defaultLabel: '音乐', shortDir: 'Music' },
  { path: '/sdcard/Documents', labelKey: 'host:batchUpload.dirPresetDocuments', defaultLabel: '文档', shortDir: 'Documents' },
] as const

/** 兼容旧引用的纯路径数组 */
export const UPLOAD_STATIC_DIRS = UPLOAD_DIR_PRESETS.map(p => p.path)
