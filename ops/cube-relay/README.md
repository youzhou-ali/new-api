# Cube 中转站

和 Cube 部署在同一台主机的 `/opt/cube-relay`，Compose 项目 `cube-relay`。后台打包在中转程序里，没有单独的前端。

- 后台：`https://relay.cubework.me:8443`
- 生产 Cube：`http://relay:3000`，走容器网络 `cube-cluster_default`
- PostgreSQL、Redis 只在自己的内部网络，Cube 的容器连不到

渠道、模型、价格、日志都在后台改，即时生效。首次部署和迁移见 [CUTOVER.md](CUTOVER.md)。

## 升级

1. 在 GitHub Actions 运行 `Build AWS release image (GHCR)`。打包后自动转存到阿里云镜像仓库，版本号见运行摘要。
2. 在主机上执行：

```bash
/opt/cube-relay/update.sh <版本>
```

脚本先备份数据库再换镜像，健康检查不过自动换回旧版本。正在输出的对话最多等 2 分钟，之后中断约 10 秒。

新版本如果改了数据库表，旧程序不一定认得新表，升级前先确认。要连数据库一起退回，就用升级前的备份恢复，升级后的扣费会丢。

主机从 GHCR 拉镜像太慢，所以经阿里云镜像仓库中转。补传某个版本，单独运行 `Copy relay image to ACR`。

## 备份与恢复

每天 03:00 自动备份到 `/opt/cube-relay/backups`，留 7 天。

```bash
cd /opt/cube-relay
./backup.sh                                  # 立即备份
./restore.sh --confirm backups/<文件>.dump   # 覆盖现有数据库，覆盖前先备份
```

## 状态与排查

```bash
cd /opt/cube-relay
docker compose ps
docker compose logs --tail=100 relay
docker compose restart relay
```

- 停 Cube 用 `docker compose stop`，不要用 `down`：中转接在它的网络上。
- 账本在 Docker 卷里，清理磁盘时不要清卷。
- 证书由主机现有的 certbot 定时续期，续期后自动重载中转的 Nginx。
