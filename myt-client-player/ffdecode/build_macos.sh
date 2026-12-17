#!/bin/bash
# Build universal (arm64 + x86_64) dylibs for macOS — FFmpeg + VideoToolbox
# Prerequisites: Xcode Command Line Tools (clang);
#   FFmpeg arm64  static libs: third_party/ffmpeg-8.1/lib/macos_arm64
#   FFmpeg x86_64 static libs: third_party/ffmpeg-8.1/lib/macos_x86_64
#   （x86_64 库用 build_ffmpeg_x86_64.sh 构建；脚本见同目录，产物不入库）
# Run from: myt-client-player/ffdecode
#
# 说明：clang 无法一次链接两套不同架构的静态库，因此每个 dylib 按
# "每架构编译链接一次 → lipo -create 合并" 产出 Universal 版本。
# 如只构建单架构，可用 ONLY_ARCH=arm64（或 x86_64）跳过另一架构。

set -euo pipefail

SCRIPT_DIR="$(cd "$(dirname "$0")" && pwd)"
MAC_LIB="$SCRIPT_DIR/third_party/ffmpeg-8.1"

ARCHS=()
if [ "${ONLY_ARCH:-}" = "arm64" ]; then
  ARCHS=(arm64)
elif [ "${ONLY_ARCH:-}" = "x86_64" ]; then
  ARCHS=(x86_64)
else
  ARCHS=(arm64 x86_64)
fi

# 校验目标架构的 FFmpeg 静态库齐备（Mach-O 归档；Windows COFF 归档在 lib/*.a，macOS 不能用）
for ARCH in "${ARCHS[@]}"; do
  MAC_LIBDIR="$MAC_LIB/lib/macos_${ARCH}"
  if [ ! -d "$MAC_LIB/include" ] || [ ! -f "$MAC_LIBDIR/libavcodec.a" ]; then
    echo "ERROR: FFmpeg macOS ${ARCH} static libs not found at $MAC_LIBDIR"
    echo "       x86_64 libs: run ./build_ffmpeg_x86_64.sh first"
    echo "       Windows COFF archives at lib/*.a cannot be linked on macOS."
    exit 1
  fi
done

# ── build_dylib ARCH OUT SRC... CLANG_ARGS... ──
# 单架构编译链接 <OUT>_<ARCH>（x86_64 链接时替换为 macos_x86_64 库路径），最后 lipo 合并
build_dylib() {
  local ARCH="$1"; shift
  local OUT="$1"; shift
  local PER_ARCH="${OUT%.dylib}_${ARCH}.dylib"
  local CLANG_ARGS=("$@")
  # x86_64：把 macos_arm64 静态库路径替换为 macos_x86_64
  if [ "$ARCH" = "x86_64" ]; then
    CLANG_ARGS=("${CLANG_ARGS[@]//macos_arm64/macos_x86_64}")
  fi
  echo "--- [$ARCH] $(basename "$OUT") ---"
  clang -arch "$ARCH" "${CLANG_ARGS[@]}" -o "$PER_ARCH"
  lipo -info "$PER_ARCH"
}

lipo_merge() {
  local OUT="$1"; shift
  if [ "$#" -eq 1 ]; then
    cp -f "$1" "$OUT"
  else
    lipo -create -output "$OUT" "$@"
  fi
  echo "=== $(basename "$OUT") (Universal) ==="
  lipo -info "$OUT"
  rm -f "$@"
}

# ─── ffdecode.dylib：FFmpeg 静态链接 + VideoToolbox ───
OUT_FF="$SCRIPT_DIR/../ffdecode.dylib"
echo "=== Building ffdecode.dylib (arm64 + x86_64, FFmpeg static) ==="
FF_ARGS=(
  -std=c11 -shared -O2
  "$SCRIPT_DIR/ffdecode.c"
  -I"$MAC_LIB/include"
  "$MAC_LIB/lib/macos_arm64/libavcodec.a"
  "$MAC_LIB/lib/macos_arm64/libswscale.a"
  "$MAC_LIB/lib/macos_arm64/libswresample.a"
  "$MAC_LIB/lib/macos_arm64/libavutil.a"
  -framework VideoToolbox
  -framework CoreFoundation
  -framework CoreMedia
  -framework CoreVideo
  -framework Security
  -framework Foundation
  -framework AudioToolbox
  -lbz2 -lz -liconv
)
FF_PER_ARCH=()
for ARCH in "${ARCHS[@]}"; do
  build_dylib "$ARCH" "$OUT_FF" "${FF_ARGS[@]}"
  FF_PER_ARCH+=("${OUT_FF%.dylib}_${ARCH}.dylib")
done
lipo_merge "$OUT_FF" "${FF_PER_ARCH[@]}"

# ─── camerapush.dylib：摄像头/麦克风采集 + H264/AAC 硬编码（纯系统框架） ───
OUT_CAM="$SCRIPT_DIR/../camerapush.dylib"
echo "=== Building camerapush.dylib (arm64 + x86_64, AVFoundation capture) ==="
CAM_ARGS=(
  -std=c11 -ObjC -shared -O2
  "$SCRIPT_DIR/camerapush.m"
  "$SCRIPT_DIR/camerapush_video.m"
  "$SCRIPT_DIR/camerapush_audio.m"
  "$SCRIPT_DIR/camerapush_screen.m"
  "$SCRIPT_DIR/camerapush_sck.m"
  -framework AVFoundation
  -framework AppKit
  -framework CoreMedia
  -framework CoreVideo
  -framework CoreGraphics
  -framework VideoToolbox
  -framework AudioToolbox
  -framework Foundation
  -weak_framework ScreenCaptureKit
)
CAM_PER_ARCH=()
for ARCH in "${ARCHS[@]}"; do
  build_dylib "$ARCH" "$OUT_CAM" "${CAM_ARGS[@]}"
  CAM_PER_ARCH+=("${OUT_CAM%.dylib}_${ARCH}.dylib")
done
lipo_merge "$OUT_CAM" "${CAM_PER_ARCH[@]}"

echo ""
echo "SUCCESS: $OUT_FF"
file "$OUT_FF"
echo "SUCCESS: $OUT_CAM"
file "$OUT_CAM"
