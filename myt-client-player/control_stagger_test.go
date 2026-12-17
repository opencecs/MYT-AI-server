package main

import (
	"encoding/binary"
	"net"
	"sync"
	"testing"
	"time"
)

type recordedSend struct {
	addr string
	at   time.Time
	data []byte
}

func TestSlaveFanoutStaggerAndPerTargetFIFO(t *testing.T) {
	var mu sync.Mutex
	var got []recordedSend

	f := newSlaveFanout(func(data []byte, addr net.Addr) error {
		cp := append([]byte(nil), data...)
		mu.Lock()
		got = append(got, recordedSend{addr: addr.String(), at: time.Now(), data: cp})
		mu.Unlock()
		return nil
	})
	f.step = 20 * time.Millisecond
	f.maxSpread = 200 * time.Millisecond
	defer f.Close()

	addrs := []net.Addr{
		&net.UDPAddr{IP: net.IPv4(10, 0, 0, 1), Port: 30104},
		&net.UDPAddr{IP: net.IPv4(10, 0, 0, 1), Port: 30204},
		&net.UDPAddr{IP: net.IPv4(10, 0, 0, 1), Port: 30304},
	}
	f.SetTargets(addrs)

	t0 := time.Now()
	down := BuildMouseKey(true, MouseLeft, 100, 200, 720, 1280)
	move := BuildMouseMotion(1, 0, 110, 220, 0, 0, 720, 1280)
	up := BuildMouseKey(false, MouseLeft, 120, 240, 720, 1280)

	f.Enqueue(down[:20])
	time.Sleep(10 * time.Millisecond)
	f.Enqueue(move[:20])
	time.Sleep(10 * time.Millisecond)
	f.Enqueue(up[:20])

	// 等待全部 3 台 × 3 条 = 9 条送达
	deadline := time.Now().Add(500 * time.Millisecond)
	for time.Now().Before(deadline) {
		mu.Lock()
		n := len(got)
		mu.Unlock()
		if n >= 9 {
			break
		}
		time.Sleep(5 * time.Millisecond)
	}

	mu.Lock()
	defer mu.Unlock()
	if len(got) != 9 {
		t.Fatalf("期望收到 9 条错峰事件，实际 %d 条", len(got))
	}

	byAddr := map[string][]recordedSend{}
	for _, r := range got {
		byAddr[r.addr] = append(byAddr[r.addr], r)
	}

	var downTimes [3]time.Time
	for i, a := range addrs {
		seq := byAddr[a.String()]
		if len(seq) != 3 {
			t.Fatalf("目标 %s 期望 3 条事件，实际 %d 条", a.String(), len(seq))
		}
		// 严格 FIFO: Down -> Move -> Up
		if seq[0].data[2] != MsgMouseKey || seq[0].data[4] != 1 {
			t.Fatalf("目标 %s 第 1 条应为 MouseDown", a.String())
		}
		if seq[1].data[2] != MsgMouseMotion {
			t.Fatalf("目标 %s 第 2 条应为 MouseMotion", a.String())
		}
		if seq[2].data[2] != MsgMouseKey || seq[2].data[4] != 0 {
			t.Fatalf("目标 %s 第 3 条应为 MouseUp", a.String())
		}
		downTimes[i] = seq[0].at
		if d := seq[0].at.Sub(t0); d < time.Duration(i+1)*15*time.Millisecond {
			t.Fatalf("目标 %s 错峰不足: delay=%v", a.String(), d)
		}
	}
	// 后一台的 Down 必须晚于前一台的 Down
	if !downTimes[1].After(downTimes[0]) || !downTimes[2].After(downTimes[1]) {
		t.Fatalf("错峰递增顺序异常: %v", downTimes)
	}
}

func TestSlaveFanoutCalcStepBounded(t *testing.T) {
	f := newSlaveFanout(func([]byte, net.Addr) error { return nil })
	if s := f.calcStep(11); s != 18*time.Millisecond {
		t.Fatalf("11 台被控期望步长 18ms，实际 %v", s)
	}
	if s := f.calcStep(50); s > 5*time.Millisecond || s < slaveStaggerMinStep {
		t.Fatalf("50 台被控应按 maxSpread 压缩步长，实际 %v", s)
	}
}

func TestSlaveFanoutEvictProtectsDiscreteEvents(t *testing.T) {
	f := newSlaveFanout(func([]byte, net.Addr) error { return nil })
	f.targets = []staggerTarget{{addr: &net.UDPAddr{IP: net.IPv4(10, 0, 0, 1), Port: 30104}, delay: time.Hour}}

	// 交替塞满队列
	for len(f.events) < slaveEventQueueCap {
		if len(f.events)%2 == 0 {
			f.events = append(f.events, staggerEvent{data: append([]byte(nil), BuildMouseMotion(1, 0, 1, 2, 0, 0, 720, 1280)[:20]...), enqueuedAt: time.Now()})
		} else {
			f.events = append(f.events, staggerEvent{data: append([]byte(nil), BuildKeyCmd(CmdAndroidKey, KeyHome)[:12]...), enqueuedAt: time.Now()})
		}
	}
	// 入队关键 MouseUp(x=99)，必须保留在队尾且队列长度不超上限
	up := BuildMouseKey(false, MouseLeft, 99, 88, 720, 1280)
	f.Enqueue(up[:20])

	if len(f.events) != slaveEventQueueCap {
		t.Fatalf("队列长度异常: %d", len(f.events))
	}
	last := f.events[len(f.events)-1].data
	if last[2] != MsgMouseKey || last[4] != 0 || binary.BigEndian.Uint16(last[8:]) != 99 {
		t.Fatalf("关键 MouseUp 未保留在队尾: type=%d pressed=%d x=%d", last[2], last[4], binary.BigEndian.Uint16(last[8:]))
	}
}
