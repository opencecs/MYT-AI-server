#!/bin/bash
# Build FFmpeg 8.1 macOS x86_64 static libs (minimal: h264/aac decode + swscale/swresample + VideoToolbox)
# Output: third_party/ffmpeg-8.1/lib/macos_x86_64/{libavcodec,libavutil,libswscale,libswresample}.a
# (静态库不入库，本脚本入库；产物用于 build_macos.sh 产出 x86_64/Universal dylib)
#
# 参数口径与 macos_arm64 构建一致（从旧 libavutil.a 的 avutil_configuration 字符串提取），
# 仅将 --arch 改为 x86_64 并调整 prefix：
#   --enable-cross-compile --target-os=darwin --arch=x86_64 --enable-static --disable-shared
#   --disable-debug --disable-doc --disable-programs --disable-network --disable-autodetect
#   --disable-everything --enable-decoder=h264 --enable-decoder=aac --enable-parser=h264,aac
#   --enable-demuxer=h264,aac,rawvideo --enable-protocol=file --enable-swscale
#   --enable-videotoolbox --enable-hwaccel=h264_videotoolbox
#
# Run from: myt-client-player/ffdecode   (本脚本可在 arm64 Mac 上交叉编译 x86_64)
# Re-run:   FORCE=1 bash build_ffmpeg_x86_64.sh   强制重建（默认产物已存在则跳过）

set -euo pipefail

SCRIPT_DIR="$(cd "$(dirname "$0")" && pwd)"
FF_VER="8.1"
OUT_LIB_DIR="$SCRIPT_DIR/third_party/ffmpeg-8.1/lib/macos_x86_64"
SRC_DIR="${FFMPEG_SRC_DIR:-/tmp/ffmpeg-n8.1}"          # 源码树（复用/下载解压）
BUILD_ROOT="${FFMPEG_BUILD_ROOT:-/tmp/ffmpeg-macos-x86_64}"
TARBALL_URL="https://ffmpeg.org/releases/ffmpeg-${FF_VER}.tar.xz"
JOBS="$(sysctl -n hw.ncpu 2>/dev/null || echo 4)"

if [ -f "$OUT_LIB_DIR/libavcodec.a" ] && [ "${FORCE:-0}" != "1" ]; then
  echo "SKIP: x86_64 libs already exist at $OUT_LIB_DIR (FORCE=1 to rebuild)"
  exit 0
fi

# ── nasm 检测：x86_64 构建默认启用汇编，无 nasm 则降级 --disable-x86asm ──
ASM_FLAGS=()
if command -v nasm >/dev/null 2>&1; then
  echo "Using nasm: $(command -v nasm)"
else
  echo "WARN: nasm not found → --disable-x86asm (纯 C 实现，h264 软解速度略降，功能不受影响)"
  ASM_FLAGS=(--disable-x86asm)
fi

# ── 源码：优先复用 /tmp 已有树，否则下载 n8.1 tarball ──
if [ ! -f "$SRC_DIR/configure" ]; then
  echo "=== Downloading FFmpeg ${FF_VER} source ==="
  TARBALL="/tmp/ffmpeg-${FF_VER}.tar.xz"
  curl -fL --retry 3 -o "$TARBALL" "$TARBALL_URL"
  rm -rf "$SRC_DIR"
  mkdir -p "$SRC_DIR"
  tar -xJf "$TARBALL" -C "$SRC_DIR" --strip-components=1
fi

# ── 构建目录（out-of-tree，源码树保持干净可复用）──
BUILD_DIR="$BUILD_ROOT/build"
rm -rf "$BUILD_DIR"
mkdir -p "$BUILD_DIR"

echo "=== Configure (x86_64, minimal) ==="
CC="clang -arch x86_64" \
"$SRC_DIR/configure" \
  --prefix="$BUILD_ROOT/dist" \
  --enable-cross-compile \
  --target-os=darwin \
  --arch=x86_64 \
  --enable-static \
  --disable-shared \
  --disable-debug \
  --disable-doc \
  --disable-programs \
  --disable-network \
  --disable-autodetect \
  --disable-everything \
  --enable-decoder=h264 \
  --enable-decoder=aac \
  --enable-parser=h264,aac \
  --enable-demuxer=h264,aac,rawvideo \
  --enable-protocol=file \
  --enable-swscale \
  --enable-videotoolbox \
  --enable-hwaccel=h264_videotoolbox \
  "${ASM_FLAGS[@]}" 2>&1 | tail -20

echo "=== Build (-j$JOBS) ==="
make -C "$BUILD_DIR" -j"$JOBS" 2>&1 | tail -5

echo "=== Install libs → $OUT_LIB_DIR ==="
mkdir -p "$OUT_LIB_DIR"
for lib in libavcodec libavutil libswscale libswresample; do
  cp "$BUILD_DIR/$lib/$lib.a" "$OUT_LIB_DIR/"
done

echo ""
echo "SUCCESS: x86_64 static libs at $OUT_LIB_DIR"
for f in "$OUT_LIB_DIR"/*.a; do
  printf '%s: ' "$(basename "$f")"
  lipo -info "$f"
done
echo "configuration: $(strings "$OUT_LIB_DIR/libavutil.a" | grep -m1 -- '--arch=x86_64' | head -c 400)"
