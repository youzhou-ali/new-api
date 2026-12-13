#!/usr/bin/env bash
# 仅供同目录维护脚本使用，互斥覆盖备份和升级。
set -euo pipefail
cd -- "$(dirname -- "${BASH_SOURCE[0]}")"
umask 077
unset RELAY_IMAGE
exec 9>.ops.lock
flock -n 9 || { echo "另一项中转维护操作正在运行" >&2; exit 1; }

compose() {
    docker compose --env-file .env "$@"
}

# mysqldump 导出的 JSON 小数会在恢复时被解析成 DOUBLE。保留从 PostgreSQL
# 迁来的已结算任务的精确预估值，仅匹配同一条、同一版本的任务。
# MySQL 对数值相等的替换可能保留 DOUBLE，同一事务内先清空再写回。
task_estimate_sql() {
    compose run --rm --no-deps -T --entrypoint sh mysql-backup -ec \
        'exec mysql --protocol=TCP --host="$MYSQL_HOST" --port="$MYSQL_TCP_PORT" --user="$MYSQL_USER" --batch --raw --skip-column-names cube_relay_prod' <<'SQL'
SET @prefix = 'UPDATE tasks SET private_data=JSON_REPLACE(private_data, ''$.billing_context.tiered_snapshot.estimated_quota_before_group'', ';
SELECT CONCAT(@prefix, 'NULL)', match_task, CHAR(10),
              @prefix, 'CAST(', CAST(estimate AS DECIMAL(65,30)), ' AS DECIMAL(65,30)))', match_task)
FROM (
    SELECT id, CONCAT(' WHERE id=', id,
           ' AND created_at <=> ', COALESCE(CAST(created_at AS CHAR),'NULL'),
           ' AND updated_at <=> ', COALESCE(CAST(updated_at AS CHAR),'NULL'), ';') AS match_task,
           JSON_EXTRACT(private_data,'$.billing_context.tiered_snapshot.estimated_quota_before_group') AS estimate
    FROM tasks WHERE status IN ('SUCCESS','FAILURE')
) snapshots WHERE JSON_TYPE(estimate)='DECIMAL' ORDER BY id;
SQL
}

backup_database() {
    local temp archive estimates
    mkdir -p backups
    chmod 700 backups
    estimates=$(task_estimate_sql) || { echo "任务计费快照导出失败" >&2; return 1; }
    temp=$(mktemp backups/.relay-XXXXXX)
    archive="backups/relay-$(date -u +%Y%m%dT%H%M%SZ)-$$.sql"
    if ! compose run --rm --no-deps -T mysql-backup > "$temp" ||
        [[ $(grep -c '^CREATE TABLE `' "$temp") -lt 39 ]] ||
        ! grep -q '^CREATE TABLE `tokens`' "$temp" ||
        ! grep -q '^CREATE TABLE `logs`' "$temp" ||
        ! grep -q '^CREATE TABLE `token_quota_grants`' "$temp" ||
        ! grep -q '^-- Dump completed on ' "$temp" ||
        ! printf '\nSTART TRANSACTION;\n%s\nCOMMIT;\n' "$estimates" >> "$temp"; then
        rm -f -- "$temp"
        echo "数据库备份失败" >&2
        return 1
    fi
    mv -- "$temp" "$archive"
    printf '%s\n' "$PWD/$archive"
}

prune_backups() {
    # 只清理已经成功发布且满七天的归档。
    find backups -maxdepth 1 -type f -name 'relay-????????T??????Z-*.sql' -mtime +6 -delete
}
