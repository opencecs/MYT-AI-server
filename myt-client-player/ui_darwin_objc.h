// ui_darwin_objc.h — darwin 播放器 C/ObjC 侧共享声明。
// ui_darwin.go（cgo 前导码）与 ui_darwin_textinput.m 是两个独立编译单元
//（go 工具链把 .m 单独用 -x objective-c 编译，不与 cgo 前导码合并），
// 两侧共同需要的类型/事件码/事件队列接口统一在此声明，#include 引用，
// 避免重复定义。
#ifndef UI_DARWIN_OBJC_H
#define UI_DARWIN_OBJC_H

#import <Cocoa/Cocoa.h>
#import <pthread.h>

// ─── 事件码（C/Go 共享约定，Go 侧 C.EV_* 常量来自 ui_darwin.go 的 #define 区）──
#define EV_KEY_TEXT   16
#define MAX_TEXT_EVENT 128

// ─── 事件结构体（C/Go 共享固定布局，勿改字段顺序）──────────────────────────
typedef struct {
    int evType;
    float x, y;
    int button, keycode, mods;
    unsigned int unicode;
    unsigned int textChar; // actual typed character from [e characters]
    float scrollDX, scrollDY;
    int width, height;
    int intArg;
    int buttonState; // mouse button state for move events
} DarwinEvent;

// MetalView 接口（实现在 ui_darwin.go 的 @implementation；IME 分类实现在
// ui_darwin_textinput.m）。_hasMarked 是 IME 组合态标记：setMarkedText: 置位、
// insertText:/unmarkText: 清除——组合态期间 keyDown 吞键。
// keyDown 普通字符键一律先 interpretKeyEvents 交给 IME（context 由
// interpretKeyEvents 自行管理，不覆写 inputContext）；_imeConsumed 由
// insertText:/setMarkedText: 置位（IME 已处理本键，含拼音组合态只更新组合串
// 不回还文本的情形），keyDown 据此避免对直发事件二次合成；_keyDownDelivered
// 由 pushDirectKeyEvent/insertText: 置位，keyUp 据此决定是否直发（IME 吞掉的
// keyDown 其 keyUp 一并抑制）；
// _capEvent/_keyCaptureValid 是 keyDown 捕获的原始按键事件，insertText: 对单
// ASCII 文本据此构造「按键直发」事件（保 keyCode/mods 语义，见 textinput.m）。
@interface MetalView : NSView {
    int _lastW, _lastH;
    BOOL _hasMarked;
    BOOL _imeConsumed;
    BOOL _keyDownDelivered; // 本 keyDown 是否已向设备送达（keyUp 直发的判据）
    BOOL _keyCaptureValid;
    NSEvent *_capEvent;
}
// 按键直发（实现在 ui_darwin.go 的 @implementation，pushEvent 定义也在该 TU）：
// 把原始 keyDown 合成为 evType=5 按键事件入队（英文单 ASCII 回还路径用，
// 保 keyCode/mods 语义与修复前直发一致）。
- (void)pushDirectKeyEvent:(NSEvent *)e;
@end

// ─── IME 确认文本暂存（实现在 ui_darwin_textinput.m）──────────────────────
// DarwinEvent 塞不下多字符文本：insertText: 先把 UTF-8 存进暂存区，再推一条
// EV_KEY_TEXT 通知事件（只做通知），Go 侧 processEvents 收到后取走文本。
void storeTextEvent(const char* utf8);
int takeTextEvent(char* out, int maxOut);

#endif // UI_DARWIN_OBJC_H
