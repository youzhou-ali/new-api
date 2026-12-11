#!/usr/bin/env bash
# 升级中转：确认本地镜像、备份数据库，只换 relay 容器；健康检查不过就换回旧镜像。
set -euo pipefail
if [[ $# -ne 1 || ! "$1" =~ ^[a-zA-Z0-9_][a-zA-Z0-9_.-]{0,127}$ ]]; then
    echo "用法：$0 <版本>" >&2
    exit 2
fi
source "$(dirname -- "${BASH_SOURCE[0]}")/common.sh"

old_image=$(sed -n 's/^RELAY_IMAGE=//p' .env)
new_image="ghcr.io/youzhou-ali/new-api:$1"
if ! docker image inspect "$new_image" >/dev/null 2>&1; then
    echo "主机没有 $new_image，请先在 Mac 上运行 deploy.sh --load-only $1" >&2
    exit 1
fi

start() {
    sed -i "s#^RELAY_IMAGE=.*#RELAY_IMAGE=$1#" .env &&
    compose up -d --no-deps --pull never --wait --wait-timeout 180 relay
}

backup_database
if start "$new_image"; then
    echo "已升级到 $1"
    exit 0
fi

# 只换镜像，不动数据库：自动还原会抹掉升级后产生的扣费。
echo "新版本没有通过健康检查，换回 $old_image" >&2
start "$old_image" || echo "旧版本也没有启动，升级前的数据库在 backups/" >&2
exit 1
