#!/bin/bash
# dev-cdp.sh — 在 dev.sh 基础上开启 WebView2 CDP 远程调试端口（仅绑 127.0.0.1）。
# 与 dev.sh 差异：①加 CDP 环境变量 ②不杀 node.exe（避免误伤 LXCode 等其他应用）③不清 bin/config 与 bin/data（保留登录态和设备列表）。
set -e

SCRIPT_DIR="$(cd "$(dirname "$0")" && pwd)"
PROJECT_ROOT="$(dirname "$SCRIPT_DIR")"

exec bash "$PROJECT_ROOT/MYT/scripts/dev-cdp.sh" "$@"
