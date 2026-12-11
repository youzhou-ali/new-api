#!/usr/bin/env bash
set -euo pipefail
if [[ $# -lt 2 || $# -gt 3 || "$1" != --confirm || ( $# -eq 3 && "$3" != --cutover ) ]]; then
    echo "用法：$0 --confirm <dump> [--cutover]" >&2
    echo "此操作将覆盖当前数据库；--cutover 仅用于迁移时同步中转设置。" >&2
    exit 2
fi
# 将调用者目录下的相对路径转为绝对路径，再切到部署目录。
dump=$(realpath -- "$2")
[[ -f "$dump" && -s "$dump" ]] || { echo "备份文件不存在或为空" >&2; exit 1; }
source "$(dirname -- "${BASH_SOURCE[0]}")/common.sh"

# 先检查归档目录，失败时不停止中转或删除库。
compose exec -T postgres pg_restore --list < "$dump" > /dev/null
compose stop nginx relay
backup_database
compose exec -T postgres sh -c '
    set -eu
    export PGPASSWORD="$POSTGRES_PASSWORD"
    dropdb --force --if-exists -U "$POSTGRES_USER" "$POSTGRES_DB"
    createdb -U "$POSTGRES_USER" "$POSTGRES_DB"
    pg_restore --exit-on-error --no-owner --no-acl --single-transaction -U "$POSTGRES_USER" -d "$POSTGRES_DB"
' < "$dump"

if [[ "${3:-}" == --cutover ]]; then
    compose exec -T postgres sh -c 'exec psql -v ON_ERROR_STOP=1 -U "$POSTGRES_USER" -d "$POSTGRES_DB"' < cutover.sql
fi

# Redis 为专用缓存；必须清空旧 Key 状态再启动。
compose exec -T redis sh -c 'REDISCLI_AUTH="$REDIS_PASSWORD" redis-cli --raw -e FLUSHALL' | grep -x OK
compose exec -T postgres sh -c 'exec psql -v ON_ERROR_STOP=1 -U "$POSTGRES_USER" -d "$POSTGRES_DB"' <<'SQL'
SELECT COUNT(*) AS key_count, COALESCE(SUM(remain_quota), 0) AS remain_quota FROM tokens;
SELECT COUNT(*) AS log_count FROM logs;
SELECT COUNT(*) AS grant_count FROM token_quota_grants;
SQL
# 核对数据后再按手册单独启用公网入口，失败则保持入口关闭。
if ! compose up -d --no-deps --wait --wait-timeout 180 relay; then
    compose stop relay || true
    echo "恢复后中转健康检查失败，保持公网入口关闭" >&2
    exit 1
fi
