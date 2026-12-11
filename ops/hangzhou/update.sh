#!/usr/bin/env bash
set -euo pipefail
if [[ $# -ne 1 ]]; then
    echo "用法：$0 <发布版本或 GHCR digest 镜像引用>" >&2
    exit 2
fi
source "$(dirname -- "${BASH_SOURCE[0]}")/common.sh"

repo=ghcr.io/youzhou-ali/new-api
digest_pattern='^ghcr\.io/youzhou-ali/new-api@sha256:[a-f0-9]{64}$'
old_image=$(sed -n 's/^RELAY_IMAGE=//p' .env)
if [[ ! "$old_image" =~ $digest_pattern ]]; then
    echo "当前 RELAY_IMAGE 必须为唯一的 digest 引用" >&2
    exit 1
fi
if [[ "$1" =~ $digest_pattern ]]; then
    candidate="$1"
elif [[ "$1" =~ ^[a-zA-Z0-9_][a-zA-Z0-9_.-]{0,127}$ ]]; then
    candidate="$repo:$1"
else
    echo "发布版本格式无效" >&2
    exit 2
fi
# 调用者已暂停 Cube 和外部入口并排空请求；旧镜像必须与实际运行镜像一致。
container=$(compose ps -q relay)
if [[ -z "$container" || "$(docker inspect --format '{{.State.Health.Status}}' "$container")" != healthy ||
      "$(docker inspect --format '{{.Image}}' "$container")" != "$(docker image inspect --format '{{.Id}}' "$old_image")" ]]; then
    echo "当前中转不健康或运行镜像与配置不一致，先检查现场" >&2
    exit 1
fi
if [[ -n "$(compose ps -q --status running nginx)" ]]; then
    echo "请先关闭公网入口、暂停 Cube 并排空请求，再升级" >&2
    exit 1
fi

backup_database
docker pull --platform linux/amd64 "$candidate"
if ! new_image=$(docker image inspect --format '{{range .RepoDigests}}{{println .}}{{end}}' "$candidate" | grep -E "$digest_pattern") ||
   [[ ! "$new_image" =~ $digest_pattern ]]; then
    echo "无法确认唯一的候选镜像 digest" >&2
    exit 1
fi

set_image() {
    local temp
    temp=$(mktemp .env.XXXXXX)
    if ! awk -v image="$1" '/^RELAY_IMAGE=/{print "RELAY_IMAGE=" image; count++; next} {print} END{if (count != 1) exit 1}' .env > "$temp"; then
        rm -f -- "$temp"
        return 1
    fi
    mv -- "$temp" .env
}

set_image "$new_image"
if compose up -d --no-deps --force-recreate --pull never --wait --wait-timeout 180 relay; then
    echo "中转升级健康检查通过：$new_image"
    exit 0
fi

# 启动会执行自动迁移；仅在旧程序兼容新表结构时才能安全回退镜像。
# 不自动恢复数据库，避免覆盖升级后发生的账务写入。
echo "候选镜像启动失败，尝试恢复旧镜像：$old_image" >&2
set_image "$old_image"
if compose up -d --no-deps --force-recreate --pull never --wait --wait-timeout 180 relay; then
    echo "旧镜像健康检查通过；本次升级失败" >&2
else
    compose stop relay || true
    echo "旧镜像恢复失败，保持停机；保留数据库与备份，按手册恢复" >&2
fi
exit 1
