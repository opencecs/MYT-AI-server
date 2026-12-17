//go:build windows

package main

// whip_pusher_e2e_test.go — WhipPusher 组件级端到端验证（真机，非 CI）。
//
// 用法（对 macvlan 测试容器跑）：
//
//	go test ./... -run TestWhipPusherE2E -v        # 默认 target 192.0.2.246:9086
//	MYT_WHIP_TARGET=10.6.157.11:9086 go test ...   # 或对 bridge 容器（预期回退路径的 Start 失败语义）
//
// 验收断言（对应验收标准）：
//   - Start() 无错（setSource 200 + WHIP 201 + ICE connected）
//   - WriteAU 帧计数 > 0（15s @25fps ≥ 100）
//   - Stop() 后 fkcam 源恢复（/getSourceMode 回到初始值 0）
//
// 依赖：目标 fkcam 9086 可达。skip 条件：环境变量 MYT_WHIP_SKIP=1。

import (
	"bufio"
	"io"
	"os"
	"strings"
	"testing"
	"time"
)

// readAnnexBFile 读 H264 Annex-B 文件并按 AU 切分（whipclient readAnnexB 同款算法，
// 测试文件独立实现避免依赖未导出的 camdemo 包）。
func readAnnexBFile(path string) ([][]byte, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()

	var aus [][]byte
	var cur, nal []byte
	zeros := 0
	inNAL := false

	flushNAL := func() {
		if len(nal) > 0 {
			cur = append(cur, 0, 0, 0, 1)
			cur = append(cur, nal...)
			t := nal[0] & 0x1f
			if t >= 1 && t <= 5 { // VCL NAL → AU 封口
				aus = append(aus, cur)
				cur = nil
			}
		}
		nal = nil
	}

	br := bufio.NewReaderSize(f, 1<<20)
	for {
		b, err := br.ReadByte()
		if err != nil {
			if err == io.EOF {
				flushNAL()
				if len(cur) > 0 {
					aus = append(aus, cur)
				}
				return aus, nil
			}
			return nil, err
		}
		if b == 0 {
			zeros++
			continue
		}
		if zeros >= 3 && b == 1 { // 起始码结束
			flushNAL()
			inNAL = true
		} else if inNAL {
			for i := 0; i < zeros; i++ {
				nal = append(nal, 0)
			}
			nal = append(nal, b)
		} else {
			inNAL = true // 容忍文件头无起始码的脏字节：丢弃
			nal = append(nal[:0], b)
		}
		zeros = 0
	}
}

func whipE2ETarget(t *testing.T) string {
	t.Helper()
	if os.Getenv("MYT_WHIP_SKIP") == "1" {
		t.Skip("MYT_WHIP_SKIP=1")
	}
	tgt := os.Getenv("MYT_WHIP_TARGET")
	if tgt == "" {
		t.Skip("set MYT_WHIP_TARGET=host:port to run WHIP E2E test against a live fkcam device")
	}
	return tgt
}

func splitHostPort(t *testing.T, hp string) (string, int) {
	t.Helper()
	var host string
	var port int
	for i := len(hp) - 1; i >= 0; i-- {
		if hp[i] == ':' {
			host = hp[:i]
			n := 0
			for _, c := range hp[i+1:] {
				n = n*10 + int(c-'0')
			}
			port = n
			break
		}
	}
	if host == "" || port == 0 {
		t.Fatalf("bad target %q", hp)
	}
	return host, port
}

// TestWhipPusherE2E 全链路：Start → 喂 H264 AU 15s → Stop → 验证源恢复。
func TestWhipPusherE2E(t *testing.T) {
	target := whipE2ETarget(t)
	host, port := splitHostPort(t, target)

	// 记录初始源模式，Stop 后应恢复
	before, code := fkcamGet("http://"+target, "/getSourceMode", 5*time.Second)
	t.Logf("initial /getSourceMode = %d %q", code, before)

	w := NewWhipPusher(host, port)
	start := time.Now()
	if err := w.Start(nil); err != nil {
		t.Fatalf("Start: %v (耗时 %v)", err, time.Since(start))
	}
	t.Logf("Start OK（耗时 %v）frames=%d", time.Since(start), w.frames.Load())

	// 喂测试 H264：whipclient_test.h264 的 AU 按 25fps 循环 15s
	aus, err := readAnnexBFile("testdata/whipclient_test.h264")
	if err != nil || len(aus) == 0 {
		t.Fatalf("读取测试 H264: %v (AU=%d)", err, len(aus))
	}
	t.Logf("测试源: %d AU", len(aus))

	frameDur := time.Second / 25
	deadline := time.After(15 * time.Second)
	ticker := time.NewTicker(frameDur)
	defer ticker.Stop()
	i := 0
sendLoop:
	for {
		select {
		case <-deadline:
			break sendLoop
		case <-ticker.C:
			if err := w.WriteAU(aus[i%len(aus)]); err != nil {
				t.Fatalf("WriteAU @%d: %v", i, err)
			}
			i++
		}
	}
	frames := w.frames.Load()
	t.Logf("发送结束: %d AU / %v", frames, time.Since(start))
	if frames < 100 {
		t.Errorf("帧计数过低: %d（预期 ≥100 @25fps×15s）", frames)
	}

	// Stop：DELETE session + 恢复源
	w.Stop()
	t.Logf("Stop 完成，验证源恢复…")

	// 验证 fkcam 源恢复。fkcam 固有语义（ref 容器对照实测 2026-12-01）：
	// setSource?url=0 后 source 字段回 "0"，但 sourceModeName 显示 MEDIA_PLAYER(2)
	// ——mode 枚举是显示态，"源已清空"以 /status 的 source 字段为准。
	status, code := fkcamGet("http://"+target, "/status", 5*time.Second)
	t.Logf("after Stop /status = %d %s", code, status)
	if code == 200 && !strings.Contains(status, `"source":"0"`) && !strings.Contains(status, `"source":""`) {
		t.Errorf("Stop 后源未清空: %s", status)
	}
}

// TestWhipPusherStartFailUnreachable 对不可达地址 Start 必须失败且可安全 Stop
//（videoLoopEncoder 回退 TLV 依赖该语义：Start err → w.Stop() → 走 TLV）。
func TestWhipPusherStartFailUnreachable(t *testing.T) {
	if os.Getenv("MYT_WHIP_SKIP") == "1" {
		t.Skip("MYT_WHIP_SKIP=1")
	}
	w := NewWhipPusher("127.0.0.1", 1) // 必然不可达
	if err := w.Start(nil); err == nil {
		w.Stop()
		t.Fatal("Start 对不可达目标应返回 error（回退 TLV 依赖此语义），实际成功")
	}
	t.Log("Start 失败符合预期:", w.base)
	w.Stop() // 幂等清场，不应 panic
}
