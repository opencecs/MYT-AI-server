package sdkapi

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestPullImage_SSEResponses(t *testing.T) {
	cases := []struct {
		name        string
		contentType string
		body        string
		wantErrSub  string
	}{
		{
			name:        "already exists SSE",
			contentType: "text/event-stream",
			body:        "data: {\"status\": \"No operation\", \"message\": \"Image already exists\"}\n\n",
		},
		{
			name:        "multi-chunk docker pull SSE",
			contentType: "text/event-stream",
			body: "data: {\"status\":\"Pulling from repo/img\",\"id\":\"latest\"}\n\n" +
				"data: {\"status\":\"Downloading\",\"progressDetail\":{\"current\":50,\"total\":100}}\n\n" +
				"data: {\"status\": \"EOF\", \"message\": \"Pull completed\"}\n\n",
		},
		{
			name:        "SSE event error JSON",
			contentType: "text/event-stream",
			body:        "event: error\ndata: {\"msg\": \"镜像拉取失败: tag 不存在\"}\n\n",
			wantErrSub:  "tag 不存在",
		},
		{
			name:        "SSE event error with raw unescaped quotes",
			contentType: "text/event-stream",
			body:        "event: error\ndata: {\"msg\": \"{\"error\": \"Stream reading error: EOF\"}\"}\n\n",
			wantErrSub:  "Stream reading error",
		},
		{
			name:        "SSE docker errorDetail",
			contentType: "text/event-stream",
			body:        "data: {\"error\":\"unauthorized\",\"errorDetail\":{\"message\":\"access denied\"}}\n\n",
			wantErrSub:  "access denied",
		},
		{
			name:        "standard JSON envelope success",
			contentType: "application/json",
			body:        `{"code":0,"msg":"ok"}`,
		},
		{
			name:        "standard JSON envelope error",
			contentType: "application/json",
			body:        `{"code":50,"message":"iSCSI offline"}`,
			wantErrSub:  "iSCSI offline",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.URL.Path != "/android/pullImage" {
					t.Errorf("unexpected path: %s", r.URL.Path)
				}
				w.Header().Set("Content-Type", tc.contentType)
				_, _ = w.Write([]byte(tc.body))
			}))
			defer srv.Close()

			cli := NewClient("127.0.0.1")
			cli.BaseURL = srv.URL

			err := cli.PullImage("registry.example.com/android:latest")
			if tc.wantErrSub == "" {
				if err != nil {
					t.Fatalf("expected nil error, got: %v", err)
				}
				return
			}
			if err == nil {
				t.Fatalf("expected error containing %q, got nil", tc.wantErrSub)
			}
			if !strings.Contains(err.Error(), tc.wantErrSub) {
				t.Fatalf("expected error containing %q, got: %v", tc.wantErrSub, err)
			}
		})
	}
}
