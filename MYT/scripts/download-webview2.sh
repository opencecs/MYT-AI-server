#!/bin/bash
# 下载微软官方 WebView2 Runtime x64 离线独立安装包（Evergreen Standalone Installer）
# 输出位置：MYT/build/windows/nsis/MicrosoftEdgeWebView2RuntimeInstallerX64.exe
#
# 用法：
#   bash MYT/scripts/download-webview2.sh          # 本地已有有效文件（>100MB）则直接复用
#   bash MYT/scripts/download-webview2.sh --force  # 强制重新下载微软最新版
set -e

SCRIPT_DIR="$(cd "$(dirname "$0")" && pwd)"
PROJECT_DIR="$(dirname "$SCRIPT_DIR")"
OUT_DIR="${PROJECT_DIR}/build/windows/nsis"
OUT_FILE="${OUT_DIR}/MicrosoftEdgeWebView2RuntimeInstallerX64.exe"
TMP_FILE="${OUT_FILE}.downloading"

# 微软官方 Evergreen Standalone x64 永久直链（LinkId=2124701；注意 2124703 是 1.8MB 在线引导器，别混用）
DOWNLOAD_URL="https://go.microsoft.com/fwlink/?linkid=2124701"
# 离线完整安装包体积通常在 150MB~180MB，低于 100MB 视为在线引导器或损坏文件
MIN_SIZE_BYTES=$((100 * 1024 * 1024))

FORCE=0
for arg in "$@"; do
  if [ "$arg" = "--force" ] || [ "$arg" = "-f" ]; then
    FORCE=1
  fi
done

file_size() {
  local f="$1"
  if stat -c%s "$f" 2>/dev/null; then
    return 0
  fi
  wc -c < "$f" | tr -d ' '
}

validate_installer() {
  local f="$1"
  if [ ! -f "$f" ]; then
    return 1
  fi
  local sz
  sz=$(file_size "$f")
  if [ -z "$sz" ] || [ "$sz" -lt "$MIN_SIZE_BYTES" ]; then
    return 1
  fi
  # 校验 PE 魔数 "MZ"（前 2 字节 4d 5a）
  local magic
  magic=$(head -c 2 "$f" 2>/dev/null || true)
  if [ "$magic" != "MZ" ]; then
    return 1
  fi
  return 0
}

mkdir -p "$OUT_DIR"

if [ "$FORCE" -eq 0 ] && validate_installer "$OUT_FILE"; then
  sz=$(file_size "$OUT_FILE")
  echo "[webview2] 复用本地离线安装包: ${OUT_FILE} ($((sz / 1024 / 1024)) MB)"
  exit 0
fi

# 支持 CI 通过环境变量指向预缓存离线包，避免每次构建重复下载
if [ "$FORCE" -eq 0 ] && [ -n "${WEBVIEW2_OFFLINE_INSTALLER_PATH:-}" ] && validate_installer "${WEBVIEW2_OFFLINE_INSTALLER_PATH}"; then
  cp -f "${WEBVIEW2_OFFLINE_INSTALLER_PATH}" "$OUT_FILE"
  sz=$(file_size "$OUT_FILE")
  echo "[webview2] 已从缓存复制离线安装包: ${WEBVIEW2_OFFLINE_INSTALLER_PATH} -> ${OUT_FILE} ($((sz / 1024 / 1024)) MB)"
  exit 0
fi

echo "[webview2] 正在下载微软官方 WebView2 Runtime x64 离线安装包..."
echo "[webview2] URL: ${DOWNLOAD_URL}"
rm -f "$TMP_FILE"

if command -v curl &>/dev/null; then
  curl -fL --retry 3 --retry-delay 2 --progress-bar -o "$TMP_FILE" "$DOWNLOAD_URL"
elif command -v powershell.exe &>/dev/null; then
  TMP_WIN=$(cygpath -w "$TMP_FILE" 2>/dev/null || echo "$TMP_FILE")
  powershell.exe -NoProfile -Command "[Net.ServicePointManager]::SecurityProtocol = [Net.SecurityProtocolType]::Tls12; Invoke-WebRequest -Uri '${DOWNLOAD_URL}' -OutFile '${TMP_WIN}' -UseBasicParsing"
else
  echo "[webview2] 错误：未找到 curl 或 powershell.exe，无法下载"
  exit 1
fi

if ! validate_installer "$TMP_FILE"; then
  sz=0
  [ -f "$TMP_FILE" ] && sz=$(file_size "$TMP_FILE")
  rm -f "$TMP_FILE"
  echo "[webview2] 错误：下载的文件校验失败（大小=${sz} bytes，期望 >100MB 的 PE 安装程序）"
  exit 1
fi

mv -f "$TMP_FILE" "$OUT_FILE"
sz=$(file_size "$OUT_FILE")
echo "[webview2] 下载完成: ${OUT_FILE} ($((sz / 1024 / 1024)) MB)"
