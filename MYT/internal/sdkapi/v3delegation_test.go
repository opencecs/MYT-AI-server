package sdkapi

// v3delegation_test.go — 首期仅重启的 v3 委托单测：形态谓词、参数与
// 超时期限注入、错误透传、凭据重建、并发懒创建（-race 下体现价值）。

import (
	"context"
	"errors"
	"fmt"
	"sync"
	"testing"
	"time"

	apiv3 "cnb.cool/openmyt/myt-sdk-golang/api/v3"
)

// stubV3 只覆写测试关注的方法，其余接口方法由嵌入的 nil 实现兜底。
type stubV3 struct {
	apiv3.DeviceV3

	gotName string
	gotCtx  context.Context
	err     error
}

func (s *stubV3) RestartAndroidContainer(ctx context.Context, req *apiv3.RestartAndroidContainerReq) (*apiv3.RestartAndroidContainerRes, error) {
	s.gotName = req.Name
	s.gotCtx = ctx
	return &apiv3.RestartAndroidContainerRes{}, s.err
}

func TestV3Eligible(t *testing.T) {
	if !NewClient("192.0.2.9").v3Eligible() {
		t.Fatal("local 客户端应满足 v3 委托条件")
	}
	if NewV2Client("192.0.2.9", 0).v3Eligible() {
		t.Fatal("v2 模式不应走 v3 委托")
	}
	if NewPublicClient("dev-1", "token", "pass").v3Eligible() {
		t.Fatal("public 模式不应走 v3 委托")
	}
	ec := &Client{errorMsg: "boom"}
	if ec.v3Eligible() {
		t.Fatal("错误客户端不应走 v3 委托")
	}
}

func TestRestartAndroidDelegation(t *testing.T) {
	c := NewClient("192.0.2.9")
	stub := &stubV3{}
	c.v3 = stub
	if err := c.RestartAndroid("ct-01"); err != nil {
		t.Fatalf("RestartAndroid 委托失败: %v", err)
	}
	if stub.gotName != "ct-01" {
		t.Fatalf("委托参数 name = %q, want ct-01", stub.gotName)
	}
	// callV3 应注入 ≤ AndroidOpTimeout 的期限（v1.12.0 SDK 遵循 ctx）
	deadline, ok := stub.gotCtx.Deadline()
	if !ok {
		t.Fatal("v3 调用应携带超时期限")
	}
	if d := time.Until(deadline); d > AndroidOpTimeout {
		t.Fatalf("期限应 ≤ AndroidOpTimeout，实际 %s", d)
	}
}

// TestRestartErrorPassthrough 错误原样透传，不做类型转换（与原路径纯重构语义一致）。
func TestRestartErrorPassthrough(t *testing.T) {
	stubErr := fmt.Errorf("API returned error code: 61, msg: auth")
	c := NewClient("192.0.2.9")
	c.v3 = &stubV3{err: stubErr}
	err := c.RestartAndroid("ct-01")
	if !errors.Is(err, stubErr) && err.Error() != stubErr.Error() {
		t.Fatalf("v3 错误应原样透传，得到 %v", err)
	}
}

func TestSetPasswordResetsV3(t *testing.T) {
	c := NewClient("192.0.2.9")
	c.v3 = &stubV3{}
	c.SetPassword("new-pass")
	if c.v3 != nil {
		t.Fatal("SetPassword 后应重置 v3 控制器")
	}
}

// TestConcurrentRestart 验证多 worker 并发触发懒创建无竞争（需 -race）。
// 不预置 stub，走真实 v3Controller 创建路径；拨号失败错误被忽略。
func TestConcurrentRestart(t *testing.T) {
	c := NewClient("192.0.2.9")
	var wg sync.WaitGroup
	for i := 0; i < 16; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			_ = c.RestartAndroid("ct-01")
		}()
	}
	wg.Wait()
}
