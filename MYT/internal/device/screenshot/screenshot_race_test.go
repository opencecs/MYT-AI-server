package screenshot

import (
	"fmt"
	"sync"
	"testing"
)

// TestNewServiceContextNotNil 验证未调用 Start 前 getContext 返回非 nil context，防止 DoRequest nil context panic。
func TestNewServiceContextNotNil(t *testing.T) {
	s := NewService()
	if s.getContext() == nil {
		t.Fatal("expected non-nil context from NewService().getContext()")
	}
}

// TestDeselectDeviceConcurrentWithDispatchPollRun 回归测试：DeselectDevice 采用 copy-on-write 替换 map，
// 并发调用 SetSelectedDevices / DeselectDevice / dispatchPollRun 不得触发 concurrent map read and map write。
func TestDeselectDeviceConcurrentWithDispatchPollRun(t *testing.T) {
	s := NewService()
	ids := make([]string, 16)
	for i := range ids {
		ids[i] = fmt.Sprintf("dev-%d", i)
	}
	s.SetSelectedDevices(ids)

	var wg sync.WaitGroup
	wg.Add(3)
	go func() {
		defer wg.Done()
		for i := 0; i < 200; i++ {
			s.SetSelectedDevices(ids)
		}
	}()
	go func() {
		defer wg.Done()
		for i := 0; i < 200; i++ {
			s.DeselectDevice(ids[i%len(ids)])
		}
	}()
	go func() {
		defer wg.Done()
		for i := 0; i < 200; i++ {
			s.dispatchPollRun(false)
		}
	}()
	wg.Wait()
}
