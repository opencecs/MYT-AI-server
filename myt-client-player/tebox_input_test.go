package main

import "testing"

// TestAsciiInjectable onText 分路判定：纯 ASCII 走 text，含非 ASCII 走 clipboard。
// 背景见 tebox_input.go onText 注释（部署版 tebox-input 逐字节 keycode，中文乱码）。
func TestAsciiInjectable(t *testing.T) {
	cases := []struct {
		in   string
		want bool
	}{
		{"", true},
		{"hello world", true},
		{"ABC xyz 019 !@#", true},
		{"line\nbreak\ttab", true},
		{"你好", false},
		{"mixed中", false},
		{"emoji😀", false},
		{"\x01ctl", false},
		{"\x7f del", false}, // 0x7f 不可打印
	}
	for _, c := range cases {
		if got := asciiInjectable(c.in); got != c.want {
			t.Errorf("asciiInjectable(%q) = %v, want %v", c.in, got, c.want)
		}
	}
}
