package v4hostsvc

import (
	"net/http"
	"net/http/httptest"
	"testing"
)

// newV4TestServer 起一个固定响应的 8088 假服务（InstanceCastPorts 测试用），
// 返回可直接传给 InstanceCastPorts 的 host（ip:port）。
func newV4TestServer(t *testing.T, body string) string {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(body))
	}))
	t.Cleanup(srv.Close)
	return srv.Listener.Addr().String()
}
