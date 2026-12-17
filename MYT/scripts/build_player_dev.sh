#!/bin/bash
# 构建 go_legacy dev 版（Windows）—— 开启完整日志，用于排查"已连接，等待画面"等现场问题。
#
# 与 build_player_windows.sh（正式构建）的差异：
#   - 不带 -tags production  → log_dev.go 编入：
#       文件日志 <exe 目录>\logs\go_legacy_<vport>.log + 终端 stderr 实时输出
#   - -gcflags=all="-l"      → 禁用内联，panic 调用栈可读
#   - 不加 -w -s             → 保留符号信息
#   - 输出到 dist/go_legacy_dev/（不动 embedded/，不影响主程序构建）
#
# 单文件分发：ffdecode.dll / d3d11render.dll 已 go:embed，运行时自动释放到 exe 同目录。
# 用法（从项目根 pc-client/ 执行）: bash scripts/build_player_dev.sh
set -euo pipefail

SCRIPT_DIR="$(cd "$(dirname "$0")" && pwd)"
MYT_DIR="$(cd "$SCRIPT_DIR/.." && pwd)"
ROOT_DIR="$(cd "$MYT_DIR/.." && pwd)"
PLAYER_DIR="$ROOT_DIR/myt-client-player"

OUT_DIR="$MYT_DIR/dist/go_legacy_dev"
OUT_EXE="$OUT_DIR/go_legacy_dev.exe"
ZIP_PATH="$MYT_DIR/dist/go_legacy_dev.zip"

if [ ! -d "$PLAYER_DIR" ]; then
  echo "[build_player_dev] 找不到子模块 myt-client-player，跳过"
  exit 0
fi

# 定位 Go 工具链。
# Git Bash 的 PATH 查找能匹配 go.exe，但 WSL 的 Linux bash 不会去掉 .exe 后缀，
# 所以 PATH 追加在 WSL 下无效——必须显式找到可执行文件并以全路径调用。
GO_BIN=""
if command -v go >/dev/null 2>&1; then
  GO_BIN="go"
else
  for d in "/mnt/c/Program Files/Go/bin" "/c/Program Files/Go/bin" "$HOME/go/bin"; do
    for b in go.exe go; do
      if [ -x "$d/$b" ]; then GO_BIN="$d/$b"; break 2; fi
    done
  done
fi
if [ -z "$GO_BIN" ]; then
  echo "[build_player_dev] 找不到 Go 工具链（go / go.exe），中止"
  exit 1
fi
GO_VER=$("$GO_BIN" version 2>&1 | head -1)
echo "[build_player_dev] 使用 Go: $GO_BIN ($GO_VER)"

mkdir -p "$OUT_DIR"

# WSL 下 go.exe/powershell.exe 是 Windows 进程，收到的参数不做路径转换：
# 直接传 /mnt/c/... 会被当成 Windows 相对路径，产物写到错误位置。必须转成 Windows 形式。
to_win() {
  if command -v wslpath >/dev/null 2>&1; then
    wslpath -w "$1"
  else
    echo "$1"
  fi
}

echo "[build_player_dev] 构建 go_legacy_dev.exe (Windows, 日志开启)..."
cd "$PLAYER_DIR"
CGO_ENABLED=0 GOOS=windows GOARCH=amd64 \
  "$GO_BIN" build -gcflags=all="-l" -o "$(to_win "$OUT_EXE")" .

SIZE=$(wc -c < "$OUT_EXE")
if [ "$SIZE" -lt 5000000 ]; then
  echo "[build_player_dev] 产物过小 ($SIZE bytes)，构建可能不完整"
  exit 1
fi
echo "[build_player_dev] -> $OUT_EXE OK ($SIZE bytes)"

# 生成使用说明 + 日志速查
cat > "$OUT_DIR/使用说明.txt" <<'EOF'
go_legacy_dev.exe — 投屏播放器 dev 版（Windows，完整日志）
================================================================

【准备】
1. 先在 MYT 里停掉同一台设备的投屏
   （RTSP 单会话：两个进程抢同一容器会 454 互踢）。
2. 把 go_legacy_dev.exe 放到任意纯英文路径目录，在该目录打开 cmd。

【获取准确参数】
3. MYT 主日志（MYT 安装目录\logs\myt.log）搜"启动"关键字，
   例如：[screencast] 启动 C:\...\go_legacy.exe [-ip 10.x.x.x -vport 30003 -cport 30004 -rtsp_tcp -playarg ...]
4. 执行（换成你自己的 ip/vport/cport）：
   go_legacy_dev.exe -ip <设备IP> -vport <视频端口> -cport <控制端口> -rtsp_tcp
   （playarg 默认已含 imagelevel#1#platform#1#heartbeat#5，不用加）

【日志输出】
- 当前目录\logs\go_legacy_<vport>.log（自动创建，如 logs\go_legacy_30003.log）
- 终端实时同步输出
- 首次运行会把 ffdecode.dll / d3d11render.dll 释放到 exe 同目录

【正常流程（对照用）】
  [main] go_legacy starting at ...
  [perf] loadFFDecode: Nms                     ← ffdecode.dll 加载
  [ui] D3D11 renderer created                  ← GPU 渲染器就绪
  [decode] H264 decoder created (FFmpeg, ...)  ← 解码器就绪
  [rtsp] PLAY ok, streaming                    ← RTSP 开始推流
  [app] setConnState: state=2 connected=true   ← 到这一步显示"已连接"
  ...
  [decode] first frame decoded (WxH, ...)      ← 首帧到达，出画面

【常见故障特征（卡在"已连接，等待画面..."时）】
  [app] decoder init failed ... (video will not render)
      → ffdecode.dll 加载/初始化失败（看同目录 DLL 是否释放完整，重试或重下）
  [ui] D3D11 renderer failed ... falling back to GDI
      → GPU 失败回退 GDI（画面可能仍会出，性能差）
  [ui] GDI init failed
      → 两种渲染器都失败，画面永远出不了
  [h264 ...] non-existing PPS 0 referenced / no frame! 大量刷屏，
     同时 [app] request keyframe #N 一直发不出效
      → 设备只发 P 帧没发关键帧头（SPS/PPS），设备端编码/推流问题
  [app] no first frame after 12s ... forcing reconnect
      → 12s 无首帧自动强制重连（循环出现说明上面某条问题持续存在）
  [rtsp] connection refused / timeout
      → 网络或端口不对（对照 myt.log 核实 vport）
  session kicked by another client (454)
      → 被其他客户端挤掉，关掉另一边

【排查开关：强制软解】
  怀疑硬解（D3D11VA）问题时，加 -hwaccel=false：
  go_legacy_dev.exe -ip <设备IP> -vport <视频端口> -cport <控制端口> -rtsp_tcp -hwaccel=false
  日志会显示 [decode] -hwaccel=false，使用软件解码
  - 软解出画面   → 硬解/GPU 驱动问题
  - 软解仍不出   → 设备推流或解码库问题

【完事之后】
把 go_legacy_<vport>.log 前 50 行发给研发。
EOF

# 打包 zip（exe + 说明），方便传输。WSL 的 PATH 里通常没有 powershell.exe，用绝对路径兜底
PS_BIN=""
if command -v powershell.exe >/dev/null 2>&1; then
  PS_BIN="powershell.exe"
elif [ -x "/mnt/c/Windows/System32/WindowsPowerShell/v1.0/powershell.exe" ]; then
  PS_BIN="/mnt/c/Windows/System32/WindowsPowerShell/v1.0/powershell.exe"
elif [ -x "/c/Windows/System32/WindowsPowerShell/v1.0/powershell.exe" ]; then
  PS_BIN="/c/Windows/System32/WindowsPowerShell/v1.0/powershell.exe"
fi
if [ -n "$PS_BIN" ]; then
  "$PS_BIN" -NoProfile -Command "Compress-Archive -Path '$(to_win "$OUT_EXE")','$(to_win "$OUT_DIR/使用说明.txt")' -DestinationPath '$(to_win "$ZIP_PATH")' -Force"
  echo "[build_player_dev] 完成 -> $ZIP_PATH"
else
  echo "[build_player_dev] 警告: 找不到 powershell，跳过打包。请手动压缩 $OUT_DIR 目录"
fi
