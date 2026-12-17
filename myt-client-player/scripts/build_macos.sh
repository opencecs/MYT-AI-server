#!/usr/bin/env bash
# 一键编译 go_legacy (macOS) 的所有依赖 dylib + Go 主程序
# 用法: bash scripts/build_macos.sh
# 前置: Xcode Command Line Tools, brew install ffmpeg (或 third_party FFmpeg)

set -euo pipefail

SCRIPT_DIR="$(cd "$(dirname "$0")" && pwd)"
PROJECT_ROOT="$(cd "$SCRIPT_DIR/.." && pwd)"
FFDECODE_DIR="$PROJECT_ROOT/ffdecode"

echo "=========================================="
echo "  go_legacy (macOS) 一键编译"
echo "=========================================="
echo "项目根目录: $PROJECT_ROOT"
echo ""

# ---- 1. 编译 ffdecode.dylib ----
echo "[1/3] 编译 ffdecode.dylib ..."
bash "$FFDECODE_DIR/build_macos.sh"
echo ""

# ---- 2. 编译 metalrender.dylib ----
echo "[2/3] 编译 metalrender.dylib ..."
bash "$FFDECODE_DIR/build_metal.sh"
echo ""

# ---- 3. 编译 go_legacy (Go, arm64 + x86_64 → Universal) ----
echo "[3/3] 编译 go_legacy (Universal: arm64 + x86_64) ..."
cd "$PROJECT_ROOT"
# -stack_size 0x4000000 (64MB)：扩容主线程栈。AppKit 主事件线程([NSApp run])固定
# 在进程主线程上，音频 oto/CoreAudio 与 runAppLoop 并发时 libobjc 深调用链可能
# 撞穿默认 8MB 主线程栈的 guard 页导致 SIGSEGV（真机投屏场景 11 次同型崩溃）。
# 两个架构的 extldflags 均保留。
# x86_64 为交叉编译（本机 arm64）：cgo 的 darwin/amd64 依赖 CC="clang -arch x86_64"。
# dylib embed 产物本身已是 Universal，两个架构的 Go 编译共用同一份。
LDFLAGS="-w -s -extldflags=-Wl,-stack_size,0x4000000"

echo "  -> arm64 ..."
CGO_ENABLED=1 GOOS=darwin GOARCH=arm64 \
  go build -trimpath -ldflags="$LDFLAGS" -o go_legacy_arm64 .
echo "  -> x86_64 ..."
CGO_ENABLED=1 GOOS=darwin GOARCH=amd64 \
  CC="clang -arch x86_64" \
  go build -trimpath -ldflags="$LDFLAGS" -o go_legacy_amd64 .

lipo -create -output go_legacy go_legacy_arm64 go_legacy_amd64
rm -f go_legacy_arm64 go_legacy_amd64
echo "  -> go_legacy OK (Universal)"
lipo -info "$PROJECT_ROOT/go_legacy"
echo "  -> $(stat -f%z "$PROJECT_ROOT/go_legacy") bytes"
echo ""

# ---- 4. 复制到 MYT ----
MYT_ROOT="$(cd "$PROJECT_ROOT/../MYT" 2>/dev/null && pwd)" || MYT_ROOT=""
if [ -d "$MYT_ROOT" ]; then
    echo "[额外] 复制到 MYT ..."
    mkdir -p "$MYT_ROOT/bin" "$MYT_ROOT/embedded"
    cp "$PROJECT_ROOT/go_legacy" "$MYT_ROOT/bin/go_legacy"
    cp "$PROJECT_ROOT/go_legacy" "$MYT_ROOT/embedded/go_legacy"
    echo "  -> MYT/bin/go_legacy OK"
    echo "  -> MYT/embedded/go_legacy OK"
fi

echo ""
echo "=========================================="
echo "  全部编译完成!"
echo "=========================================="
