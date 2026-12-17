package v2host

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"sync"
	"testing"
	"time"
)

type fakeDockerExecHandler struct {
	mu         sync.Mutex
	seenCmds   [][]string
	startDelay time.Duration
	reply      func(idx int, cmd []string) (startStatus int, startBody string, exitCode int)
}

func (f *fakeDockerExecHandler) serve(t *testing.T) *httptest.Server {
	t.Helper()
	return httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.Method == http.MethodPost && strings.HasSuffix(r.URL.Path, "/exec"):
			var req struct {
				Cmd []string `json:"Cmd"`
			}
			if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
				http.Error(w, err.Error(), http.StatusBadRequest)
				return
			}
			f.mu.Lock()
			idx := len(f.seenCmds)
			f.seenCmds = append(f.seenCmds, req.Cmd)
			f.mu.Unlock()
			w.WriteHeader(http.StatusCreated)
			_, _ = fmt.Fprintf(w, `{"Id":"exec-%d"}`, idx)

		case r.Method == http.MethodPost && strings.HasPrefix(r.URL.Path, "/exec/") && strings.HasSuffix(r.URL.Path, "/start"):
			if f.startDelay > 0 {
				time.Sleep(f.startDelay)
			}
			id := strings.TrimSuffix(strings.TrimPrefix(r.URL.Path, "/exec/"), "/start")
			var idx int
			_, _ = fmt.Sscanf(id, "exec-%d", &idx)
			f.mu.Lock()
			cmd := f.seenCmds[idx]
			f.mu.Unlock()
			status, body, _ := f.reply(idx, cmd)
			if status == 0 {
				status = http.StatusOK
			}
			w.WriteHeader(status)
			_, _ = w.Write([]byte(body))

		case r.Method == http.MethodGet && strings.HasPrefix(r.URL.Path, "/exec/") && strings.HasSuffix(r.URL.Path, "/json"):
			id := strings.TrimSuffix(strings.TrimPrefix(r.URL.Path, "/exec/"), "/json")
			var idx int
			_, _ = fmt.Sscanf(id, "exec-%d", &idx)
			f.mu.Lock()
			cmd := f.seenCmds[idx]
			f.mu.Unlock()
			_, _, code := f.reply(idx, cmd)
			w.WriteHeader(http.StatusOK)
			_, _ = fmt.Fprintf(w, `{"Running":false,"ExitCode":%d}`, code)

		default:
			http.NotFound(w, r)
		}
	}))
}

func TestExecContainerUsesSdFirstAndNormalizesCRLF(t *testing.T) {
	h := &fakeDockerExecHandler{
		reply: func(_ int, _ []string) (int, string, int) {
			return http.StatusOK, "Success\r\n", 0
		},
	}
	srv := h.serve(t)
	defer srv.Close()

	c := NewClient()
	c.port = portOf(srv)

	res, err := c.ExecContainer(context.Background(), "127.0.0.1", "box1", "pm install -r -t '/data/local/tmp/a.apk'")
	if err != nil {
		t.Fatalf("ExecContainer failed: %v", err)
	}
	if res.ExitCode != 0 || res.Output != "Success" {
		t.Fatalf("unexpected result: %+v", res)
	}
	wantCmds := [][]string{
		{"sd", "-c", "pm install -r -t '/data/local/tmp/a.apk'"},
	}
	if !reflect.DeepEqual(h.seenCmds, wantCmds) {
		t.Fatalf("seenCmds = %#v, want %#v", h.seenCmds, wantCmds)
	}
}

func TestExecContainerFallsBackToShWhenSdMissing(t *testing.T) {
	h := &fakeDockerExecHandler{
		reply: func(idx int, _ []string) (int, string, int) {
			if idx == 0 {
				return http.StatusOK, `OCI runtime exec failed: exec failed: unable to start container process: exec: "sd": executable file not found in $PATH: unknown` + "\r\n", 126
			}
			return http.StatusOK, "ok\r\n", 0
		},
	}
	srv := h.serve(t)
	defer srv.Close()

	c := NewClient()
	c.port = portOf(srv)

	res, err := c.ExecContainer(context.Background(), "127.0.0.1", "box1", "echo ok")
	if err != nil {
		t.Fatalf("ExecContainer fallback failed: %v", err)
	}
	if res.ExitCode != 0 || res.Output != "ok" {
		t.Fatalf("unexpected result: %+v", res)
	}
	wantCmds := [][]string{
		{"sd", "-c", "echo ok"},
		{"sh", "-c", "echo ok"},
	}
	if !reflect.DeepEqual(h.seenCmds, wantCmds) {
		t.Fatalf("seenCmds = %#v, want %#v", h.seenCmds, wantCmds)
	}
}

func TestExecContainerDoesNotFallbackOnInnerCommandError(t *testing.T) {
	h := &fakeDockerExecHandler{
		reply: func(_ int, _ []string) (int, string, int) {
			return http.StatusOK, "cp: '/sdcard/upload/a.apk': No such file or directory\r\n", 127
		},
	}
	srv := h.serve(t)
	defer srv.Close()

	c := NewClient()
	c.port = portOf(srv)

	res, err := c.ExecContainer(context.Background(), "127.0.0.1", "box1", "cp '/sdcard/upload/a.apk' '/data/local/tmp/a.apk'")
	if err != nil {
		t.Fatalf("unexpected transport error: %v", err)
	}
	if res.ExitCode != 127 {
		t.Fatalf("expected exit 127, got %d", res.ExitCode)
	}
	if len(h.seenCmds) != 1 {
		t.Fatalf("expected single sd exec without sh fallback, got %#v", h.seenCmds)
	}
}

func TestExecContainerArgvAndContextDeadline(t *testing.T) {
	h := &fakeDockerExecHandler{
		startDelay: 120 * time.Millisecond,
		reply: func(_ int, _ []string) (int, string, int) {
			return http.StatusOK, "line1\r\nline2\r\n", 7
		},
	}
	srv := h.serve(t)
	defer srv.Close()

	c := NewClient()
	c.port = portOf(srv)
	// 让 opsHC 极短而 ctx deadline 更长：验证带 deadline 的 ctx 走 pullHC 不被 opsHC 截断
	c.opsHC = &http.Client{Timeout: 50 * time.Millisecond}

	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()

	// create/inspect 仍用 opsHC（极快），start 耗时 120ms 超过 opsHC 的 50ms，
	// 只有切换到 pullHC 才能成功返回，且 /json 必须拿到真实退出码 7
	res, err := c.ExecContainerArgv(ctx, "127.0.0.1", "box1", []string{"pm", "path", "android"})
	if err != nil {
		t.Fatalf("ExecContainerArgv should honor ctx deadline via pullHC: %v", err)
	}
	if res.ExitCode != 7 || res.Output != "line1\nline2" {
		t.Fatalf("unexpected result: %+v", res)
	}
	wantCmds := [][]string{{"pm", "path", "android"}}
	if !reflect.DeepEqual(h.seenCmds, wantCmds) {
		t.Fatalf("seenCmds = %#v, want %#v", h.seenCmds, wantCmds)
	}
}
