package main

import "testing"

func TestIsValidIPv4(t *testing.T) {
	cases := []struct {
		in   string
		want bool
	}{
		{"1.2.3.4", true},
		{"0.0.0.0", true},
		{"255.255.255.255", true},
		{"192.0.2.201", true},
		{" 192.168.1.1 ", true},
		{"256.1.1.1", false},
		{"1.2.3", false},
		{"1.2.3.4.5", false},
		{"1.2.a.4", false},
		{"", false},
		{"1..3.4", false},
	}
	for _, tc := range cases {
		if got := isValidIPv4(tc.in); got != tc.want {
			t.Errorf("isValidIPv4(%q)=%v, want %v", tc.in, got, tc.want)
		}
	}
}

func TestFilterSideLangs(t *testing.T) {
	if len(sideLangs) < 180 {
		t.Fatalf("expected full lang list, got %d", len(sideLangs))
	}
	all := filterSideLangs("")
	if len(all) != len(sideLangs) {
		t.Fatalf("empty query should return all langs")
	}
	zh := filterSideLangs("中文")
	if len(zh) == 0 || zh[0].Code != "zh" {
		t.Fatalf("expected zh match, got %+v", zh)
	}
	en := filterSideLangs("ENGLISH")
	foundEn := false
	for _, l := range en {
		if l.Code == "en" {
			foundEn = true
		}
	}
	if !foundEn {
		t.Fatalf("expected case-insensitive english match")
	}
	if lbl := findSideLangLabel("zh"); lbl != "中文 (zh)" {
		t.Fatalf("unexpected zh label: %q", lbl)
	}
	if lbl := findSideLangLabel(""); lbl != "" {
		t.Fatalf("empty code should return empty label, got %q", lbl)
	}
}

func TestValidateUploadDirInput(t *testing.T) {
	if p, e := validateUploadDirInput(""); p != "" || e != "" {
		t.Fatalf("empty should be ok, got %q %q", p, e)
	}
	if p, e := validateUploadDirInput("/sdcard/Download/"); p != "/sdcard/Download" || e != "" {
		t.Fatalf("expected trim trailing slash, got %q %q", p, e)
	}
	if _, e := validateUploadDirInput("sdcard/Download"); e == "" {
		t.Fatalf("relative path should fail")
	}
	if _, e := validateUploadDirInput("/sdcard/../etc"); e == "" {
		t.Fatalf("path traversal should fail")
	}
	if _, e := validateUploadDirInput("/sdcard/a;rm"); e == "" {
		t.Fatalf("unsafe char should fail")
	}
}

func TestMergeUploadDirCandidates(t *testing.T) {
	opts := mergeUploadDirCandidates([]string{"/sdcard/Download", "/sdcard/Alarms", "/sdcard/ZCustom"})
	if len(opts) < 3 || opts[0].Value != "" {
		t.Fatalf("first option must be default empty value: %+v", opts)
	}
	seen := map[string]int{}
	for _, o := range opts {
		seen[o.Value]++
		if seen[o.Value] > 1 {
			t.Fatalf("duplicate dir option: %q", o.Value)
		}
	}
	if seen["/sdcard/Alarms"] != 1 || seen["/sdcard/ZCustom"] != 1 {
		t.Fatalf("dynamic dirs missing: %+v", opts)
	}
}

func TestSplitCamDropdownValue(t *testing.T) {
	cam, src := splitCamDropdownValue("screen:screenWindowRect")
	if cam != "" || src != "screenWindowRect" {
		t.Fatalf("pseudo cam split failed: cam=%q src=%q", cam, src)
	}
	cam, src = splitCamDropdownValue("Integrated Webcam")
	if cam != "Integrated Webcam" || src != camSrcCam {
		t.Fatalf("real cam split failed: cam=%q src=%q", cam, src)
	}
	cam, src = splitCamDropdownValue("")
	if cam != "" || src != camSrcCam {
		t.Fatalf("empty cam split failed: cam=%q src=%q", cam, src)
	}
}
