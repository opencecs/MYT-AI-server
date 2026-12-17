package v4hostsvc

// 整包直拉（PC 中转两段式）：发布站 zip → PC 临时文件 → 上传设备（zip 上传链路
// 服务端解压原子落盘）。与 UploadRomImage 的差异：本地文件不是用户选的，而是
// 先从发布站 URL 下载到 %TEMP%，所以取消句柄、进度事件、互斥都复用同一张表，
// CancelRomUpload 一站式覆盖两阶段。
//
// 不复用 updater/download.go：它带 5 分钟整体超时（自更新场景够用），ROM zip
// 动辄数 GB 会中途被掐断；这里用 ctx-aware 下载器 + Range 断点续传。

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"io"
	"log"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/moyunteng/myt/internal/taskqueue"
)

// romZipDownloadClient 专用 HTTP 客户端：不设整体超时（大文件 + 慢速链路），
// 由 ctx 控制生命周期；连接/响应头超时兜底防服务端无响应挂死。
var romZipDownloadClient = &http.Client{
	Timeout: 0,
	Transport: &http.Transport{
		TLSHandshakeTimeout:   15 * time.Second,
		ResponseHeaderTimeout: 60 * time.Second,
		IdleConnTimeout:       90 * time.Second,
	},
}

// romZipProgressThrottleBytes 进度节流（字节条件）：约每 4MB 一次。原 64MB/次在
// 慢速链路上进度条一段一段跳（64MB 才动一格）；4MB 换算 ~200+ 次回调，视觉平滑。
const romZipProgressThrottleBytes = 4 << 20

// romZipProgressThrottleInterval 进度节流（时间条件）：500ms 内无字节条件触发也
// 强制回调一次——高速链路（本地网络 / 断点续传命中）下 4MB 可能瞬间写完，若只看
// 字节数进度条会长时间不动。双条件先到者触发，覆盖快慢两端。
const romZipProgressThrottleInterval = 500 * time.Millisecond

// PullRomZip 整包直拉（Wails 直调兼容入口）：Background ctx + 进度经
// rom:upload-progress 事件推送（Phase=download/upload）。任务队列执行走
// PullRomZipWithProgress（ctx + 进度回调，见 handlers_rom.go）。
func (s *V4ServiceWrapper) PullRomZip(host, variant, url, sha256sum string) (*V4RomUploadResult, error) {
	return s.PullRomZipWithProgress(context.Background(), host, variant, url, sha256sum, nil)
}

// PullRomZipWithProgress 整包直拉：先下载 url 到 PC 临时文件（阶段①），成功后走
// UploadRomImage 同款上传链路上传到设备（阶段②，zip 后缀自动 zip 模式）。
//
//   - sha256 非空时下载完成后校验（发布站 artifact 自带），失败删临时文件报错；
//   - 进度经 onProgress 回调上抛（phase=download/upload）；回调为 nil 时退化为
//     rom:upload-progress 事件（兼容直调入口）；
//   - 取消：ctx 取消即中断任一阶段（下载 NewRequestWithContext / 上传链路绑 ctx /
//     校验也 ctx-aware）；同时注册进 v4RomUploadCancels（key=ip|variant），
//     CancelRomUpload 仍可中断（互斥/取消表语义保留）；
//   - 同一变体互斥（复用现有 cancels 表）。
func (s *V4ServiceWrapper) PullRomZipWithProgress(ctx context.Context, host, variant, url, sha256sum string, onProgress func(phase string, pct int, sentBytes, totalBytes int64, filename string)) (*V4RomUploadResult, error) {
	if s.configManager.GetDeployMode() != "v4" {
		return nil, requireV4Mode("ROM 整包拉取")
	}
	if strings.TrimSpace(url) == "" {
		return nil, fmt.Errorf("下载地址不能为空")
	}
	ip, err := s.resolveRomHost(host)
	if err != nil {
		return nil, err
	}
	key := romUploadKey(ip, variant)

	v4RomUploadMu.Lock()
	if _, busy := v4RomUploadCancels[key]; busy {
		v4RomUploadMu.Unlock()
		return nil, fmt.Errorf("该变体已有上传/拉取在进行，请先等待完成或取消")
	}
	ctx, cancel := context.WithCancel(ctx)
	v4RomUploadCancels[key] = &v4RomUploadCancel{cancel: cancel, started: time.Now()}
	v4RomUploadMu.Unlock()
	defer func() {
		v4RomUploadMu.Lock()
		delete(v4RomUploadCancels, key)
		v4RomUploadMu.Unlock()
		cancel()
	}()

	// 进度上抛：有回调走回调（任务队列路径），否则退化为事件（直调路径）
	emit := func(phase string, sent, total int64, filename string) {
		percent := 0.0
		if total > 0 {
			if sent >= total {
				percent = 100.0
			} else {
				percent = float64(sent) / float64(total) * 100
			}
		}
		if onProgress != nil {
			pct := int(percent)
			onProgress(phase, pct, sent, total, filename)
			return
		}
		s.emitRomUploadProgress(V4RomUploadProgress{
			Host: ip, Variant: variant, Phase: phase, Filename: filename,
			Sent: sent, Total: total, Percent: percent,
		})
	}

	tmpPath, err := s.downloadRomZipToTemp(ctx, ip, variant, url, sha256sum, emit)
	if err != nil {
		return nil, err
	}
	defer func() {
		if tmpPath != "" {
			if rmErr := os.Remove(tmpPath); rmErr != nil && !os.IsNotExist(rmErr) {
				log.Printf("[v4:rom] 清理临时文件失败: %s: %v", tmpPath, rmErr)
			}
		}
	}()

	// 阶段②：复用 UploadRomImage 内部路径——zip 后缀自动走服务端解压
	start := time.Now()
	lastLogged := time.Now()
	res, err := NewInstanceClient(ip).UploadImage(ctx, variant, tmpPath, "", func(sent, total int64) {
		emit("upload", sent, total, "")
		if time.Since(lastLogged) >= 5*time.Second {
			lastLogged = time.Now()
			log.Printf("[v4:rom] 主机 %s 整包上传中: variant=%s %d/%d (%.1f%%) 已耗时 %v",
				ip, variant, sent, total, 100.0*float64(sent)/float64(max(total, 1)), time.Since(start))
		}
	})
	if err != nil {
		return nil, err
	}
	// 上传成功：保留 tmpPath 非空以便 defer 清理数 GB 临时 zip，避免磁盘泄漏与二次拉取 416
	log.Printf("[v4:rom] 主机 %s 整包直拉完成: variant=%s size=%d ready=%v 总耗时=%v",
		ip, variant, res.Size, res.Ready, time.Since(start))
	return &V4RomUploadResult{
		Variant: res.Variant, Filename: res.Filename, Size: res.Size, Ready: res.Ready,
	}, nil
}

// downloadRomZipToTemp 阶段①：下载 url 到 %TEMP%\myt-rom-<variant>.zip（确定性
// 命名——同变体重试可命中半成品断点续传；同变体并发已由 cancels 表互斥），支持
// 断点续传（Range）与可选 SHA256 校验；进度经 emit 上抛（phase="download"）。
// 成功返回临时文件路径；失败（含取消）返回空路径并清理半成品。
func (s *V4ServiceWrapper) downloadRomZipToTemp(ctx context.Context, ip, variant, url, sha256sum string, emit func(phase string, sent, total int64, filename string)) (string, error) {
	tmpPath, err := romZipTempPath(ip, variant)
	if err != nil {
		return "", err
	}
	removeTmp := func() {
		if rmErr := os.Remove(tmpPath); rmErr != nil && !os.IsNotExist(rmErr) {
			log.Printf("[v4:rom] 清理临时文件失败: %s: %v", tmpPath, rmErr)
		}
	}

	start := time.Now()
	if err := romZipDownload(ctx, url, tmpPath, func(sent, total int64) {
		emit("download", sent, total, filepath.Base(tmpPath))
	}); err != nil {
		// 取消路径不清半成品——确定性命名下，重试可断点续传
		if ctx.Err() != nil {
			return "", ctx.Err()
		}
		removeTmp()
		return "", fmt.Errorf("下载到本机失败: %w", err)
	}

	// 可选校验（发布站 artifact 自带 sha256 时启用）；分块读 + 每 8ms 让出检查
	// ctx 取消——数 GB 文件全量哈希分钟级，原实现不可取消
	if sha256sum != "" {
		// 校验阶段先上抛一帧（phase="verify"，无字节进度）：数 GB 全量哈希分钟级，
		// 不发这帧下载 100% 后界面像卡死。前端 unknown phase 兜底为 download 段。
		emit("verify", 0, 0, filepath.Base(tmpPath))
		ok, err := fileSHA256MatchesCtx(ctx, tmpPath, sha256sum)
		if err != nil {
			removeTmp()
			return "", fmt.Errorf("校验下载文件失败: %w", err)
		}
		if !ok {
			removeTmp()
			return "", fmt.Errorf("下载文件 SHA256 校验失败，已删除临时文件，请重试")
		}
		log.Printf("[v4:rom] 整包 SHA256 校验通过: %s", tmpPath)
	}

	// 续传场景下 Range 起点偏移已计入，这里只记日志
	if info, statErr := os.Stat(tmpPath); statErr == nil {
		log.Printf("[v4:rom] 主机 %s 整包已下载到本机: %s (%d 字节) 耗时=%v",
			ip, tmpPath, info.Size(), time.Since(start).Round(time.Second))
	}
	return tmpPath, nil
}

// romZipTempPath 生成按主机+变体隔离的临时 zip 路径，防止多主机并发拉同变体互踩及路径穿越。
func romZipTempPath(ip, variant string) (string, error) {
	if variant == "" || strings.ContainsAny(variant, `/\`) || strings.Contains(variant, "..") {
		return "", fmt.Errorf("变体名非法，无法确定临时文件名: %q", variant)
	}
	hostKey := strings.NewReplacer(":", "_", "/", "_", "\\", "_", " ", "_").Replace(strings.TrimSpace(ip))
	if hostKey == "" {
		hostKey = "local"
	}
	return filepath.Join(os.TempDir(), fmt.Sprintf("myt-rom-%s-%s.zip", hostKey, variant)), nil
}

// romZipDownload ctx-aware 下载：支持 Range 断点续传，遇 HTTP 416 自动删旧重下。
func romZipDownload(ctx context.Context, url, dest string, onProgress func(sent, total int64)) error {
	for attempt := 0; attempt < 2; attempt++ {
		var offset int64
		if info, err := os.Stat(dest); err == nil {
			offset = info.Size()
		}
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
		if err != nil {
			return fmt.Errorf("创建请求失败: %w", err)
		}
		if offset > 0 {
			req.Header.Set("Range", fmt.Sprintf("bytes=%d-", offset))
		}
		resp, err := romZipDownloadClient.Do(req)
		if err != nil {
			if ctx.Err() != nil {
				return ctx.Err()
			}
			return fmt.Errorf("下载请求失败: %w", err)
		}
		if resp.StatusCode == http.StatusRequestedRangeNotSatisfiable && offset > 0 && attempt == 0 {
			resp.Body.Close()
			_ = os.Remove(dest)
			continue
		}
		return writeRomZipResp(ctx, resp, dest, offset, onProgress)
	}
	return fmt.Errorf("下载重试次数耗尽")
}

func writeRomZipResp(ctx context.Context, resp *http.Response, dest string, offset int64, onProgress func(sent, total int64)) error {
	defer resp.Body.Close()

	resumed := resp.StatusCode == http.StatusPartialContent
	if resp.StatusCode != http.StatusOK && !resumed {
		return fmt.Errorf("下载失败: HTTP %d", resp.StatusCode)
	}
	var file *os.File
	var err error
	if resumed && offset > 0 {
		file, err = os.OpenFile(dest, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o644)
	} else {
		offset = 0
		file, err = os.Create(dest)
	}
	if err != nil {
		return fmt.Errorf("写入临时文件失败: %w", err)
	}
	defer file.Close()

	totalSize := resp.ContentLength
	if resumed && totalSize >= 0 {
		totalSize += offset
	}

	buf := make([]byte, 256*1024)
	var written int64
	var sinceThrottle int64
	lastEmit := time.Now()
	for {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		n, readErr := resp.Body.Read(buf)
		if n > 0 {
			if _, wErr := file.Write(buf[:n]); wErr != nil {
				return fmt.Errorf("写入临时文件失败: %w", wErr)
			}
			written += int64(n)
			sinceThrottle += int64(n)
			if onProgress != nil && (sinceThrottle >= romZipProgressThrottleBytes || time.Since(lastEmit) >= romZipProgressThrottleInterval) {
				sinceThrottle = 0
				lastEmit = time.Now()
				onProgress(offset+written, totalSize)
			}
		}
		if readErr == io.EOF {
			break
		}
		if readErr != nil {
			if ctx.Err() != nil {
				return ctx.Err()
			}
			return fmt.Errorf("下载读取失败: %w", readErr)
		}
	}
	if onProgress != nil {
		onProgress(offset+written, totalSize)
	}
	return nil
}

// fileSHA256MatchesCtx 计算文件 SHA256 并与期望值比对（容忍 "sha256:" 前缀，忽略
// 大小写）。数 GB 文件全量哈希分钟级，分块读 + 每 128ms 检查 ctx 取消——任务
// 取消时立即中断（原 fileSHA256Matches 不可取消，是取消链路的死窗口）。
func fileSHA256MatchesCtx(ctx context.Context, path, expected string) (bool, error) {
	hashHex := expected
	if _, after, found := strings.Cut(expected, ":"); found {
		hashHex = after
	}
	hashHex = strings.TrimSpace(hashHex)
	if hashHex == "" {
		return true, nil
	}
	f, err := os.Open(path)
	if err != nil {
		return false, err
	}
	defer f.Close()
	h := sha256.New()
	buf := make([]byte, 512*1024)
	lastCheck := time.Now()
	for {
		n, readErr := f.Read(buf)
		if n > 0 {
			if _, wErr := h.Write(buf[:n]); wErr != nil {
				return false, wErr
			}
			if time.Since(lastCheck) >= 128*time.Millisecond {
				if err := ctx.Err(); err != nil {
					return false, fmt.Errorf("校验已取消: %w", err)
				}
				lastCheck = time.Now()
			}
		}
		if readErr == io.EOF {
			break
		}
		if readErr != nil {
			return false, readErr
		}
	}
	actual := hex.EncodeToString(h.Sum(nil))
	if !strings.EqualFold(actual, hashHex) {
		log.Printf("[v4:rom] SHA256 不匹配: 期望 %s 实际 %s", hashHex, actual)
		return false, nil
	}
	return true, nil
}

// fileSHA256Matches 计算文件 SHA256 并与期望值比对（容忍 "sha256:" 前缀，忽略大小写）。
func fileSHA256Matches(path, expected string) (bool, error) {
	hashHex := expected
	if _, after, found := strings.Cut(expected, ":"); found {
		hashHex = after
	}
	hashHex = strings.TrimSpace(hashHex)
	if hashHex == "" {
		return true, nil
	}
	f, err := os.Open(path)
	if err != nil {
		return false, err
	}
	defer f.Close()
	h := sha256.New()
	if _, err := io.Copy(h, f); err != nil {
		return false, err
	}
	actual := hex.EncodeToString(h.Sum(nil))
	if !strings.EqualFold(actual, hashHex) {
		log.Printf("[v4:rom] SHA256 不匹配: 期望 %s 实际 %s", hashHex, actual)
		return false, nil
	}
	return true, nil
}

// RomZipPullAdapter V4ServiceWrapper → taskqueue.RomZipPullProvider 适配器
// （setup.go 注入任务队列；避免 internal/taskqueue 反向依赖 main 包）。
// v4 用闭包延迟取值：setup.go 注入点早于 V4ServiceWrapper 创建（值注入时 v4Svc
// 还是 nil，任务执行时才 panic），必须运行时再取。
type RomZipPullAdapter struct {
	getV4 func() *V4ServiceWrapper
}

// PullRomZipForTask 整包直拉（任务队列路径）：结果只关心成败（res.Ready=false
// 视为失败——服务端解压后三件套仍不齐）。
func (a RomZipPullAdapter) PullRomZipForTask(ctx context.Context, host, variant, url, sha256sum string, onProgress func(phase string, pct int, sentBytes, totalBytes int64, filename string)) error {
	v4, err := a.v4()
	if err != nil {
		return err
	}
	res, err := v4.PullRomZipWithProgress(ctx, host, variant, url, sha256sum, onProgress)
	if err != nil {
		return err
	}
	if res == nil || !res.Ready {
		return fmt.Errorf("整包上传完成但三件套未齐全，请在「本机镜像」页检查缺失文件")
	}
	return nil
}

// RomFilePullForTask 逐文件拉取编排（romFilePull 任务路径）。
func (a RomZipPullAdapter) RomFilePullForTask(ctx context.Context, host, variant string, files []taskqueue.RomFilePullSpec, onProgress func(phase string, pct int, sentBytes, totalBytes int64, filename string), onFiles func(files []taskqueue.RomFileStatus)) error {
	v4, err := a.v4()
	if err != nil {
		return err
	}
	specs := make([]RomFilePullFile, len(files))
	for i, f := range files {
		specs[i] = RomFilePullFile{Filename: f.Filename, URL: f.URL}
	}
	return v4.RomFilePullForTask(ctx, host, variant, specs, onProgress, func(list []romFileStatus) {
		if onFiles == nil {
			return
		}
		out := make([]taskqueue.RomFileStatus, len(list))
		for i, f := range list {
			out[i] = taskqueue.RomFileStatus{
				Filename: f.Filename, Status: f.Status,
				Downloaded: f.Downloaded, Total: f.Total, Error: f.Error,
			}
		}
		onFiles(out)
	})
}

// UploadRomImageForTask 本地上传（romUpload 任务路径）：Ready=false 视为失败
// （单文件方式三件套未齐属正常流程——只在 zip 场景判定；单文件 partial 返回 nil）。
func (a RomZipPullAdapter) UploadRomImageForTask(ctx context.Context, host, variant, filePath, filename string, onProgress func(phase string, pct int, sentBytes, totalBytes int64, filename string)) (bool, error) {
	v4, err := a.v4()
	if err != nil {
		return false, err
	}
	res, err := v4.UploadRomImageWithProgress(ctx, host, variant, filePath, filename, onProgress)
	if err != nil {
		return false, err
	}
	// 单文件上传成功但三件套未齐 = 正常（还需上传其余文件），不算失败
	return res.Ready, nil
}

// v4 延迟取值（防 setup 注入点早于 v4Svc 创建的 panic）。
func (a RomZipPullAdapter) v4() (*V4ServiceWrapper, error) {
	if a.getV4 == nil {
		return nil, fmt.Errorf("ROM 任务服务未就绪")
	}
	v4 := a.getV4()
	if v4 == nil {
		return nil, fmt.Errorf("ROM 任务服务未就绪（V4 服务未初始化）")
	}
	return v4, nil
}

// NewRomZipPullAdapter 创建适配器（setup 装配用；getV4 闭包延迟取值防 panic）。
func NewRomZipPullAdapter(getV4 func() *V4ServiceWrapper) RomZipPullAdapter {
	return RomZipPullAdapter{getV4: getV4}
}
