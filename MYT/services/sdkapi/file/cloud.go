package file

// file_cloud.go — FileService 云机文件操作（双栏云机侧），从 sdkapi_service_file.go 拆出。

import (
	"fmt"
	"github.com/moyunteng/myt/internal/mytos/container"
	"github.com/moyunteng/myt/internal/sdkapi"
	"log"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/moyunteng/myt/internal/mytos"
)

// --- 云机文件操作 ---

// ListCloudFiles 获取云机指定目录下的文件列表
func (f *FileService) ListCloudFiles(deviceIP, androidName, dirPath string) ([]mytos.CloudFileEntry, error) {
	// V4 云机分流：SDK 无文件列目录接口，明确报暂不支持（V4 拨 V3 的 9082/公式
	// 端口必然 connect refused，误导排障——如实报「暂不支持」优于拨错端口）
	if a, err := f.getAndroid(deviceIP, androidName); err == nil && isV4CloudMachine(a) {
		return nil, v4Unsupported("列目录")
	}
	client, err := f.getMytosClient(deviceIP, androidName)
	if err != nil {
		return nil, err
	}
	entries, err := client.ListFiles(dirPath)
	if err != nil {
		return nil, err
	}
	// 排序：文件夹在前，文件在后，各自按名称排序
	sort.Slice(entries, func(i, j int) bool {
		if entries[i].Flag != entries[j].Flag {
			return entries[i].Flag
		}
		return strings.ToLower(entries[i].Name) < strings.ToLower(entries[j].Name)
	})
	return entries, nil
}

// DownloadCloudFile 从云机下载文件到本地目录
func (f *FileService) DownloadCloudFile(deviceIP, androidName, cloudFilePath, saveDir string, taskID ...string) (string, error) {
	ctx, done := registerUploadCancel(firstString(taskID))
	defer done()
	// V4 云机分流：SDK 无文件下载接口，明确报暂不支持（同 ListCloudFiles 说明）
	if a, err := f.getAndroid(deviceIP, androidName); err == nil && isV4CloudMachine(a) {
		return "", v4Unsupported("下载文件")
	}
	client, err := f.getMytosClient(deviceIP, androidName)
	if err != nil {
		return "", err
	}

	// 确保 saveDir 存在
	if err := os.MkdirAll(saveDir, 0755); err != nil {
		return "", fmt.Errorf("创建保存目录失败: %w", err)
	}

	fileName := filepath.Base(cloudFilePath)
	if fileName == "" || fileName == "." || fileName == "/" {
		fileName = "downloaded_file"
	}
	savePath := filepath.Join(saveDir, fileName)

	// 如果文件已存在，添加后缀
	if _, err := os.Stat(savePath); err == nil {
		ext := filepath.Ext(fileName)
		base := strings.TrimSuffix(fileName, ext)
		for i := 1; ; i++ {
			savePath = filepath.Join(saveDir, fmt.Sprintf("%s_%d%s", base, i, ext))
			if _, err := os.Stat(savePath); err != nil {
				break
			}
		}
	}

	// DownloadToFile：30min 超时 + HTTP 状态码校验 + 流式写盘（下载失败不落盘错误报文）
	if err := client.DownloadToFileCtx(ctx, cloudFilePath, savePath); err != nil {
		return "", fmt.Errorf("下载失败: %w", err)
	}
	return savePath, nil
}

// .apks/.xapk 先打包成 /installapks 要求的外层 ZIP（创建方负责 cleanup），再逐容器上传。
func (f *FileService) installApksToCloud(deviceIP, androidName, fileName, zipPath string) error {
	client, err := f.getMytosClient(deviceIP, androidName)
	if err != nil {
		return err
	}
	installingNotified := false
	onProgress := func(uploaded, total int64) {
		var pct int
		if total > 0 {
			pct = int(uploaded * 80 / total)
		}
		f.emitEvent("file:upload-progress", map[string]any{
			"deviceIP": deviceIP, "androidName": androidName, "fileName": fileName,
			"progress": pct, "stage": "uploading", "uploaded": uploaded, "totalBytes": total,
		})
		if !installingNotified && total > 0 && uploaded >= total {
			installingNotified = true
			f.emitFileProgress(deviceIP, androidName, fileName, 80, "installing")
		}
	}
	if err := client.InstallApks(zipPath, onProgress); err != nil {
		f.emitFileProgress(deviceIP, androidName, fileName, 100, "failed")
		return fmt.Errorf("批量安装失败: %w", err)
	}
	f.emitFileProgress(deviceIP, androidName, fileName, 100, "done")
	return nil
}

// UploadToCloud 上传本地文件到云机
// .apks/.xapk 文件走 /installapks 批量安装接口
// .apk 文件走 /upload 后再 pm install 安装（设备端无 /installapk 接口）
// 其他文件走 /upload
// autoGrantPermissions：pm install 追加 -g（自动授予所有运行时权限），
// 仅对 .apk 生效（/installapks 不支持 -g），默认 false 维持现状。
// targetDir：普通文件的目标目录（文件管理器「浏览到哪传到哪」）。设备端 /upload
// 不支持目标路径参数（multipart 仅 file 字段，固定落 /sdcard/upload），故非空时
// 上传后经容器内 mkdir -p + mv -f 挪到目标目录（覆盖同名），失败清理 upload 残留。
// 空值保持旧行为（落 /sdcard/upload）；apk/apks/xapk 为安装链，忽略 targetDir。
// taskID 可选（变参，兼容既有调用点）：前端任务 ID，非空时登记取消句柄——
// 前端取消任务时调 CancelUpload(taskID) 断在途 HTTP（文件传输「取消」能力，
// 见 cancel.go 与 registerCancels.ts）。
func (f *FileService) UploadToCloud(deviceIP, androidName, localFilePath string, autoGrantPermissions bool, targetDir string, taskID ...string) (string, error) {
	ctx, done := registerUploadCancel(firstString(taskID))
	defer done()

	// V4 云机分流（前置判断，V3 老路径零改动）：tebox 云机没有 MYTOS 9082 服务，
	// 按 V3 约定拨 9082/公式端口必然 connect refused。识别条件：缓存条目带
	// HostPorts（V4 云机实例专属字段）。上传/装 APK 改走 SDK adb 通道：
	// .apk → /android/apk/install（push + pm install 一步到位）；
	// 其他文件 → /android/file/push（targetDir 作为 remote_path 直传，
	// SDK 无 mv 类接口，/sdcard/upload 中转语义不适用）。
	if a, err := f.getAndroid(deviceIP, androidName); err == nil && isV4CloudMachine(a) {
		return f.uploadToCloudV4(ctx, deviceIP, androidName, localFilePath, autoGrantPermissions, targetDir)
	}
	// 非云机（V3 容器等）：getMytosClient 按 V3 约定解析端口，原路径不动
	client, err := f.getMytosClient(deviceIP, androidName)
	if err != nil {
		return "", err
	}

	ext := strings.ToLower(filepath.Ext(localFilePath))

	// 进度回调：上传阶段 0-80%，安装阶段 80-100%
	// installingNotified：EOF 终发（uploaded==total，ProgressReader 保证可靠到达）
	// 时即时切换「安装中」——安装阶段（cp→pm install→验证）耗时可能远超上传
	// （338MB APK 数分钟），不前移的话 UI 停在传输进度上像卡死（用户实测）。
	// 与 .apks/.xapk 分支（installApksToCloud）同模式。
	installingNotified := false
	onUploadProgress := func(uploaded, total int64) {
		var pct int
		if total > 0 {
			pct = int(uploaded * 80 / total)
		}
		f.emitEvent("file:upload-progress", map[string]any{
			"deviceIP":    deviceIP,
			"androidName": androidName,
			"fileName":    filepath.Base(localFilePath),
			"progress":    pct,
			"stage":       "uploading",
			"uploaded":    uploaded,
			"totalBytes":  total,
		})
		if !installingNotified && total > 0 && uploaded >= total {
			installingNotified = true
			f.emitFileProgress(deviceIP, androidName, filepath.Base(localFilePath), 80, "installing")
		}
	}

	if ext == ".apks" || ext == ".xapk" {
		zipPath, cleanup, err := container.CreateApksZip(localFilePath)
		if err != nil {
			f.emitFileProgress(deviceIP, androidName, filepath.Base(localFilePath), 100, "failed")
			return "", fmt.Errorf("打包安装包失败: %w", err)
		}
		defer cleanup()
		f.emitFileProgress(deviceIP, androidName, filepath.Base(localFilePath), 0, "uploading")
		if err := f.installApksToCloud(deviceIP, androidName, filepath.Base(localFilePath), zipPath); err != nil {
			return "", err
		}
		return "安装完成", nil
	}

	remotePath, err := client.UploadFileWithProgressCtx(ctx, localFilePath, onUploadProgress)
	if err != nil {
		// 失败终态事件：此前只有 batch.go 发 failed，单文件路径失败时前端
		// 进度停在上传百分比无终态（只能靠任务队列编排方超时/报错兜底）。
		// ctx 取消（用户主动取消）同样走 failed——编排方 catch 后按 ac.signal
		// 区分显示「已取消」；无编排方（旧调用）时 failed 语义也成立。
		f.emitFileProgress(deviceIP, androidName, filepath.Base(localFilePath), 100, "failed")
		return "", fmt.Errorf("上传失败: %w", err)
	}

	// 普通文件挪到目标目录（apk/apks/xapk 是安装链，不落用户目录，忽略 targetDir）
	if targetDir != "" && ext != ".apk" && ext != ".apks" && ext != ".xapk" {
		if err := f.moveToTargetDir(deviceIP, androidName, remotePath, targetDir); err != nil {
			f.emitFileProgress(deviceIP, androidName, filepath.Base(localFilePath), 100, "failed")
			return remotePath, err
		}
		remotePath = joinPosixPath(targetDir, filepath.Base(localFilePath))
	}

	// APK 上传后同步安装（pm install 耗时较长，前端通过任务队列异步等待）。
	// installing 已在上传 EOF 回调即时 emit（上移）；这里补发兜底：若上传体
	// 走了无 ProgressReader 的路径（防御，正常 EOF 终发必达则此事件是重复的
	// installing，前端 stage 幂等无害）。
	if ext == ".apk" {
		if !installingNotified {
			f.emitEvent("file:upload-progress", map[string]any{
				"deviceIP":    deviceIP,
				"androidName": androidName,
				"fileName":    filepath.Base(localFilePath),
				"progress":    80,
				"stage":       "installing",
			})
		}

		sdkClient := f.sdkApiSvc.NewClientWithTimeout(deviceIP, 5*time.Minute)
		sdkClient.SetContext(ctx)
		fileName := filepath.Base(localFilePath)
		installPath := fmt.Sprintf("/data/local/tmp/%s", fileName)

		// 安装子步骤事件：让 UI 显示「安装中 · 当前步骤」——pm install 338MB
		// 数分钟全程无反馈是「卡住但实际在装」的直接原因。message 经
		// DeviceProgress.currentMessage 通道透传（前端 TaskQueueRow 的
		// installing 分支显示「安装中 · {message}」）。
		f.emitFileProgress(deviceIP, androidName, fileName, 82, "installing", "正在传输 APK 到安装目录")

		// 复制到临时安装目录（shellQuote 防单引号/特殊字符注入；sd -c 对失败命令
		// 可能仍返回 exit=0，cp 成功时标准输出为空，非空输出直接视为失败避免误装旧包）
		cpRes, err := sdkClient.DockerExec(androidName, fmt.Sprintf("cp -f %s %s", shellQuote(remotePath), shellQuote(installPath)))
		if err != nil {
			f.emitFileProgress(deviceIP, androidName, fileName, 100, "failed")
			return remotePath, fmt.Errorf("文件已上传但安装准备失败: %w", err)
		}
		if cpRes != nil {
			if cpOut := strings.TrimSpace(cpRes.Output); cpOut != "" {
				f.emitFileProgress(deviceIP, androidName, fileName, 100, "failed")
				return remotePath, fmt.Errorf("文件已上传但安装准备失败: %s", cpOut)
			}
		}

		// pm install 同步执行：-r 覆盖安装，-t 允许测试包；勾选自动授权时追加 -g
		// （默认不带，按 Android 标准由 App 运行时按需申请，避免过度授权）。
		f.emitFileProgress(deviceIP, androidName, fileName, 85, "installing", "正在安装（大文件需要一些时间）")
		installCmd := "pm install -r -t"
		if autoGrantPermissions {
			installCmd = "pm install -r -t -g"
		}
		result, err := sdkClient.DockerExec(androidName, fmt.Sprintf("%s %s", installCmd, shellQuote(installPath)))
		// 清理临时文件（用独立客户端避免父 ctx 取消导致清理跳过）
		cleanupClient := f.sdkApiSvc.NewClientWithTimeout(deviceIP, 15*time.Second)
		_, _ = cleanupClient.DockerExec(androidName, fmt.Sprintf("rm -f %s", shellQuote(installPath)))
		if err != nil {
			f.emitFileProgress(deviceIP, androidName, fileName, 100, "failed")
			return remotePath, fmt.Errorf("APK安装失败: %w", err)
		}
		// 安装结果判定：pm install 成功时输出 "Success"。只查 "Failure" 会放过其他形式的失败
		// （Error/空输出/模拟器非标准输出）→ 静默假成功（任务完成但应用没装上）。
		// 输出原样进日志，便于对模拟器等非标准镜像取证。
		// v2 81 shell 特例：stdout 完全不回显，成功响应 data 即 {"shell_code":N}
		// （schema 实锤：主仓日志 704775 行原文 {"code":200,"data":{"shell_code":0},"message":""}），
		// DockerExec 已按 shell_code 归一：v2 下 output 为空 + err=nil 即 shell_code=0，
		// 视为安装成功（修 v2 单 APK 安装假失败）。
		out := strings.TrimSpace(result.Output)
		log.Printf("[APK安装] %s → %s: exit=%d output=%q", fileName, androidName, result.ExitCode, out)
		if err == nil && out == "" {
			log.Printf("[APK安装] 安装成功(shell_code=0 空输出): %s", fileName)
		} else if !strings.Contains(out, "Success") {
			f.emitFileProgress(deviceIP, androidName, fileName, 100, "failed")
			return remotePath, fmt.Errorf("APK安装失败: %s", out)
		}
		log.Printf("[APK安装] 安装成功: %s", fileName)

		f.emitEvent("file:upload-progress", map[string]any{
			"deviceIP":    deviceIP,
			"androidName": androidName,
			"fileName":    filepath.Base(localFilePath),
			"progress":    100,
			"stage":       "done",
		})
	}

	// 非安装文件（非 apk/apks/xapk）上传完成后发送 done 事件，推动前端进度拉满
	if ext != ".apk" && ext != ".apks" && ext != ".xapk" {
		f.emitEvent("file:upload-progress", map[string]any{
			"deviceIP":    deviceIP,
			"androidName": androidName,
			"fileName":    filepath.Base(localFilePath),
			"progress":    100,
			"stage":       "done",
		})
	}

	return remotePath, nil
}

// joinPosixPath 拼接设备端 POSIX 路径：统一去掉尾斜杠后以 / 相接，避免出现 // 或缺失分隔符
func joinPosixPath(dir, name string) string {
	return strings.TrimSuffix(dir, "/") + "/" + name
}

// shellQuote POSIX shell 单引号包裹转义：' → '\”（闭合引号 + 转义引号 + 重开引号），
// 使文件名中的单引号/空格等元字符安全嵌入 sh -c 命令串。存量 cp '%s' 风格调用点未改。
func shellQuote(s string) string {
	return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'"
}

// moveToTargetDir 把已上传到 /sdcard/upload 的文件挪到云机目标目录。
// 走容器内 sd shell：mkdir -p（目标目录可能不存在，幂等）+ mv -f（覆盖同名）。
// mv 只发不看结果（v2 81 shell 的 exitCode/stdout 回显均不可靠），落位确认改走
// MYTOS 文件列表通道（HTTP /files?list=...）：与 exec 完全独立，天然跨通道，
// 列表里看到目标文件名才算成功。
// mv 成功后追加 MEDIA_SCANNER_SCAN_FILE 广播触发媒体库扫描：mv 是纯文件系统操作，
// 绕过 MediaProvider，媒体索引不更新导致相册看不到（手动移走经 MediaProvider 通道
// 会触发扫描所以可以）。am 对 file:// URI 的支持因设备版本而异，尽力而为，失败仅记日志。
// 失败（mv 疑似未落位/确认通道不可用）时不清 upload 残留——宁可 upload 留一份也比
// 误删原件强；target 不删：mv 本身原子，target 半成品不可能存在，误删已存在的同名
// 文件反而破坏数据。
func (f *FileService) moveToTargetDir(deviceIP, androidName, uploadPath, targetDir string) error {
	sdkClient := f.sdkApiSvc.NewClientWithTimeout(deviceIP, 30*time.Second)
	name := filepath.Base(uploadPath)
	target := joinPosixPath(targetDir, name)

	cmd := fmt.Sprintf("mkdir -p %s && mv -f %s %s",
		shellQuote(targetDir), shellQuote(uploadPath), shellQuote(target))
	if _, err := sdkClient.DockerExec(androidName, cmd); err != nil {
		log.Printf("[moveToTargetDir] mv 命令发送失败（列表确认仍会执行）: %v", err)
	}

	client, err := f.getMytosClient(deviceIP, androidName)
	if err != nil {
		return fmt.Errorf("移动文件到 %s 失败: 无法建立 MYTOS 列表确认通道: %w", targetDir, err)
	}
	entries, err := client.ListFiles(targetDir)
	if err != nil {
		return fmt.Errorf("移动文件到 %s 失败: 列表确认不可用: %w", targetDir, err)
	}
	for _, e := range entries {
		if !e.Flag && e.Name == name {
			log.Printf("[moveToTargetDir] 列表确认落位: %s", target)
			f.triggerMediaScan(sdkClient, androidName, target)
			return nil
		}
	}
	return fmt.Errorf("移动文件到 %s 失败: 列表确认未发现目标文件 %s", targetDir, name)
}

// triggerMediaScan 落位成功后广播 MEDIA_SCANNER_SCAN_FILE 让 MediaProvider 重新索引
// 目标文件（相册可见）。尽力而为：老设备 am 可能不支持 file:// URI scheme，失败仅记日志。
func (f *FileService) triggerMediaScan(sdkClient *sdkapi.Client, androidName, target string) {
	scanCmd := fmt.Sprintf("am broadcast -a android.intent.action.MEDIA_SCANNER_SCAN_FILE -d file://%s", target)
	if _, err := sdkClient.DockerExec(androidName, scanCmd); err != nil {
		log.Printf("[moveToTargetDir] 媒体扫描广播发送失败（忽略）: %v", err)
	}
}

// DownloadCloudFolder 递归下载云机文件夹到本地（返回下载的文件数）
func (f *FileService) DownloadCloudFolder(deviceIP, androidName, cloudDirPath, localSaveDir string) (int, error) {
	// V4 云机分流：SDK 无列目录/下载接口，明确报暂不支持
	if a, err := f.getAndroid(deviceIP, androidName); err == nil && isV4CloudMachine(a) {
		return 0, v4Unsupported("下载文件夹")
	}
	client, err := f.getMytosClient(deviceIP, androidName)
	if err != nil {
		return 0, err
	}

	if err := os.MkdirAll(localSaveDir, 0755); err != nil {
		return 0, fmt.Errorf("创建本地目录失败: %w", err)
	}

	var count int
	var recurse func(remoteDir, localDir string) error
	recurse = func(remoteDir, localDir string) error {
		entries, err := client.ListFiles(remoteDir)
		if err != nil {
			return fmt.Errorf("列出 %s 失败: %w", remoteDir, err)
		}
		for _, entry := range entries {
			localPath := filepath.Join(localDir, entry.Name)
			if entry.Flag {
				if err := os.MkdirAll(localPath, 0755); err != nil {
					continue
				}
				if err := recurse(entry.File, localPath); err != nil {
					continue
				}
			} else {
				if err := client.DownloadToFile(entry.File, localPath); err != nil {
					continue
				}
				count++
			}
		}
		return nil
	}

	if err := recurse(cloudDirPath, localSaveDir); err != nil {
		return count, err
	}
	return count, nil
}
