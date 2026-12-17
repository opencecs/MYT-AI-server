package sdkver

import (
	"fmt"
	"io"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"testing"
)

type interleavedReleaseTransport struct {
	version int
	arrived chan int
	release chan int
}

func (t *interleavedReleaseTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	t.arrived <- t.version
	<-t.release
	body := fmt.Sprintf(`{"code_id":200,"data":{"latest_version":%q,"files":[{"description":%q}]}}`,
		strconv.Itoa(t.version), fmt.Sprintf("desc%d", t.version))
	return &http.Response{
		StatusCode: http.StatusOK,
		Body:       io.NopCloser(strings.NewReader(body)),
		Header:     make(http.Header),
	}, nil
}

func TestFetchLatestReleaseConcurrentVersionDescriptionPairing(t *testing.T) {
	client := NewClient(t.TempDir())
	arrived := make(chan int, 2)
	release := make(chan int)
	transports := map[int]*interleavedReleaseTransport{
		223: {version: 223, arrived: arrived, release: release},
		224: {version: 224, arrived: arrived, release: release},
	}
	start := make(chan struct{})
	var wg sync.WaitGroup
	for _, version := range []int{223, 224} {
		wg.Add(1)
		go func() {
			defer wg.Done()
			<-start

			release, err := client.FetchLatestReleaseWithTransport(transports[version])
			if err != nil {
				t.Errorf("FetchLatestRelease(%d): %v", version, err)
				return
			}
			if release.Version != version || release.Description != fmt.Sprintf("desc%d", version) {
				t.Errorf("release = {Version:%d Description:%q}, want {%d desc%d}",
					release.Version, release.Description, version, version)
			}
		}()
	}

	close(start)
	for i := 0; i < 2; i++ {
		<-arrived
	}
	for _, version := range []int{223, 224} {
		release <- version
	}
	wg.Wait()
}
