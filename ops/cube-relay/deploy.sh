#!/usr/bin/env bash
# 在 Mac 上下载、上传并导入镜像；主机独立完成升级。
set -euo pipefail

load_only=false
if [[ ${1:-} == --load-only ]]; then
    load_only=true
    shift
fi
if [[ $# -ne 1 || ! "$1" =~ ^[a-zA-Z0-9_][a-zA-Z0-9_.-]{0,127}$ ]]; then
    echo "用法：$0 [--load-only] <版本>" >&2
    exit 2
fi
[[ -n ${CUBE_ECS_ID:-} ]] || { echo "请设置环境变量 CUBE_ECS_ID（Cube 应用 ECS 实例 ID）" >&2; exit 2; }
command -v crane >/dev/null 2>&1 || { echo "缺少 crane，请运行 brew install crane" >&2; exit 1; }
command -v workbench >/dev/null 2>&1 || { echo "缺少 Workbench CLI，请先安装并登录" >&2; exit 1; }

version=$1
image="ghcr.io/youzhou-ali/new-api:$version"
target=(--instance-id "$CUBE_ECS_ID" --region cn-hangzhou --product ecs)
temp_dir=$(mktemp -d "${TMPDIR:-/tmp}/cube-relay.XXXXXXXX")
trap 'rm -rf -- "$temp_dir"' EXIT
trap 'exit 130' INT
trap 'exit 143' TERM
archive="$temp_dir/relay-image.tar"
remote_archive=/opt/cube-relay/relay-image.tar

crane pull --platform linux/amd64 "$image" "$archive"
checksum=$(shasum -a 256 "$archive")
checksum=${checksum%% *}
workbench upload "$archive" /opt/cube-relay/ "${target[@]}" --force
workbench exec "${target[@]}" --timeout 300 --command "
    rc=0
    printf '%s  %s\\n' '$checksum' '$remote_archive' | sha256sum --check && docker load -i '$remote_archive' || rc=\$?
    rm -f -- '$remote_archive' || { cleanup_rc=\$?; [ \"\$rc\" -ne 0 ] || rc=\$cleanup_rc; }
    exit \"\$rc\""
echo "已导入 $image"
if $load_only; then exit 0; fi

# 固定的 systemd unit 防止并行升级，连接断开也会继续执行。
workbench exec "${target[@]}" --timeout 600 --command "
    rc=0
    systemd-run --quiet --wait --collect --unit=cube-relay-update --service-type=exec /opt/cube-relay/update.sh '$version' || rc=\$?
    journalctl -u cube-relay-update -n 20 --no-pager || true
    exit \"\$rc\""
