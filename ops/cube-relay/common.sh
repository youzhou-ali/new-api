#!/usr/bin/env bash
# 仅供同目录维护脚本使用，互斥覆盖备份、升级和恢复。
set -euo pipefail
cd -- "$(dirname -- "${BASH_SOURCE[0]}")"
umask 077
unset RELAY_IMAGE
exec 9>.ops.lock
flock -n 9 || { echo "另一项中转维护操作正在运行" >&2; exit 1; }

compose() {
    docker compose --env-file .env "$@"
}

backup_database() {
    local temp archive
    mkdir -p backups
    chmod 700 backups
    temp=$(mktemp backups/.relay-XXXXXX)
    archive="backups/relay-$(date -u +%Y%m%dT%H%M%SZ)-$$.dump"
    if ! compose exec -T postgres sh -c 'PGPASSWORD="$POSTGRES_PASSWORD" exec pg_dump -U "$POSTGRES_USER" -d "$POSTGRES_DB" -Fc' > "$temp" || [[ ! -s "$temp" ]]; then
        rm -f -- "$temp"
        echo "数据库备份失败" >&2
        return 1
    fi
    mv -- "$temp" "$archive"
    printf '%s\n' "$PWD/$archive"
}

prune_backups() {
    # 只清理已经成功发布且满七天的归档。
    find backups -maxdepth 1 -type f -name 'relay-????????T??????Z-*.dump' -mtime +6 -delete
}
