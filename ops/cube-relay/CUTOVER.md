# New API 一次切换到 Cube 所用的 RDS MySQL

2026-12-13 已完成。主库和日志使用 `cube_relay_prod`，旧 PostgreSQL 15.17 已停机并保留数据卷。以下为首次切换记录，现网不要重新执行。日常操作见[运行手册](README.md)。

只从当前 Cube 中转读取数据。停写一次、复制一次、核对后启动。AWS 继续独立运行。Cube 只使用 RDS 中的一套账本，无双写或增量同步。

## 1. 建库与建表

1. 在 Cube 的 RDS MySQL 8.0.36 实例创建独立库 `cube_relay_prod`。推荐使用以下 SQL，或在 RDS 控制台建库后核对字符集。
2. 用建表账号在新空库执行一次 [schema.sql](pg2mysql/schema.sql)。文件以 `USE cube_relay_prod` 开头，只有选库和 39 条建表语句，含 480 列、主键和索引。表显式采用 InnoDB、`utf8mb4_bin`，区分大小写，时间保留微秒。执行后各表保留为空，不要先启动应用。若执行中断，检查已建表，只补失败和未执行的语句。
3. 创建独立账号 `cube_relay_app`。应用只需对 `cube_relay_prod.*` 增删改查，无需建表、修改结构或访问 Cube 两个库。生产授权采用 RDS 的 `DMLOnly`，该预设还包含临时表、锁表、查看视图、执行存储过程、事件和触发器等权限。核实 ECS 经现有 VPC 可连接 RDS 内网地址。不开放数据库公网访问。

```sql
CREATE DATABASE `cube_relay_prod` CHARACTER SET utf8mb4 COLLATE utf8mb4_bin;
```

新库单独授权和逻辑备份，与 `cube_prod`、`cube_playground_prod` 共用实例的容量、连接配额和故障域。这次把数据库移出应用机，不新增分片、RDS 副本或应用副本。高可用能力沿用现有实例规格。Redis 继续作为本机缓存。

## 2. 切换前准备

- 复核源库仍是本机 `newapi`，主库和日志同库。目标使用 [RDS 内网地址](https://help.aliyun.com/zh/rds/apsaradb-rds-for-mysql/connect-to-an-apsaradb-rds-for-mysql-instance)，检查可用空间、连接余量和备份策略。记录切换前 Cube 的全部有效 Token 绑定、余额、用量、账单、充值流水和渠道状态，避免保存明文 Key。
- 从同一提交构建 New API 镜像和迁移工具。当前发布工作流的 `database_mode` 选 `unchanged`，建表和跨库复制单独执行。用 `ops/cube-relay/deploy.sh --load-only <版本>` 预载新镜像，**不要在旧目录执行升级**。旧镜像 `ghcr.io/youzhou-ali/new-api:20261110t151830290294z-d80aa92bda80` 没有关闭自动迁表的开关。
- 在 Mac 上构建 Linux 工具，准备备份客户端。上传至 ECS，核对 SHA-256 后用 `docker load` 导入客户端，确认镜像名与 Compose 一致。主机无需安装 Go 或常驻 MySQL。

```bash
CGO_ENABLED=0 GOOS=linux GOARCH=amd64 go build -trimpath -ldflags='-s -w' \
  -o ops/cube-relay/pg2mysql-linux-amd64 ./ops/cube-relay/pg2mysql
crane pull --platform linux/amd64 public.ecr.aws/docker/library/mysql:8.0.36 mysql-client.tar
shasum -a 256 ops/cube-relay/pg2mysql-linux-amd64 mysql-client.tar
```

将新版运维文件和可执行工具放到 `/opt/cube-relay-rds`（0700）。按 [.env.example](.env.example) 在该目录受保护的 `.env`（0600）填写新版镜像、`RELAY_MYSQL_HOST`、端口（默认 3306）、账号和密码，沿用原 `SESSION_SECRET` 和 `REDIS_PASSWORD`。含特殊字符的值用 Compose 单引号字面量。不要在聊天、命令行或配置检查输出中暴露密码。避免 shell 环境变量覆盖文件内容。

```bash
cd /opt/cube-relay-rds
docker compose --profile maintenance config --quiet
./migrate.sh check
```

预检由一次性容器访问原 PostgreSQL 和 RDS，用只读事务检查源账本、管理员、授权、任务状态、两端表和列、目标结构及空表，再逐行读取源数据。预检不模拟写入。停写后导入时会重复检查。检查失败先修复，不能跳过。

## 3. 一次切换

以下每步成功才继续。整个窗口暂停发版和管理操作。保留原目录、镜像、数据卷、证书及两个 Docker 网络，禁止执行 `down`、`--remove-orphans` 和清卷。

1. 停止备份定时器，确认备份和升级已退出。确认没有执行中的 Cube Run、生成任务或未结算任务。用现有 Cube 运维流程停止 Backend、Worker 等调用方。关闭中转入口和写入，保持源库运行，最后备份一次。
2. 在新目录执行复制和独立复核。脚本会检查旧入口和中转容器均已停止，并与旧目录的备份互斥。迁移程序使用 PostgreSQL 只读一致性快照，按列名保留原 ID、凭据、渠道、价格、余额、任务和全部日志。MySQL 在一个严格模式事务内批量插入并读回，按表比较每行 SHA-256 和重复次数，处理时区、定长字符填充、JSON 键序和数值精度。全部相符才提交。目标非空时拒绝导入。

```bash
set -e
systemctl stop cube-relay-backup.timer
# 确认维护进程已退出，Cube 写入方已停
cd /opt/cube-relay
docker compose stop nginx relay
archive=$(./backup.sh)
docker compose exec -T postgres pg_restore --exit-on-error --file=/dev/null < "$archive"
cd /opt/cube-relay-rds
./migrate.sh copy
./migrate.sh verify
```

3. 核实 39 张表逐表通过，目标自增主键的下一个值高于已导入最大值。原 PostgreSQL 未使用的序号空隙不迁移。复核完成后停止原 PostgreSQL 与 Redis，将原目录保存在一个未占用的私有路径，新目录改回 `/opt/cube-relay`，沿用同一 Compose 项目名。先重建无持久化的 Redis 和中转，暂缓开放入口。

```bash
set -e
cd /opt/cube-relay
test ! -e /opt/cube-relay-before-rds
docker compose stop redis postgres
cd /opt
mv cube-relay cube-relay-before-rds
mv cube-relay-rds cube-relay
cd /opt/cube-relay
docker compose up -d --pull never --force-recreate --wait --wait-timeout 180 redis relay
docker compose exec -T relay wget -qO- http://localhost:3000/api/status
./backup.sh
```

4. 连接池上限 20、空闲 5、连接寿命 300 秒，时间按 UTC 读写。不设置 `LOG_SQL_DSN`。`SQL_AUTO_MIGRATE=false` 让主节点保留后台任务，启动时读取表列、安装记录和旧令牌截止时间，缺失即失败。无自动建表或空库初始化。仅在新中转健康、内网鉴权和首份备份通过后执行下列操作，再按原流程启动 Cube 调用方。

```bash
set -e
cd /opt/cube-relay
install -m 644 cube-relay-backup.service cube-relay-backup.timer /etc/systemd/system/
systemctl daemon-reload
systemctl enable --now cube-relay-backup.timer
docker compose up -d --pull never --wait nginx
```

## 4. 验收与失败处理

- 核实中转连接的是新库。Cube 仍走 `http://relay:3000`，开发和后台仍走 `https://relay.cubework.me:8443`。复核登录入口、未认证模型请求返回 401、授权模型列表以及 Cube 现有全部绑定（上次 10 个）的余额、账单合计、空间和 Run 分组、充值流水。检查渠道和价格，Gemini 保持禁用。若做真实调用，使用独立限额 Key 并核对新增扣费。
- 导入报错时保持停写。提交前失败会回滚。若提交结果不明，先 `./migrate.sh verify`，仅当确认仍为空库才可重试复制。独立复核要在新中转启动前执行，启动后后台任务会修改数据。
- 新库未接收新业务写入时，可停新版，换回受保护的原目录、原镜像和原定时器，用原 Compose 启动 PostgreSQL、Redis、中转和入口，再启动 Cube。已有新业务写入就保持停写，按[恢复流程](README.md#备份与恢复)先在隔离库恢复、对账。禁止直接切回旧账本或对整个共享 RDS 做覆盖恢复。
- 验收后检查定时器和首份可恢复备份。旧 PostgreSQL 保持停止，何时删除旧卷和备份另行决定。

## 5. 本地验证记录

2026-12-12，在隔离环境使用 Go 1.26.10、SQLite 3.50.4、PostgreSQL 17.10、MySQL 8.0.36。

- `go test -count=1 ./...` 通过 48 个有测试的包，`go build ./...` 和上面的 Linux amd64 静态构建通过。指定临时数据库的 `TEST_POSTGRES_DSN`、`TEST_MYSQL_DSN` 后，`go test -count=1 ./model ./ops/cube-relay/pg2mysql` 通过。
- 三种主库均用空库及旧版本数据库验证。旧版基线为 `65c71ca3`（数据库代码与线上 `d80aa92bda80` 一致）。以主节点连续两次调用 `InitDB()`、`InitLogDB()`、`CloseDB()`，覆盖默认升级、`SQL_AUTO_MIGRATE=false`、独立日志库、超过 32 位的余额和已有令牌。
- 在 MySQL 8.0.36 执行本次建表 SQL，用仅有上述四种权限的账号执行 `pg2mysql check`、`pg2mysql copy`、`pg2mysql verify`。39 张表共 94,014 行合成数据通过。核对 33 个自增字段的下一编号均高于已导入的最大值。用同一账号连续两次初始化主库、权限、登录加密、设置和日志，均成功。接近末尾注入写入故障后全库无持久化写入。结构偏差、重复导入、任务未完成和读回差异均被拦截。
- 使用与 Compose 一致的 [mysqldump 选项](https://dev.mysql.com/doc/refman/8.0/en/mysqldump.html)导出，恢复到独立空库后逐表数据汇总摘要一致。Compose 2.27.1 的 `config --quiet`、维护配置、缺参拦截及脚本 `bash -n` 通过。本机无 Docker 引擎，尚未启动整套容器。

## 6. 生产验收

2026-12-13，从应用 ECS 的 PostgreSQL 15.17 一次切换至 RDS MySQL 8.0.36。应用镜像基于 `f20cbed142dc` 在本机构建并直传，未推送 GHCR。切换前两端分别完成备份，按授权仅保留管理员账号。迁入 RDS 时清除失效 Key，只为有历史引用的记录保留编号。旧站独立运行，关闭自助注册，保留登录和 API。

- 首次复制在任务快照的 JSON 小数校验处回滚。确认所有目标表为空后，改用 DECIMAL 写回原始预估值。重新导入及独立逐行验证均通过，共 39 张表、105,739 行。33 个自增字段检查通过，预留旧用户编号。
- Cube 的 10 个绑定、余额、用量、分组、充值和 1,357 条窗口内的消费记录汇总摘要一致。已验证内网管理鉴权、授权模型列表、公网登录页、未授权请求拦截与 Cube readiness。此次未提交计费生成任务。
- 在无网络的临时 MySQL 8.0.36 中恢复新备份，核对 39 张表。用户、密钥、充值、日志、渠道、配置、60 条任务及其中 7 个精确小数与线上逐表摘要一致。已实测系统备份服务并启用每日定时器。
