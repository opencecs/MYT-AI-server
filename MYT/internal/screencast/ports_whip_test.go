//go:build windows

package screencast

import (
	"slices"
	"testing"

	"github.com/moyunteng/myt/internal/config"
)

func argPairPresent(args []string, flag, val string) bool {
	for i := 0; i+1 < len(args); i++ {
		if args[i] == flag && args[i+1] == val {
			return true
		}
	}
	return false
}

func TestCalcProjectionParamsWhipTopologies(t *testing.T) {
	// 1. macvlan 直连（portBindings 空）：信令复用 10006，不设 CamWhipMedia（不 munge，兼容新老镜像）
	macvlanDirect := config.AndroidInfo{
		ID:          "1",
		Name:        "box1",
		IP:          "192.0.2.202",
		IndexNum:    1,
		NetworkName: "myt",
		ContainerIP: "192.0.2.22",
	}
	cfg := CalcProjectionParams(macvlanDirect, "192.0.2.202")
	if cfg.CamWhipPort != 10006 || cfg.CamWhipSignal != "192.0.2.22:10006" || cfg.CamWhipMedia != "" {
		t.Fatalf("macvlan direct whip = (port=%d, sig=%q, media=%q)", cfg.CamWhipPort, cfg.CamWhipSignal, cfg.CamWhipMedia)
	}

	// 2. macvlan 宽松直连（缺 10000/10001 映射）：信令复用 10006，不设 CamWhipMedia
	macvlanLoose := macvlanDirect
	macvlanLoose.PortBindings = map[string][]config.PortBinding{
		"9082/tcp": {{HostPort: "30001"}},
	}
	cfg = CalcProjectionParams(macvlanLoose, "192.0.2.202")
	if cfg.CamWhipPort != 10006 || cfg.CamWhipSignal != "192.0.2.22:10006" || cfg.CamWhipMedia != "" {
		t.Fatalf("macvlan loose whip = (port=%d, sig=%q, media=%q)", cfg.CamWhipPort, cfg.CamWhipSignal, cfg.CamWhipMedia)
	}

	// 3a. macvlan + portmap.conf 含 10006 与 10007 → 走宿主映射口
	macvlanMappedFull := macvlanDirect
	macvlanMappedFull.PortBindings = map[string][]config.PortBinding{
		"10000/tcp": {{HostPort: "30003"}},
		"10001/udp": {{HostPort: "30004"}},
		"10006/tcp": {{HostPort: "30005"}},
		"10007/udp": {{HostPort: "30006"}},
	}
	cfg = CalcProjectionParams(macvlanMappedFull, "192.0.2.202")
	if cfg.CamWhipPort != 30005 || cfg.CamWhipSignal != "192.0.2.202:30005" || cfg.CamWhipMedia != "192.0.2.202:30006" {
		t.Fatalf("macvlan portmap full whip = (port=%d, sig=%q, media=%q)", cfg.CamWhipPort, cfg.CamWhipSignal, cfg.CamWhipMedia)
	}

	// 3b. macvlan + portmap.conf 不含 10006 → 回退容器直连 LAN IP:10006（不设 CamWhipMedia）
	macvlanMappedNo10006 := macvlanDirect
	macvlanMappedNo10006.PortBindings = map[string][]config.PortBinding{
		"10000/tcp": {{HostPort: "30003"}},
		"10001/udp": {{HostPort: "30004"}},
		"10007/udp": {{HostPort: "30006"}},
	}
	cfg = CalcProjectionParams(macvlanMappedNo10006, "192.0.2.202")
	if cfg.CamWhipPort != 0 || cfg.CamWhipSignal != "192.0.2.22:10006" || cfg.CamWhipMedia != "" {
		t.Fatalf("macvlan portmap legacy fallback whip = (port=%d, sig=%q, media=%q)", cfg.CamWhipPort, cfg.CamWhipSignal, cfg.CamWhipMedia)
	}

	// 4a. bridge 含 10006 + 10007 → 复用 10006 信令 + 10007 媒体启用 WHIP
	bridgeFull := config.AndroidInfo{
		ID:          "2",
		Name:        "box2",
		IP:          "192.0.2.202",
		IndexNum:    1,
		NetworkName: "bridge",
		ContainerIP: "172.17.0.2",
		PortBindings: map[string][]config.PortBinding{
			"10000/tcp": {{HostPort: "30003"}},
			"10001/udp": {{HostPort: "30004"}},
			"10006/tcp": {{HostPort: "30005"}},
			"10007/udp": {{HostPort: "30006"}},
		},
	}
	cfg = CalcProjectionParams(bridgeFull, "192.0.2.202")
	if cfg.CamWhipPort != 30005 || cfg.CamWhipSignal != "192.0.2.202:30005" || cfg.CamWhipMedia != "192.0.2.202:30006" {
		t.Fatalf("bridge full whip = (port=%d, sig=%q, media=%q)", cfg.CamWhipPort, cfg.CamWhipSignal, cfg.CamWhipMedia)
	}

	// 4b. bridge 缺 10006 或缺 10007 → 全部置空/0（WHIP 置灰）
	bridgeMissing10006 := bridgeFull
	bridgeMissing10006.PortBindings = map[string][]config.PortBinding{
		"10000/tcp": {{HostPort: "30003"}},
		"10001/udp": {{HostPort: "30004"}},
		"10007/udp": {{HostPort: "30006"}},
	}
	cfg = CalcProjectionParams(bridgeMissing10006, "192.0.2.202")
	if cfg.CamWhipPort != 0 || cfg.CamWhipSignal != "" || cfg.CamWhipMedia != "" {
		t.Fatalf("bridge missing 10006 should disable whip, got (port=%d, sig=%q, media=%q)", cfg.CamWhipPort, cfg.CamWhipSignal, cfg.CamWhipMedia)
	}

	bridgeMissing10007 := bridgeFull
	bridgeMissing10007.PortBindings = map[string][]config.PortBinding{
		"10000/tcp": {{HostPort: "30003"}},
		"10001/udp": {{HostPort: "30004"}},
		"10006/tcp": {{HostPort: "30005"}},
	}
	cfg = CalcProjectionParams(bridgeMissing10007, "192.0.2.202")
	if cfg.CamWhipPort != 0 || cfg.CamWhipSignal != "" || cfg.CamWhipMedia != "" {
		t.Fatalf("bridge missing 10007 should disable whip, got (port=%d, sig=%q, media=%q)", cfg.CamWhipPort, cfg.CamWhipSignal, cfg.CamWhipMedia)
	}

	// 4c. myt_bridge_* 私有桥接按非直连口径处理（需 10006 + 10007 映射，不取 ContainerIP）
	privBridge := bridgeMissing10006
	privBridge.NetworkName = "myt_bridge_1"
	privBridge.ContainerIP = "172.20.0.5"
	cfg = CalcProjectionParams(privBridge, "192.0.2.202")
	if cfg.CamWhipPort != 0 || cfg.CamWhipSignal != "" || cfg.CamWhipMedia != "" {
		t.Fatalf("myt_bridge_* missing 10006 should disable whip, got (port=%d, sig=%q, media=%q)", cfg.CamWhipPort, cfg.CamWhipSignal, cfg.CamWhipMedia)
	}
}

func TestBuildArgsPassesWhipSignalAndMedia(t *testing.T) {
	pw := &ProjectionWindow{
		config: ProjectionConfig{
			RTSPParams: RTSPParams{
				DeviceIP:    "192.0.2.202",
				VideoPort:   30003,
				ControlPort: 30004,
			},
			CamPushExe:    `C:\temp\ffmpeg.exe`,
			CamTCPPort:    30005,
			CamWhipPort:   30009,
			CamWhipSignal: "192.0.2.202:30009",
			CamWhipMedia:  "192.0.2.202:30006",
		},
	}
	args := pw.buildArgs()
	for _, want := range [][2]string{
		{"-cam-ffmpeg", `C:\temp\ffmpeg.exe`},
		{"-cam-tcp-port", "30005"},
		{"-cam-whip-signal", "192.0.2.202:30009"},
		{"-cam-whip-media", "192.0.2.202:30006"},
		{"-cam-whip-port", "30009"},
	} {
		if !argPairPresent(args, want[0], want[1]) {
			t.Fatalf("buildArgs missing %s %s in %v", want[0], want[1], args)
		}
	}

	// CamTCPPort=0 但有 WHIP 时也应传 -cam-ffmpeg 而非跳过
	pwWhipOnly := &ProjectionWindow{
		config: ProjectionConfig{
			RTSPParams: RTSPParams{
				DeviceIP:    "192.0.2.22",
				VideoPort:   10000,
				ControlPort: 10001,
			},
			CamPushExe:    `C:\temp\ffmpeg.exe`,
			CamWhipSignal: "192.0.2.22:9086",
			CamWhipMedia:  "192.0.2.22:10007",
		},
	}
	args2 := pwWhipOnly.buildArgs()
	if !argPairPresent(args2, "-cam-ffmpeg", `C:\temp\ffmpeg.exe`) {
		t.Fatalf("expected -cam-ffmpeg when CamWhipSignal is set and CamTCPPort=0, got %v", args2)
	}
	if slices.Contains(args2, "-cam-tcp-port") {
		t.Fatalf("did not expect -cam-tcp-port when CamTCPPort=0, got %v", args2)
	}
}
