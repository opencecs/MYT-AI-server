package sdkver

import (
	"errors"
	"io"
	"net/http"
	"strings"
	"testing"
)

type roundTripFunc func(*http.Request) (*http.Response, error)

func (fn roundTripFunc) RoundTrip(req *http.Request) (*http.Response, error) {
	return fn(req)
}

func TestFindVersionDescriptionExactMatch(t *testing.T) {
	transport := roundTripFunc(func(req *http.Request) (*http.Response, error) {
		if got := req.URL.Query().Get("sdk_type"); got != "box_sdk" {
			t.Fatalf("sdk_type = %q, want box_sdk", got)
		}
		body := `{"code_id":200,"data":{"sdk_type":"box_sdk","versions":[` +
			`{"sdk_type":"box_sdk","version":"223","files":[{"description":"223 日志"}]},` +
			`{"sdk_type":"box_sdk","version":"22","files":[{"description":"22 日志"}]},` +
			`{"sdk_type":"v2_box_sdk","version":"223","files":[{"description":"v2 日志"}]},` +
			`{"sdk_type":"box_sdk","version":"205","files":[{"description":"205 旧日志"}]}]}}`
		return &http.Response{StatusCode: http.StatusOK, Body: io.NopCloser(strings.NewReader(body)), Header: make(http.Header)}, nil
	})

	for _, tc := range []struct {
		version string
		want    string
	}{
		{version: "223", want: "223 日志"},
		{version: "22", want: "22 日志"},
		{version: "0223", want: ""},
		{version: "224", want: ""},
	} {
		got, err := FindVersionDescriptionWithTransport(transport, "box_sdk", tc.version)
		if err != nil {
			t.Fatalf("FindVersionDescription(%q): %v", tc.version, err)
		}
		if got != tc.want {
			t.Errorf("FindVersionDescription(%q) = %q, want %q", tc.version, got, tc.want)
		}
	}
}

func TestFindVersionDescriptionListError(t *testing.T) {
	transport := roundTripFunc(func(req *http.Request) (*http.Response, error) {
		return nil, errors.New("fake network error")
	})

	got, err := FindVersionDescriptionWithTransport(transport, "box_sdk", "223")
	if err == nil {
		t.Fatal("expected list error")
	}
	if got != "" {
		t.Fatalf("description = %q, want empty", got)
	}
}
