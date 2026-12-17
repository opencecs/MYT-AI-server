package main

// camera_push_source_reset.go — fkcam 源模式复位（TLV 推流前自愈，无平台依赖）。
//
// fkcam 的 source 模式是持久化的：WHIP 测试残留 WHIP_INGEST（或媒体播放器残留
// video 模式）后，TLV 视频帧被设备端静默丢弃——PC 端零报错、设备端黑屏。
// 已验证复位方式（9086 HTTP 控制口）：
//
//	GET /setSource?url=          （空 url 清源；注意 setSource?url=0 的 "0"
//	                              会被 fkcam 误识别为媒体文件路径，不能用）
//	GET /setSourceMode?value=0   （源模式归零）
//
// 复位失败不阻断推流（仅日志）：9086 不通时设备端或许本就没残留，TCP 推流
// 建连与否交由后续 net.DialTimeout 判定。
//
// 注意：fkcamGet/fkcamSetSource 在 camera_push_whip.go（带 whip build tag，默认
// 构建不编译），本文件不能引用——自持一份最小 HTTP 逻辑。

import (
	"fmt"
	"io"
	"net/http"
	"time"
)

// resetTcpPushSource: TLV 推流前复位 fkcam 源模式，自愈 WHIP/媒体播放器残留
// （setSource 持久化，残留非 TCP_PUSH 模式时 TLV 帧被静默丢弃、设备端黑屏）。
// port = cp.whipPort（语义：fkcam HTTP 控制口端口——macvlan=容器IP:9086 直连、
// bridge=9086 的宿主映射端口、0=未知则调用方跳过）。
func resetTcpPushSource(deviceIP string, port int) {
	base := fmt.Sprintf("http://%s:%d", deviceIP, port)
	client := &http.Client{Timeout: 5 * time.Second}
	for _, path := range []string{"/setSource?url=", "/setSourceMode?value=0"} {
		resp, err := client.Get(base + path)
		if err != nil {
			logf("[enc] source reset failed (non-fatal): %s: %v", path, err)
			return
		}
		body, _ := io.ReadAll(io.LimitReader(resp.Body, 1024))
		resp.Body.Close()
		logf("[enc] source reset %s -> HTTP %d body=%q", path, resp.StatusCode, body)
	}
	// 保守 200ms：fkcam 侧 setSourceMode 语义上 HTTP 返回即生效，但源切换涉及
	// 相机管线重建，留一小段缓冲再让调用方 dial TCP，防模式未落稳帧被丢。
	time.Sleep(200 * time.Millisecond)
}
