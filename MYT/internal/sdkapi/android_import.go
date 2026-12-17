package sdkapi

import (
	"archive/tar"
	"compress/gzip"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

// progressReader 包装 io.Reader，在流式读取/上传过程中按节流间隔回报已读字节数。
type progressReader struct {
	r        io.Reader
	total    int64
	read     int64
	interval time.Duration
	lastEmit time.Time
	onRead   func(read, total int64)
}

func newProgressReader(r io.Reader, total int64, onRead func(read, total int64)) *progressReader {
	return &progressReader{
		r:        r,
		total:    total,
		interval: 180 * time.Millisecond,
		onRead:   onRead,
	}
}

func (p *progressReader) Read(buf []byte) (int, error) {
	n, err := p.r.Read(buf)
	if n > 0 {
		p.read += int64(n)
		if p.onRead != nil {
			now := time.Now()
			if p.lastEmit.IsZero() || now.Sub(p.lastEmit) >= p.interval || (p.total > 0 && p.read >= p.total) {
				p.lastEmit = now
				p.onRead(p.read, p.total)
			}
		}
	}
	if errors.Is(err, io.EOF) && p.onRead != nil && p.total > 0 && p.read >= p.total {
		p.onRead(p.read, p.total)
	}
	return n, err
}

// importStageDefaultProgress 为未携带具体数字 progress 的设备 SSE 阶段提供合理进度基线。
func importStageDefaultProgress(stage string) int {
	switch strings.ToLower(strings.TrimSpace(stage)) {
	case "prepare":
		return 5
	case "verify":
		return 10
	case "extract":
		return 25
	case "restore", "gunzip", "e2fsck", "resize2fs":
		return 55
	case "pull_image":
		return 75
	case "start":
		return 92
	case "complete":
		return 100
	default:
		return 0
	}
}

// importStageLabel 将设备端英文 stage 映射为可读中文描述（ev.Msg 为空时兜底）。
func importStageLabel(stage string) string {
	switch strings.ToLower(strings.TrimSpace(stage)) {
	case "prepare":
		return "准备导入备份"
	case "verify_local":
		return "校验本地备份包"
	case "upload":
		return "正在上传备份包"
	case "verify":
		return "校验备份包"
	case "extract":
		return "正在解压备份"
	case "restore", "gunzip", "e2fsck", "resize2fs":
		return "正在还原云机数据"
	case "pull_image":
		return "拉取云机镜像"
	case "start":
		return "正在启动云机"
	case "complete":
		return "导入完成"
	default:
		return stage
	}
}

// ImportAndroid 从设备本地备份包导入安卓云机（/android/importLocal）
// backupName /backup 列表里的备份压缩包文件名
// indexNum 目标坑位（0=自动分配）
// newName 导入后云机名称（留空用备份包里的原始名）
// start 导入后是否开机
// keepMac 保持原始MAC地址（跨设备迁移不退登）
//
// 响应双兼容（doPostSSE 自带嗅探分流）：新固件返回 SSE 进度流
// （verify/extract/restore/gunzip/e2fsck/resize2fs/pull_image/start/complete/error），
// 旧固件返回同步 JSON {code,data:{name}}。onEvent 在 SSE 模式下逐事件回调。
func (c *Client) ImportAndroid(backupName string, indexNum int, newName string, start bool, keepMac bool, onEvent SSEEventFn) (string, error) {
	return c.ImportAndroidWithType(backupName, indexNum, newName, start, keepMac, "", onEvent)
}

// ImportAndroidWithType 从设备本地备份包导入安卓云机，支持显式指定容器/模拟器形态：
//   - androidType == "V2"：优先请求 POST /androidV2/importLocal，若设备端未实现（HTTP 404）自动回退 /android/importLocal
//   - androidType == "" / "auto" / "V3"：请求 POST /android/importLocal
func (c *Client) ImportAndroidWithType(backupName string, indexNum int, newName string, start bool, keepMac bool, androidType string, onEvent SSEEventFn) (string, error) {
	payload := map[string]any{"backupName": backupName}
	if indexNum > 0 {
		payload["indexNum"] = indexNum
	}
	if newName != "" {
		payload["name"] = newName
	}
	payload["start"] = start
	payload["keepMac"] = keepMac

	// 导入是长任务（30 分钟超时，避免中途断开取消设备端 ctx）
	// 单调进度包装 + 老固件/缓冲响应心跳兜底：
	// - 请求启动立即上报 5%（消除一直停在 0% 无反馈）
	// - 设备实时推送 SSE 时直接消费真实进度，未带数字时按 stage 映射基线
	// - 若设备为老固件（同步 JSON）或代理缓冲 SSE，超过 2s 未收到真实事件则温和渐近推进至 88%，
	//   收到任意真实 SSE 事件即自动让位
	var emitMu sync.Mutex
	maxPct := 0
	var gotRealSSE atomic.Bool
	safeEmit := func(ev SSEResult, real bool) {
		if onEvent == nil {
			return
		}
		emitMu.Lock()
		defer emitMu.Unlock()
		if real {
			gotRealSSE.Store(true)
		} else if gotRealSSE.Load() {
			return
		}
		pct := ev.Progress
		if pct <= 0 {
			pct = importStageDefaultProgress(ev.Stage)
		}
		if pct < maxPct {
			pct = maxPct
		}
		if ev.Stage != "complete" && pct > 99 {
			pct = 99
		}
		maxPct = pct
		ev.Progress = pct
		if ev.Msg == "" {
			ev.Msg = importStageLabel(ev.Stage)
		}
		onEvent(ev)
	}

	safeEmit(SSEResult{Stage: "prepare", Progress: 5, Msg: "设备端准备导入备份"}, false)

	stopFallback := make(chan struct{})
	fallbackDone := make(chan struct{})
	go func() {
		defer close(fallbackDone)
		ticker := time.NewTicker(2 * time.Second)
		defer ticker.Stop()
		steps := []struct {
			pct   int
			stage string
			msg   string
		}{
			{12, "verify", "设备端正在校验备份包"},
			{24, "extract", "设备端正在解压备份"},
			{38, "restore", "设备端正在还原云机数据"},
			{52, "restore", "设备端正在还原云机数据"},
			{64, "restore", "设备端正在还原云机数据"},
			{74, "restore", "设备端正在还原云机数据"},
			{82, "restore", "设备端正在还原云机数据"},
			{88, "start", "设备端正在收尾并准备开机"},
		}
		idx := 0
		for {
			select {
			case <-stopFallback:
				return
			case <-c.requestContext().Done():
				return
			case <-ticker.C:
				if gotRealSSE.Load() || idx >= len(steps) {
					return
				}
				st := steps[idx]
				idx++
				safeEmit(SSEResult{Stage: st.stage, Progress: st.pct, Msg: st.msg}, false)
			}
		}
	}()

	onRealEvent := func(ev SSEResult) {
		safeEmit(ev, true)
	}

	wantV2 := strings.ToUpper(strings.TrimSpace(androidType)) == "V2"
	var lastBody []byte
	var err error
	if wantV2 {
		lastBody, err = c.doPostSSE("/androidV2/importLocal", payload, typedStageAdapter(onRealEvent), 30*time.Minute)
		if err != nil && strings.Contains(err.Error(), "HTTP 404") {
			log.Printf("[ImportAndroid] 设备不支持 /androidV2/importLocal，回退 /android/importLocal")
			lastBody, err = c.doPostSSE("/android/importLocal", payload, typedStageAdapter(onRealEvent), 30*time.Minute)
		}
	} else {
		lastBody, err = c.doPostSSE("/android/importLocal", payload, typedStageAdapter(onRealEvent), 30*time.Minute)
	}
	close(stopFallback)
	<-fallbackDone
	if err != nil {
		return "", err
	}

	// 新固件：SSE 流（doPostSSE 已逐事件回放，末事件应为 complete/error）
	var lastEv SSEResult
	if json.Unmarshal(lastBody, &lastEv) == nil && lastEv.Stage != "" {
		switch lastEv.Stage {
		case "error":
			return "", fmt.Errorf("设备端操作失败: %s", lastEv.Msg)
		case "complete":
			log.Printf("[ImportAndroid] SSE 完成: backup=%s name=%q", backupName, lastEv.Name)
			if lastEv.Name != "" {
				return lastEv.Name, nil
			}
			return backupName, nil
		default:
			return "", fmt.Errorf("导入未完成（最后阶段: %s）", lastEv.Stage)
		}
	}

	// 旧固件：同步 JSON {code, data:{name}}
	log.Printf("[ImportAndroid] JSON 响应: %s", truncateStr(string(lastBody), 500))
	apiResp, err := parseAPIResponse(lastBody)
	if err != nil {
		return "", err
	}
	var result struct {
		Name string `json:"name"`
	}
	if err := json.Unmarshal(apiResp.Data, &result); err != nil {
		return "", err
	}
	return result.Name, nil
}

// ImportAndroidFromFile 从本地备份文件导入安卓云机（V2: POST /androidV2/import；
// V1: POST /android/import）。流式上传（application/octet-stream，绕开 multipart）+
// 设备端 SSE 进度流。
//
//	filename: 备份包文件名（不能含 /，取 filePath 的 basename）
//	indexNum: 目标坑位（0=自动分配）
//	name: 导入后名称（newName 非空用 newName，否则 machineName）
//	start/keepMac/keepPorts: 开机/保持 MAC/保持端口
//
// onEvent 接收设备端 SSE 事件：
//
//	upload（每秒一条，P%+current/total/speed）→ verify(3) → extract(5) →
//	restore(10，子事件 gunzip/e2fsck/resize2fs/pull_image) → start(95) → complete(100，含 name)
//	任意阶段失败：error（含 msg）。
//
// 长任务：30 分钟超时（上传+还原可达分钟级，避免中途断开取消设备端 ctx）。
// inspectBackupArchive 单趟流式扫描备份包：
//  1. 对 .gz 文件顺带完成完整 gzip 校验（替代单独 VerifyGzipFile，零额外 IO）；
//  2. 读取包内 myt.json 的 config.Labels["v"]，与设备端 GET /android 口径完全一致：
//     v=="3" 为 V3 模拟器（走 /android/import），其余为 V2 容器（走 /androidV2/import）。
//
// detected=false 表示包内未找到可解析的 myt.json（回退调用方 MarkV2Image 标记）。
func inspectBackupArchive(filePath string) (isV2 bool, detected bool, verifyErr error) {
	return inspectBackupArchiveWithProgress(filePath, nil)
}

func inspectBackupArchiveWithProgress(filePath string, onRead func(read, total int64)) (isV2 bool, detected bool, verifyErr error) {
	f, err := os.Open(filePath)
	if err != nil {
		return false, false, fmt.Errorf("打开文件失败: %w", err)
	}
	defer f.Close()

	var totalSize int64
	if fi, statErr := f.Stat(); statErr == nil {
		totalSize = fi.Size()
	}

	isGzip := strings.HasSuffix(strings.ToLower(filePath), ".gz")
	var baseReader io.Reader = f
	if onRead != nil && totalSize > 0 {
		baseReader = newProgressReader(f, totalSize, onRead)
	}
	var r io.Reader = baseReader
	var gr *gzip.Reader
	if isGzip {
		gr, err = gzip.NewReader(baseReader)
		if err != nil {
			return false, false, fmt.Errorf("gzip 头解析失败: %w", err)
		}
		r = gr
	}

	tr := tar.NewReader(r)
	for {
		hdr, tErr := tr.Next()
		if errors.Is(tErr, io.EOF) {
			break
		}
		if tErr != nil {
			// 非 tar 格式或提前损坏：.gz 仍走完剩余流触发 gzip CRC/EOF 校验
			break
		}
		if filepath.Base(hdr.Name) == "myt.json" && hdr.Size > 0 {
			data, rErr := io.ReadAll(io.LimitReader(tr, 1<<20))
			if rErr == nil {
				var meta struct {
					Config *struct {
						Labels map[string]string `json:"Labels"`
					} `json:"config"`
				}
				if json.Unmarshal(data, &meta) == nil && meta.Config != nil {
					detected = true
					isV2 = meta.Config.Labels["v"] != "3"
				}
			}
			if !isGzip {
				return isV2, detected, nil
			}
			break
		}
	}

	if gr != nil {
		if _, err := io.Copy(io.Discard, gr); err != nil {
			_ = gr.Close()
			return false, false, fmt.Errorf("gzip 校验失败: %w", err)
		}
		if err := gr.Close(); err != nil {
			return false, false, fmt.Errorf("gzip 校验失败: %w", err)
		}
	}
	return isV2, detected, nil
}

// InspectBackupArchiveType 快速探测本地备份包类型（不校验整包 gzip CRC，读到 myt.json 即返回）：
//   - "V3"：模拟器（config.Labels["v"] == "3"，走 /android/import）
//   - "V2"：容器（其余 myt.json 值，走 /androidV2/import）
//   - ""：包内未找到可解析的 myt.json（需用户手动选择或走默认回退）
func InspectBackupArchiveType(filePath string) string {
	f, err := os.Open(filePath)
	if err != nil {
		return ""
	}
	defer f.Close()

	var r io.Reader = f
	if strings.HasSuffix(strings.ToLower(filePath), ".gz") {
		gr, err := gzip.NewReader(f)
		if err != nil {
			return ""
		}
		defer gr.Close()
		r = gr
	}

	tr := tar.NewReader(r)
	for {
		hdr, tErr := tr.Next()
		if tErr != nil {
			return ""
		}
		if filepath.Base(hdr.Name) == "myt.json" && hdr.Size > 0 {
			data, rErr := io.ReadAll(io.LimitReader(tr, 1<<20))
			if rErr != nil {
				return ""
			}
			var meta struct {
				Config *struct {
					Labels map[string]string `json:"Labels"`
				} `json:"config"`
			}
			if json.Unmarshal(data, &meta) == nil && meta.Config != nil {
				if meta.Config.Labels["v"] == "3" {
					return "V3"
				}
				return "V2"
			}
			return ""
		}
	}
}

func (c *Client) ImportAndroidFromFile(filePath, machineName, newName string, indexNum int, start, keepMac, keepPorts bool, onEvent SSEEventFn) (string, error) {
	return c.ImportAndroidFromFileWithType(filePath, machineName, newName, indexNum, start, keepMac, keepPorts, "", onEvent)
}

// ImportAndroidFromFileWithType 从本地备份文件导入安卓云机，支持显式指定导入类型：
//   - androidType == "V2"：强制走 POST /androidV2/import（容器）
//   - androidType == "V3"：强制走 POST /android/import（模拟器）
//   - androidType == "" / "auto"：按备份包内 myt.json 自动识别，未识别时回退 c.isV2Image
func (c *Client) ImportAndroidFromFileWithType(filePath, machineName, newName string, indexNum int, start, keepMac, keepPorts bool, androidType string, onEvent SSEEventFn) (string, error) {
	log.Printf("[sdkapi] ImportAndroidFromFile: file=%s, name=%s, indexNum=%d, type=%q", filePath, machineName, indexNum, androidType)

	// 全程单调进度协调器：
	//   阶段 1 (0% -> 10%)：本地校验备份包（按压缩文件读取字节实时推进）
	//   阶段 2 (10% -> 70%)：HTTP 流式上传（按实际已发送字节实时推进并附带 Current/Total 供前端算速率）
	//   阶段 3 (70% -> 99%)：设备端解压还原/开机（设备 SSE 映射至 70~99%；无流式 SSE 时平滑渐近兜底）
	var emitMu sync.Mutex
	maxPct := 0
	var gotDeviceRestoreSSE atomic.Bool
	emitProgress := func(ev SSEResult, isDeviceSSE bool) {
		if onEvent == nil {
			return
		}
		emitMu.Lock()
		defer emitMu.Unlock()
		if isDeviceSSE {
			gotDeviceRestoreSSE.Store(true)
		}
		if ev.Progress < maxPct {
			ev.Progress = maxPct
		}
		if ev.Stage != "complete" && ev.Progress > 99 {
			ev.Progress = 99
		}
		maxPct = ev.Progress
		if ev.Msg == "" {
			ev.Msg = importStageLabel(ev.Stage)
		}
		onEvent(ev)
	}

	emitProgress(SSEResult{Stage: "verify_local", Progress: 1, Msg: "校验本地备份包"}, false)

	// 上传前单趟流式完成：本地 gzip 完整性校验 + 读取包内 myt.json 权威判定 V2/V1。
	// 不再依赖目标设备容器缓存（导入新设备时目标设备缓存里本就没有该云机）。
	archiveIsV2, detected, verifyErr := inspectBackupArchiveWithProgress(filePath, func(read, total int64) {
		if total <= 0 {
			return
		}
		pct := 1 + int(read*9/total)
		if pct > 10 {
			pct = 10
		}
		emitProgress(SSEResult{Stage: "verify_local", Progress: pct, Msg: "校验本地备份包"}, false)
	})
	if verifyErr != nil && strings.HasSuffix(strings.ToLower(filePath), ".gz") {
		return "", fmt.Errorf("本地文件损坏，请重新导出: %w", verifyErr)
	}
	var useV2 bool
	switch strings.ToUpper(strings.TrimSpace(androidType)) {
	case "V2":
		useV2 = true
	case "V3", "V1":
		useV2 = false
	default:
		useV2 = c.isV2Image
		if detected {
			useV2 = archiveIsV2
		}
	}

	f, err := os.Open(filePath)
	if err != nil {
		return "", fmt.Errorf("打开备份文件失败: %w", err)
	}
	defer f.Close()

	fi, err := f.Stat()
	if err != nil {
		return "", fmt.Errorf("获取文件信息失败: %w", err)
	}
	fileSize := fi.Size()

	emitProgress(SSEResult{Stage: "upload", Current: 0, Total: fileSize, Progress: 10, Msg: "正在上传备份包"}, false)

	// 上传结束后若设备在返回响应头前先完成解压还原，启动温和兜底心跳（72% -> 95%）
	var uploadFinished atomic.Bool
	var hbMu sync.Mutex
	hbStopped := false
	hbStarted := false
	stopPostUpload := make(chan struct{})
	postUploadDone := make(chan struct{})
	startPostUploadHeartbeat := func() {
		hbMu.Lock()
		if hbStopped || hbStarted {
			hbMu.Unlock()
			return
		}
		hbStarted = true
		hbMu.Unlock()
		go func() {
			defer close(postUploadDone)
			ticker := time.NewTicker(2 * time.Second)
			defer ticker.Stop()
			steps := []struct {
				pct   int
				stage string
				msg   string
			}{
				{74, "extract", "上传完成，设备端正在解压备份"},
				{80, "restore", "设备端正在还原云机数据"},
				{86, "restore", "设备端正在还原云机数据"},
				{91, "restore", "设备端正在还原云机数据"},
				{95, "start", "设备端正在收尾并准备开机"},
			}
			idx := 0
			for {
				select {
				case <-stopPostUpload:
					return
				case <-c.requestContext().Done():
					return
				case <-ticker.C:
					if gotDeviceRestoreSSE.Load() || idx >= len(steps) {
						return
					}
					st := steps[idx]
					idx++
					emitProgress(SSEResult{Stage: st.stage, Progress: st.pct, Msg: st.msg}, false)
				}
			}
		}()
	}
	stopHeartbeat := func() {
		hbMu.Lock()
		if hbStopped {
			hbMu.Unlock()
			return
		}
		hbStopped = true
		started := hbStarted
		close(stopPostUpload)
		hbMu.Unlock()
		if started {
			<-postUploadDone
		}
	}

	bodyReader := newProgressReader(f, fileSize, func(uploaded, total int64) {
		if total <= 0 {
			return
		}
		pct := 10 + int(uploaded*60/total)
		if pct > 70 {
			pct = 70
		}
		emitProgress(SSEResult{
			Stage:    "upload",
			Current:  uploaded,
			Total:    total,
			Progress: pct,
			Msg:      "正在上传备份包",
		}, false)
		if uploaded >= total && uploadFinished.CompareAndSwap(false, true) {
			emitProgress(SSEResult{
				Stage:    "extract",
				Current:  total,
				Total:    total,
				Progress: 70,
				Msg:      "上传完成，设备端正在解压还原",
			}, false)
			startPostUploadHeartbeat()
		}
	})

	query := url.Values{}
	query.Set("filename", filepath.Base(filePath))
	query.Set("indexNum", fmt.Sprintf("%d", indexNum)) // 0 = 自动分配坑位
	// 仅在用户显式指定 newName 时传 name；留空时不传，由设备端使用备份包内的原始名称
	if newName != "" {
		query.Set("name", newName)
	}
	query.Set("start", fmt.Sprintf("%v", start))
	query.Set("keepMac", fmt.Sprintf("%v", keepMac))
	query.Set("keepPorts", fmt.Sprintf("%v", keepPorts))

	importPath := "/android/import"
	if useV2 {
		importPath = "/androidV2/import"
	}
	path := importPath + "?" + query.Encode()
	req, err := http.NewRequestWithContext(c.requestContext(), "POST", c.buildURL(path), bodyReader)
	if err != nil {
		stopHeartbeat()
		return "", fmt.Errorf("创建导入请求失败: %w", err)
	}
	req.Header.Set("Content-Type", "application/octet-stream")
	req.ContentLength = fileSize
	c.setAuth(req)

	client := &http.Client{Timeout: 30 * time.Minute, Transport: deviceRoundTripper}
	resp, err := client.Do(req)
	if err != nil {
		stopHeartbeat()
		return "", fmt.Errorf("导入请求失败: %s", friendlyNetError(err))
	}
	defer resp.Body.Close()
	defer stopHeartbeat()

	if resp.StatusCode == http.StatusUnauthorized {
		return "", fmt.Errorf("认证失败，请检查设备密码")
	}
	if resp.StatusCode != http.StatusOK {
		respBody, _ := io.ReadAll(io.LimitReader(resp.Body, 4096))
		return "", fmt.Errorf("导入失败: HTTP %d, %s", resp.StatusCode, string(respBody))
	}

	// 兼容设备返回同步 JSON（老固件不返回 SSE）
	ct := resp.Header.Get("Content-Type")
	if !strings.Contains(ct, "text/event-stream") {
		body, readErr := io.ReadAll(resp.Body)
		if readErr != nil {
			return "", fmt.Errorf("读取导入响应失败: %w", readErr)
		}
		if !isSSEBody(body) {
			apiResp, parseErr := parseAPIResponse(body)
			if parseErr != nil {
				return "", parseErr
			}
			var res struct {
				Name string `json:"name"`
			}
			_ = json.Unmarshal(apiResp.Data, &res)
			if res.Name != "" {
				return res.Name, nil
			}
			return machineName, nil
		}
		// 响应体是 SSE 但未标 Content-Type
		events := parseSSEEvents(body)
		var lastEv SSEResult
		for _, rawEv := range events {
			var ev SSEResult
			if json.Unmarshal(rawEv, &ev) != nil || ev.Stage == "" {
				continue
			}
			lastEv = ev
			if ev.Stage == "error" {
				return "", fmt.Errorf("设备端操作失败: %s", ev.Msg)
			}
			if ev.Stage != "upload" {
				devPct := ev.Progress
				if devPct <= 0 {
					devPct = importStageDefaultProgress(ev.Stage)
				}
				mapped := 70 + devPct*29/100
				if ev.Stage == "complete" {
					mapped = 99
				}
				emitProgress(SSEResult{Stage: ev.Stage, Progress: mapped, Msg: ev.Msg}, true)
			}
			if ev.Stage == "complete" {
				if ev.Name != "" {
					return ev.Name, nil
				}
				return machineName, nil
			}
		}
		return "", fmt.Errorf("导入未完成（最后阶段: %s）", lastEv.Stage)
	}

	result, err := readSSEResponse(resp, func(ev SSEResult) {
		// 本地流式上传已完成 10% -> 70%；设备端回放的 upload 事件不倒退进度，
		// 后续还原/解压/启动阶段平滑映射到 70% -> 99%
		if ev.Stage == "upload" {
			return
		}
		devPct := ev.Progress
		if devPct <= 0 {
			devPct = importStageDefaultProgress(ev.Stage)
		}
		mapped := 70 + devPct*29/100
		if ev.Stage == "complete" {
			mapped = 99
		}
		emitProgress(SSEResult{
			Stage:    ev.Stage,
			Progress: mapped,
			Msg:      ev.Msg,
		}, true)
	})
	if err != nil {
		return "", err
	}
	log.Printf("[sdkapi] ImportAndroidFromFile 完成: name=%q", result.Name)
	if result.Name != "" {
		return result.Name, nil
	}
	return machineName, nil
}
