package sdkapi

import (
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"github.com/moyunteng/myt/internal/sdkapi"
	"github.com/moyunteng/myt/internal/sdkver"
)

type upgradeRoundTripFunc func(*http.Request) (*http.Response, error)

func (fn upgradeRoundTripFunc) RoundTrip(req *http.Request) (*http.Response, error) {
	return fn(req)
}

type sdkUpgradeFakeTransport struct {
	mu        sync.Mutex
	responses map[string][]string
	calls     map[string]int
}

func (f *sdkUpgradeFakeTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	var key string
	switch req.URL.Path {
	case "/api/v1/sdk_ver/latest":
		key = "latest"
	case "/api/v1/sdk/list":
		key = "list:" + req.URL.Query().Get("sdk_type")
	default:
		return nil, fmt.Errorf("unexpected request path %q", req.URL.Path)
	}

	f.mu.Lock()
	defer f.mu.Unlock()
	f.calls[key]++
	responses := f.responses[key]
	if len(responses) == 0 {
		return nil, errors.New("fake request failed")
	}
	body := responses[0]
	if len(responses) > 1 {
		f.responses[key] = responses[1:]
	}
	if body == "error" {
		return nil, errors.New("fake request failed")
	}
	return &http.Response{
		StatusCode: http.StatusOK,
		Body:       io.NopCloser(strings.NewReader(body)),
		Header:     make(http.Header),
	}, nil
}

func newSDKUpgradeTestWrapper(t *testing.T, localVersion int, transport http.RoundTripper) *SdkApiServiceWrapper {
	t.Helper()
	sdkDir := t.TempDir()
	if err := os.WriteFile(filepath.Join(sdkDir, "myt-sdk.version"), []byte(fmt.Sprintf("%d", localVersion)), 0o600); err != nil {
		t.Fatal(err)
	}
	return &SdkApiServiceWrapper{
		sdkVer:       sdkver.NewClient(sdkDir),
		ipToDeviceID: make(map[string]string),
	}
}

func latestResponse(version, description string) string {
	return fmt.Sprintf(`{"code_id":200,"data":{"latest_version":%q,"sdk_type":"box_sdk","files":[{"description":%q}]}}`, version, description)
}

func listResponse(version, description string) string {
	return fmt.Sprintf(`{"code_id":200,"data":{"sdk_type":"box_sdk","versions":[{"sdk_type":"box_sdk","version":%q,"files":[{"description":%q}]}]}}`, version, description)
}

func TestSdkCheckUpgradeDescriptionMatchesTargetVersion(t *testing.T) {
	tests := []struct {
		name          string
		cloudVersion  string
		localVersion  int
		listResponses []string
		wantVersion   int
		wantDesc      string
		wantListCalls int
	}{
		{
			name:         "云端高于本地时使用云端日志",
			cloudVersion: "223",
			localVersion: 205,
			wantVersion:  223,
			wantDesc:     "223 云端日志",
		},
		{
			name:          "本地高于云端时查询本地版本日志",
			cloudVersion:  "205",
			localVersion:  223,
			listResponses: []string{listResponse("223", "223 日志")},
			wantVersion:   223,
			wantDesc:      "223 日志",
			wantListCalls: 1,
		},
		{
			name:          "本地版本无日志时不回退云端旧日志",
			cloudVersion:  "205",
			localVersion:  223,
			listResponses: []string{`{"code_id":200,"data":{"sdk_type":"box_sdk","versions":[]}}`},
			wantVersion:   223,
			wantListCalls: 1,
		},
		{
			name:          "列表查询失败不影响版本结果",
			cloudVersion:  "205",
			localVersion:  223,
			listResponses: []string{"error"},
			wantVersion:   223,
			wantListCalls: 1,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			transport := &sdkUpgradeFakeTransport{
				responses: map[string][]string{
					"latest":       {latestResponse(tc.cloudVersion, tc.cloudVersion+" 云端日志")},
					"list:box_sdk": tc.listResponses,
				},
				calls: make(map[string]int),
			}
			wrapper := newSDKUpgradeTestWrapper(t, tc.localVersion, transport)

			got := wrapper.applyCloudSDKVersion(&sdkapi.APIVersionInfo{CurrentVersion: tc.localVersion}, transport)
			if got.LatestVersion != tc.wantVersion {
				t.Errorf("LatestVersion = %d, want %d", got.LatestVersion, tc.wantVersion)
			}
			if got.Description != tc.wantDesc {
				t.Errorf("Description = %q, want %q", got.Description, tc.wantDesc)
			}
			if gotCalls := transport.calls["list:box_sdk"]; gotCalls != tc.wantListCalls {
				t.Errorf("list calls = %d, want %d", gotCalls, tc.wantListCalls)
			}
		})
	}
}

func TestLocalSDKDescriptionCacheKeyAndFailureRetry(t *testing.T) {
	transport := &sdkUpgradeFakeTransport{
		responses: map[string][]string{
			"list:box_sdk": {
				listResponse("223", "223 日志"),
				listResponse("224", "224 日志"),
			},
			"list:v2_box_sdk": {"error"},
		},
		calls: make(map[string]int),
	}
	wrapper := &SdkApiServiceWrapper{}

	if got := wrapper.localSDKDescription(transport, "box_sdk", "223"); got != "223 日志" {
		t.Fatalf("first description = %q", got)
	}
	if got := wrapper.localSDKDescription(transport, "box_sdk", "223"); got != "223 日志" {
		t.Fatalf("cached description = %q", got)
	}
	if gotCalls := transport.calls["list:box_sdk"]; gotCalls != 1 {
		t.Fatalf("cached list calls = %d, want 1", gotCalls)
	}
	if got := wrapper.localSDKDescription(transport, "v2_box_sdk", "223"); got != "" {
		t.Fatalf("different sdkType reused cache: %q", got)
	}
	if got := wrapper.localSDKDescription(transport, "box_sdk", "224"); got != "224 日志" {
		t.Fatalf("different version description = %q", got)
	}
	if gotCalls := transport.calls["list:box_sdk"]; gotCalls != 2 {
		t.Fatalf("list calls = %d, want 2", gotCalls)
	}
	if gotCalls := transport.calls["list:v2_box_sdk"]; gotCalls != 1 {
		t.Fatalf("v2 list calls = %d, want 1", gotCalls)
	}
}
