package v2host

import (
	"encoding/binary"
	"testing"
)

func TestValidateV2ContainerNameAndDataPath(t *testing.T) {
	validNames := []string{"myt_1", "box-01.test", "A123"}
	for _, n := range validNames {
		if err := validateV2ContainerName(n); err != nil {
			t.Fatalf("expected valid container name %q, got err: %v", n, err)
		}
	}
	invalidNames := []string{"", "../evil", "a;rm -rf /", "foo bar", "-dash", "a/b"}
	for _, n := range invalidNames {
		if err := validateV2ContainerName(n); err == nil {
			t.Fatalf("expected error for invalid container name %q", n)
		}
	}

	validPaths := []string{"/mmc/data/box1", "/mmc/data/a/b"}
	for _, p := range validPaths {
		if _, err := validateV2DataPath(p); err != nil {
			t.Fatalf("expected valid data path %q, got err: %v", p, err)
		}
	}
	invalidPaths := []string{"", "/", "/mmc/data", "/mmc/data/", "/mmc/data/../etc", "/etc/passwd", "/mmc/data/a;id"}
	for _, p := range invalidPaths {
		if _, err := validateV2DataPath(p); err == nil {
			t.Fatalf("expected error for invalid data path %q", p)
		}
	}
}

func TestPosixShellQuote(t *testing.T) {
	if got := posixShellQuote("abc"); got != "'abc'" {
		t.Fatalf("got %q", got)
	}
	if got := posixShellQuote("a'b"); got != `'a'\''b'` {
		t.Fatalf("got %q", got)
	}
}

func TestStripDockerLogFrames(t *testing.T) {
	payload := []byte("hello docker\n")
	frame := make([]byte, 8+len(payload))
	frame[0] = 1 // stdout
	binary.BigEndian.PutUint32(frame[4:8], uint32(len(payload)))
	copy(frame[8:], payload)

	if got := stripDockerLogFrames(frame); got != "hello docker\n" {
		t.Fatalf("expected stripped frame %q, got %q", "hello docker\n", got)
	}

	// 普通文本（非 Docker multiplex 帧头）应原样保留
	plain := []byte("\x01not-a-frame-header")
	if got := stripDockerLogFrames(plain); got != string(plain) {
		t.Fatalf("expected plain text preserved, got %q", got)
	}
}
