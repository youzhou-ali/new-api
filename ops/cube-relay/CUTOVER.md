# 首次部署与迁移

将 AWS 中转的 PostgreSQL 快照一次性导入杭州，Cube 直接使用杭州。AWS 继续运行，保留原配置。两边独立记账，快照之后 AWS 上的变化不会进入杭州。

## 前提

- Cube 发布版本包含新的模型目录和内网管理地址。按 Cube 的 `deploy/flow/README.md` 准备此次目录更新的迁移计划
- DNS `relay.cubework.me` 指向 Cube 主机，8443 已放行
- 系统盘有可用备份，空间足以容纳新镜像、备份和临时库
- Mac 已安装 crane、Workbench CLI 已登录；GHCR 有与 AWS 现网一致的镜像 `20261110t151830290294z-d80aa92bda80`

## 1. 部署中转（不影响 Cube）

把本目录的文件放到主机 `/opt/cube-relay`。先在 Mac 的 newapi 仓库导入镜像：

```bash
export CUBE_ECS_ID='Cube 应用 ECS 实例 ID'
ops/cube-relay/deploy.sh --load-only 20261110t151830290294z-d80aa92bda80
```

然后在主机执行：

```bash
cd /opt/cube-relay && chmod 700 . && chmod +x *.sh
test -e .env || (umask 077; cat > .env <<EOF
RELAY_IMAGE=ghcr.io/youzhou-ali/new-api:20261110t151830290294z-d80aa92bda80
POSTGRES_PASSWORD=$(openssl rand -hex 32)
REDIS_PASSWORD=$(openssl rand -hex 32)
SESSION_SECRET=$(openssl rand -hex 32)
EOF
)

# 重启后自动恢复：入口 Nginx 自动启动，Docker 等 NAS 挂好
docker update --restart unless-stopped dazzling_yalow
install -D -m 644 docker-nas.conf /etc/systemd/system/docker.service.d/cube-nas.conf
install -m 644 cube-relay-backup.service cube-relay-backup.timer /etc/systemd/system/
systemctl daemon-reload && systemctl enable --now cube-relay-backup.timer

# 证书
LE=/docker/nginx/conf.d/certs/letsencrypt
install -m 644 acme.conf /docker/nginx/conf.d/zz-cube-relay-acme.conf
docker exec dazzling_yalow nginx -t && docker exec dazzling_yalow nginx -s reload
/opt/cube-certbot/bin/certbot certonly -n --webroot -w /docker/nginx/html/.cube-acme \
  -d relay.cubework.me --config-dir $LE --work-dir /var/lib/letsencrypt --logs-dir /var/log/letsencrypt
install -D -m 755 cert-deploy.sh $LE/renewal-hooks/deploy/cube-relay

# 8443 先不开：空库会显示初始化页面，谁都能注册管理员
docker compose pull postgres redis nginx
docker compose up -d --wait --wait-timeout 180 postgres redis
```

先确认数据库和缓存健康。此时应用和 8443 不对外提供服务。

## 2. 在线导出和校验

在 AWS 上使用现有 PostgreSQL 容器在线导出。不停止或重启 AWS 中转，不改 AWS 数据库、Key、渠道或入口。使用仅当前用户可读的临时目录。

```bash
set -eu
umask 077
cd "$(mktemp -d)"
docker exec postgres sh -c 'exec pg_dump --lock-wait-timeout=5s -U "$POSTGRES_USER" -d "$POSTGRES_DB" -Fc' > relay.dump
docker exec -i postgres pg_restore --exit-on-error --file=/dev/null < relay.dump
sha256sum relay.dump > relay.dump.sha256
pwd
```

将这两个文件通过已验证的 SSH 加密传输至杭州主机的 `/opt/cube-relay/`，权限 0600，勿放到共享 NAS。确认导入成功后清理本次临时传输文件。

在杭州主机执行以下命令。

```bash
set -eu
cd /opt/cube-relay
sha256sum --check relay.dump.sha256
./restore.sh --confirm relay.dump --cutover
curl -fsS https://relay.cubework.me:8443/api/status | python3 -c 'import json,sys; r=json.load(sys.stdin); assert r["success"] and r["data"]["setup"] and not r["data"]["register_enabled"]'
```

脚本先在临时库完整恢复，检查初始化、管理员、Cube 账户、管理令牌、模型 Key 和充值归属。只有检查通过后才备份并替换杭州库，清除本机 Redis 缓存，启动中转和 Nginx。核对输出的 Key 数、余额、日志及充值统计。以导出时的快照为准，避免和仍在变化的 AWS 实时账本逐条比较。

`--cutover` 只修改杭州副本的站点地址、注册开关和其他用户的 Key 状态。渠道和模型配置由管理员后续维护。

## 3. Cube 一次切换

同一次应用发布内完成配置修改，不保留旧入口或双写逻辑。

1. 配置 Flow 变量组设 `CFG_PLAYGROUND_RELAY_BASE_URL=http://relay:3000`。在应用 Flow 的维护脚本中同步 `deployment.candidate.env` 里的 `PLAYGROUND_RELAY_BASE_URL`，由 Flow 写入 `/etc/cube/deployment.env`。保留原管理令牌及其他配置。不要并行发布。
2. 在应用 Flow 的发布锁内，维护脚本先备份 `/mnt/cube/models.json`，只将内置部署 `api_base` 的旧地址前缀改为 `http://relay:3000`。保留 `/v1` 和 `/doubao/api/v3`、自定义配置、文件属主及权限。预检和发布均核对 16 个内置地址。部署新版 Backend 和 Worker，保持一个 Worker。
3. 开发环境的管理地址和模型目录使用 `https://relay.cubework.me:8443`，已有模型目录需显式更新。8443 仅向授权的管理员和开发环境开放。

## 4. 核对结果

- 在杭州用原管理员登录，确认已初始化、禁止注册、渠道及历史账本可见。
- 核对 Cube 管理身份、余额、明细、充值记录及按空间和 Run 的统计。仅检查 Cube readiness 无法确认中转接入成功。
- 配好渠道后用一次模型调用核对杭州日志和扣费。注册、充值和真实计费测试按授权执行。

导入校验失败时修正备份后重新导入。正式切换后以杭州为准，避免用 AWS 快照覆盖杭州新增的账目和 Key。
