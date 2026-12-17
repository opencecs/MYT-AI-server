//go:build darwin

package main

import (
	"strings"
	"unsafe"
)

// ─── IME 确认文本 → 设备注入 ──────────────────────────────────────────────
//
// ObjC 侧链路：MetalView keyDown（组合态）→ interpretKeyEvents → IME 候选窗 →
// insertText:（选字/回车确认）→ g_textEvent 暂存 UTF-8 + 推 EV_KEY_TEXT 通知。
// Go 侧：processEvents 收到 EV_KEY_TEXT → handleTextInput → SendText
// （按 59 字节 UTF-8 分帧送设备，见 app_control.go SendText / event.go BuildKeyText）。
//
// cgo 声明：ObjC 实现在 ui_darwin_textinput.m（独立编译单元，符号全局可见，
// 此处声明即可链接）。

/*
int cGetTextEvent(char* out, int maxOut);
*/
import "C"

// DarwinEvent 是 C/Go 共享固定布局，多字符文本放不下——EV_KEY_TEXT 只是通知，
// 文本从 g_textEvent 暂存区取（cGetTextEvent，一次性读后清空）。
func (ui *DarwinUI) handleTextInput() {
	var buf [128]byte
	n := int(C.cGetTextEvent((*C.char)(unsafe.Pointer(&buf[0])), C.int(len(buf))))
	if n <= 0 {
		return
	}
	text := strings.TrimSpace(string(buf[:n]))
	if text == "" {
		return
	}
	logf("[ime] confirmed text len=%d (runes=%d)\n", len(text), len([]rune(text)))
	ui.app.SendText(text)
}
