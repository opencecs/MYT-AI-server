//go:build darwin

// ui_darwin_clipboard.m — NSPasteboard 直读写（替代 pbpaste/pbcopy 子进程）。
//
// 为什么不用子进程：pbpaste 无 locale 时回落 C 编码，中文剪贴板内容读出即乱码
//（原 ui_darwin_api.go:43-49 的缺陷）；NSPasteboard API 返回 NSString，
// UTF8String 显式转 UTF-8，编码确定。
//
// 线程模型：NSPasteboard 是 AppKit API，官方要求在主线程访问。调用方
//（Ctrl+V 分支 / app_dispatch.go 的 host.ReadClipboardText()）都跑在 Go
// goroutine（非主线程），因此这里统一 dispatch_sync 到主线程执行——调用方
// 阻塞等待结果，语义与原同步函数一致。注意：Go 侧 renderLoop 每 tick 的
// processEvents 也在非主线程，与本函数无共享状态，dispatch_sync 由主线程
// run loop 消化，不会死锁（主线程 runAppLoop 的事件循环始终在跑）。

#import <Cocoa/Cocoa.h>

// 读剪贴板纯文本 → UTF-8。返回 malloc 的 C 字符串（调用方 free），空剪贴板
// 返回 NULL。
char* darwinPasteboardRead(void) {
    __block char* result = NULL;
    dispatch_sync(dispatch_get_main_queue(), ^{
        NSPasteboard* pb = [NSPasteboard generalPasteboard];
        NSString* s = [pb stringForType:NSPasteboardTypeString];
        if (s.length == 0) { result = NULL; return; }
        const char* utf8 = s.UTF8String;
        if (!utf8) { result = NULL; return; }
        result = strdup(utf8);
    });
    return result;
}

// 写剪贴板纯文本（UTF-8 C 字符串）。成功返回 0，失败返回 -1。
int darwinPasteboardWrite(const char* utf8) {
    if (!utf8) return -1;
    __block int result = 0;
    dispatch_sync(dispatch_get_main_queue(), ^{
        NSPasteboard* pb = [NSPasteboard generalPasteboard];
        NSString* s = [NSString stringWithUTF8String:utf8];
        if (!s) { result = -1; return; }
        [pb clearContents];
        BOOL ok = [pb setString:s forType:NSPasteboardTypeString];
        result = ok ? 0 : -1;
    });
    return result;
}
