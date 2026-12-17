package v4hostsvc

// 任务队列路径的 ROM 逐文件拉取编排（romFilePull 任务执行体）。
//
// 编排：触发设备 POST /image/pull（PullRomImageCtx）→ 1.5s 轮询
// GET /image/status/{task_id}（RomImageStatusCtx）→ per-file 终态。
// 取代原前端 useRomPullProgress 的组件级轮询：队列化后轮询在后端跑，
// 进度经 deviceProgress + Details.files 回流（task:updated 事件），切模式/
// 切 tab/切页面不再断链。
//
// 取消语义：设备端 POST /image/pull 无取消接口 → 任务取消 = 停止跟踪（当前
// 文件轮询中断、后续文件不再触发），设备端可能继续把在途文件下完（与 romZipPull
// 的「取消掐断在途」不同——设备侧下载不可中断，只能停止跟踪）。ctx 取消同时
// 中断在途的触发/轮询 HTTP 请求。

import (
	"context"
	"fmt"
	"log"
	"time"

	"github.com/moyunteng/myt/internal/v4host"
)

const (
	// romFilePullPollInterval 设备端下载进度轮询间隔（与原前端 1.5s 一致）
	romFilePullPollInterval = 1500 * time.Millisecond
	// romFilePullPollTimeout 单文件轮询兜底：30 分钟无终态视为异常（镜像文件
	// 正常几分钟到几十分钟，慢速链路给足余量）
	romFilePullPollTimeout = 30 * time.Minute
)

// romFileStatus 单文件明细（Details.files 数组项，flattenTask 平铺随
// task:updated 回流；进度行/文案展示由前端派生）。
type romFileStatus struct {
	Filename string `json:"filename"`
	// Status pending=排队 / running=下载中 / completed=完成 / failed=失败 /
	// skipped=取消或前序失败后跳过
	Status string `json:"status"`
	// Downloaded/Total 设备端已下载/总字节（running 态展示进度条）
	Downloaded int64  `json:"downloaded"`
	Total      int64  `json:"total"`
	Error      string `json:"error,omitempty"`
}

// RomFilePullForTask 逐文件拉取编排：按 files 顺序逐个触发设备下载并轮询到终态。
// onProgress 进度回调（phase: pull，pct = 当前文件 0-100），per-file 明细经
// onFileStatus 上抛（调用方写 Details.files 回流前端）。
//
// 文件级失败不中断批次：某文件 failed 后继续下一个（与原前端逐文件语义一致），
// 最终返回失败文件数。ctx 取消 → 剩余文件标 skipped 并立即返回。
func (s *V4ServiceWrapper) RomFilePullForTask(ctx context.Context, host, variant string, files []RomFilePullFile, onProgress func(phase string, pct int, sentBytes, totalBytes int64, filename string), onFileStatus func(files []romFileStatus)) error {
	if s.configManager.GetDeployMode() != "v4" {
		return requireV4Mode("ROM 逐文件下载")
	}
	if variant == "" {
		return fmt.Errorf("变体名为空")
	}
	ip, err := s.resolveRomHost(host)
	if err != nil {
		return err
	}

	statuses := make([]romFileStatus, len(files))
	for i, f := range files {
		statuses[i] = romFileStatus{Filename: f.Filename, Status: "pending"}
	}
	emit := func() {
		if onFileStatus != nil {
			onFileStatus(statuses)
		}
	}
	emit()

	failed := 0
	for i, f := range files {
		if ctx.Err() != nil {
			markSkipped(statuses[i:], "已取消")
			emit()
			return ctx.Err()
		}
		st := &statuses[i]
		st.Status = "running"
		st.Error = ""
		emit()
		ok := s.pullOneFile(ctx, ip, variant, f, st, onProgress)
		emit()
		if !ok {
			failed++
		}
	}
	if failed > 0 {
		return fmt.Errorf("%d/%d 个文件下载失败", failed, len(files))
	}
	return nil
}

// pullOneFile 触发单文件下载并轮询到终态；返回是否成功。取消/超时/失败写 st.Error。
func (s *V4ServiceWrapper) pullOneFile(ctx context.Context, ip, variant string, f RomFilePullFile, st *romFileStatus, onProgress func(phase string, pct int, sentBytes, totalBytes int64, filename string)) bool {
	// 触发设备端下载（POST /image/pull 立即返回 task_id）
	triggerCtx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	res, err := NewInstanceClient(ip).PullImage(triggerCtx, v4host.PullRequest{
		Variant: variant, URL: f.URL, Filename: f.Filename,
	})
	if err != nil {
		if ctx.Err() != nil {
			st.Status = "skipped"
			st.Error = "已取消"
			return false
		}
		st.Status = "failed"
		st.Error = fmt.Sprintf("触发下载失败: %v", err)
		return false
	}
	log.Printf("[v4:rom] 主机 %s 已触发下载: variant=%s file=%s task=%s", ip, variant, f.Filename, res.TaskID)

	// 轮询设备端进度到终态（取消/超时/查询失败与原前端 useRomPullProgress 同策略）
	startedAt := time.Now()
	queryFailures := 0
	ticker := time.NewTicker(romFilePullPollInterval)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			st.Status = "skipped"
			st.Error = "已取消（设备端可能仍在下载）"
			return false
		case <-ticker.C:
		}
		pollCtx, pollCancel := context.WithTimeout(ctx, 20*time.Second)
		status, err := NewInstanceClient(ip).ImageStatus(pollCtx, res.TaskID)
		pollCancel()
		if err != nil {
			if ctx.Err() != nil {
				st.Status = "skipped"
				st.Error = "已取消（设备端可能仍在下载）"
				return false
			}
			// 查询失败不立即终止：网络抖动下一轮重试；连续失败达上限判 failed
			queryFailures++
			if queryFailures >= 10 {
				st.Status = "failed"
				st.Error = "状态查询连续失败，请检查主机连接"
				return false
			}
			continue
		}
		queryFailures = 0
		st.Downloaded = status.Downloaded
		st.Total = status.Total
		if onProgress != nil {
			pct := 100
			if status.Total > 0 && status.Downloaded < status.Total {
				pct = int(float64(status.Downloaded) / float64(status.Total) * 100)
			}
			onProgress("pull", pct, status.Downloaded, status.Total, f.Filename)
		}
		switch status.Status {
		case "completed":
			st.Status = "completed"
			log.Printf("[v4:rom] 主机 %s 文件下载完成: variant=%s file=%s size=%d 耗时=%v",
				ip, variant, f.Filename, status.Downloaded, time.Since(startedAt).Round(time.Second))
			return true
		case "failed":
			st.Status = "failed"
			st.Error = status.Error
			return false
		case "pending", "running":
			if time.Since(startedAt) >= romFilePullPollTimeout {
				st.Status = "failed"
				st.Error = "下载超时（超过 30 分钟未完成），请检查网络后重试"
				return false
			}
		default:
			// 契约外状态：无法推进也不该挂起，判 failed（与原前端同策略）
			st.Status = "failed"
			st.Error = fmt.Sprintf("未知任务状态：%s", status.Status)
			return false
		}
	}
}

// markSkipped 剩余文件标 skipped（取消时剩余文件不再触发）。
func markSkipped(statuses []romFileStatus, reason string) {
	for i := range statuses {
		if statuses[i].Status == "pending" {
			statuses[i].Status = "skipped"
			statuses[i].Error = reason
		}
	}
}

// RomFilePullFile 逐文件拉取的单文件参数（服务端契约：filename 必须是三件套之一）。
type RomFilePullFile struct {
	Filename string
	URL      string
}
