# Codex 订阅反代与缓存保活经验指南

本文沉淀自 Cube 通过自建 `new-api` 接入 ChatGPT Codex 订阅渠道（渠道类型 `57`，上游 `https://chatgpt.com/backend-api/codex/responses`）的实际排障与实测经验，用于指导后续面对 Codex CLI 协议调整或 GPT 新模型上线时的快速对齐与排障。

> **核心维护原则**：官方 `QuantumNous/new-api` 已在 Issue 模板中明确表示**不负责将 Codex 订阅接口反代为通用 API 产生的协议兼容问题**（如 [QuantumNous/new-api#3389](https://github.com/QuantumNous/new-api/issues/3389) 长期未修复，`relay/channel/codex/adaptor.go` 长期滞后）。
>
> **后续任何 Codex 渠道协议变更、新模型适配或缓存异常，都必须优先横向对齐以下两个高频跟进上游协议的开源项目，而不是仅依赖官方 `new-api`：**
>
> 1. **`Wei-Shaw/sub2api`**
>    - 重点参考：`backend/internal/service/openai_gateway_forward.go`、`openai_gateway_passthrough.go`、`openai_codex_transform.go`、`openai_ws_forwarder_*.go`
> 2. **`router-for-me/CLIProxyAPI`（CPA）**
>    - 重点参考：`internal/runtime/executor/codex_executor_request.go`、`codex_websockets_request.go`
> 3. **上游官方客户端事实源：`openai/codex`**
>    - 重点参考：`codex-rs/core/src/client.rs`、`codex-rs/models-manager/models.json`

---

## 一、已验证的协议差异与避坑清单

以下结论均经线上 `chatgpt.com/backend-api/codex/responses`（`gpt-6.3-astra` 等模型）控制变量探针实测验证，对应实现见 `relay/channel/codex/adaptor.go`。

### 1. 请求体协议差异（Codex 后端比 `api.openai.com` 更严格）

| 差异点 | 现象 / 上游报错 | 正确处理方式 |
| --- | --- | --- |
| `input[]` 中存在 `role: "system"` | `400 System messages are not allowed` | 原地改写为 `role: "developer"`（保留消息位置与其余字段，不吞消息、不破坏多轮顺序）。 |
| 显式缓存标记字段 | `400 prompt_cache_breakpoint is not supported` / `Unknown parameter: cache_control` | 剥离 item 顶层及嵌套 `content` / `output` 中的 `prompt_cache_breakpoint`、`cache_control`。 |
| 不支持的顶层参数 | `400 Unsupported parameter` | 清空 `prompt_cache_retention`、`prompt_cache_options`、`top_p`、`temperature`、`max_output_tokens`、`frequency_penalty`、`presence_penalty`；保留 `prompt_cache_key`；非 compact 强制 `store: false`。 |
| 非流式调用（`stream: false` 或省略） | `400 Stream must be set to true`（典型触发点：Cube 上下文压缩摘要） | 上游强制 `stream: true` + `Accept: text/event-stream`，`DoResponse` 用 `codexBufferedResponsesStreamHandler` 聚合 SSE 为单次 JSON：原样写出终态 `response` 字节（保留 `id`、`encrypted_content`、`phase`），截断 EOF / `error` / `response.failed` 必须返回明确错误，不能伪造 200。 |
| `reasoning` 项回放 | 官方/Codex 实测支持 | 不要误删 `reasoning` 项；保留 `encrypted_content` 与原始字节。 |

### 2. Prompt Cache 命中率保活的 4 个必要条件（缺一不可）

实测同一套 Cube 多轮对话在官方 API（渠道 30）上缓存命中率达 **82.9%–99.6%**，切到未对齐的 Codex 渠道（渠道 31）后跌至 **0.9%–2.7%**；补齐以下 4 项并上线（镜像 `20261213t143900383222z-44ef547e5f5d`）后，客户端完全不带任何 Codex 请求头（仅传 `prompt_cache_key`、`User-Agent: OpenAI/Python 1.99.0`）实测结果：

- **滑动 `prompt_cache_breakpoint` + 递增多轮历史（E1）**：Turn 1 `0 / 6,763` → Turn 2 **`6,656 / 8,820`（75.5%）** → Turn 3 **`8,704 / 10,877`（80.0%）** → Turn 4 **`10,752 / 10,898`（98.7%）**，每轮均 100% 命中上一轮全部 128-token 对齐前缀，首字耗时由 `2094ms` 降至 `809–1363ms`。
- **顶层非空 `instructions` 自动搬移（E2）**：Turn 1 `0 / 4,728` → Turn 2/3 稳定 **`4,608 / 4,728`（97.5%）**，首字耗时 `~800ms`。

1. **搬移非空顶层 `instructions` 到 `input[]` 开头 `developer` 消息**（对齐 `sub2api#8930` / `sub2api#9350`）
   - **原因**：从 GPT-6.2/6.3 起，Responses API 顶层 `instructions` 语义变为 turn-scoped，**会被拼接在 `input` 之后且不参与前缀缓存**（实测 4.7k token 放顶层 `instructions` 连打 3 轮全为 `cached=0`；移到 `input[0]` `developer` 且顶层置 `""` 则第 2/3 轮稳定 97.6%）。
   - **边界**：仅对**非 `/responses/compact`** 且**非 `previous_response_id` 续链**请求执行搬移；插入位置须在任何前置 `type: "additional_tools"` 项之后。

2. **`input[]` 必须原位字节级修改，严禁 `map` 重序列化与 HTML 转义**（对齐 `sub2api#9350`、CPA `ojson`）
   - **原因**：Go 标准库 `json.Marshal(map[string]json.RawMessage)` 会按 key 字典序重排字段，且把 `<`、`>`、`&` 转义成 `\u003c` / `\u003e` / `\u0026`。
   - 当客户端（如 Cube）逐轮滑动 `prompt_cache_breakpoint` 时，第 N 轮被 `json.Marshal` 改写过的历史消息，在第 N+1 轮断点滑走后走原样透传路径，会导致**同一条历史消息跨轮出现字节漂移**，缓存被精准截断在第一条滑动消息处（线上观测为命中永远卡死在 6,400 / 8,448 tokens）。
   - **做法**：全程使用 `gjson` + `sjson`（`SetRawBytes` / `DeleteBytes`）原位修改，数组拼接直接写原始字节（`joinJSONRawArray`），新增文本编码使用 `json.NewEncoder` + `SetEscapeHTML(false)`。

3. **对齐 Codex 官方粘性路由请求头**（对齐 CPA `applyCodexHeadersWithSIWC` / `applyCodexRoutingHint`、`sub2api` `stripOpenAILegacyResponsesBeta`）
   - **移除过时头**：不再默认注入 `OpenAI-Beta: responses=experimental`，并主动剥离客户端传入的该项（保留其他 beta token）。
   - **自动同步会话头**：从 `prompt_cache_key`（或客户端会话头）自动同步设置 `Session-Id`、`session_id`、`conversation_id`。
   - **路由提示头**：自动注入 `X-Codex-Routing-Hint: model=<upstream_model>[;tier=<service_tier>]`。
   - **客户端指纹**：默认 `Originator: codex-tui`；对非 Codex SDK 客户端（UA 不含 `codex`，如 `OpenAI/Python` / `litellm`）使用标准 `codex-tui` `User-Agent`，同时保留原生 Codex CLI 的 `User-Agent`。
   - **`new-api` 框架特别注意**：`relay/channel/api_request.go` 的 `DoApiRequest` 先执行 `SetupRequestHeader`，**后执行 `ApplyHeaderOverride`**。命中 `codex cli trace` 亲和规则时，`pass_headers` 会把客户端 `User-Agent` 写入 `info.RuntimeHeadersOverride["user-agent"]`，若不将其清理，后续 `ApplyHeaderOverride` 会把规范化后的 UA 覆盖回 `OpenAI/Python`。

4. **中转侧按 `(channel_id, session_key)` 代管并回传 `X-Codex-Turn-State`**（对齐 `sub2api` `guardOpenAICodexTurnStateEcho`）
   - **实测证据**：同样全套 CPA 请求头与前缀，去掉 `X-Codex-Turn-State` 回传后，第 2/3 轮缓存命中立即从 **97.6% 跌回 0%**。
   - **做法**：通用 `/v1/responses` 客户端（Cube / LiteLLM）不会回传该私有响应头。中转在 `DoResponse` 提取上游响应头 `X-Codex-Turn-State` 存入有界内存缓存（滑动 TTL 30 分钟），下轮在 `SetupRequestHeader` 自动回填；若客户端自己传了该头则尊重客户端值。
   - **跨号隔离红线**：缓存键必须包含 `channel_id`（对应单个 OAuth 账号），**严禁把 A 账号签发的 `X-Codex-Turn-State` 回传给 B 账号**，否则会触发上游路由状态错乱或缓存失效。
   - **单实例边界**：当前 `defaultCodexTurnStateStore` 为进程内内存缓存（杭州中转为单实例，重启后下一轮自动重新学习）；若后续扩容为多副本，需迁移到 Redis 或在网关前置层按 `prompt_cache_key` 做实例粘性。

### 3. `new-api` 运营与发布配置相关已知坑

- **新建未保存渠道点「获取模型列表」超时**：`controller/channel.go` 对未保存渠道拉取模型时不会带上表单里的 `Proxy`，杭州 ECS 裸连 `chatgpt.com` 必超时；务必**先保存渠道（含代理），再拉模型**。
- **手动测试渠道报错 `Stream must be set to true`**：在后台测试界面勾选**流式**即可。
- **失败是否自动切渠道**：由系统设置 `RetryTimes` 与 `codex cli trace` 亲和规则的 `skip_retry_on_failure` 共同决定；如果由上游应用（如 Cube）自行负责渠道/模型兜底，需确保 `RetryTimes = 0`。
- **特性分支手动触发 GHCR 构建**：`.github/workflows/ghcr-release.yml` 的 `inputs.source_ref` 默认为 `main`，从非 `main` 分支打包预发布镜像时必须显式传入 `-f source_ref=<branch-or-sha>`，并核对构建日志产出的镜像 tag SHA 后缀是否一致。

---

## 二、后续 Codex / 新模型升级对齐 Checklist

当 OpenAI 发布新一代模型、更新 Codex CLI，或线上出现缓存命中率突降、400 参数拒收、503 过载异常时，按以下顺序对照 `Wei-Shaw/sub2api` 和 `router-for-me/CLIProxyAPI` 最近 2 周的 PR/Commit 核查：

1. **请求头与指纹变化**
   - 检查 `OpenAI-Beta`、`Originator`、`User-Agent`（版本阈值）、`X-Codex-Routing-Hint`、`X-Codex-Beta-Features`、`X-OpenAI-Internal-Codex-Responses-Lite`、`Session-Id` / `session_id` / `conversation_id`、`X-Codex-Turn-State` 是否有新增或废弃。
2. **顶层字段与 `instructions` 形态**
   - 检查新模型对 `instructions`（省略 vs 空串 vs 前置 `developer`）、`store`、`reasoning.effort`（例如 GPT-6.3 的 `persistent` / `disabled` / `max` 档位）、`service_tier`、`include` 的校验规则是否收紧。
3. **多模态与特殊 `input` item 形态**
   - 检查 `input_audio`（如 `audio_url` 归一化）、`input_image`、`additional_tools`、`compaction`（`cmp_` 跨号/跨上游失效）在 `sub2api` / CPA 中是否有新增转换规则。
4. **传输层演进（HTTP SSE vs Responses WebSocket）**
   - 关注上游是否对 HTTP SSE 限流或把长上下文增量缓存进一步向 WebSocket（WSv2）倾斜；CPA 已在 `#9049` 实现可选 `http_to_websockets` 透明转换，`sub2api` 已实现 WSv2 转发与作用域隔离。
5. **缓存命中回归最小探针（先定位再改代码）**
   - 发 3 轮相同长前缀（>4,000 tokens 真实文本）控制变量对比：
     - A 组：直连 `chatgpt.com/backend-api/codex/responses`（对照当前 CPA/sub2api 最新请求头与 body）；
     - B 组：经自建 `new-api` 发往 Codex 渠道；
     - C 组：同请求发往官方 `api.openai.com` 渠道。
   - 快速区分是「客户端前缀漂移」「中转头/字节改写问题」还是「上游模型/账号限流问题」。

---

## 三、长期架构取舍参考

- **短期 / 单订阅号过渡（当前方案）**：在自建 `new-api` 的 `relay/channel/codex/adaptor.go` 内维护上述最小对齐补丁，架构最轻、无需新增服务组件，但每次 Codex 协议大改都需要人工对照 `sub2api` / CPA 同步补丁。
- **长期 / 多订阅号或重度依赖 Codex 订阅**：当需要同时维护多个 ChatGPT/Claude OAuth 账号池、HTTP→WebSocket 透明转换、账号健康度冷却或高频跟进上游协议变化时，建议由 **`sub2api` 或 `CLIProxyAPI`** 专职承接订阅账号反代层，再作为上游渠道（`new-api` 已内置 Sub2API / OpenAI 兼容渠道）挂载到 `new-api` 统一做账本、令牌和分发。
