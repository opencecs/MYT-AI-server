#!/bin/bash
# clean-tebox.sh —— tebox 全量根除脚本（设备端，由 PC 客户端经 SSH+SFTP 上传执行）
#
# 清理范围（只动 tebox 体系，其余不动）：
#   1. 容器：tebox 四合一基座 + 所有 tebox-cm-* 云机容器（rm -f，含运行状态）
#   2. 镜像：tebox-bundle 全部 tag + mytos/dobox 基座 + suyunfei tebox/dobox
#            + docker.opencecs.com/tebox-admin
#   3. 目录：/mmc/tebox（含云机 userdata）、/mmc/tebox-images
#   4. 残留：板上直跑的 QEMU 进程（pkill 兜底）+ docker dangling 层
#   5. 宿主 SDK 残留：/home/user/tobox_player 安装目录 + crontab run.sh 自启条目 + 残留进程
#
# 退出码：0=无残留根除完成；1=仍有容器/镜像/目录残留。

set -u

log()  { printf '==> %s\n' "$*"; }
step() { printf '[%d/7] %s\n' "$1" "$2"; }
exec_cmd() { printf '[EXEC] %s\n' "$1" && eval "$1" || printf '[SKIP] %s\n' "$1"; }

echo "========== tebox 全量根除开始 =========="

step 1 "删除容器（tebox 基座 + tebox-cm-* 云机）"
exec_cmd "docker rm -f tebox 2>/dev/null || true"
# 使用 POSIX while read 循环替代 xargs -r，兼容 Alpine BusyBox xargs
exec_cmd "docker ps -aq --filter name=tebox-cm- 2>/dev/null | while IFS= read -r id; do [ -n \"\$id\" ] && docker rm -f \"\$id\"; done"

step 2 "删除镜像（tebox-bundle / dobox / tebox-admin 等）"
exec_cmd "docker images --format '{{.Repository}}:{{.Tag}}' 2>/dev/null | grep -E '^((docker\.opencecs\.com/)?tebox-bundle:|docker\.opencecs\.com/tebox-admin:|registry\.cn-guangzhou\.aliyuncs\.com/mytos/dobox:|registry\.suyunfei\.com/(tebox|dobox):)' | while IFS= read -r img; do [ -n \"\$img\" ] && docker rmi -f \"\$img\"; done"

step 3 "删除数据目录（/mmc/tebox 含云机 userdata、/mmc/tebox-images）"
# 仅卸载挂载点落在 /mmc/tebox 或 /mmc/tebox-images 及其子路径下的挂载（绝不动 /mmc 本身），
# 防止手工 bind 挂载导致 rm -rf 误删源盘数据或因 Device or resource busy 残留。
unmount_tebox_mounts() {
  local mp
  awk '{print $2}' /proc/mounts 2>/dev/null \
    | grep -E '^/mmc/tebox(-images)?(/|$)' \
    | awk '{print length, $0}' | sort -rn | cut -d' ' -f2- \
    | while IFS= read -r mp; do
        [ -n "$mp" ] && exec_cmd "umount \"$mp\" 2>/dev/null || umount -l \"$mp\" 2>/dev/null || true"
      done
}
unmount_tebox_mounts
exec_cmd "rm -rf /mmc/tebox /mmc/tebox-images"

step 4 "清理 QEMU 残留进程"
exec_cmd "pkill -f 'qemu-system-aarch64.*tebox' 2>/dev/null || true"

step 5 "prune docker dangling 层"
exec_cmd "docker image prune -f"

step 6 "清理宿主 SDK 残留（tobox_player 目录 / crontab 自启 / 残留进程）"
exec_cmd "rm -rf /home/user/tobox_player"
# 仅在存在匹配行时才更新 crontab，并同时检查 root 与 user，避免误写入空 crontab
clean_crontab_for() {
  local user_flag="$1"
  local cur
  cur=$(crontab $user_flag -l 2>/dev/null || true)
  if printf '%s\n' "$cur" | grep -Fq '/home/user/tobox_player/run.sh'; then
    printf '%s\n' "$cur" | grep -Fv '/home/user/tobox_player/run.sh' | crontab $user_flag - || true
  fi
}
clean_crontab_for ""
clean_crontab_for "-u user"
exec_cmd "pkill -f '(^|/)tobox_player$' 2>/dev/null || true; pkill -f '/home/user/tobox_player/run.sh$' 2>/dev/null || true; true"

step 7 "校验残留"
HAS_RESIDUE=0
RESIDUE=$(docker ps -a --format '{{.Names}}' 2>/dev/null | grep -i tebox || true)
if [ -n "$RESIDUE" ]; then
  printf '[RESIDUE] 容器残留: %s\n' "$RESIDUE"
  HAS_RESIDUE=1
else
  echo "[OK] tebox 容器无残留"
fi
RESIDUE=$(docker images --format '{{.Repository}}:{{.Tag}}' 2>/dev/null | grep -i tebox || true)
if [ -n "$RESIDUE" ]; then
  printf '[RESIDUE] 镜像残留: %s\n' "$RESIDUE"
  HAS_RESIDUE=1
else
  echo "[OK] tebox 镜像无残留"
fi
if [ -d /mmc/tebox ] || [ -d /mmc/tebox-images ]; then
  echo "[RESIDUE] 目录残留: /mmc/tebox 或 /mmc/tebox-images 仍存在"
  HAS_RESIDUE=1
else
  echo "[OK] 数据目录已删除"
fi

if [ "$HAS_RESIDUE" -ne 0 ]; then
  echo "========== tebox 根除未彻底（存在残留） =========="
  exit 1
fi

echo "========== tebox 全量根除完成 =========="
