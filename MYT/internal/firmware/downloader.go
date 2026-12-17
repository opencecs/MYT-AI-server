// downloader.go 固件下载到本地缓存（doc.opencecs.com mirror 直链）。
//
// hotlink 根因与决策：mirror CDN 按 Referer 白名单放行，WebView 内 window.open
// 带 wails.localhost Referer 被 403——实测空 Referer 放行。固件统一由客户端
// Go 侧拉包（与 teboxsdk「客户端统一拉包、不走设备侧直下」同一决策口径），
// 存 {程序目录}/firmware/{subcategory_id}/{id}_{filename}（rk-tool.md 缓存规范）。
package firmware

import (
	"context"
	"fmt"
	"io"
	"log"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"time"
)

// 看门狗参数（对齐 imagemgr/downloader.go 口径）：读空闲超 60s、或 60s 窗口
// 内累计传输低于阈值，自动取消。大文件（550MB+）不设整体 deadline 防误杀。
const (
	idleCheckInterval = 10 * time.Second
	idleTimeout       = 60 * time.Second
	windowMinBytes    = 10 * 1024
)

// dlHTTPClient 专用下载 client：克隆默认 Transport（沿用 main.go 的 Proxy=nil
// 口径），设响应头超时。不设 Client.Timeout（大文件不能误杀），空闲由看门狗兜底。
// 关键：Go 默认不发 Referer——空 Referer 实测放行（403 复现于 wails.localhost）。
var dlHTTPClient = newDlHTTPClient()

func newDlHTTPClient() *http.Client {
	tr := http.DefaultTransport.(*http.Transport).Clone()
	tr.Proxy = nil
	tr.ResponseHeaderTimeout = 30 * time.Second
	return &http.Client{Transport: tr}
}

// progressThrottle 进度节流：最少间隔 500ms 且变化 ≥0.5% 才回调
const progressMinIntervalMs = 500
const progressMinDelta = 0.5

// progressReader 带进度回调 + 看门狗喂活计数的 io.Reader 包装。
// Callback 参数为百分比（0~100，totalSize 已知——固件接口必带 file_size）。
type progressReader struct {
	reader     io.Reader
	totalSize  int64
	readBytes  int64
	lastPct    float64
	lastCall   int64
	lastActive *int64 // atomic：读活跃时间戳（看门狗判据一）
	totalRead  *int64 // atomic：累计字节数（看门狗判据二）
	onProgress func(bytesDone, bytesTotal int64)
}

// Read 实现 io.Reader：读取时累计进度。
func (pr *progressReader) Read(p []byte) (int, error) {
	n, err := pr.reader.Read(p)
	if n > 0 {
		now := time.Now().UnixMilli()
		atomic.StoreInt64(pr.lastActive, now)
		atomic.AddInt64(pr.totalRead, int64(n))
		pr.readBytes += int64(n)
		if pr.onProgress != nil && pr.totalSize > 0 {
			pct := float64(pr.readBytes) / float64(pr.totalSize) * 100
			if pct-pr.lastPct >= progressMinDelta || now-pr.lastCall >= progressMinIntervalMs {
				pr.lastPct = pct
				pr.lastCall = now
				pr.onProgress(pr.readBytes, pr.totalSize)
			}
		}
	}
	return n, err
}

// startIdleWatchdog 读看门狗（对齐 imagemgr）：每 10s 检查，读空闲超 60s 或
// 60s 窗口内传输量低于阈值 → cancel。ctx.Done 后退出。
func startIdleWatchdog(ctx context.Context, lastActive, totalRead *int64, cancel context.CancelFunc) {
	go func() {
		ticker := time.NewTicker(idleCheckInterval)
		defer ticker.Stop()
		windowStartBytes := atomic.LoadInt64(totalRead)
		windowStart := time.Now()
		for {
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
				idleFor := time.Since(time.UnixMilli(atomic.LoadInt64(lastActive)))
				window := time.Since(windowStart)
				if window < idleTimeout {
					if idleFor > idleTimeout {
						log.Printf("[firmware] 下载停滞超过 %s（0 字节传输），自动取消", idleTimeout)
						cancel()
						return
					}
					continue
				}
				windowBytes := atomic.LoadInt64(totalRead) - windowStartBytes
				windowStartBytes = atomic.LoadInt64(totalRead)
				windowStart = time.Now()
				if idleFor > idleTimeout {
					log.Printf("[firmware] 下载停滞超过 %s，自动取消", idleTimeout)
					cancel()
					return
				}
				if windowBytes < windowMinBytes {
					log.Printf("[firmware] 下载停滞（%s 窗口内仅传输 %d 字节），自动取消", idleTimeout, windowBytes)
					cancel()
					return
				}
			}
		}
	}()
}

// sanitizePathSegment 清洗单段路径名，防止 ../ 或路径分隔符导致路径穿越。
func sanitizePathSegment(s string) string {
	s = strings.TrimSpace(s)
	s = strings.ReplaceAll(s, "\\", "/")
	s = filepath.Base(s)
	if s == "" || s == "." || s == ".." {
		return "unknown"
	}
	return s
}

// localFilename 本地缓存文件名：{id}_{original_filename}（id 前缀防同名互覆；
// original_filename 为空回退 mirror_url 的 base）。
func localFilename(fw *Firmware) string {
	name := fw.OriginalFilename
	if name == "" {
		name = filepath.Base(fw.MirrorURL)
	}
	return fmt.Sprintf("%d_%s", fw.ID, sanitizePathSegment(name))
}

// localPath 固件本地缓存路径：{fwDir}/{subcategory_id}/{id}_{filename}
func localPath(fwDir string, fw *Firmware) string {
	sub := ""
	if strings.TrimSpace(fw.SubcategoryID) != "" {
		sub = sanitizePathSegment(fw.SubcategoryID)
	}
	return filepath.Join(fwDir, sub, localFilename(fw))
}

// CachedFirmwarePath 已缓存的固件本地路径：存在且大小与 file_size 一致返回路径，
// 否则空串（下载前的「秒回」判断）。
func CachedFirmwarePath(fwDir string, fw *Firmware) string {
	if fw.MirrorURL == "" {
		return ""
	}
	p := localPath(fwDir, fw)
	st, err := os.Stat(p)
	if err != nil || st.IsDir() {
		return ""
	}
	// 大小比对（接口无 hash 字段，file_size 是唯一可校验口径；0 视为未知不校验）
	if fw.FileSize > 0 && st.Size() != fw.FileSize {
		return "" // 半截文件/版本更替，重新下载覆盖
	}
	return p
}

// DownloadFirmware 下载固件到 {fwDir}/{subcategory_id}/{id}_{filename}：
// .downloading 临时文件防半截，完成后 rename + size 校验。
// onProgress(bytesDone, bytesTotal) 节流回调；cancelCh 关闭即取消（清理临时文件）。
// 接口无 hash 字段（实测 keys），校验口径为 file_size 比对。
func DownloadFirmware(fwDir string, fw *Firmware, onProgress func(bytesDone, bytesTotal int64), cancelCh <-chan struct{}) (string, error) {
	if fw.MirrorURL == "" {
		return "", fmt.Errorf("固件 %d 无下载地址", fw.ID)
	}
	// 秒回：已缓存（存在 + 大小一致）直接返回
	if p := CachedFirmwarePath(fwDir, fw); p != "" {
		if onProgress != nil {
			onProgress(fw.FileSize, fw.FileSize)
		}
		return p, nil
	}

	finalPath := localPath(fwDir, fw)
	downloadingPath := finalPath + ".downloading"
	if err := os.MkdirAll(filepath.Dir(downloadingPath), 0755); err != nil {
		return "", fmt.Errorf("创建固件目录失败: %w", err)
	}

	// 取消桥接：cancelCh → ctx cancel（对齐 imagemgr 的桥接模式）
	lastActive := time.Now().UnixMilli()
	totalRead := int64(0)
	ctx, ctxCancel := context.WithCancel(context.Background())
	cancelDone := make(chan struct{})
	go func() {
		defer close(cancelDone)
		select {
		case <-cancelCh:
			ctxCancel()
		case <-ctx.Done():
		}
	}()
	defer func() {
		ctxCancel()
		<-cancelDone
	}()
	// 区分看门狗超时与用户主动取消，避免网络卡顿超时被误判为「下载已取消」
	var timedOut atomic.Bool
	watchdogCancel := func() {
		timedOut.Store(true)
		ctxCancel()
	}
	startIdleWatchdog(ctx, &lastActive, &totalRead, watchdogCancel)

	req, err := http.NewRequestWithContext(ctx, http.MethodGet, fw.MirrorURL, nil)
	if err != nil {
		return "", fmt.Errorf("创建请求失败: %w", err)
	}
	// 不带 Referer 头：Go http 默认就不发 Referer；CDN 白名单对 wails.localhost
	// 403，空 Referer 实测放行。专属 client（dlHTTPClient）保证不受其他请求影响。
	req.Header.Del("Referer")

	resp, err := dlHTTPClient.Do(req)
	if err != nil {
		if timedOut.Load() {
			return "", fmt.Errorf("下载超时（长时间无数据响应）")
		}
		if ctx.Err() == context.Canceled {
			return "", fmt.Errorf("下载已取消")
		}
		return "", fmt.Errorf("下载失败: %w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return "", fmt.Errorf("下载失败: HTTP %d", resp.StatusCode)
	}

	// 总量：file_size（接口声明）优先——它是校验口径；Content-Length 仅在
	// file_size 未知（<=0）时作展示兜底。不用 Content-Length 覆盖声明值：
	// 响应被截断时服务器 Content-Length 也会跟着变小，size 校验会失效。
	total := fw.FileSize
	if total <= 0 {
		total = resp.ContentLength
	}

	out, err := os.Create(downloadingPath)
	if err != nil {
		return "", fmt.Errorf("创建临时文件失败: %w", err)
	}

	pr := &progressReader{
		reader:     resp.Body,
		totalSize:  total,
		lastActive: &lastActive,
		totalRead:  &totalRead,
		onProgress: onProgress,
	}
	buf := make([]byte, 64*1024)
	for {
		select {
		case <-cancelCh:
			out.Close()
			os.Remove(downloadingPath)
			return "", fmt.Errorf("下载已取消")
		default:
		}
		n, readErr := pr.Read(buf)
		if n > 0 {
			if _, wErr := out.Write(buf[:n]); wErr != nil {
				out.Close()
				os.Remove(downloadingPath)
				return "", fmt.Errorf("写入失败: %w", wErr)
			}
		}
		if readErr != nil {
			if readErr == io.EOF {
				break
			}
			out.Close()
			os.Remove(downloadingPath)
			select {
			case <-cancelCh:
				return "", fmt.Errorf("下载已取消")
			default:
				if timedOut.Load() {
					return "", fmt.Errorf("下载超时（长时间无数据响应）")
				}
				if ctx.Err() == context.Canceled {
					return "", fmt.Errorf("下载已取消")
				}
				return "", fmt.Errorf("读取响应失败: %w", readErr)
			}
		}
	}
	if err := out.Close(); err != nil {
		os.Remove(downloadingPath)
		return "", fmt.Errorf("保存临时文件失败: %w", err)
	}

	// size 校验（无 hash 字段，file_size 是唯一校验口径；>0 才校验）
	st, statErr := os.Stat(downloadingPath)
	if statErr != nil {
		os.Remove(downloadingPath)
		return "", fmt.Errorf("校验临时文件失败: %w", statErr)
	}
	if total > 0 && st.Size() != total {
		os.Remove(downloadingPath)
		return "", fmt.Errorf("下载不完整: 已下 %d 字节, 应为 %d 字节", st.Size(), total)
	}

	if err := os.Rename(downloadingPath, finalPath); err != nil {
		os.Remove(downloadingPath)
		return "", fmt.Errorf("落位失败: %w", err)
	}
	if onProgress != nil {
		onProgress(total, total)
	}
	log.Printf("[firmware] 固件下载完成: %s", finalPath)
	return finalPath, nil
}
