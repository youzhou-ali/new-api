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
if [[ -z ${CUBE_ECS_ID:-} ]]; then
    echo "请设置环境变量 CUBE_ECS_ID（Cube 应用 ECS 实例 ID）" >&2
    exit 2
fi
if ! command -v crane >/dev/null 2>&1; then
    echo "缺少 crane，请运行 brew install crane" >&2
    exit 1
fi
if ! command -v workbench >/dev/null 2>&1; then
    echo "缺少 Workbench CLI，请先安装并登录" >&2
    exit 1
fi

version=$1
image="ghcr.io/youzhou-ali/new-api:$version"
target=(--instance-id "$CUBE_ECS_ID" --region cn-hangzhou --product ecs)
# help 未承诺透传主机退出码，所以也在命令输出中带回退出码。
remote() {
    local timeout=$1 command=$2 output rc=0
    output=$(workbench exec "${target[@]}" --timeout "$timeout" --command \
        "($command); rc=\$?; printf '\\n__RELAY_EXIT__=%s\\n' \"\$rc\"; exit \"\$rc\"") || rc=$?
    printf '%s\n' "$output"
    if [[ $output =~ __RELAY_EXIT__=([0-9]+) ]]; then
        return "${BASH_REMATCH[1]}"
    fi
    echo "未收到主机命令的退出状态" >&2
    return "$((rc == 0 ? 1 : rc))"
}

temp_dir=$(mktemp -d "${TMPDIR:-/tmp}/cube-relay.XXXXXXXX")
archive="$temp_dir/relay.tar"
# 固定的 staging 目录一次只容纳一个包，也防止并行上传互相覆盖。
staging=/opt/cube-relay/.relay-upload
remote_archive="$staging/relay.tar"
remove_staging="rm -f -- '$remote_archive' && rmdir -- '$staging'"
staged=false
cleanup() {
    local rc=$?
    if $staged && ! remote 30 "$remove_staging"; then
        echo "主机临时包清理失败，请确认没有部署在运行后清理 $staging" >&2
        if (( rc == 0 )); then rc=1; fi
    fi
    rm -f -- "$archive"
    rmdir -- "$temp_dir"
    exit "$rc"
}
trap cleanup EXIT
trap 'exit 130' INT
trap 'exit 143' TERM

crane pull --platform linux/amd64 "$image" "$archive"
checksum=$(shasum -a 256 "$archive")
checksum=${checksum%% *}

if ! remote 30 "umask 077; mkdir '$staging'"; then
    echo "无法创建 $staging；若有遗留目录，确认没有部署在运行后清理再重试" >&2
    exit 1
fi
staged=true
workbench upload "$archive" "$staging/" "${target[@]}"
remote 180 "if ! printf '%s  %s\\n' '$checksum' '$remote_archive' | sha256sum --check --status; then echo 'SHA-256 校验失败' >&2; exit 1; fi; docker load -i '$remote_archive' && docker image inspect '$image' >/dev/null"
remote 30 "$remove_staging"
staged=false
rm -f -- "$archive"
echo "已导入 $image"
if $load_only; then
    exit 0
fi

# Workbench exec 默认只等 30 秒；systemd 独立运行整个升级（包括回退）。
# RemainAfterExit 保留退出状态，直到 Mac 读到结果后清理服务。
unit="cube-relay-update-${temp_dir##*.}.service"
echo "主机升级服务：$unit（连接中断时先用 systemctl status / journalctl -u 检查）"
remote 30 "systemd-run --quiet --unit='$unit' --service-type=exec --property=RemainAfterExit=yes /opt/cube-relay/update.sh '$version'"
while true; do
    status=$(remote 30 "systemctl show --property=ActiveState,SubState,ExecMainCode,ExecMainStatus '$unit'")
    if [[ ! $status =~ ActiveState=([a-z-]+) ]]; then
        echo "无法确认升级状态，请检查 $unit" >&2
        exit 1
    fi
    state=${BASH_REMATCH[1]}
    if [[ ! $status =~ SubState=([a-z-]+) ]]; then
        echo "无法确认升级状态，请检查 $unit" >&2
        exit 1
    fi
    case "$state:${BASH_REMATCH[1]}" in
        active:exited|failed:*|inactive:dead) ;;
        active:running|activating:*|deactivating:*)
            sleep 5
            continue
            ;;
        *)
            echo "无法确认升级状态，请检查 $unit" >&2
            exit 1
            ;;
    esac
    if [[ ! $status =~ ExecMainCode=([123]) ]]; then
        echo "无法确认升级结果，请检查 $unit" >&2
        exit 1
    fi
    code=${BASH_REMATCH[1]}
    if [[ ! $status =~ ExecMainStatus=([0-9]+) ]]; then
        echo "无法确认升级退出码，请检查 $unit" >&2
        exit 1
    fi
    rc=${BASH_REMATCH[1]}
    # ExecMainCode=1 表示正常退出；被信号终止时按 shell 约定返回 128+信号。
    if (( code != 1 )); then rc=$((128 + rc)); fi
    remote 30 "journalctl -u '$unit' --no-pager; systemctl stop '$unit' && (systemctl reset-failed '$unit' 2>/dev/null || true)" || \
        echo "读取日志或清理服务失败，请检查 $unit" >&2
    exit "$rc"
done
