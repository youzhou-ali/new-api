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

# 只有完整恢复和业务校验都通过，才停杭州中转。归档目录可读不能证明数据块完好。
candidate="relay_check_$$_$RANDOM"
previous="relay_previous_$$_$RANDOM"
pg() {
    compose exec -T postgres sh -c 'export PGUSER="$POSTGRES_USER" PGPASSWORD="$POSTGRES_PASSWORD"; exec "$@"' sh "$@"
}
pg createdb -T template0 "$candidate"
trap 'pg dropdb --if-exists "$candidate"' EXIT
pg pg_restore --exit-on-error --no-owner --no-acl --single-transaction -d "$candidate" < "$dump"

if [[ "${3:-}" == --cutover ]]; then
    pg psql -X -v ON_ERROR_STOP=1 -d "$candidate" < cutover.sql
fi

pg psql -X -v ON_ERROR_STOP=1 -d "$candidate" <<'SQL'
DO $$
BEGIN
    IF NOT EXISTS (SELECT FROM setups)
       OR NOT EXISTS (SELECT FROM users WHERE role = 100 AND status = 1 AND deleted_at IS NULL) THEN
        RAISE EXCEPTION 'Missing setup or active administrator';
    END IF;
    IF NOT EXISTS (SELECT FROM users WHERE id = 1 AND status = 1 AND deleted_at IS NULL)
       OR NOT EXISTS (SELECT FROM user_access_tokens WHERE user_id = 1
                      AND (expires_at <= 0 OR expires_at > EXTRACT(EPOCH FROM now())))
       OR NOT EXISTS (SELECT FROM tokens WHERE user_id = 1 AND deleted_at IS NULL) THEN
        RAISE EXCEPTION 'Missing Cube account or tokens';
    END IF;
    IF EXISTS (SELECT FROM tokens t WHERE NOT EXISTS (SELECT FROM users u WHERE u.id = t.user_id))
       OR EXISTS (SELECT FROM token_quota_grants g WHERE NOT EXISTS (
           SELECT FROM tokens t WHERE t.id = g.token_id AND t.user_id = g.user_id
       )) THEN
        RAISE EXCEPTION 'Inconsistent token or quota grant ownership';
    END IF;
END $$;
SELECT COUNT(*) AS key_count, COALESCE(SUM(remain_quota), 0) AS remain_quota FROM tokens;
SELECT COUNT(*) AS log_count FROM logs;
SELECT COUNT(*) AS grant_count FROM token_quota_grants;
SQL

compose stop nginx relay
backup_database
# 两次改名在同一事务中完成，任何一步失败均保留原库名和数据。
pg psql -X -v ON_ERROR_STOP=1 -d postgres -v candidate="$candidate" -v previous="$previous" <<'SQL'
\getenv live POSTGRES_DB
BEGIN;
ALTER DATABASE :"live" RENAME TO :"previous";
ALTER DATABASE :"candidate" RENAME TO :"live";
COMMIT;
SQL
trap - EXIT
# Redis 为专用缓存，必须清空旧 Key 状态再启动。
compose exec -T redis sh -c 'REDISCLI_AUTH="$REDIS_PASSWORD" redis-cli --raw -e FLUSHALL' | grep -x OK
# Nginx 依赖 relay 健康，中转起不来时公网入口不会打开。
compose up -d --wait --wait-timeout 180
pg dropdb "$previous"
