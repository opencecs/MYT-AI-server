package main

// blow.go — 「自动吹一吹」合成吹气音频源（平台无关）：
// 合成一段高斯白噪声吹气 PCM（s16le 44100Hz mono，0.9s），包络为
// 30ms 起音 → 350ms 线性爬升 → 300ms 平台 → 220ms 衰减，样本包级缓存复用。
// blowPCMSource 以实时速率（88200 B/s）按 2048B 块供数据，替代 ffmpeg stdout
// 字节流进同一 injectAudio 循环（io.Reader 同形）。设备端经 fkcam 虚拟麦克风
// 收到吹气音频——游戏侧读 AudioRecord 判定响度即触发吹气。
// 各平台接入：windows=camera_push_audio.go 哨兵分支；darwin=blow_darwin.go。

import (
	"io"
	"math"
	"math/rand"
	"sync"
	"time"
)

// blowMicSentinel 吹一吹哨兵麦克风名：Start("", __blow__, "") 起纯音频路。
const blowMicSentinel = "__blow__"

// 吹气合成参数（与调研结论一致）
const (
	blowSampleRate  = 44100
	blowDurationMs  = 900                // 总时长 0.9s
	blowAttackMs    = 30                 // 起音
	blowRampMs      = 350                // 线性爬升到峰值
	blowPlateauMs   = 300                // 平台
	blowPeakAmp     = 30000              // 峰值幅度（s16le clip ±30000）
	blowChunkSize   = 2048               // 每块字节数（与 injectAudio 读取块一致）
	blowBytesPerSec = blowSampleRate * 2 // mono s16le = 2B/样本
)

var (
	blowOnce    sync.Once
	blowSamples []byte // 合成好的完整 PCM（0.9s，约 79KB），包级缓存复用
)

// synthesizeBlow 一次性合成吹气 PCM 样本（首次调用时缓存）。
func synthesizeBlow() []byte {
	blowOnce.Do(func() {
		total := blowSampleRate * blowDurationMs / 1000
		pcm := make([]byte, total*2)

		// 高斯白噪声（Box-Muller），固定种子保证复现
		rng := rand.New(rand.NewSource(0x0B10))

		// 包络分段（样本数）；衰减取余下全部时长
		nAttack := blowSampleRate * blowAttackMs / 1000
		nRamp := blowSampleRate * blowRampMs / 1000
		nPlateau := blowSampleRate * blowPlateauMs / 1000
		nDecay := total - nAttack - nRamp - nPlateau

		env := func(i int) float64 {
			switch {
			case i < nAttack: // 快速起音（0 → 0.3 平滑衔接爬升段）
				return 0.3 * float64(i) / float64(nAttack)
			case i < nAttack+nRamp: // 线性爬升（0.3 → 1.0）
				return 0.3 + 0.7*float64(i-nAttack)/float64(nRamp)
			case i < nAttack+nRamp+nPlateau: // 平台
				return 1.0
			default: // 衰减（余弦，比线性更自然）
				t := float64(i-(nAttack+nRamp+nPlateau)) / float64(nDecay)
				return 0.5 * (1 + math.Cos(math.Pi*t))
			}
		}

		for i := 0; i < total; i++ {
			u1 := rng.Float64()
			if u1 < 1e-12 {
				u1 = 1e-12
			}
			u2 := rng.Float64()
			// Box-Muller 高斯白噪声；σ≈0.25 使幅度集中在 ±1 内，乘峰值后 clip 兜底
			z := math.Sqrt(-2*math.Log(u1)) * math.Cos(2*math.Pi*u2)
			s := z * 0.25 * blowPeakAmp * env(i)
			if s > blowPeakAmp {
				s = blowPeakAmp
			} else if s < -blowPeakAmp {
				s = -blowPeakAmp
			}
			v := int16(s)
			pcm[2*i] = byte(v)
			pcm[2*i+1] = byte(v >> 8)
		}
		blowSamples = pcm
	})
	return blowSamples
}

// blowPCMSource 把合成 PCM 以实时速率按 2048B 块写成 io.Reader（模仿 ffmpeg
// stdout 字节流节奏）。Read 阻塞到下一块到点；数据发完返回 io.EOF（吹气结束）。
type blowPCMSource struct {
	data  []byte
	pos   int
	start time.Time
}

func newBlowPCMSource() *blowPCMSource {
	return &blowPCMSource{data: synthesizeBlow(), start: time.Now()}
}

// Read 按 2048B 块供数据，块间以实时速率 pacing（88200 B/s）。
// 尾块不足 2048B 截断（io.ReadFull 得到 ErrUnexpectedEOF）；发完返回 io.EOF。
func (s *blowPCMSource) Read(p []byte) (int, error) {
	if s.pos >= len(s.data) {
		return 0, io.EOF
	}
	// 实时 pacing：等到本块应交付的时刻（首块立即）
	nBlocks := s.pos / blowChunkSize
	due := s.start.Add(time.Duration(nBlocks) * time.Second * blowChunkSize / blowBytesPerSec)
	if wait := time.Until(due); wait > 0 {
		time.Sleep(wait)
	}
	n := blowChunkSize
	if remain := len(s.data) - s.pos; remain < n {
		n = remain
	}
	if len(p) < n {
		n = len(p)
	}
	copy(p[:n], s.data[s.pos:s.pos+n])
	s.pos += n
	return n, nil
}

// BlowAvailable 吹一吹可用性（合成音频不依赖 ffmpeg，只要 camera TCP 端口在）。
func (cp *CameraPusher) BlowAvailable() bool {
	return cp != nil && cp.tcpPort > 0
}

// clearBlowTarget 吹气会话结束后清空期望态（仅当仍指向吹气目标），
// 否则下次 Start("", __blow__, "") 会被 apply 的 desired 相等幂等短路吞掉。
// 异步执行：调用点在 audioOnlyLoop 收尾路径，apply 内部 waitDone 需等本
// goroutine 的 defer 关闭 h.done，同步调用会自等至超时。
func (cp *CameraPusher) clearBlowTarget() {
	cp.mu.Lock()
	still := cp.desired == (camTarget{mic: blowMicSentinel})
	cp.mu.Unlock()
	if still {
		cp.apply(camTarget{})
	}
}
