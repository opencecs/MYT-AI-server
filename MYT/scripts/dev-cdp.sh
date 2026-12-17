#!/bin/bash
# dev-cdp.sh — 兼容薄壳：CDP 能力已合入 dev.sh（默认开启，端口 9333）。
# 保留本脚本避免破坏既有用法与文档，直接转发到 dev.sh（参数原样透传）。
set -e

SCRIPT_DIR="$(cd "$(dirname "$0")" && pwd)"
PROJECT_DIR="$(dirname "$SCRIPT_DIR")"

exec bash "${PROJECT_DIR}/scripts/dev.sh" "$@"
