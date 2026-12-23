# Cube 中转站

中转和 Cube 在同一台 ECS 上。中转目录为 `/opt/cube-relay`，Compose 项目名为 `cube-relay`。管理后台随 New API 镜像发布。

- 管理员在 [中转后台](https://relay.cubework.me:8443) 维护渠道、模型和计价。开发环境的 OpenAI 兼容地址为 `https://relay.cubework.me:8443/v1`。
- 生产 Cube 通过 `cube-cluster_default` 直连 `http://relay:3000`。停止 Cube 用 `docker compose stop`，保留共享网络。
- 主库和日志使用 Cube 所用 RDS 实例的独立库 `cube_relay_prod`。Redis 只接入中转内部网络。已完成[一次切换](CUTOVER.md)，旧 PostgreSQL 保持停止。

## 人民币计费

Cube 线上使用站点配置 `general_setting.quota_display_type=CNY`、`USDExchangeRate=7`、`Price=7`、`QuotaPerUnit=3500000`。1 美元 = 7 元 = 700 积分，1 元 = 500,000 原生单位，1 积分 = 5,000 原生单位。切换前的积分和消费记录不重算。

模型表达式按美元计价。美元报价直接填写，人民币报价除以 7 后填写，保留原计费单位。新增 Seedance 时分别核对每个分辨率下有、无视频输入的每百万 Token 价格。升级后检查 `/api/status` 的币种、汇率和额度比例，再通过 `/api/pricing` 核对实际表达式。站点显式定价优先于镜像内置价。

## 后续升级

在 GitHub Actions 运行 `Build release image (GHCR)`。核对发布版本的数据库要求。中转账号无 DDL 权限，表结构有变化时要先准备并执行对应增量 SQL。首次建表文件不可在已用库上重跑。

在 Mac 上安装 crane 并登录 Workbench CLI，设置 `CUBE_ECS_ID` 后执行以下命令。

```bash
ops/cube-relay/deploy.sh <版本>
```

脚本在 Mac 下载镜像，上传 ECS 后校验 SHA-256，再导入并删除临时包。`--load-only` 仅导入。正常升级由 ECS 的 `update.sh` 更换中转容器，不导出数据库。健康检查失败只换回前一版镜像。避免并行部署，连接中断时可用 `journalctl -u cube-relay-update` 查结果。

### 豆包音色目录

`deploy.sh` 只传镜像。首次启用音色查询时，先核对主机 `/opt/cube-relay/docker-compose.yml` 和待发版本的差异，合入 `relay` 的两个环境变量。在主机受保护的 `.env` 中设置 `VOLCENGINE_SPEECH_ACCESS_KEY_ID` 和 `VOLCENGINE_SPEECH_SECRET_ACCESS_KEY`，文件权限为 `0600`。只授予所需的火山 `ListSpeakers` 查询权限。执行 `docker compose config --quiet` 后再按上文部署。不要打印展开后的配置。

升级后用有 `seed-tts-2.0` 权限的限额 Key 实测[查询朗读音色](../../docs/audio-api.md#查询朗读音色)，确认返回在线音色，查询前后额度一致。健康检查不验证火山凭证。缺少凭证时该接口返回 503，合成继续使用渠道 Key。

单独轮换凭证时更新 `.env`，执行 `docker compose config --quiet` 和 `docker compose up -d --no-deps --pull never --wait relay`，再复测查询。仅执行 `restart` 不会重新加载环境变量。

## 备份与恢复

日常使用 RDS 的自动快照和日志备份。恢复前核对可恢复时间范围，先将中转库恢复到隔离环境并核账。ECS 上的 `cube-relay-backup.timer` 已停用，升级和迁移时不要启用。旧主机可用 `systemctl disable --now cube-relay-backup.timer` 停用并取消开机自启。

仅在明确需要独立 SQL 副本时手动运行 `./backup.sh`。MySQL 8.0.36 客户端只导出中转库的结构和数据。恢复时要执行完整文件，包含 mysqldump 结束注释后的事务，用于精确恢复已结算任务中的 JSON 计费小数。备份含密钥和账单，目录权限为 0700，文件为 0600，异地副本需加密。定时器停用后不会每日清理文件，手动导出后按需清理。

恢复时，在隔离的空库中用维护账号执行 `mysql --login-path=<恢复配置> <空库名> < <备份文件>`。核对表、索引、管理员、渠道、绑定、余额、扣费明细与充值流水。先停止写入并备份现状，再按核对结果决定如何恢复中转库。整实例回滚会同时影响 Cube 的两个库，禁止用它覆盖现网。

## 日常排查

```bash
cd /opt/cube-relay
docker compose ps
docker compose logs --tail=100 relay
systemctl show cube-relay-backup.timer -p ActiveState -p UnitFileState
```

检查日志时隐去请求内容和凭据。主机 certbot 自动续期，续期钩子重载中转 Nginx。请保留切换前的 PostgreSQL 卷和受保护的旧目录，清理磁盘时不要清卷。
