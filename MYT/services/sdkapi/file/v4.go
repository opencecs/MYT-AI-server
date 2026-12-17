package file

// v4.go — V4（tebox）云机实例的文件操作分流。
//
// 背景（实战踩坑）：V4 云机容器（tebox-cm-*）没有 MYTOS 9082 服务，也没有该端口
// 映射（只有 adb/grpc/cast/audio/control 五条）。getMytosClient 按 V3 老约定拨
// 9082：PortBindings 查不到 9082 就按 V3 公式端口 CalcPort(indexNum, offset) 兜底，
// 拨一个不存在的端口 → `dial tcp ... connect refused`。受影响：UploadToCloud /
// UploadToCloudBatch / DownloadCloudFile / ListCloudFiles / 侧边栏 APK 上传安装等
// 一切走 getMytosClient 的云机文件操作。
//
// 修复：V4 实例的文件操作改走 tobox_player SDK 既有 adb 通道接口（8088 管理入口
// 9000 反代透传，Basic Auth）：
//   - 上传：  POST /android/file/push（multipart，instance_ids + file + remote_path）
//   - 装 APK：POST /android/apk/install（multipart，push + pm install 一步到位）
//   - 下载/列表：SDK 无对应文件接口（api_swagger.json 全量端点核对），明确报暂不支持
//
// 识别条件：config.AndroidInfo 的 HostPorts 非空（V4 云机实例专属字段，V3 恒 nil，
// 见 config.AndroidInfo 注释）。V3 容器不进本分流，原路径零改动。

import (
	"context"
	"fmt"
	"log"
	"path/filepath"
	"strings"

	"github.com/moyunteng/myt/internal/config"
	"github.com/moyunteng/myt/internal/v4host"
	"github.com/moyunteng/myt/services/v4hostsvc"
)

// isV4CloudMachine 该实例是否 V4 云机（tebox 模式的 QEMU 实例）。
// 判定用 HostPorts 非空（v4InstancesToCache / WS 快照两条写入路径都下发，
// 云机实例专属；非云机实例与 V3 容器恒为 nil）。
func isV4CloudMachine(a *config.AndroidInfo) bool {
	return a != nil && a.HostPorts != nil
}

// v4ResolveRef 解析 V4 实例的 REST 主键 {backend, id}（复用 v4hostsvc.ResolveRef：
// nameOrID → 缓存反查 → 拆联合主键）。deviceIP 经 HostIP 归一为纯 IP。
func v4ResolveRef(cm *config.Manager, deviceIP, nameOrID string) (v4host.InstanceRef, error) {
	ip := v4hostsvc.HostIP(deviceIP)
	if ip == "" {
		ip = v4hostsvc.HostIP(nameOrID)
	}
	return v4hostsvc.ResolveRef(cm, ip, nameOrID)
}

// v4AdbPush 把本地文件推到 V4 云机（POST /android/file/push，单实例）。
// remotePath 透传语义（与 V3 差异如实暴露）：
//   - 空：落 SDK 默认目录 /data/local/tmp/
//   - 非空：作为 remote_path 直传（V3 是「固定落 /sdcard/upload 再 mv」，
//     V4 是 adb push 直达目标路径）；guest 内目录不存在时结果 detail 里有
//     adb 报错，原样透出（不静默改道）。
//
// ctx 非空时接入取消（registerUploadCancel 包出的 ctx），取消断在途 multipart。
// a 参数保留调用点上下文（当前仅用 nameOrID 解析，HostPorts 判定在入口完成）。
func (f *FileService) v4AdbPush(ctx context.Context, deviceIP, androidName, localFilePath, remotePath string) (string, error) {
	ref, err := v4ResolveRef(f.cm, deviceIP, androidName)
	if err != nil {
		return "", fmt.Errorf("解析 V4 实例失败: %w", err)
	}
	ip := v4hostsvc.HostIP(deviceIP)
	if ctx == nil {
		ctx = context.Background()
	}
	results, err := v4hostsvc.NewInstanceClient(ip).AdbPush(ctx, []string{ref.ID}, localFilePath, remotePath)
	if err != nil {
		return "", err
	}
	r := results[0]
	if !r.OK {
		// 逐实例结果失败：error 优先，detail 兜底（服务端部分失败形态）
		msg := r.Error
		if msg == "" {
			msg = r.Detail
		}
		return "", fmt.Errorf("推送失败: %s", msg)
	}
	// 成功路径：返回目标路径（remotePath 非空按传入目录拼文件名；空则 SDK 默认目录）
	if remotePath != "" {
		if strings.HasSuffix(remotePath, "/") || !strings.Contains(remotePath[strings.LastIndex(remotePath, "/")+1:], ".") {
			return strings.TrimSuffix(remotePath, "/") + "/" + filepath.Base(localFilePath), nil
		}
		return remotePath, nil
	}
	return "/data/local/tmp/" + filepath.Base(localFilePath), nil
}

// v4InstallApk 上传 APK 并安装（POST /android/apk/install，push + pm install 一步
// 到位，替代 V3 的 /upload + DockerExec cp + pm install 链）。
func (f *FileService) v4InstallApk(ctx context.Context, deviceIP, androidName, localFilePath string, autoGrantPermissions bool) error {
	ref, err := v4ResolveRef(f.cm, deviceIP, androidName)
	if err != nil {
		return fmt.Errorf("解析 V4 实例失败: %w", err)
	}
	ip := v4hostsvc.HostIP(deviceIP)
	if ctx == nil {
		ctx = context.Background()
	}
	results, err := v4hostsvc.NewInstanceClient(ip).AdbInstall(ctx, []string{ref.ID}, localFilePath, autoGrantPermissions, true)
	if err != nil {
		return err
	}
	r := results[0]
	if !r.OK {
		msg := r.Error
		if msg == "" {
			msg = r.Detail
		}
		return fmt.Errorf("安装失败: %s", msg)
	}
	// pm install 输出原样进日志，便于对非标准镜像取证（与 V3 链同款取证口径）
	log.Printf("[APK安装][v4] %s → %s(%s): detail=%q", filepath.Base(localFilePath), androidName, ref.ID, r.Detail)
	if d := strings.TrimSpace(r.Detail); d != "" && !strings.Contains(d, "Success") {
		// 服务端报 ok 但 pm install 输出无 Success：非标准成功，如实透出（不静默假成功）
		log.Printf("[APK安装][v4] 注意：服务端报成功但输出无 Success: %s", d)
	}
	return nil
}

// v4Upload 注册取消句柄的 push 入口（UploadToCloud 的 V4 分支用，taskID 语义
// 与 V3 链一致：前端取消 → CancelUpload(taskID) 断在途 multipart）。
func (f *FileService) v4Upload(ctx context.Context, deviceIP, androidName, localFilePath, targetDir string) (string, error) {
	return f.v4AdbPush(ctx, deviceIP, androidName, localFilePath, targetDir)
}

// uploadToCloudV4 UploadToCloud 的 V4 云机分支。adb push 是一次性 multipart
//（接口无逐字节回调），进度保留任务队列 0/100 两态：
//   - 0 uploading：入队即发（前端任务立刻有视觉反馈）
//   - 80 installing：.apk 切安装阶段（服务端 push 完进入 pm install）
//   - 100 done / failed：终态
//
// 取消沿用 registerUploadCancel 包出的 ctx（调用方透传）。
func (f *FileService) uploadToCloudV4(ctx context.Context, deviceIP, androidName, localFilePath string, autoGrantPermissions bool, targetDir string) (string, error) {
	ext := strings.ToLower(filepath.Ext(localFilePath))
	fileName := filepath.Base(localFilePath)

	if ext == ".apk" || ext == ".ipa" {
		f.emitFileProgress(deviceIP, androidName, fileName, 0, "uploading")
		if err := f.v4InstallApk(ctx, deviceIP, androidName, localFilePath, autoGrantPermissions); err != nil {
			f.emitFileProgress(deviceIP, androidName, fileName, 100, "failed")
			return "", fmt.Errorf("上传失败: %w", err)
		}
		f.emitFileProgress(deviceIP, androidName, fileName, 80, "installing")
		f.emitFileProgress(deviceIP, androidName, fileName, 100, "done")
		return "/data/local/tmp/" + fileName, nil
	}

	// 普通文件（.apks/.xapk 也走 push——V4 无 /installapks 接口，SDK 侧
	// 无批量分包安装能力，push 到目标目录原样透出结果）
	f.emitFileProgress(deviceIP, androidName, fileName, 0, "uploading")
	remotePath, err := f.v4Upload(ctx, deviceIP, androidName, localFilePath, targetDir)
	if err != nil {
		f.emitFileProgress(deviceIP, androidName, fileName, 100, "failed")
		return "", fmt.Errorf("上传失败: %w", err)
	}
	f.emitFileProgress(deviceIP, androidName, fileName, 100, "done")
	return remotePath, nil
}

// v4BatchUpload 同设备多 V4 云机批量上传（UploadToCloudBatch 的 V4 分支）。
// SDK adb 接口原生支持多 instance_ids（服务端一次接收文件、逐实例 adb push/
// pm install，部分失败不影响其他实例），比逐实例各推一份快。结果按实例写回
// result（Installed/Failed + 进度事件）。
// .apk 走 /android/apk/install（push + pm install 一步到位）；其他文件走
// /android/file/push（targetDir 作 remote_path 直传）。
func (f *FileService) v4BatchUpload(deviceIP string, names []string, localFilePath string, autoGrantPermissions bool, targetDir, taskID string, result *BatchUploadResult) {
	ctx, done := registerUploadCancel(taskID)
	defer done()

	fileName := filepath.Base(localFilePath)
	ext := strings.ToLower(filepath.Ext(localFilePath))

	// 解析实例 id（ResolveRef 失败的实例直接记失败明细，不整组报废）
	ids := make([]string, 0, len(names))
	idOf := make(map[string]string, len(names)) // REST id → 实例名
	nameOf := make(map[string]string, len(names))
	for _, name := range names {
		ref, err := v4ResolveRef(f.cm, deviceIP, name)
		if err != nil {
			f.emitFileProgress(deviceIP, name, fileName, 100, "failed")
			result.Failed = append(result.Failed, BatchUploadFailure{AndroidName: name, Error: err.Error()})
			continue
		}
		ids = append(ids, ref.ID)
		idOf[ref.ID] = name
		nameOf[name] = ref.ID
	}
	if len(ids) == 0 {
		return
	}

	ip := v4hostsvc.HostIP(deviceIP)
	client := v4hostsvc.NewInstanceClient(ip)

	for _, name := range names {
		if _, ok := nameOf[name]; ok {
			f.emitFileProgress(deviceIP, name, fileName, 0, "uploading")
		}
	}

	var results []v4host.AdbOpResult
	var err error
	if ext == ".apk" || ext == ".ipa" {
		results, err = client.AdbInstall(ctx, ids, localFilePath, autoGrantPermissions, true)
	} else {
		// .apks/.xapk 在 V4 无 /installapks 批量安装接口，按普通文件 push 落盘
		//（是否安装由用户在云机内手动完成）；targetDir 空 = SDK 默认 /data/local/tmp/
		results, err = client.AdbPush(ctx, ids, localFilePath, targetDir)
	}
	if err != nil {
		// 整体失败（网络/认证/HTTP 错误）：已解析的实例全部记失败
		for _, name := range names {
			if _, ok := nameOf[name]; ok {
				f.emitFileProgress(deviceIP, name, fileName, 100, "failed")
				result.Failed = append(result.Failed, BatchUploadFailure{AndroidName: name, Error: err.Error()})
			}
		}
		return
	}

	// 逐实例结果写回；.apk 装机成功补一次 installing 阶段事件（批量接口无阶段
	// 回调，与单发分支同款 0/80/100 三点）；未覆盖的实例（results 缺失）按
	// 服务端侧跳过处理。
	seen := make(map[string]bool, len(results))
	for _, r := range results {
		name, ok := idOf[r.InstanceID]
		if !ok {
			// 服务端可能回传请求集之外的 id（防御）：按原始 id 记录
			name = r.InstanceID
		}
		seen[name] = true
		if r.OK {
			if ext == ".apk" || ext == ".ipa" {
				f.emitFileProgress(deviceIP, name, fileName, 80, "installing")
			}
			f.emitFileProgress(deviceIP, name, fileName, 100, "done")
			result.Installed = append(result.Installed, name)
			continue
		}
		msg := r.Error
		if msg == "" {
			msg = r.Detail
		}
		f.emitFileProgress(deviceIP, name, fileName, 100, "failed")
		result.Failed = append(result.Failed, BatchUploadFailure{AndroidName: name, Error: msg})
	}
	for _, name := range names {
		if _, ok := nameOf[name]; ok && !seen[name] {
			f.emitFileProgress(deviceIP, name, fileName, 100, "failed")
			result.Failed = append(result.Failed, BatchUploadFailure{AndroidName: name, Error: "服务端未返回该实例结果（实例不存在或未运行）"})
		}
	}
}

// v4Unsupported 云机（V4）不支持的操作统一错误（下载/列表/递归下载/文件夹安装）。
// SDK（tobox_player api_swagger.json 全量端点核对）无文件下载/列目录接口——
// 宁可明确报暂不支持，也不能拨 V3 端口报 connect refused 误导排障。
func v4Unsupported(op string) error {
	return fmt.Errorf("云机（tebox）暂不支持%s：SDK 未提供文件下载/列目录接口", op)
}
