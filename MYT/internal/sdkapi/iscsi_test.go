package sdkapi

import (
	"encoding/json"
	"testing"
)

func TestPartitionIscsiUnmarshalObjectParts(t *testing.T) {
	// SDK returns {"success": true, "parts": ["/dev/sda1"]}
	raw := json.RawMessage(`{"success":true,"parts":["/dev/sda1"]}`)
	var obj struct {
		Parts []string `json:"parts"`
	}
	if err := json.Unmarshal(raw, &obj); err != nil {
		t.Fatalf("unmarshal parts object: %v", err)
	}
	if len(obj.Parts) != 1 || obj.Parts[0] != "/dev/sda1" {
		t.Fatalf("unexpected parts: %+v", obj.Parts)
	}
}
