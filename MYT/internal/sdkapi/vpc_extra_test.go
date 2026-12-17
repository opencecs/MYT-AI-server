package sdkapi

import (
	"encoding/json"
	"strings"
	"testing"
)

func TestVpcProfileFullRoundTrip(t *testing.T) {
	insecure := true
	in := VpcProfile{
		ConfigType:          0, // VMESS == 0，必须始终出现在 JSON 中，不能被 omitempty 省略
		SubscriptionID:      "sub-1",
		Remarks:             "vmess-node",
		Server:              "10.0.0.1",
		ServerPort:          "443",
		Password:            "uuid-1234",
		Method:              "auto",
		Flow:                "xtls-rprx-vision",
		Username:            "alice",
		AlterId:             1,
		Network:             "xhttp",
		HeaderType:          "none",
		Host:                "example.com",
		Path:                "/ws",
		Seed:                "seed-1",
		QuicSecurity:        "aes-128-gcm",
		QuicKey:             "qkey",
		Mode:                "multi",
		ServiceName:         "svc",
		Authority:           "auth.example.com",
		XhttpMode:           "auto",
		XhttpExtra:          "{}",
		Security:            "reality",
		SNI:                 "sni.example.com",
		ALPN:                "h2,http/1.1",
		Fingerprint:         "chrome",
		Insecure:            &insecure,
		Mldsa65Verify:       "pqv",
		PublicKey:           "reality-pk",
		ShortID:             "abcd1234",
		SpiderX:             "/spx",
		SecretKey:           "wg-secret",
		PreSharedKey:        "wg-psk",
		LocalAddress:        "10.0.0.2/32",
		Reserved:            "1,2,3",
		MTU:                 1420,
		ObfsPassword:        "hy2-obfs",
		PortHopping:         "20000-30000",
		PortHoppingInterval: "30",
		PinSHA256:           "sha256-fp",
		BandwidthDown:       "100 mbps",
		BandwidthUp:         "50 mbps",
		RemoteDNS:           true,
		ViaVpcID:            7,
		CACert:              "-----BEGIN CERTIFICATE-----",
	}

	raw, err := json.Marshal(in)
	if err != nil {
		t.Fatalf("marshal failed: %v", err)
	}
	if !strings.Contains(string(raw), `"configType":0`) {
		t.Fatalf("expected configType:0 in JSON, got %s", string(raw))
	}

	var out VpcProfile
	if err := json.Unmarshal(raw, &out); err != nil {
		t.Fatalf("unmarshal failed: %v", err)
	}
	if out.Username != in.Username || out.PublicKey != in.PublicKey || out.ShortID != in.ShortID ||
		out.ServiceName != in.ServiceName || out.SecretKey != in.SecretKey || out.ObfsPassword != in.ObfsPassword ||
		out.ViaVpcID != in.ViaVpcID || !out.RemoteDNS || out.CACert != in.CACert || out.MTU != in.MTU ||
		out.Insecure == nil || !*out.Insecure {
		t.Fatalf("round-trip lost fields: got %+v", out)
	}
}
