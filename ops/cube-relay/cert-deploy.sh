#!/usr/bin/env bash
set -euo pipefail

# 只响应中转证书续期，不影响现有入口 Nginx 的钩子。
[[ "${RENEWED_LINEAGE:-}" == /docker/nginx/conf.d/certs/letsencrypt/live/relay.cubework.me ]] || exit 0
cd /opt/cube-relay
if [[ -n "$(docker compose ps -q --status running nginx)" ]]; then
    docker compose exec -T nginx nginx -t
    docker compose exec -T nginx nginx -s reload
fi
