#!/bin/bash
# 构建 go_legacy.exe（投屏播放器子模块，Windows 平台）并复制到 MYT/embedded/
# 子模块为纯 Go（零 CGO）：purego 加载 ffdecode.dll + D3D11，无需 mingw。
# 用法: bash scripts/build_player_windows.sh
set -euo pipefail

SCRIPT_DIR="$(cd "$(dirname "$0")" && pwd)"
PROJECT_DIR="$(cd "$SCRIPT_DIR/.." && pwd)"
PLAYER_DIR="$(cd "$PROJECT_DIR/../myt-client-player" 2>/dev/null && pwd)"

if [ ! -d "$PLAYER_DIR" ]; then
  echo "[build_player_windows] 找不到子模块 myt-client-player，跳过"
  exit 0
fi

# Git for Windows 的 bash 不设置 USER（只有 USERNAME），set -u 下 `${USER}` 会直接报
# "USER: unbound variable" 中止 dev.sh，这里统一取一个可用的用户名
WIN_USER="${USER:-${USERNAME:-$(id -un)}}"

# 确保 Windows Go 工具链和 Go 工具在 PATH 中（Git Bash/WSL 模式下可能缺失）
for d in "$HOME/go/bin" "/c/Users/${WIN_USER}/go/bin" "/mnt/c/Users/${WIN_USER}/go/bin" \
         "/c/Program Files/Go/bin" "/mnt/c/Program Files/Go/bin" "C:/Program Files/Go/bin"; do
  [ -d "$d" ] && export PATH="$PATH:$d"
done

echo "[build_player_windows] 构建 go_legacy.exe (Windows) ..."
cd "$PLAYER_DIR"
# 子模块零 CGO：purego 加载 ffdecode.dll，D3D11 渲染走 syscall，无需 mingw
CGO_ENABLED=0 GOOS=windows GOARCH=amd64 go build -trimpath -ldflags="-w -s" -o go_legacy.exe .
echo "  -> go_legacy.exe OK ($(stat -c%s go_legacy.exe 2>/dev/null || stat -f%z go_legacy.exe) bytes)"

# 复制到 MYT/embedded/（go:embed 编译需要）
EMBEDDED_DIR="$PROJECT_DIR/embedded"
mkdir -p "$EMBEDDED_DIR"
cp -f "$PLAYER_DIR/go_legacy.exe" "$EMBEDDED_DIR/go_legacy.exe"
echo "[build_player_windows] 已复制到 $EMBEDDED_DIR/go_legacy.exe"
