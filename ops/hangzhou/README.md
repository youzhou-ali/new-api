# 杭州中转站运行手册

适用 Alibaba Cloud Linux 3、Docker 26.1.3、Compose v2.27.0、linux/amd64。
独立项目 `cube-relay` 位于 `/opt/cube-relay`。生产 Cube 走 `http://relay:3000`，
开发和管理后台走 `https://relay.cubework.me:8443`。只发布 8443；PostgreSQL、Redis
仅在中转的内部网络，Redis 仅作缓存。数据和备份都在本机系统盘，不放 Worker 可读的 NAS。
以下操作在获准的维护窗口执行，默认使用 root shell；所有备份、密钥和配置明文留在受保护目录。

## 1. 首次部署

前置：Cube 已发布允许内网 HTTP 的管理客户端；DNS、8443 连通性和系统盘快照已准备。
确认 NAS 已按开机挂载配置且挂载成功，保留回退所需镜像，清理核实不用的旧镜像，磁盘使用率低于 60%。
不要使用批量 volume/system prune。

从本目录复制文件到宿主机目标目录（首次部署，不覆盖已有环境文件）：

```bash
set -euo pipefail
install -d -m 700 /opt/cube-relay
install -m 644 .env.example docker-compose.yml nginx.conf.template acme.conf \
  common.sh cutover.sql docker-nas.conf cube-relay-backup.service cube-relay-backup.timer /opt/cube-relay/
install -m 755 backup.sh update.sh restore.sh cert-deploy.sh /opt/cube-relay/
cd /opt/cube-relay
umask 077
(
  set -e -C
  test ! -e .env
  pg_secret=$(openssl rand -hex 32)
  redis_secret=$(openssl rand -hex 32)
  session_secret=$(openssl rand -hex 32)
  {
    grep '^RELAY_IMAGE=' .env.example
    printf 'POSTGRES_PASSWORD=%s\n' "$pg_secret"
    printf 'REDIS_PASSWORD=%s\n' "$redis_secret"
    printf 'SESSION_SECRET=%s\n' "$session_secret"
  } > .env
)
chmod 600 .env
docker update --restart unless-stopped dazzling_yalow
mountpoint /mnt/cube
install -D -m 644 docker-nas.conf /etc/systemd/system/docker.service.d/cube-nas.conf
systemctl daemon-reload
df -h /
docker system df
docker network inspect cube-cluster_default --format '{{.Name}}'
docker compose config --quiet
docker compose pull
```

上述步骤应在 `test ! -e .env` 失败时停止（不要轮换现有密钥）；已部署时跳过整个生成密钥块。
NAS 挂载由现有宿主机配置负责，drop-in 令 Docker 等待它且挂载点不存在时不启动；不立即重启 Docker。
`cube-cluster_default` 应已由 Cube 创建。若不存在，先恢复 Cube 的部署，不自行建同名网络。
镜像为固定 GHCR digest 及 ECR Public 的固定版本，不从 Docker Hub 拉取。

### 证书及空库

```bash
cd /opt/cube-relay
install -d /docker/nginx/html/.cube-acme
install -m 644 acme.conf /docker/nginx/conf.d/cube-relay-acme.conf
docker exec dazzling_yalow nginx -t
docker exec dazzling_yalow nginx -s reload
/opt/cube-certbot/bin/certbot certonly --webroot \
  -w /docker/nginx/html/.cube-acme -d relay.cubework.me \
  --cert-name relay.cubework.me \
  --config-dir /docker/nginx/conf.d/certs/letsencrypt \
  --work-dir /var/lib/letsencrypt --logs-dir /var/log/letsencrypt
install -D -m 755 cert-deploy.sh \
  /docker/nginx/conf.d/certs/letsencrypt/renewal-hooks/deploy/cube-relay
docker compose up -d --wait --wait-timeout 180
docker compose exec -T nginx nginx -t
curl --fail --silent --show-error https://relay.cubework.me:8443/api/status
docker compose stop nginx
```

空库测试期间限制外部访问，勿建立用户或产生消费；检查 TLS、8443、`success: true` 后关闭公网入口，直到整库导入和设置完成。
现有证书续期 timer 原样保留，包括 `--deploy-hook /usr/local/sbin/cube-api-cert-deploy`。
[Certbot v5.8.0 源码](https://github.com/certbot/certbot/blob/v5.8.0/certbot/src/certbot/_internal/hooks.py)
的 `deploy_hook` 会先取目录钩子，再追加命令行钩子并去重；只要没有 `--no-directory-hooks`，二者均执行。
中转钩子只处理自己的证书，先测试配置再重载。证书目录整体只读挂载，保留 live 到 archive 的软链接。

```bash
/opt/cube-certbot/bin/certbot renew --cert-name relay.cubework.me --dry-run \
  --config-dir /docker/nginx/conf.d/certs/letsencrypt \
  --work-dir /var/lib/letsencrypt --logs-dir /var/log/letsencrypt \
  --run-deploy-hooks --deploy-hook /usr/local/sbin/cube-api-cert-deploy
```

实际检查钩子时应在 nginx 已运行的维护窗口执行。Nginx 通过官方镜像从容器内读取 DNS，
按短缓存期重新解析 relay，升级时不需手工修改上游地址。

## 2. 一次切换（停机、禁止双写）

### 2.1 停 Cube、排空请求

确认生产、开发没有进行中的 Agent Run、异步视频任务、充值等写操作。
先在开发仓库运行 `make local-shutdown`（其他运行方式停相应进程）。
随后在杭州 root shell 从当前已发布应用包定位 Compose，取得应用和配置 Flow 的共同发布锁；
在同一 shell 一直持锁直至生产验收通过或回退（不要关闭终端）：

```bash
set -euo pipefail
umask 077
exec 9>/opt/cube/releases/.publish.lock
flock -x -w 3600 9
CUBE_BUNDLE=$(python3 -c 'import json; print(json.load(open("/opt/cube/releases/production.json"))["backend"]["bundle"])')
CUBE_ENV=/etc/cube/deployment.env
compose_cube() {
  docker compose -f "$CUBE_BUNDLE/deploy/docker/docker-compose.cluster.yml" --env-file "$CUBE_ENV" "$@"
}
compose_cube stop playground worker
compose_cube ps
```

必须使用 stop（不要 down）。现有应用 Flow 的 `make docker-up` 和配置 Flow 的
`compose up --no-deps` 只重建本项目的服务，不删除网络或中转的容器；
`docker compose down` 则会尝试删除 Cube 的默认网络，接有中转时会因活动端点失败。
若维护确实需要删除该网络，应先停机并移除中转项目相关容器（不删卷），网络重建后再启动中转。

### 2.2 AWS 主机停中转、整库导出

在 AWS 主机的现有 Compose 目录，先关闭**仅中转**的公网入口及直连端口，不能停止共享入口或其他服务。
参照原有 `ops/deploy/RUNBOOK.md` 的排空约束：确认没有进行中的连接及上游任务；最后一次
请求完成后再至少等 10 秒。源码 `common/init.go` 默认 `BATCH_UPDATE_INTERVAL=5`，
`model/utils.go` 每隔该时间刷批量更新，`main.go` 收到信号只做 HTTP Shutdown 和看板缓存落库，
**没有批量额度更新的退出刷盘**。检查日志里的批处理完成及无失败；若间隔有调整至少等两轮实际间隔，
仍有连接/批处理/任务则继续等，不得强行停机。确认管理端也不再写入。

```bash
set -euo pipefail
umask 077
docker compose ps --services
# 确认实际服务名，若不同仅修改这两个本地变量。
APP_SERVICE=new-api
DB_SERVICE=postgres
sleep 10
docker compose stop -t 150 "$APP_SERVICE"
test -z "$(docker compose ps -q --status running "$APP_SERVICE")"
docker compose exec -T "$DB_SERVICE" sh -c \
  'exec psql -v ON_ERROR_STOP=1 -U "$POSTGRES_USER" -d "$POSTGRES_DB"' <<'SQL'
SELECT COUNT(*) AS key_count, COALESCE(SUM(remain_quota), 0) AS remain_quota FROM tokens;
SELECT COUNT(*) AS log_count FROM logs;
SELECT COUNT(*) AS grant_count FROM token_quota_grants;
SQL
docker compose exec -T "$DB_SERVICE" sh -c \
  'exec pg_dump -U "$POSTGRES_USER" -d "$POSTGRES_DB" -Fc' > relay-final.dump.partial
test -s relay-final.dump.partial
docker compose exec -T "$DB_SERVICE" pg_restore --list < relay-final.dump.partial >/dev/null
mv relay-final.dump.partial relay-final.dump
chmod 600 relay-final.dump
sha256sum relay-final.dump
```

保留以上四个数据指标（含软删除记录）、校验和与源库。通过 SSH 直接传输 dump 到杭州的
`/opt/cube-relay/backups/relay-final.dump`（目录 0700、文件 0600），不经第三方，不打印 Key 或导出内容。
先在杭州比对 `sha256sum`，随后导入；AWS 主机的中转保持停止，禁止同时扣费。

### 2.3 杭州导入和 N2

```bash
cd /opt/cube-relay
install -d -m 700 backups
sha256sum backups/relay-final.dump
./restore.sh --confirm backups/relay-final.dump --cutover
docker compose ps
docker compose exec -T postgres sh -c \
  'exec psql -v ON_ERROR_STOP=1 -U "$POSTGRES_USER" -d "$POSTGRES_DB"' <<'SQL'
SELECT COUNT(*) AS key_count, COALESCE(SUM(remain_quota), 0) AS remain_quota FROM tokens;
SELECT COUNT(*) AS log_count FROM logs;
SELECT COUNT(*) AS grant_count FROM token_quota_grants;
SELECT key, value FROM options
WHERE key IN ('ServerAddress', 'RegisterEnabled', 'PasswordRegisterEnabled', 'TaskPublicAddress');
SELECT COUNT(*) AS non_cube_active_keys FROM tokens WHERE user_id IS DISTINCT FROM 1 AND status IS DISTINCT FROM 2;
SQL
```

四个数据指标和源库必须一致；非 Cube Key 未停用数必须为 0。
`--cutover` 在中转停止时执行 `cutover.sql`，其中 ServerAddress 指向新 HTTPS 地址、
两个注册选项为 false、非 user_id=1 的 Key 为禁用；不改渠道、模型和额度。
`TaskPublicAddress` 非空时会覆盖通用任务产物 URL 的 ServerAddress 回退，请在切换前确认没有遗留旧域名；
若不符，暂停验收，请管理员确认后另行修改。旧 WebAuthn 凭据受原域名 RP ID 限制，
固定 SESSION_SECRET 会使旧后台会话及旧的签名产物链接失效；请重新用原账号登录。
Cube 模型 Key 及管理 PAT 的身份与校验记录仍在数据库中。

### 2.4 S1 / S2：生产地址变更

继续使用 2.1 的持锁 root shell，在 Cube 停止时备份并原子替换配置：

```bash
STAMP=$(date -u +%Y%m%dT%H%M%SZ)
cp -a /mnt/cube/models.json "/mnt/cube/models.json.before-relay-$STAMP"
cp -a "$CUBE_ENV" "$CUBE_ENV.before-relay-$STAMP"
python3 - <<'PY'
import json
import os
from pathlib import Path
import tempfile

models = Path('/mnt/cube/models.json')
env = Path('/etc/cube/deployment.env')
old, new = 'https://packapi.top', 'http://relay:3000'
original = models.read_text()
assert original.count(old) == 16, '中转地址数不是 16，停止核对'
updated = original.replace(old, new)
json.loads(updated)
key = 'PLAYGROUND_RELAY_BASE_URL='
lines = env.read_text().splitlines()
assert sum(line.startswith(key) for line in lines) <= 1, '配置存在重复键'
lines = [line for line in lines if not line.startswith(key)]
lines.append(key + new)
for path, data, uid, gid in (
    (models, updated, 10001, 10001),
    (env, '\n'.join(lines) + '\n', 0, 0),
):
    fd, tmp = tempfile.mkstemp(dir=path.parent, prefix='.' + path.name + '.')
    with os.fdopen(fd, 'w') as output:
        output.write(data)
        os.fchmod(output.fileno(), 0o600)
        os.fchown(output.fileno(), uid, gid)
    os.replace(tmp, path)
PY
stat -c '%u:%g %a %n' /mnt/cube/models.json "$CUBE_ENV"
make -C "$CUBE_BUNDLE" docker-check ENV_FILE="$CUBE_ENV" DOCKER_WORKERS=1
make -C "$CUBE_BUNDLE" docker-preflight ENV_FILE="$CUBE_ENV" DOCKER_WORKERS=1
make -C "$CUBE_BUNDLE" docker-up ENV_FILE="$CUBE_ENV" DOCKER_WORKERS=1
make -C "$CUBE_BUNDLE" docker-status ENV_FILE="$CUBE_ENV" DOCKER_WORKERS=1
cd /opt/cube-relay
docker compose up -d --no-deps nginx
docker compose exec -T nginx nginx -t
curl --fail --silent --show-error https://relay.cubework.me:8443/api/status
```

`models.json` 属主必须为 10001:10001、0600；env 为 root、0600。
同时把 Flow 共享变量组的 `CFG_PLAYGROUND_RELAY_BASE_URL` 设成 `http://relay:3000`，
不要在持锁时运行 Flow；对方若未设置该可选字段会保留 ECS 原值，若仍设为旧地址则下次配置发布会覆盖。
应用 Flow 只替换镜像/rollout 字段；配置 Flow 从变量组生成并原子替换 env，因此应保持两处一致。
Backend readiness 必须全部为 true（`docker-status` 会读取 `/health/ready`），Worker 数必须为 1。

## 3. 验收及开发切换

- 原后台账号登录，核对渠道、Key、日志；管理员开启两步验证。
- 从生产 Cube 用 MiniMax 含工具调用对话，杭州新增正确的消费日志；核对余额与原值，查看明细、充值记录，调用后余额减少。
- 大盘按空间/Run 消耗、一次充值到账、新手机号注册拿 Key 并对话；博查搜索、豆包朗读各一次。
- 生成一次视频并确认 Worker 能取到完整文件：Cube 以相同 api_base 请求 `/v1/videos/<id>/content`，
  new-api 在该路由代理产物，不依赖 Host 头；若使用返回的绝对产物链接，检查该域名及 8443 从 Worker 可达。
- 停用旧注册入口、非 Cube Key 后验证不能调用；核验 Nginx 限流、流式响应和证书。
- 重启 ECS 一次，确认 NAS 已挂载，Docker、共享入口、中转和 Cube 自动恢复（生产服务正常且未处于手工停止状态）。

确认生产验收完成后在 2.1 的 shell 执行 `flock -u 9`；开启后续发布。
再在开发仓库处理 S3（输入实际 `CUBE_ROOT_DIR/models.json` 路径）：

```bash
set -euo pipefail
read -r -p '开发 models.json 完整路径：' MODELS
STAMP=$(date -u +%Y%m%dT%H%M%SZ)
cp -p .env ".env.before-relay-$STAMP"
cp -p "$MODELS" "$MODELS.before-relay-$STAMP"
python3 - "$MODELS" <<'PYTHON'
import json
from pathlib import Path
import sys

models, env = Path(sys.argv[1]), Path('.env')
new = 'https://relay.cubework.me:8443'
updated = models.read_text().replace('https://packapi.top', new)
json.loads(updated)
key = 'PLAYGROUND_RELAY_BASE_URL='
lines = env.read_text().splitlines()
assert sum(line.startswith(key) for line in lines) <= 1
lines = [line for line in lines if not line.startswith(key)] + [key + new]
models.write_text(updated)
env.write_text('\n'.join(lines) + '\n')
PYTHON
make local-start
```

保留原文件权限和属主；确认开发环境可以对话，且杭州产生该次日志。

## 4. 回退

回退会丢失切换后新增的消费、充值、Key 等写入在 AWS 主机侧的记录，账本无法自动合并。
如已发生写入，先停生产/开发 Cube 与杭州入口、排空，再备份杭州数据库并人工确认如何处置；
不能悄悄覆盖源库。

在生产原持锁 shell（若已释放则重新按 2.1 取得锁、定位 bundle 和停止 Cube）：

```bash
compose_cube stop playground worker
cd /opt/cube-relay
docker compose stop nginx
# 待无请求和后台任务、批量写入落库后再停中转。
sleep 10
docker compose stop relay
./backup.sh
# STAMP 必须是 2.4 本次切换的备份时间戳；若重开 shell 则先手工恢复该变量。
cp -a "/mnt/cube/models.json.before-relay-$STAMP" /mnt/cube/models.json
cp -a "$CUBE_ENV.before-relay-$STAMP" "$CUBE_ENV"
```

在 AWS 主机确认杭州中转已停后，启动原中转并恢复原公网/直连接入，检查原管理接口和模型调用。
把 Flow 变量组恢复到切换前的值，再在杭州运行 `make -C "$CUBE_BUNDLE" docker-up ENV_FILE="$CUBE_ENV" DOCKER_WORKERS=1`
及 `docker-status`，验证生产，再恢复开发配置并启动开发环境。回退成功后释放发布锁。
AWS 主机的中转停机保留两周，其他服务不动；退机器需管理员单独确认。

## 5. 日常维护

```bash
cd /opt/cube-relay
docker compose ps
docker compose logs --tail=100 relay
docker compose restart relay
install -m 644 cube-relay-backup.service cube-relay-backup.timer /etc/systemd/system/
systemctl daemon-reload
systemctl enable --now cube-relay-backup.timer
systemctl start cube-relay-backup.service
systemctl list-timers cube-relay-backup.timer
```

备份每日 03:00（宿主机时区），`pg_dump -Fc` 先写临时文件，成功后改名为 0600 的归档，
每天保留七天；系统盘自动快照作为第二层保护。应用文件日志关闭，stdout/stderr 每容器最多三份 10m，
数据库消费日志保留（监控数据盘增长）；不要把文件备份、env 或日志明文上传。
恢复前停所有调用者、排空并关闭入口，校验 dump、确认覆盖及恢复点，然后：

```bash
cd /opt/cube-relay
read -r -p '已确认的归档完整路径：' DUMP
./restore.sh --confirm "$DUMP"
# 核对四项指标和后台健康后
docker compose up -d --no-deps nginx
```

恢复会先备份现库，再删建、单事务导入、清专用 Redis，最后只启动 relay。任一步骤失败，
公网入口仍关闭，不继续启动。普通灾难恢复不带 `--cutover`，保持备份中选项状态。

### 升级

仍用原 GitHub Actions 构建经过审查的发布制品。优先用 release.json 的完整 image_ref，
也接受发布版本 tag（脚本拉取后以 digest 持久化）。先排空 Cube、外部管理请求和异步任务，
关闭公网入口、等待批量写入完成；按原 `ops/deploy/RUNBOOK.md` 的方式，在隔离备份库预演新镜像两次以及旧镜像对升级后库的兼容性。
new-api 默认 master 启动执行 `model/main.go:migrateDB`，含 GORM AutoMigrate 和显式数据迁移。
**镜像回退只在旧程序与升级后 DB 兼容时安全**；不兼容的 schema/数据变化需另行审核维护计划，
不要直接使用这个升级脚本。预演确认后：

```bash
cd /opt/cube-relay
docker compose stop nginx
sleep 10
read -r -p '已预演的发布版本或 digest：' RELEASE
./update.sh "$RELEASE"
# 只有退出 0 并通过账本和管理接口检查，才重新开放入口
docker compose up -d --no-deps nginx
```

升级锁覆盖备份、拉取、仅替换 relay；启动健康失败自动尝试旧镜像，退出非 0。
如果旧镜像也失败，将保持停机，保留升级前备份和现库。不能仅凭健康检查断言无 schema/数据变化。
仅在确认不兼容、已保存当前数据并决定如何处置升级后写入时，才用 `restore.sh --confirm` 恢复升级前归档；
不要自动覆盖新数据。异常中断先查 `docker compose ps`、运行镜像、现有配置及备份，不盲目重跑。
备份、恢复、升级共用 `.ops.lock`，不要删除锁文件绕过互斥。升级后检查状态、重启前后 UID/Key/额度和模型调用。

本目录不包含生产凭据；证书续期、容器 DNS、镜像实际可拉取性、ECS 重启、模型及业务验收需由维护者在 ECS 验证。
