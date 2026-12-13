#!/usr/bin/env bash
# 只在源库仍在本机运行时使用。从新版本暂存目录执行，不改动运行目录。
set -euo pipefail
umask 077
cd -- "$(dirname -- "${BASH_SOURCE[0]}")"
case "${1:-}" in
  check|copy|verify) ;;
  *) echo "用法：$0 check|copy|verify" >&2; exit 2 ;;
esac
[[ $# == 1 && -f .env && -x pg2mysql-linux-amd64 ]] || {
    echo "请先准备新版本 .env 与迁移程序" >&2; exit 2;
}
exec 9>/opt/cube-relay/.ops.lock
flock -n 9 || { echo "中转维护正在运行" >&2; exit 1; }
if [[ "$1" != check ]]; then
    for name in cube-relay-nginx-1 cube-relay-relay-1; do
        [[ $(docker inspect --format '{{.State.Status}}' "$name") == exited ]] || {
            echo "请先停止原中转写入和公网入口" >&2; exit 1;
        }
    done
fi
PGPASSWORD=$(docker exec cube-relay-postgres-1 sh -c 'printf %s "$POSTGRES_PASSWORD"')
[[ -n "$PGPASSWORD" ]]
export PGPASSWORD
# 一次性容器加入现有的数据库网和 Cube 网。密码不进入命令参数。
docker compose --env-file .env run --no-deps --rm -T \
    -e PGHOST=postgres -e PGUSER=newapi -e PGDATABASE=newapi -e PGSSLMODE=disable -e PGPASSWORD \
    -v "$PWD/pg2mysql-linux-amd64:/pg2mysql:ro" --entrypoint /pg2mysql relay "$1"
