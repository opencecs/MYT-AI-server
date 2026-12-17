package sdkapi

import (
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"
)

func newRemarkTestClient(srv *httptest.Server) *Client {
	return &Client{
		BaseURL:    srv.URL,
		Username:   DeviceUser,
		Password:   "secret123",
		httpClient: srv.Client(),
	}
}

func TestGetAndSetDeviceRemark(t *testing.T) {
	var saved string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/info/remark" {
			http.NotFound(w, r)
			return
		}
		switch r.Method {
		case http.MethodGet:
			_ = json.NewEncoder(w).Encode(map[string]any{
				"code": 200,
				"msg":  "ok",
				"data": map[string]string{"remark": saved},
			})
		case http.MethodPost:
			u, p, ok := r.BasicAuth()
			if !ok || u != DeviceUser || p != "secret123" {
				w.WriteHeader(http.StatusUnauthorized)
				return
			}
			var req struct {
				Remark string `json:"remark"`
			}
			if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
				w.WriteHeader(http.StatusBadRequest)
				return
			}
			saved = req.Remark
			_ = json.NewEncoder(w).Encode(map[string]any{
				"code": 200,
				"msg":  "ok",
				"data": map[string]string{"remark": saved},
			})
		}
	}))
	defer srv.Close()

	c := newRemarkTestClient(srv)
	got, err := c.GetDeviceRemark()
	if err != nil || got != "" {
		t.Fatalf("initial GetDeviceRemark = (%q, %v), want (\"\", nil)", got, err)
	}

	got, err = c.SetDeviceRemark("机架A-01")
	if err != nil || got != "机架A-01" {
		t.Fatalf("SetDeviceRemark = (%q, %v), want (\"机架A-01\", nil)", got, err)
	}

	got, err = c.GetDeviceRemark()
	if err != nil || got != "机架A-01" {
		t.Fatalf("GetDeviceRemark after set = (%q, %v), want (\"机架A-01\", nil)", got, err)
	}

	got, err = c.SetDeviceRemark("")
	if err != nil || got != "" {
		t.Fatalf("SetDeviceRemark clear = (%q, %v), want (\"\", nil)", got, err)
	}
}

func TestDeviceRemarkUnsupported404(t *testing.T) {
	srv := httptest.NewServer(http.NotFoundHandler())
	defer srv.Close()

	c := newRemarkTestClient(srv)
	if _, err := c.GetDeviceRemark(); !errors.Is(err, ErrDeviceRemarkUnsupported) {
		t.Fatalf("GetDeviceRemark 404 err = %v, want ErrDeviceRemarkUnsupported", err)
	}
	if _, err := c.SetDeviceRemark("abc"); !errors.Is(err, ErrDeviceRemarkUnsupported) {
		t.Fatalf("SetDeviceRemark 404 err = %v, want ErrDeviceRemarkUnsupported", err)
	}
}

func TestSetDeviceRemarkUnauthorized(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusUnauthorized)
		_, _ = w.Write([]byte("unauthorized"))
	}))
	defer srv.Close()

	c := newRemarkTestClient(srv)
	_, err := c.SetDeviceRemark("abc")
	if err == nil {
		t.Fatalf("expected error on 401")
	}
	if errors.Is(err, ErrDeviceRemarkUnsupported) {
		t.Fatalf("401 must not be classified as ErrDeviceRemarkUnsupported: %v", err)
	}
}

func TestSetDeviceRemarkEmptyOrNullDataFallback(t *testing.T) {
	cases := []struct {
		name   string
		body   string
		input  string
		expect string
	}{
		{"null data falls back to input", `{"code":200,"msg":"ok","data":null}`, "机架B-02", "机架B-02"},
		{"omitted data falls back to input", `{"code":200,"msg":"ok"}`, "机架B-03", "机架B-03"},
		{"empty object data falls back to input", `{"code":200,"msg":"ok","data":{}}`, "机架B-04", "机架B-04"},
		{"null data with empty input returns empty", `{"code":200,"msg":"ok","data":null}`, "", ""},
		{"explicit remark field wins", `{"code":200,"msg":"ok","data":{"remark":"服务端归一备注"}}`, "原始备注", "服务端归一备注"},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				w.Header().Set("Content-Type", "application/json")
				_, _ = w.Write([]byte(tc.body))
			}))
			defer srv.Close()

			c := newRemarkTestClient(srv)
			got, err := c.SetDeviceRemark(tc.input)
			if err != nil {
				t.Fatalf("SetDeviceRemark(%q) err=%v", tc.input, err)
			}
			if got != tc.expect {
				t.Fatalf("SetDeviceRemark(%q) = %q, want %q", tc.input, got, tc.expect)
			}
		})
	}
}
