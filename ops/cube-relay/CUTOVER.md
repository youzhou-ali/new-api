# 首次部署与迁移

从 AWS 主机整体迁到 Cube 主机，只做一次，停机约 1 小时。以 root 执行，期间不要运行 Cube 的发布流水线。

## 前提

- Cube 后端已发布「内网中转地址允许 HTTP」的版本
- DNS `relay.cubework.me` 指向 Cube 主机，8443 已放行
- 系统盘已建快照，磁盘使用率低于 60%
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
docker compose up -d --wait --wait-timeout 180 relay
```

通过标准：relay、postgres、redis 都是 healthy。

## 2. 停服并导出

停生产 Cube：

```bash
BUNDLE=$(python3 -c 'import json; print(json.load(open("/opt/cube/releases/production.json"))["backend"]["bundle"])')
docker compose -f $BUNDLE/deploy/docker/docker-compose.cluster.yml --env-file /etc/cube/deployment.env stop playground worker
```

停开发环境的 Cube，然后在 AWS 主机的中转目录：

```bash
sleep 10    # AWS 开着批量写入：每 5 秒落库一次，退出时不落
docker compose stop -t 150 new-api
docker exec -i postgres sh -c 'psql -U "$POSTGRES_USER" -d "$POSTGRES_DB"' <<'SQL'
SELECT COUNT(*) AS key_count, COALESCE(SUM(remain_quota), 0) AS remain_quota FROM tokens;
SELECT COUNT(*) AS log_count FROM logs;
SELECT COUNT(*) AS grant_count FROM token_quota_grants;
SQL
(umask 077; docker exec postgres sh -c 'pg_dump -U "$POSTGRES_USER" -d "$POSTGRES_DB" -Fc' > relay.dump)
sha256sum relay.dump
```

通过 SSH 传到 Cube 主机的 `/opt/cube-relay/relay.dump`，不经第三方。AWS 的中转保持停止，避免两边同时扣费。

## 3. 导入

```bash
cd /opt/cube-relay
sha256sum relay.dump
./restore.sh --confirm relay.dump --cutover
curl -fsS https://relay.cubework.me:8443/api/status > /dev/null && echo ok
```

`--cutover` 同时把后台地址改成新域名、关闭注册、停用不属于 Cube 的 Key。

通过标准：校验和、Key 数、余额合计、日志数、充值记录数与第 2 步一致，8443 能打开。

## 4. 切换生产 Cube

```bash
cp -a /mnt/cube/models.json /mnt/cube/models.json.before-relay
cp -a /etc/cube/deployment.env /etc/cube/deployment.env.before-relay
sed -i 's#https://packapi\.top#http://relay:3000#g' /mnt/cube/models.json
sed -i '/^PLAYGROUND_RELAY_BASE_URL=/d' /etc/cube/deployment.env &&
  echo 'PLAYGROUND_RELAY_BASE_URL=http://relay:3000' >> /etc/cube/deployment.env

grep -c http://relay:3000 /mnt/cube/models.json                       # 16
stat -c '%u:%g %a %n' /mnt/cube/models.json /etc/cube/deployment.env  # 10001:10001 600、0:0 600
make -C $BUNDLE docker-up docker-status ENV_FILE=/etc/cube/deployment.env DOCKER_WORKERS=1
```

再把配置流水线变量组的 `CFG_PLAYGROUND_RELAY_BASE_URL` 设为 `http://relay:3000`，那里若有旧值，下次发布配置会改回去。

通过标准：`docker-status` 打印的 readiness 全为 true，Worker 只有一个。

## 5. 验收

- 原账号登录后台，渠道、Key、日志都在；开两步验证
- MiniMax 对话一次，含工具调用，后台能看到日志
- 积分余额和切换前一致，明细、充值记录、大盘能打开；对话后余额减少
- 充值一次到账；新手机号注册后能对话
- 博查搜索、豆包朗读、视频各一次
- 重启主机一次，Cube 和中转自动恢复

## 6. 切换开发环境

`.env` 的 `PLAYGROUND_RELAY_BASE_URL` 和运行目录 `models.json` 里的 `https://packapi.top` 都改成 `https://relay.cubework.me:8443`，再启动。

## 回退

切换后新产生的扣费、充值和 Key 不会回到 AWS。

```bash
docker compose -f $BUNDLE/deploy/docker/docker-compose.cluster.yml --env-file /etc/cube/deployment.env stop playground worker
cd /opt/cube-relay && ./backup.sh && docker compose stop
cp -a /mnt/cube/models.json.before-relay /mnt/cube/models.json
cp -a /etc/cube/deployment.env.before-relay /etc/cube/deployment.env
```

在 AWS 主机 `docker compose start new-api`，确认正常后：

```bash
make -C $BUNDLE docker-up docker-status ENV_FILE=/etc/cube/deployment.env DOCKER_WORKERS=1
```

变量组和开发环境也改回。
