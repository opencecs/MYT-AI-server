#!/bin/bash
# Build metalrender.dylib for macOS — Metal GPU renderer
# Prerequisites: Xcode Command Line Tools (clang)
# Run from: myt-client-player/ffdecode

set -euo pipefail

SCRIPT_DIR="$(cd "$(dirname "$0")" && pwd)"
SRC="$SCRIPT_DIR/metalrender.m"
OUT="$SCRIPT_DIR/../metalrender.dylib"

echo "=== Building metalrender.dylib (Metal GPU renderer, arm64 + x86_64) ==="

# 单架构编译链接（统一"每架构一次 → lipo 合并"口径，与 build_macos.sh 一致）
ARM_OUT="${OUT%.dylib}_arm64.dylib"
X64_OUT="${OUT%.dylib}_x86_64.dylib"
clang -arch arm64 -std=c11 -ObjC -shared -O2 -o "$ARM_OUT" "$SRC" \
  -framework Metal \
  -framework MetalKit \
  -framework AppKit \
  -framework CoreVideo \
  -framework QuartzCore \
  -framework Foundation
clang -arch x86_64 -std=c11 -ObjC -shared -O2 -o "$X64_OUT" "$SRC" \
  -framework Metal \
  -framework MetalKit \
  -framework AppKit \
  -framework CoreVideo \
  -framework QuartzCore \
  -framework Foundation
lipo -create -output "$OUT" "$ARM_OUT" "$X64_OUT"
rm -f "$ARM_OUT" "$X64_OUT"

if [ -f "$OUT" ]; then
  echo ""
  echo "SUCCESS: $OUT"
  lipo -info "$OUT"
  file "$OUT"
else
  echo ""
  echo "FAILED"
  exit 1
fi
