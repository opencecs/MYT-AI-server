//go:build darwin

// ui_darwin_textinput.m — MetalView 的 NSTextInputClient(IME) 实现与确认文本暂存。
//
// 本文件是独立编译单元（go 工具链把包内 .m 用 -x objective-c 单独编译，不与
// ui_darwin.go 的 cgo 前导码合并），MetalView 接口 / DarwinEvent / EV_KEY_TEXT /
// pushEvent 声明经共享头 ui_darwin_objc.h 引入；事件队列 pushEvent 的定义仍在
// ui_darwin.go（static，本 TU 用不到——通知事件由 ui_darwin.go 的 keyDown 关联
// 逻辑之外的 insertText: 推送，见下方 extern 转发说明）。
// Go 侧 API 声明在 ui_darwin_textinput.go 的 cgo 块。

#import <Cocoa/Cocoa.h>
#import <pthread.h>
#include "ui_darwin_objc.h"

// pushEvent 定义在 ui_darwin.go 的 cgo 前导码里（static）。本 TU 不能直接引用
// static 定义，这里 extern 声明后经 Apple linker 的 static 语义无法跨 TU 解析——
// 因此事件推送改为在 ui_darwin.go 侧提供一个非 static 的转发函数。
extern void pushEventNonStatic(DarwinEvent ev);

// ─── 已确认文本暂存（全局 + 互斥锁，"全局暂存 + 事件码通知"模式）──────────
// DarwinEvent 是 C/Go 共享的固定布局结构体，塞不下多字符文本；insertText:
// 先把 UTF-8 存进 g_textEvent，再推一条 EV_KEY_TEXT 事件（只做通知），
// Go 侧 processEvents 收到后用 cGetTextEvent 取走文本。
static char g_textEvent[MAX_TEXT_EVENT] = {0};
static pthread_mutex_t g_textMtx = PTHREAD_MUTEX_INITIALIZER;

void storeTextEvent(const char* utf8) {
    pthread_mutex_lock(&g_textMtx);
    strncpy(g_textEvent, utf8, sizeof(g_textEvent)-1);
    g_textEvent[sizeof(g_textEvent)-1] = '\0';
    pthread_mutex_unlock(&g_textMtx);
}

// 取走暂存文本（一次性读取，读后清空）。返回字节数（不含结尾 0）。
int takeTextEvent(char* out, int maxOut) {
    pthread_mutex_lock(&g_textMtx);
    if (g_textEvent[0] == '\0') { pthread_mutex_unlock(&g_textMtx); return 0; }
    int len = (int)strlen(g_textEvent);
    if (len >= maxOut) len = maxOut-1;
    memcpy(out, g_textEvent, len); out[len] = '\0';
    g_textEvent[0] = '\0';
    pthread_mutex_unlock(&g_textMtx);
    return len;
}

// MetalView 的 NSTextInputClient 分类实现（IME 支持：拼音候选窗/组合态/选字上屏）。
// 分类可跨编译单元挂在主 @implementation（ui_darwin.go）上——ObjC 运行期按类名
// 合并方法表，AppKit 经 NSTextInputClient 协议查询能找到这里的实现。
@interface MetalView (TextInput) <NSTextInputClient>
@end
@implementation MetalView (TextInput)

- (BOOL)hasMarkedText { return _hasMarked; }
- (NSRange)markedRange { return _hasMarked ? NSMakeRange(0, 1) : NSMakeRange(NSNotFound, 0); }
- (NSRange)selectedRange { return NSMakeRange(NSNotFound, 0); }
- (void)setMarkedText:(id)string selectedRange:(NSRange)sel replacementRange:(NSRange)rep {
    (void)string; (void)sel; (void)rep;
    // 无本地文本编辑区：组合态文本（拼音预输入）不上屏，候选窗由 IME 自行渲染。
    // 置组合态标记——keyDown（ui_darwin.go）据此判定「按键交给 IME 处理」。
    _hasMarked = YES;
    // 组合串更新即视为 IME 已消费本键：拼音输入法对字母键只调 setMarkedText:
    // （不回还 insertText:/doCommandBySelector），若不置位，keyDown 会落到直发
    // 兜底、把拼音字母原样发给设备（huan+空格 → 设备收到「huan黄」重复）。
    // 统一置位语义正确：无论 IME 因何场景更新组合串，该 keyDown 都不属直发路径。
    _imeConsumed = YES;
}
- (void)unmarkText { _hasMarked = NO; }
- (NSArray*)validAttributesForMarkedText { return @[]; }
// inputContext 不覆写：NSView 默认实现按视图第一响应者状态创建并持有视图私有的
// NSTextInputContext（标准做法）。旧实现返回 [NSTextInputContext
// currentInputContext]（进程级共享 context）会让 IME 组合态操作重入/嵌套触发
// AppKit 递归回调（stowUI 闪退根因之一）。其余 NSTextInputClient 协议方法全部保留。
- (NSRect)firstRectForCharacterRange:(NSRange)range actualRange:(NSRange*)actual {
    (void)range;
    if (actual) *actual = range;
    // 候选窗定位：无光标可依，放在视频区顶部中央附近
    NSRect frame = [self convertRect:self.bounds toView:nil];
    NSRect scr = [[self window] convertRectToScreen:frame];
    return NSMakeRect(scr.origin.x + scr.size.width/2, scr.origin.y + scr.size.height - 60, 10, 20);
}
- (NSUInteger)characterIndexForPoint:(NSPoint)point { (void)point; return NSNotFound; }
- (NSAttributedString*)attributedSubstringForProposedRange:(NSRange)range actualRange:(NSRange*)actual {
    (void)range;
    if (actual) *actual = NSMakeRange(NSNotFound, 0);
    return nil;
}

// insertText: 组合确认（选字/回车上屏）后由 IME 调用。完整 NSString → UTF-8
// 暂存（多字符/代理对由 NSString→UTF-8 转换保证正确），再推 EV_KEY_TEXT 通知。
//
// 单 ASCII 字符特判（英文直输语义保持）：无组合态时 IME（或 doCommandBySelector
// 的 insertText: 命令回还）会对普通字母/数字原样回还。此时若仍走「文本注入」
// （EV_KEY_TEXT → SendText），会把字母从「按键事件」降级为「文本注入」，丢失
// keyCode/mods 语义，破坏游戏按键映射。故对单 ASCII：从 keyDown 捕获的原始
// NSEvent（_capEvent）构造与旧直发路径逐字段一致的 evType=5 按键事件——Go 侧
// handleKey 的 sym/scancode 映射、键位映射引擎、textChar 文本注入全部不变；
// 捕获缺失（兜底路径）时才退回文本注入，语义不丢字符。
- (void)insertText:(id)text replacementRange:(NSRange)rep {
    (void)rep;
    _hasMarked = NO; // 组合确认：清组合态标记
    _imeConsumed = YES; // 本次 keyDown 已由 IME 处理，勿再走直发兜底
    _keyDownDelivered = YES; // 本键已向设备送达（按键直发或文本注入），keyUp 照常直发
    NSString *str = [text isKindOfClass:[NSAttributedString class]]
        ? [(NSAttributedString*)text string] : (NSString*)text;
    if ([str length] == 0) return;
    const char* utf8 = [str UTF8String];
    if (!utf8 || !*utf8) return;
    // 单 ASCII（length==1 且 < 0x80）：优先按按键事件直发（与修复前英文直输一致）
    if ([str length] == 1 && [str characterAtIndex:0] < 0x80) {
        if (_keyCaptureValid && _capEvent) {
            NSEvent *e = _capEvent;
            _capEvent = nil; _keyCaptureValid = NO;
            [self pushDirectKeyEvent:e];
            return;
        }
        // 兜底：无捕获事件时以文本注入送达（仍送对字符，仅丢键码语义）
    }
    storeTextEvent(utf8);
    DarwinEvent ev; memset(&ev, 0, sizeof(ev));
    ev.evType = EV_KEY_TEXT;
    pushEventNonStatic(ev);
}

// 组合态中的命令键（候选翻页/取消等）交给 IME 处理后在此吞掉，不回传常规路径。
// 非「insertText:」的命令（如 insertNewline: 之外的编辑命令）视为 IME 已消费；
// 「insertText:」命令由 IME 随后调用 insertText: 处理（其中已置 _imeConsumed）。
// 对英文回还路径：普通键在无组合态时也可能走 doCommandBySelector(insertText:)，
// 随后的 insertText: 调用保证回到单 ASCII 直发语义——此处无需额外处理。
- (BOOL)doCommandBySelector:(SEL)sel {
    (void)sel;
    // 非组合态放行：不置 _imeConsumed 且返回 NO，让 keyDown（ui_darwin.go）
    // 的直发兜底接管——IME 在非组合态发来的编辑类命令（如 deleteBackward:，
    // 即 Backspace）此前被无条件吞掉导致按键丢失；放行后控制键本就在 keyDown
    // 判为非 printable 直发，其余误入此处的编辑命令键也回落直发语义。
    // 组合态（hasMarkedText）保持吞掉：IME 删拼音/候选操作属 IME 内部处理。
    // 英文单 ASCII 回还路径不受影响：insertText: 自行置 _imeConsumed 并直发，
    // 与本方法返回值无关。
    if (!self.hasMarkedText) return NO;
    _imeConsumed = YES;
    return YES;
}
@end

// ─── C API（Go 侧调用，经 ui_darwin_textinput.go 的 cgo 声明）─────────────
// Go 侧读取暂存的已确认文本（一次性读后清空）。
int cGetTextEvent(char* out, int maxOut) {
    return takeTextEvent(out, maxOut);
}
