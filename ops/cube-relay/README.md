# Cube 中转站

中转和 Cube 在同一台 ECS 上。中转目录为 `/opt/cube-relay`，Compose 项目名为 `cube-relay`。管理后台随 New API 镜像发布。

- 管理员在 [中转后台](https://relay.cubework.me:8443) 维护渠道、模型和计价。开发环境的 OpenAI 兼容地址为 `https://relay.cubework.me:8443/v1`。
- 生产 Cube 通过 `cube-cluster_default` 直连 `http://relay:3000`。停止 Cube 用 `docker compose stop`，保留共享网络。
- 主库和日志使用 Cube 所用 RDS 实例的独立库 `cube_relay_prod`。Redis 只接入中转内部网络。已完成[一次切换](CUTOVER.md)，旧 PostgreSQL 保持停止。

## 人民币计费

Cube 线上使用站点配置 `general_setting.quota_display_type=CNY`、`USDExchangeRate=7`、`Price=7`、`QuotaPerUnit=3500000`。1 美元 = 7 元 = 700 积分，1 元 = 500,000 原生单位，1 积分 = 5,000 原生单位。切换前的积分和消费记录不重算。

模型表达式按美元计价。美元报价直接填写，人民币报价除以 7 后填写，保留原计费单位。新增 Seedance 时分别核对每个分辨率下有、无视频输入的每百万 Token 价格。升级后检查 `/api/status` 的币种、汇率和额度比例，再通过 `/api/pricing` 核对实际表达式。站点显式定价优先于镜像内置价。

## 即梦 CLI 渠道

[接入与验收](seedance-jimeng-cli-plan.md)列出 7 个 Seedance 版本及 HappyWan 的能力范围。默认不启用，只加入已合并并通过验收的模型。服务只与 relay 共享专用网络，CLI 需要出网，不发布宿主端口。即梦成功时 Cube 记录 0 积分，账号仍会消耗即梦积分。切到官方时按官方渠道现价结算。

1. 保留原有 `doubao`（Seedance）、`alibaba`（HappyWan）渠道和模型价格。在受保护的 `.env` 中配置 `JIMENG_BRIDGE_KEY`（独立随机密钥，至少 32 字符）。专用模式只填 `JIMENG_CLI_TOKEN_ID`（数据库数字 ID）。共享模式设置 `JIMENG_CLI_SHARED=true` 并留空 ID，所有获准使用该渠道分组和模型的 Token 共用账号积分与画布，账号可见素材和成片。两项同时启用、开关值非法或两项均未启用时均不选即梦。按需填单次和每日积分上限，日界为北京时间零点。未设置或 0 不限额，超过上限直接停止。配置密钥轮换前先结清任务，未结请求使用该密钥加密。
2. 将 [jimeng](jimeng/) 目录放到 Compose 文件旁。用 `docker compose --profile jimeng build jimeng-cli` 在 Linux amd64 构建。容器的 `/data` 由持久卷保存。首次授权在本人终端执行 `docker compose --profile jimeng run --rm --no-deps --entrypoint dreamina-canvas jimeng-cli auth login --no-browser`，按官方登录提示完成浏览器授权，再在同一卷执行 `auth wait`、`auth status` 和 `auth account`。设备码只在本人终端短时使用。不要复制其他机器的 OAuth 文件，不要把登录输出放入工单、仓库或日志。
3. 在 `.env` 设置 `JIMENG_OWNER` 为个人 userId、`JIMENG_PROJECT` 为专用画布 ID。执行 `docker compose --profile jimeng up -d --no-deps jimeng-cli`。用同一卷重启验证登录态，确认 `/ready` 为 204 后再更新 relay。单卷仅允许一个工作进程，下载缓存保留 24 小时，不删除账号作品。
4. 新建类型 61 的 `jimeng-cli` 渠道，地址 `http://jimeng-cli:8197`，渠道 Key 与 `JIMENG_BRIDGE_KEY` 一致，不设代理或模型映射。每个启用的模型按 `jimeng-cli::<模型 ID>`（如 `jimeng-cli::happywan`）单独设置插件专属表达式 `tier("jimeng_free", 0)`。共享模式将渠道加入已提供相应模型的官方分组，仅提高即梦渠道的优先级，保留原有官方渠道、分组、Token 和模型权限。专用模式使用独立分组，核对本人可选分组、分组倍率和分组数量上限，只在本人 Token 的 auto 列表中将该组排在原官方组之前。Token 若限制来源 IP，后台无法复验来源时拒绝自动重提。
5. 对每个启用的模型，用限额 Token 验证 `POST /v1/videos`、轮询、两次下载和用量明细。核对实际命中的插件、即梦作品扣分、零额记录及无官方重提，再验证同用户其他 Token 无法读取。停用时先撤回即梦选路，保留服务、渠道和密钥直到在途任务及缓存到期。生产变更按下方升级流程单独执行。

即梦视频及其官方重提任务在 `/v1/responses` 和产物列表中返回需要原 Token 的下载链接。客户端用原来的 Bearer 请求头下载，不要给链接附加凭据。匿名签名和后台管理员预览均不能代替原 Token。共享模式下直接走官方的请求仍可使用原签名链接。同一个 Token 内无法区分不同的 Cube 成员。

在渠道编辑页的「路由与映射 → 路由策略」设置「即梦并发上限」（整数 1–100，默认 10）。保存后下一轮任务轮询生效，调低后已开始的任务继续运行，等空出名额再启动排队任务。重启桥接后，已绑定渠道的队列等待中转重新下发上限。旧中转未传渠道信息的任务沿用原来的 2 个名额。

全部并发名额都因状态无法确认或下载失败而阻塞时，`/ready` 返回 503，新请求可走官方。连续 15 分钟无法确认，或运行达到 24 小时，桥接服务结束本地等待并释放名额。重启后重新观察 15 分钟，24 小时上限仍按原始开始时间计算。遇到 `submission_unconfirmed` 或 `download_failed`，用任务记录中的 `Submit` 或 `Resource` 去即梦核对并找回作品。保留积分预留记录，未核实前不要重新提交。正常退出桥接进程会停止监听，登录态留在挂载卷中。

安全检查参考 [OWASP ASVS 5.0.0](https://owasp.org/www-project-application-security-verification-standard/)、[认证](https://cheatsheetseries.owasp.org/cheatsheets/Authentication_Cheat_Sheet.html)、[会话](https://cheatsheetseries.owasp.org/cheatsheets/Session_Management_Cheat_Sheet.html)、[SSRF 防护](https://cheatsheetseries.owasp.org/cheatsheets/Server_Side_Request_Forgery_Prevention_Cheat_Sheet.html)和 [REST API](https://cheatsheetseries.owasp.org/cheatsheets/REST_Security_Cheat_Sheet.html)。回归覆盖跨 Token 访问、过期授权、重放、请求篡改、私网地址和下载中断。Linux 登录持久化及真实官方扣费仍需在授权环境验收。

### 视频扩展发布与回退

先从与中转相同的已验收提交重新构建并启动 `jimeng-cli`，再升级中转。`update.sh` 只更新中转。核对运行容器的 `.Image` 与本次构建的 `cube-relay-jimeng:1.6.1-r10` 镜像 ID 一致。旧版也会返回 `/ready` 204，但 r9 及更早版本不会应用渠道并发上限，r8 及更早版本会拒绝带 `execution_expires_after` 的请求，r7 及更早版本还不支持文生和普通参考的画幅推断。

用 Cube 对 Seedance 2.6 Flash 和 HappyWan 分别验证文生视频、参考图和首尾帧，核对实际渠道、零价账单及成片宽高。用 `ratio=adaptive` 或省略画幅，指定分辨率档位和时长。文生视频在提示词中写明“画幅 9:16”。参考图用 720×1280 图片，提示词不写比例，两个模型分别传 `omni_reference_task_type=reference` 和 `reference_task_type=reference`。首尾帧使用两张画幅相同的非标准比例图片。Seedance 请求在 multipart 顶层传 `execution_expires_after=3600`。用模拟官方渠道检查多张参考图画幅冲突时只回退一次，保留原请求的画幅字段，并核对方舟请求顶层的超时值为数字 `3600`。

核对容器内 FFmpeg 可执行。用原 Token 重复下载视频和所请求的尾帧，比对摘要。检查静音结果没有音轨、缺省保留原片，尾帧与最后显示帧一致。指定 `watermark=false` 时检查原片是否有可见水印，若有则撤回对应模型的个人优先级。在目标主机用 60 MiB 和接近 200 MiB 的自制 MP4 验证下载和分流，不向官方提交测试订单。

升级前用普通用户视角保存 `/api/pricing` 中这 8 个模型的官方价格。即使不启用即梦渠道，共享模型也会校验官方表达式的全部 `u()` 字段，包括未命中的分支。优先检查 `billing_plugin_variants` 中官方插件的表达式，无分项时检查模型的 `billing_expr`。对照待发版的官方插件，方舟只用 `tokens`、`resolution`、`video_input`，百炼 HappyWan 只用 `seconds`、`resolution`。特别核对依赖站点配置的 Fast 和 Mini。缺价或字段不兼容时保留现有版本。升级后再比对官方分项和普通 Token 的可用模型，通过后才把扩展加入个人组。不能把即梦零价填到模型级。

**撤回时，共享模式将即梦渠道移入无用户的独立分组，专用模式从本人 Token 的 auto 分组中移除即梦组并恢复原有组顺序。保留当前镜像、桥接、渠道和密钥。** 在途任务继续轮询，已切到百炼的 HappyWan 用原任务号查询和下载。#27 只认识方舟子任务，直接换回该镜像会使百炼子任务的原 ID 失效，已扣费用也不会因此退回。

换镜像前同时核对目标镜像和 `update.sh` 健康检查失败时会恢复的镜像。只要其中一个不识别百炼子任务，就要先停止即梦接单，确认所有即梦父任务及 `task_jm_*` 百炼子任务已结清，取回所需成片且下载保留期已结束。仍需按原 ID 下载时保留兼容版本。误回退后恢复兼容镜像并按原 ID 核查，不重发生成或恢复数据库。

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
