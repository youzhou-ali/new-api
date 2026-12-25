# Cube 中转站视频生成 API

Cube 通过中转站异步生成视频。Agent 先看 [Cube 接入](#cube-接入百炼视频)，按目标选 [Seedance](#seedance-选型与价格)、[HappyWan 生成与延长](#happywan-生成与延长)、[HappyWan 编辑](#happywan-视频编辑) 或 [Animate Mix](#wan-animate-mix-换人)。直接调接口可从 [OpenAPI](openapi/relay.json) 选请求体，按 [Seedance HTTP 示例](#seedance-http-示例)、[HTTP 提交](#百炼视频的-http-调用) 和 [轮询下载](#轮询和下载) 执行。

阿里云官方 API 文档见 [HappyWan 视频生成](https://help.aliyun.com/zh/model-studio/happywan-video-generation-api-reference) 和 [万相 Wan 2.2 Animate Mix 视频换人](https://help.aliyun.com/zh/model-studio/wan-animate-mix-api)。官方示例中的百炼域名、Key 和异步请求头由中转站处理。百炼示例只使用已接入的 `happywan` 和 `wan2.2-animate-mix`，不要照抄优速版模型 ID。

| 环境 | 中转站根地址 `RELAY_BASE_URL` | Cube 视频部署的 `api_base` |
| --- | --- | --- |
| 生产容器内网 | `http://relay:3000` | `http://relay:3000/v1` |
| 开发环境 | `https://relay.cubework.me:8443` | `https://relay.cubework.me:8443/v1` |

内置模型沿用空间 Owner 的中转站模型令牌 `cube_api_key`。创建、查询、下载均使用同一个 `Authorization: Bearer <中转站模型令牌>`。百炼 Key 只保存在渠道里。管理接口的访问令牌不能用来生成视频。Cube 沿用 `X-Usage-Tag`（空间 ID）和 `X-Usage-Ref`（Run ID）记录用量归属。

下文 HTTP 路径相对**根地址**。服务端示例从环境读取模型令牌 `RELAY_API_KEY`。先用同一令牌查 `GET /v1/models`，确认目标模型对该令牌可见。如果令牌限制了模型，核对它的白名单和 `default` 分组权限。

```bash
RELAY_BASE_URL=https://relay.cubework.me:8443
curl --fail-with-body --silent --show-error \
  -H "Authorization: Bearer ${RELAY_API_KEY}" \
  "${RELAY_BASE_URL}/v1/models" | jq -r '.data[].id'
```

| 操作 | 方法和路径 | 响应 |
| --- | --- | --- |
| 创建任务 | `POST /v1/videos` | HTTP 200，JSON 中的 `id` 是中转站任务 ID |
| 查询状态 | `GET /v1/videos/{id}` | JSON，包括 `status` 和 `progress` |
| 下载成片 | `GET /v1/videos/{id}/content` | 视频二进制，默认输出为 MP4 |

| 模型 ID | HTTP 兼容字段 `size` | HTTP 兼容字段 `seconds` |
| --- | --- | --- |
| [`magi-2`](#sand-ai-magi-2-单条生成) | `1080p` | 4–30 的整数，省略为 5 秒，`-1` 为自动时长 |
| `doubao-seedance-2-6-flash-261215` | `720p`、`1080p` | 4–30 的整数，或 `-1` |
| `doubao-seedance-2-6-261215` | `720p`、`1080p`、`4k` | 4–30 的整数，或 `-1` |
| `doubao-seedance-2-5-flash-261115` | `480p`、`720p` | 4–30 的整数，或 `-1` |
| `doubao-seedance-2-5-260628` | `480p`、`720p`、`1080p` | 4–30 的整数，或 `-1` |
| `doubao-seedance-2-0-260128` | `480p`、`720p`、`1080p`、`4k` | 4–15 的整数，或 `-1` |
| `doubao-seedance-2-0-fast-260128` | `480p`、`720p` | 4–15 的整数，或 `-1` |
| `doubao-seedance-2-0-mini-260615` | `480p`、`720p` | 4–15 的整数，或 `-1` |
| `MiniMax-H3` | `768P`、`2K` | 4–15 的整数 |
| `happywan` | `480p`、`720p`、`1080p` | 2–45 的整数，省略或 `-1` 为智能时长。编辑必须用智能时长 |
| `wan2.2-animate-mix` | 随参考视频 | 随参考视频（2–30 秒） |

## Sand AI MAGI-2 单条生成

在中转站新建「任务插件」渠道（类型 61），选 `sandai`，根地址用 `https://api.sandai.cn`，添加模型 `magi-2`。每个渠道只填一把国内站 API Key，以便后台轮询使用同一把密钥。调用方继续使用中转站模型令牌。

```bash
curl --fail-with-body --silent --show-error \
  -H "Authorization: Bearer ${RELAY_API_KEY}" -H 'Content-Type: application/json' \
  -d '{"model":"magi-2","prompt":"白鹭飞过清晨的湖面","seconds":4,"metadata":{"ratio":"16:9","generate_audio":false}}' \
  "${RELAY_BASE_URL}/v1/videos" > task.json
```

按[轮询和下载](#轮询和下载)取成片。中转站沿用视频任务的统一重试策略，遇到断连、上游返回 `503` 或成功响应缺少有效任务 ID 时，可能再次提交。[Sand AI 单条创建不保证幂等](https://platform.sandai.cn/docs/limits/)。如果上游已受理前一次请求，重试可能导致重复生成和计费。调用方在状态不明时请勿再次提交，已有任务 ID 时直接查询原任务。

- 按[官方限速说明](https://platform.sandai.cn/docs/limits/)，同一组织的所有密钥默认共享每 60 秒 20 次的生成任务查询额度。后台逐任务轮询和下载链接临近一小时有效期时的刷新都会消耗这份额度。高并发时请限制在途任务数或申请提额。
- `ratio` 默认 `adaptive`，也可选 `21:9`、`16:9`、`4:3`、`1:1`、`3:4` 或 `9:16`。首帧用 `input_reference`，可在 `metadata.content` 加一张 `last_frame`。普通参考图、视频、音频可混用，与首尾帧互斥。素材使用 HTTPS 直链，图片和音频也支持 data URL。表单请求用 `metadata_json` 传 JSON 字符串。各项格式见[方舟兼容接口](https://platform.sandai.cn/docs/ark-generations/)。
- [单条生成价格](https://platform.sandai.cn/docs/model-pricing/)为每秒 ¥0.50。按请求时长预扣，自动时长先预扣 30 秒。成功时按上游返回的有效 `duration` 结算，缺失或异常时保留预扣，失败退回预扣。若只上传插件，需为 `sandai` 的 `magi-2` 单独配置任务计费表达式 `tier("standard", u("seconds") * 0.07142857142857142)`，按 ¥7 兑 1 美元换算。

## Cube 接入百炼视频

| 目标 | 选用的模型 | 关键参数 |
| --- | --- | --- |
| 在原片中把主角换成指定角色，尽量保留动作、表情、场景和镜头 | `wan2.2-animate-mix` | 一张角色图的链接、一段视频，`mode` 必选。先用 `wan-std` 预览，`wan-pro` 提高画质 |
| 用文字生成，或指定开始、结束画面 | `happywan` | `reference_task_type=auto`，不传素材或传首帧、尾帧、首尾帧 |
| 参考动作生成新镜头，可换场景、改时长 | `happywan` | `reference_task_type=reference`，提示词说明动作来源、角色和新场景 |
| [按指令编辑原片](#happywan-视频编辑)，修改角色、场景、动作、风格或声音 | `happywan` | `reference_task_type=edit`，至少一段原片，`ratio=adaptive`，Cube 省略 `seconds` |
| 在原片前、后或两端续拍 | `happywan` | `reference_task_type=extend`，只传视频，`ratio=adaptive`，提示词写明方向 |

### 让 Agent 发现模型

中转站的模型目录和 Cube 的部署清单独立。Agent 先调用 `MediaModelList({"kind":"video"})`，再用返回的部署 `code` 作为 `VideoGenerate.model`。中转站 HTTP 请求的 `model` 则用表中的模型 ID。列表里没有目标部署时，先配置清单。省略 `model` 会调用当前默认视频模型。

以下是供 Cube 接入时合入 `models.json` 的两条 `deployments` 示例。`description` 会显示给 Agent。示例使用生产内网地址。Cube 仓库的 `deploy/production/root/models.json` 和 `apps/playground/backend/config/models.json` 分别用上表的生产、开发地址。已有运行目录须同步更新实际加载的清单。保留已有部署、默认模型、凭证引用和用量请求头。

```json
[
  {
    "code": "cube-happywan",
    "name": "HappyWan",
    "kind": "video",
    "provider": "openai",
    "vendor": "dashscope",
    "model": "happywan",
    "api_base": "http://relay:3000/v1",
    "timeout": 600,
    "description": "文字或首尾帧生成用 auto。首帧用 first_frame，末帧 last_frame 须搭配首帧，单独指定末帧可在 options.input.media 中传 type 为 last_frame 的图片链接。参考图、视频、音频可单用或混用，填 reference_images、reference_videos、reference_audio，options.reference_task_type 设为 reference，提示词用图1、视频1、音频1指代。编辑原片用 options.reference_task_type=edit，reference_videos 至少一段，可加图或音频，写清改动和保留项，ratio=adaptive，必须省略 seconds。改声音用 audio=true。延长用 extend 和 ratio=adaptive，只填视频，说明前后方向。size 选 480p、720p、1080p。非编辑任务 seconds 选 2–45，省略为智能时长。"
  },
  {
    "code": "cube-wan2.2-animate-mix",
    "name": "Wan 2.2 Animate Mix",
    "kind": "video",
    "provider": "openai",
    "vendor": "dashscope",
    "model": "wan2.2-animate-mix",
    "api_base": "http://relay:3000/v1",
    "timeout": 600,
    "description": "用指定角色替换原片主角并保留动作和场景。reference_videos 只填一段 2–30 秒的视频路径，options.image_url 填一张可下载的角色图 HTTPS 链接，本地图片需先取得签名链接。options.mode 必填，预览用 wan-std，专业版用 wan-pro。不要用 reference_images、首尾帧、seconds 或 size。prompt 填换人意图，模型只使用素材和参数。"
  }
]
```

### 工具与素材

下面的 JSON 是 `VideoGenerate` 参数。每次选一条，示例 code 对应上面的部署。文件路径相对当前工作目录，须已挂载且可读。`path` 可指定成片保存路径。Cube 自动提交、轮询和下载，转入后台后等通知，避免重提。

- `reference_videos` 填共享存储中的 MP4 或 MOV 路径。Cube 自动签发有效期一小时的公网链接。没有可供百炼访问的下载地址时，先解决文件签名问题。
- `first_frame` 作为首帧文件上传。`last_frame`、`reference_images`、`reference_audio` 会编码成 data URL。首尾帧不能和参考图、参考视频、参考音频混用。
- 示例中的 `https://cdn.example/…` 都要换成真实可下载的链接。私有素材用临时签名链接，覆盖排队和读取时间。不要把签名、模型令牌写进提示词、清单或日志。

## HappyWan 生成与延长

[HappyWan 官方 API](https://help.aliyun.com/zh/model-studio/happywan-video-generation-api-reference) 定义了素材类型、组合和输出参数。下文中 `auto`、`reference`、[`edit`](#happywan-视频编辑)、`extend` 写在 Cube 的 `options.reference_task_type`。不指定时为 `auto`。有参考素材时建议明确选择任务类型，区分生成新镜头、编辑原片和延长原片。

### 文生视频和图生视频

这四种用法都用 `auto`。只给提示词时模型自行构图。指定帧时描述画面如何变化，参考图仅提供外观或风格，不能替代固定帧。

| 用法 | Cube 参数 | HTTP 原生字段 `input.media` | OpenAPI 示例名 |
| --- | --- | --- | --- |
| 文生视频 | 只写 `prompt`，不传素材 | 省略 | `text` |
| 首帧生视频 | `first_frame` 用本地路径 | 一项 `first_frame` | `firstFrame` |
| 尾帧生视频 | 单独指定结束画面时用 `options.input.media` 和可下载图片链接 | 一项 `last_frame` | `lastFrame` |
| 首尾帧生视频 | 同时填 `first_frame` 和 `last_frame`，两者都是路径 | 依次放 `first_frame`、`last_frame` | `firstLastFrame` |

**文生视频**。例如生成 5 秒静音横屏视频。

```json
{
  "model": "cube-happywan",
  "prompt": "固定机位拍摄木桌，一只红色纸鹤振翅飞向窗外，窗帘轻轻摆动。",
  "seconds": 5,
  "size": "720p",
  "ratio": "16:9",
  "audio": false,
  "options": {"reference_task_type": "auto"}
}
```

**首帧生视频**。从指定图片开始，首帧文件使用 PNG、JPEG 或 WebP。

```json
{
  "model": "cube-happywan",
  "prompt": "从图中的折纸开始，纸鹤慢慢展开双翅飞离桌面。",
  "first_frame": "start.png",
  "seconds": 5,
  "size": "720p"
}
```

**尾帧生视频**。Cube 的顶层 `last_frame` 必须和 `first_frame` 一起用。单独传尾帧时，用下例的链接写法。若只有本地图片，先取得受授权的签名链接。

```json
{
  "model": "cube-happywan",
  "prompt": "从空桌面开始，纸鹤飞回画面并落在指定的结束位置。",
  "seconds": 5,
  "size": "720p",
  "options": {
    "input": {
      "media": [
        {"type": "last_frame", "url": "https://cdn.example/end.png"}
      ]
    }
  }
}
```

**首尾帧生视频**。`last_frame` 控制结束画面。另一个开关 `return_last_frame` 请求百炼额外返回成片最后一帧的 JPEG。Cube 默认只保存视频，取 JPEG 的方法见[轮询和下载](#轮询和下载)。

```json
{
  "model": "cube-happywan",
  "prompt": "纸鹤从桌边飞到书架，镜头平稳跟随，自然过渡到尾帧。",
  "first_frame": "start.png",
  "last_frame": "end.png",
  "seconds": 5,
  "size": "720p",
  "options": {"return_last_frame": true}
}
```

### 参考生视频

设 `options.reference_task_type` 为 `reference`。提示词分别用“图1”“视频1”“音频1”指代每一类列表中的第一个素材。下例借用视频的动作，保留角色外观，重新生成场景。

```json
{
  "model": "cube-happywan",
  "prompt": "让图1的角色按视频1的节奏转身、抬手，在海边木栈道上完成同一组动作。保持图1的服装和脸部特征。",
  "reference_images": ["actor.png"],
  "reference_videos": ["motion.mp4"],
  "seconds": 5,
  "size": "720p",
  "ratio": "16:9",
  "audio": false,
  "options": {"reference_task_type": "reference"}
}
```

七种组合都可用。沿用上例的模型和 `options`，只保留下表列出的素材字段并替换提示词。参考音频指导生成。需要成片带声音时设 `audio=true`。

| 组合 | Cube 素材字段 | 提示词示例 | OpenAPI 示例名 |
| --- | --- | --- | --- |
| 仅图 | `reference_images` | 保留图1的角色造型，让角色转身向镜头挥手。 | `refImage` |
| 仅视频 | `reference_videos` | 参照视频1的运镜和运动节奏，改在雪地中拍摄。 | `refVideo` |
| 仅音频 | `reference_audio` | 让舞台灯光跟随音频1的鼓点明灭。 | `refAudio` |
| 图＋视频 | `reference_images`、`reference_videos` | 用图1的角色复刻视频1的动作。 | `refImageVideo` |
| 图＋音频 | `reference_images`、`reference_audio` | 让图1的角色按音频1的节奏跳舞。 | `refImageAudio` |
| 视频＋音频 | `reference_videos`、`reference_audio` | 参照视频1的舞步，按音频1的节拍安排动作。 | `refVideoAudio` |
| 图＋视频＋音频 | `reference_images`、`reference_videos`、`reference_audio` | 用图1的角色复刻视频1的舞步，按音频1的节奏落脚。 | `refAll` |

下例同时使用三类素材，分别提供角色外观、动作和节奏。

```json
{
  "model": "cube-happywan",
  "prompt": "用图1的角色复刻视频1的舞步，按音频1的节奏落脚。",
  "reference_images": ["actor.png"],
  "reference_videos": ["motion.mp4"],
  "reference_audio": ["beat.mp3"],
  "seconds": 5,
  "size": "720p",
  "ratio": "16:9",
  "audio": true,
  "options": {"reference_task_type": "reference"}
}
```

### 视频延长

用 `options.reference_task_type=extend`、`ratio=adaptive`，素材只传 `reference_videos`。延长方向和新增画面写在提示词里。以 5 秒原片为例，单向延长只返回新增片段，保留原片时需自行拼接。双向延长直接返回包含原片的完整视频。

| 方向 | 提示词示例 | Cube 的 `seconds` 及成片 | OpenAPI 示例名 |
| --- | --- | --- | --- |
| 向前 | 向前延长视频1，补出角色进屋并走向桌子的过程。 | `3`，返回开头新增的 3 秒 | `extendBefore` |
| 向后 | 向后延长视频1，角色从桌上拿起纸鹤，递向镜头。 | `4`，返回结尾新增的 4 秒 | `extendAfter` |
| 双向 | 同时向前和向后延长视频1，开头补进屋的镜头，结尾补离开的镜头。 | `9`，返回含原片在内共 9 秒 | `extendBoth` |

```json
{
  "model": "cube-happywan",
  "prompt": "向后延长视频1，角色从桌上拿起纸鹤，递向镜头。",
  "reference_videos": ["motion.mp4"],
  "seconds": 4,
  "size": "720p",
  "ratio": "adaptive",
  "options": {"reference_task_type": "extend"}
}
```

### HappyWan 参数与素材上限

| Cube 参数 | HTTP 原生字段 | 取值与默认行为 |
| --- | --- | --- |
| `prompt` | `input.prompt` | 工具必填，最多 8000 字符。HTTP 原生请求至少提供提示词和素材中的一项，提示词上限 25000 字符 |
| `size` | `parameters.resolution` | `480p`、`720p`、`1080p`，原生写大写 P。默认 1080P。标准版不支持 4K、HDR |
| `seconds` | `parameters.duration` | 2–45 的整数。智能时长在工具里省略，在 HTTP 原生参数中为 `-1`。编辑只用智能时长。延长时按上表区分新增和总时长 |
| `ratio` | `parameters.ratio` | 默认 `adaptive`。也可用 `21:9`、`16:9`、`4:3`、`1:1`、`3:4`、`9:16`。编辑和延长必须用 `adaptive` |
| `audio` | `parameters.audio` | 默认 `true`。设 `false` 生成无声视频，单价不变 |
| `options.watermark` | `parameters.watermark` | 默认 `false`，设 `true` 添加水印 |
| `options.return_last_frame` | `parameters.return_last_frame` | 默认 `false`，设 `true` 请求额外的尾帧图片 |
| `options.output_format` | `parameters.output_format` | 默认 `mp4`，百炼也支持 `mov`。Cube 自动保存建议沿用 MP4 |
| `options.dynamic_range` | `parameters.dynamic_range` | 当前模型沿用 `sdr`。官方文档的 4K、HDR 示例属于其他型号 |

| 素材 | Cube 工具上限 | 百炼接口上限和传法 |
| --- | --- | --- |
| 参考图 | `reference_images` 最多 4 张 | `reference_image` 最多 50 张。单边 240–8000 像素，长短边比例不超过 8，单张不超过 30 MB，支持链接或图片 data URL |
| 参考视频 | `reference_videos` 最多 3 段 | `reference_video` 最多 10 段。MP4/MOV，单段 2–45 秒，合计不超过 45 秒，24–60 fps，单边 240–4096 像素，长短边比例不超过 8，每段不超过 200 MB。只传链接 |
| 参考音频 | `reference_audio` 最多 3 段 | `reference_audio` 最多 10 段。MP3/WAV，单段 2–45 秒，合计不超过 45 秒，每段不超过 15 MB，支持链接或音频 data URL |

Cube 对内联图片和音频另有合计 16 MiB 的请求预算，按 Base64 编码后的大小计算。参考音频原文件共享 6 MiB 上限。用工具时同时满足工具和上游限制。HTTP 提交多份大素材时优先传链接。

## HappyWan 视频编辑

用 `edit` 在原片上修改指定内容，例如保留表演和镜头，只替换角色、背景或对白。想借用动作拍一个新镜头、另定时长时用 [`reference`](#参考生视频)。用一张角色图替换原片主角、无需文字控制时也可选 [Animate Mix](#wan-animate-mix-换人)。

### 编辑参数

| 用途 | Cube 的 `VideoGenerate` | HTTP 请求体 |
| --- | --- | --- |
| 指定编辑 | `options.reference_task_type` 填 `edit` | `parameters.reference_task_type` 填 `edit` |
| 原片与指令 | `reference_videos` 至少填一段视频路径，`prompt` 说明改哪里、怎么改、保留什么 | `input.media` 至少一项 `reference_video`，指令写在 `input.prompt` |
| 补充素材 | 可加 `reference_images`、`reference_audio` 或第二段参考视频。不要传首尾帧 | 追加 `reference_image`、`reference_audio` 或 `reference_video`。每类素材从 1 单独编号 |
| 画幅与时长 | `ratio` 填 `adaptive`，**省略 `seconds`**。工具不接受负秒数 | `parameters.ratio` 填 `adaptive`，`parameters.duration` 填数字 `-1`。不能指定固定秒数 |
| 画质与声音 | `size` 可选 `480p`、`720p`、`1080p`。需要对白、环境声或配乐时设 `audio=true` | `parameters.resolution` 用大写 P，默认 `1080P`。`parameters.audio` 默认 `true`，`false` 会去掉整条音轨 |

素材规格和数量见[参数与素材上限](#happywan-参数与素材上限)。下例把待编辑原片放在视频列表首位，提示词称它为“视频1”。多段视频要写清哪段是原片、哪段只提供动作或运镜。参考音频用来指导生成，`audio` 决定成片是否带声音。若要原声完全一致，下载后按成片时长对齐并合回原音轨。

### 编辑示例

[百炼 API](https://help.aliyun.com/zh/model-studio/happywan-video-generation-api-reference) 支持以下四种素材组合。每个 JSON 都是一次独立的 `VideoGenerate` 调用。右列示例名可用于[提取 HTTP 请求体](#直接提交-json)。

| 素材组合 | 适用场景 | OpenAPI 示例名 |
| --- | --- | --- |
| 仅视频 | 增删物体、改背景、材质、画风、光线、表情或镜头，调整画质，修改对白和配乐。也可传第二段视频参考动作 | `editVideo`、`editSound`、`editMotion` |
| 视频＋图片 | 按图片替换角色、商品或场景 | `editVideoImage` |
| 视频＋音频 | 参考声音修改对白或配乐 | `editVideoAudio` |
| 视频＋图片＋音频 | 同时指定画面和声音的修改目标 | `editAll` |

**只改原片的某一段**。在提示词中用时间、镜头编号或画面事件指定修改范围。模型返回编辑后的整段视频。局部修改的起止位置和保留效果需要看成片确认。

```json
{
  "model": "cube-happywan",
  "prompt": "编辑视频1，只在第1至3秒让桌上的纸鹤发出柔和的金光。其余时段保持原样，全程保留原机位、人物动作和现场声。",
  "reference_videos": ["clip.mp4"],
  "size": "720p",
  "ratio": "adaptive",
  "audio": true,
  "options": {"reference_task_type": "edit"}
}
```

沿用上例时，也可以按下表修改视频列表和提示词，两种用法都保持 `audio=true`。

| 示例 | `reference_videos` | 替换后的 `prompt` |
| --- | --- | --- |
| 只改声音 `editSound` | `["clip.mp4"]` | 编辑视频1，去掉背景音乐，保留对白和现场声，画面和剪辑不变。 |
| 借用另一段动作 `editMotion` | `["clip.mp4", "motion.mp4"]` | 编辑视频1，主角转身后改用视频2中的招手动作。只参考视频2的动作，保留视频1的人物外形、背景、机位和声音。 |

**按角色图换人**。HappyWan 可直接填本地角色图路径。此例生成静音视频，需要保留声音时改为 `audio=true` 并在提示词里说明。

```json
{
  "model": "cube-happywan",
  "prompt": "用图1中的角色替换视频1中的人物，保持原动作、背景和镜头运动。",
  "reference_videos": ["clip.mp4"],
  "reference_images": ["actor.png"],
  "size": "720p",
  "ratio": "adaptive",
  "audio": false,
  "options": {"reference_task_type": "edit"}
}
```

**按参考音频修改配乐**。`reference_audio` 是音频文件路径列表。

```json
{
  "model": "cube-happywan",
  "prompt": "编辑视频1，参考音频1的鼓点和曲风重新配乐。保留画面、对白和脚步声，有对白时降低音乐音量。",
  "reference_videos": ["clip.mp4"],
  "reference_audio": ["beat.mp3"],
  "size": "720p",
  "ratio": "adaptive",
  "audio": true,
  "options": {"reference_task_type": "edit"}
}
```

**同时改角色和配乐**。用同一条指令分别指定图像和声音的来源。

```json
{
  "model": "cube-happywan",
  "prompt": "编辑视频1的第二个镜头，把主角换成图1的角色，配乐节奏参考音频1。保留原表演、机位和对白，其余镜头不动。",
  "reference_videos": ["clip.mp4"],
  "reference_images": ["actor.png"],
  "reference_audio": ["beat.mp3"],
  "size": "720p",
  "ratio": "adaptive",
  "audio": true,
  "options": {"reference_task_type": "edit"}
}
```

更多分时段和多素材写法见[百炼编辑指南](https://help.aliyun.com/zh/model-studio/happywan-guide)和[官方提示词指南](https://help.aliyun.com/zh/model-studio/happywan-video-generation-prompt-guide)。

### 编辑时长与费用

编辑结果可能比原片短约 0.2 秒，剪辑或对齐声音时以实际成片为准。`GET /v1/videos/{id}` 返回的 `seconds` 是输出时长（如果上游提供）。在[百炼原生查询](#百炼原生接口)中，`usage.input_video_duration` 是所有输入视频的总秒数，`usage.output_video_duration` 是成片秒数。计费字段 `usage.duration` 已包含两者，无需再加一次原片时长。

例如 720P 编辑先按 45 秒输入和 45 秒输出预扣 54 元。若输入 5 秒、输出 4.8 秒，按 `9.8 × 0.60 = 5.88` 元结算，退回差额。具体档位和异常处理见[预扣与结算](#预扣与结算)。

## Wan Animate Mix 换人

[万相视频换人官方 API](https://help.aliyun.com/zh/model-studio/wan-animate-mix-api) 支持同一种换人任务的两档质量。目标是让图片里的角色出现在原片中，尽量保留表情、动作、背景和光照。需要改场景或靠提示词控制新动作时，使用 HappyWan 参考生成。

| Cube 参数 | HTTP 原生字段 | 要求 |
| --- | --- | --- |
| `options.image_url` | `input.image_url` | 一张可下载的角色图。JPG/JPEG、PNG、BMP 或 WebP，单边 200–4096 像素，不超过 5 MB |
| `reference_videos` | `input.video_url` | 一段 2–30 秒参考片，单边 200–2048 像素，不超过 200 MB。Cube 支持 MP4/MOV，直接调 HTTP 还可用 AVI |
| `options.mode` | `parameters.mode` | 必填。`wan-std` 为标准版，适合预览。`wan-pro` 为专业版，适合对画质和动作流畅度要求更高的成片 |
| `options.check_image` | `parameters.check_image` | 默认 `true`，生成前检查角色图。该开关不改变内容审核规则 |
| `options.watermark` | `input.watermark` | 默认 `false`，设 `true` 添加水印。注意原生字段在 `input` 内 |
| `prompt` | 无 | Cube 要求填写非空意图，中转站不会将提示词传给 Mix。直接调 HTTP 时省略 |

两份素材的宽高比均需在 1:3 到 3:1 之间。选清晰单人图，人物在画面中的大小尽量和视频相近。三视图建议先裁出正面角色。链接中的中文等非 ASCII 字符需做 URL 编码。

**角色图必须传链接**。Cube 只会自动为参考视频签名。本地角色图须先由有权限的服务提供百炼可读取的 HTTPS 链接。不要填 `reference_images`、`first_frame` 或上传图片文件，Mix 不接受 Base64。时长和画面尺寸跟随参考视频，省略 `seconds`、`size`、`ratio` 和 `audio`。

**标准版**使用 `wan-std`，对应 OpenAPI 示例 `mixStd`。

```json
{
  "model": "cube-wan2.2-animate-mix",
  "prompt": "用指定角色替换原片主角，保留原动作和镜头。",
  "reference_videos": ["motion.mp4"],
  "options": {
    "image_url": "https://cdn.example/actor.png",
    "mode": "wan-std",
    "check_image": true,
    "watermark": false
  },
  "path": "wan-std.mp4"
}
```

**专业版**使用 `wan-pro`，对应 OpenAPI 示例 `mixPro`。下面是独立的可选请求，按需求选一档提交。

```json
{
  "model": "cube-wan2.2-animate-mix",
  "prompt": "用指定角色替换原片主角，保留原动作和镜头。",
  "reference_videos": ["motion.mp4"],
  "options": {
    "image_url": "https://cdn.example/actor.png",
    "mode": "wan-pro",
    "check_image": true,
    "watermark": false
  },
  "path": "wan-pro.mp4"
}
```

百炼[计划于 2027 年 3 月 1 日下线该模型](https://help.aliyun.com/zh/model-studio/model-depreciation)，以实际变更时间为准。

## 百炼视频的 HTTP 调用

### 直接提交 JSON

两个模型都用 `POST /v1/videos`。下例使用百炼的 `input` 和 `parameters`，由中转站处理鉴权、任务和计费。原生字段写法中，分辨率和时长取自 `parameters.resolution` 和 `parameters.duration`。顶层 `size`、`seconds` 和 `metadata` 不会覆盖它们。HappyWan 省略两项时按默认 1080P、智能时长预扣。

**HappyWan 参考动作**。把角色图作为 `reference_image`，视频作为 `reference_video`。HTTP 请求用 `type` 和 `url` 组成的 `input.media` 数组传入素材。

```json
{
  "model": "happywan",
  "input": {
    "prompt": "让图1的角色按视频1的节奏转身、抬手，在海边木栈道上完成同一组动作。保持图1的服装和脸部特征。",
    "media": [
      {"type": "reference_image", "url": "https://cdn.example/actor.png"},
      {"type": "reference_video", "url": "https://cdn.example/motion.mp4"}
    ]
  },
  "parameters": {
    "reference_task_type": "reference",
    "resolution": "720P",
    "duration": 5,
    "ratio": "16:9",
    "audio": false
  }
}
```

**HappyWan 编辑原片**。对应上面的[按角色图换人](#编辑示例)和 OpenAPI 示例 `editVideoImage`。HTTP 直接传原片和角色图链接，`duration` 用数字 `-1`。

```json
{
  "model": "happywan",
  "input": {
    "prompt": "用图1中的角色替换视频1中的人物，保持原动作、背景和镜头运动。",
    "media": [
      {"type": "reference_video", "url": "https://cdn.example/clip.mp4"},
      {"type": "reference_image", "url": "https://cdn.example/actor.png"}
    ]
  },
  "parameters": {"reference_task_type": "edit", "resolution": "720P", "duration": -1, "ratio": "adaptive", "audio": false}
}
```

**Animate Mix 换人**。注意模型 ID 里的点号和连字符。把 `mode` 改为 `wan-pro` 即可选择专业版。

```json
{
  "model": "wan2.2-animate-mix",
  "input": {
    "image_url": "https://cdn.example/actor.png",
    "video_url": "https://cdn.example/motion.mp4",
    "watermark": false
  },
  "parameters": {
    "mode": "wan-std",
    "check_image": true
  }
}
```

[OpenAPI](openapi/relay.json) 的 `POST /v1/videos` 提供每种用法的完整请求。可在中转站仓库根目录按上文示例名提取一个请求体，保存为 `request.json`。下例选 `editVideoImage`。素材路径按需替换，已有请求体时跳过提取。

```bash
jq -e --arg name editVideoImage \
  '.paths["/v1/videos"].post.requestBody.content["application/json"].examples[$name].value' \
  docs/openapi/relay.json > request.json
```

```bash
curl --fail-with-body --silent --show-error \
  -H "Authorization: Bearer ${RELAY_API_KEY}" \
  -H 'Content-Type: application/json' \
  --data-binary @request.json \
  "${RELAY_BASE_URL}/v1/videos" > task.json
```

百炼的 [OSS 临时 URL](https://help.aliyun.com/zh/model-studio/get-temporary-file-url) 只适用于同一阿里云主账号、上传时绑定同一模型的文件，中转站会自动设置解析请求头。使用 Cube 中转站模型令牌时，直接提供百炼可下载的 HTTPS 链接即可。

### 导出视频接口的 OpenAPI

需要导入接口工具时，下面的命令只提取创建、查询、下载三个接口及其示例和鉴权定义。导入后按运行环境选择服务地址，并在客户端配置中转站模型令牌。

```bash
jq '{
  openapi, info: (.info + {title: "Cube 中转站视频 API"}),
  servers: [{url: "https://relay.cubework.me:8443"}, {url: "http://relay:3000"}],
  paths: (.paths | with_entries(select(.key | startswith("/v1/videos")))),
  components: {
    securitySchemes: (.components.securitySchemes | {BearerAuth}),
    schemas: (.components.schemas | {OpenAIVideo, OpenAIVideoError, ErrorResponse})
  }
}' docs/openapi/relay.json > cube-video.openapi.json
```

### Cube 表单字段对照

使用 `VideoGenerate` 时由 Cube 组装 multipart 表单。以下映射供对接和排错。

| Cube 工具参数 | 中转站表单 | 百炼请求 |
| --- | --- | --- |
| `model` 部署 code | `model` 为部署对应的模型 ID | `model` |
| HappyWan 的 `prompt`、`size`、`seconds` | 独立同名字段 | `input.prompt`、`parameters.resolution`、`parameters.duration` |
| HappyWan 的 `first_frame`、`last_frame` | 首帧文件 `input_reference`，尾帧是 `metadata_json.content` 中的 `last_frame` | `input.media` 的 `first_frame`、`last_frame` |
| HappyWan 的 `reference_images`、`reference_videos`、`reference_audio` | `metadata_json.content` 中每项含 `type`、`role` 和对应的 URL 对象 | `input.media` 中的 `reference_image`、`reference_video`、`reference_audio` |
| HappyWan 的 `ratio`、`audio`、`options.reference_task_type` | `metadata_json` 中的 `ratio`、`generate_audio`、`reference_task_type` | `parameters.ratio`、`parameters.audio`、`parameters.reference_task_type` |
| Mix 的 `options.image_url`、`reference_videos` | `metadata_json` 中的 `image_url` 和一条 `reference_video` | `input.image_url`、`input.video_url` |
| Mix 的 `options.mode`、`options.check_image`、`options.watermark` | `metadata_json` 中的 `mode`、`check_image`、`watermark` | `parameters.mode`、`parameters.check_image`、`input.watermark` |

`metadata_json` 是一个序列化一次的 JSON 对象。Cube 将 `options` 的字段直接放进该对象。用 JSON 调用兼容接口时，相同内容放在 `metadata` 对象里。两种兼容写法都不要同时传顶层 `input`。

编辑时可对照 OpenAPI 的 multipart 示例 `happywanEdit`。表单中省略 `seconds` 和 `duration`，把 `reference_task_type` 设为 `edit`，`ratio` 设为 `adaptive`，连同 `content` 一起序列化到 `metadata_json`。中转站将时长转换为 `parameters.duration=-1`。

HappyWan 兼容写法中，顶层 `seconds` 和 `duration` 同时提供时必须相等。两者都省略时才读取 `metadata.duration`。Cube 工具不能在 `options` 里写 `duration`、`seconds`、`size`、`resolution` 或 `ratio`。

### 百炼原生接口

中转站管理员在渠道中选择 `alibaba` 任务插件，使用北京区业务空间专属域名 `https://{WorkspaceId}.cn-beijing.maas.aliyuncs.com` 和具有这两个模型推理权限的百炼 Key。Cube 客户端沿用中转站地址和模型令牌。

需要百炼响应格式时，使用同一中转站根地址和模型令牌，把上面的 JSON 发往对应原生路径。一次任务只选一个创建入口。用返回的 `output.task_id` 查询 `GET /ali/api/v1/tasks/{task_id}`，`output.task_status` 为 `SUCCEEDED` 时取成片。下载百炼返回的临时链接时不要携带中转站令牌。

| 模型 | 原生创建路径（POST） | 成片字段 |
| --- | --- | --- |
| `happywan` | `/ali/api/v1/services/aigc/video-generation/video-synthesis` | `output.video_url` |
| `wan2.2-animate-mix` | `/ali/api/v1/services/aigc/image2video/video-synthesis` | `output.results.video_url` |

### 预扣与结算

内置价格按[百炼北京区价目表](https://help.aliyun.com/zh/model-studio/model-pricing)换算，沿用中转站每美元 7 元的汇率。失败任务退回预扣。以下单价均为人民币，未叠加管理员自定义价格或分组倍率。

| 模型 | 每秒单价 | 预扣 | 成功后结算 |
| --- | --- | --- | --- |
| HappyWan | 480P 0.30 元、720P 0.60 元、1080P 1.20 元 | 指定输出时长或智能时长上限 45 秒，有参考视频再预扣 45 秒 | 按输出分辨率计输入与输出视频总时长。5 秒输入、4.8 秒输出的 720P 参考生成共 5.88 元 |
| Animate Mix | `wan-std` 0.60 元、`wan-pro` 0.90 元 | 输出上限 30 秒 | 仅按 `usage.video_duration` 计输出，5 秒分别为 3 元和 4.50 元 |

HappyWan 的请求上限仍为 45 秒。结算时，中转站为输入和输出各留一帧（按默认 24 帧/秒计算）的取整误差，按百炼返回的小数秒计费。若时长为负、超出容差或总时长与已知分项矛盾，中转站记录用量异常并保留预扣。

## 轮询和下载

保存 `POST /v1/videos` 响应中的 `id`。任务可能在 `queued` 或 `in_progress` 停留几分钟，可以每 10–15 秒查询一次。创建请求超时且未拿到 ID 时，先查中转站任务记录再决定是否重提，以免创建两个计费任务。

```bash
TASK_ID=$(jq -er '.id' task.json)

curl --fail-with-body --silent --show-error \
  -H "Authorization: Bearer ${RELAY_API_KEY}" \
  "${RELAY_BASE_URL}/v1/videos/${TASK_ID}"
```

`status: "completed"` 后下载视频并保存到 Cube 的文件存储。百炼返回的临时视频地址通常只保留 24 小时，完成后及时下载。已完成的查询响应可以返回 `seconds`（字符串）和 `size`。收到 `status: "failed"` 时结束轮询，记录任务 ID 和返回的 `error`（如有）。

```bash
curl --fail-with-body --silent --show-error \
  -H "Authorization: Bearer ${RELAY_API_KEY}" \
  "${RELAY_BASE_URL}/v1/videos/${TASK_ID}/content" \
  --output result.mp4
```

HappyWan 要额外取尾帧时，在 `parameters`、兼容写法的 `metadata` 或 Cube 的 `options` 中设 `return_last_frame: true`。若查询响应含 `last_frame_url`，将这个相对路径拼到中转站根地址，用同一模型令牌 GET 下载 JPEG。百炼原生查询保留 `output.last_frame_url`，访问该外部链接时不带中转站令牌。

### 常见问题

| 现象 | 检查项 |
| --- | --- |
| 中转站能看到模型，`MediaModelList` 没列出 | 核对 Cube 当前加载的 `deployments`、`kind=video` 和空间 Owner 的可用模型。两个目录独立维护 |
| Mix 提示缺少图片或视频链接 | 检查 `options.image_url` 和单个 `reference_videos` 路径。图片不能是 data URL。确认两个链接未过期且公网可读 |
| `edit requires a reference video, adaptive ratio and smart duration` | 至少传一段 `reference_video`，设 `ratio=adaptive`。Cube 删掉 `seconds`，HTTP 原生请求设 `parameters.duration=-1` |
| HappyWan 提示帧和参考素材冲突 | 固定开头或结尾用帧，参考角色或动作用参考素材。一次请求只选一组 |
| 额度足够生成几秒却被拒 | 对照[预扣与结算](#预扣与结算)检查预扣上限。例如 5 秒标准版 Mix 预扣 18 元，成功输出 5 秒后按 3 元结算 |
| 上游提示真人、肖像或内容审核限制 | 两个模型都受上游审核约束。核对素材授权和上游错误码，不能保证任意真人参考片通过。不要重复提交同一被拒请求 |

## Seedance 和 MiniMax H3

### Seedance 选型与价格

**Seedance 2.6 和 2.6 Flash 都不支持 `480p`，传入会在预扣前返回 HTTP 400。** 初次验证可用 2.6 Flash、`720p`、4 秒。需要 `4k` 或更多参考素材时选 2.6 旗舰版。需要 `480p` 且时长超过 15 秒时可选 2.5 Flash。H3 验证用 `768P`、4 秒。分辨率还受生成模式和素材限制，详见[火山方舟参数](https://docs.volcengine.com/docs/ark/create-video-generation-task-api?lang=zh)和 [MiniMax H3 参数](https://platform.minimax.io/docs/api-reference/video-generation-v2-create)。

下表是三款新增型号的方舟标准价。每档按**无视频输入 / 有视频输入**列出人民币元/百万 tokens。只有图片或音频参考时按无视频输入计。末列为 16:9、5 秒、无视频输入的参考费用，按 **720p / 1080p** 排列，单位为元。

| 型号与中转站模型 ID | 输出时长 | 方舟参考素材与用途 | 分辨率及单价（无 / 有） | 5 秒费用（720p / 1080p） |
| --- | --- | --- | --- | --- |
| 2.6 Flash `doubao-seedance-2-6-flash-261215` | 4–30 秒或 `-1` | 最多 10 图、5 视频、5 音频。支持首尾帧、全模态参考、编辑、延长和原生音频 | 720p 28 / 17，1080p 25 / 15 | 3.024 / 6.075 |
| 2.6 旗舰版 `doubao-seedance-2-6-261215` | 4–30 秒或 `-1` | 最多 30 图、10 视频、10 音频，合计 50 份。支持编辑、延长和原生音频，不支持草稿模式 | 720p 70 / 42，1080p 77 / 46，4k 31 / 19 | 7.560 / 18.711 |
| 2.5 Flash `doubao-seedance-2-5-flash-261115` | 4–30 秒或 `-1` | 可传参考视频。素材数量按方舟该型号限制，最高 720p | 480p 和 720p 均为 46 / 28 | 4.968 / 不支持 |

Cube 的 `VideoGenerate` 一次最多传 4 张参考图、3 段参考视频、3 段参考音频，仍须满足模型限制。更多素材可通过 HTTP 的 `content` 数组提交。首尾帧和全模态参考分开使用。

### Cube 部署 Seedance

将下列对象追加到 `models.json` 的 `deployments` 数组。生产内网用示例地址，开发环境替换为 `https://relay.cubework.me:8443/v1`。保留已有凭证引用、用量请求头和默认模型。先确认渠道启用了 `doubao` 插件和目标模型，再用 `GET /v1/models` 核对令牌权限，用 `MediaModelList({"kind":"video"})` 核对 Cube 加载的部署。

```json
{
  "code": "cube-seedance-2.6-flash",
  "name": "Seedance 2.6 Flash",
  "kind": "video",
  "provider": "openai",
  "vendor": "bytedance",
  "model": "doubao-seedance-2-6-flash-261215",
  "api_base": "http://relay:3000/v1",
  "timeout": 600,
  "description": "文生视频、首尾帧或图视频音频参考。size 选 720p 或 1080p，seconds 填 4–30 整数或省略，audio 控制声音。首尾帧与参考素材分开用。编辑或延长传 reference_videos，ratio 设为 adaptive，options.omni_reference_task_type 选 edit 或 extend，编辑省略 seconds。"
}
```

接入旗舰版或 2.5 Flash 时分别新建部署，按上表替换 `model`，同步调整 `code`、`name` 和 `description` 中的分辨率与能力说明。Agent 调工具时用部署 `code`，HTTP 请求用模型 ID。

### Seedance 的 VideoGenerate 示例

每段 JSON 都是一次独立调用。路径相对当前工作目录，视频须位于能签发公网下载链接的共享存储。Cube 将 `audio` 映射为 `generate_audio`，将 `options` 的字段放进 `metadata_json`。时长、分辨率和比例用顶层 `seconds`、`size`、`ratio`。

**文生视频**。指定 5 秒、720p，关闭声音。

```json
{
  "model": "cube-seedance-2.6-flash",
  "prompt": "固定机位，一只橙色小球沿浅木桌滚向窗边，在阳光下停住。",
  "seconds": 5,
  "size": "720p",
  "ratio": "16:9",
  "audio": false
}
```

**首尾帧**。把首帧和尾帧分别放在两个文件里。只限制开头时省略 `last_frame`。

```json
{
  "model": "cube-seedance-2.6-flash",
  "prompt": "从首帧开始，小球沿桌面向右滚动，逐渐减速，在尾帧指定的位置停下。",
  "first_frame": "start.png",
  "last_frame": "end.png",
  "seconds": 5,
  "size": "1080p",
  "ratio": "adaptive"
}
```

**图、视频、音频全模态参考**。按素材类型分别编号。

```json
{
  "model": "cube-seedance-2.6-flash",
  "prompt": "保留图1中小球的条纹，参考视频1的弹跳轨迹，让每次落地都对齐音频1的鼓点。",
  "reference_images": ["ball.png"],
  "reference_videos": ["motion.mp4"],
  "reference_audio": ["beat.mp3"],
  "seconds": 5,
  "size": "720p",
  "ratio": "16:9",
  "audio": true,
  "options": {"omni_reference_task_type": "reference"}
}
```

**视频编辑**。用一段参考视频，`ratio` 必须为 `adaptive`。Cube 省略 `seconds`，直接调方舟格式时写 `duration: -1`，使输出沿用原片时长。不要在 `options` 填 `duration`。

```json
{
  "model": "cube-seedance-2.6-flash",
  "prompt": "把视频1中的木桌换成绿色台球桌，保留小球、运动轨迹和机位。",
  "reference_videos": ["motion.mp4"],
  "size": "720p",
  "ratio": "adaptive",
  "options": {"omni_reference_task_type": "edit"}
}
```

**视频延长**。用提示词说明从原片的哪一端接续，以及新镜头的内容。

```json
{
  "model": "cube-seedance-2.6-flash",
  "prompt": "从视频1的结尾向后延长，小球滚出画面，镜头停在空桌上。",
  "reference_videos": ["motion.mp4"],
  "seconds": 5,
  "size": "720p",
  "ratio": "adaptive",
  "options": {"omni_reference_task_type": "extend"}
}
```

### Seedance HTTP 示例

一次任务只选一个创建入口。以下两种写法使用同一中转站根地址和模型令牌。兼容入口 `POST /v1/videos` 创建后按[轮询和下载](#轮询和下载)取成片。

```bash
curl --fail-with-body --silent --show-error \
  -H "Authorization: Bearer ${RELAY_API_KEY}" \
  -H 'Content-Type: application/json' \
  "${RELAY_BASE_URL}/v1/videos" --data-binary @- > task.json <<'JSON'
{
  "model": "doubao-seedance-2-6-flash-261215",
  "prompt": "固定机位，一只橙色小球沿浅木桌滚向窗边，在阳光下停住。",
  "seconds": 5,
  "size": "720p",
  "metadata": {"ratio": "16:9", "generate_audio": false}
}
JSON
```

原生入口 `POST /doubao/api/v3/contents/generations/tasks` 使用方舟字段。以下是视频编辑请求，先将示例 URL 换成方舟可下载的素材链接。

```bash
curl --fail-with-body --silent --show-error \
  -H "Authorization: Bearer ${RELAY_API_KEY}" \
  -H 'Content-Type: application/json' \
  "${RELAY_BASE_URL}/doubao/api/v3/contents/generations/tasks" --data-binary @- > task.json <<'JSON'
{
  "model": "doubao-seedance-2-6-flash-261215",
  "content": [
    {"type": "text", "text": "把视频1中的木桌换成绿色台球桌，保留小球、运动轨迹和机位。"},
    {"type": "video_url", "role": "reference_video", "video_url": {"url": "https://cdn.example/motion.mp4"}}
  ],
  "omni_reference_task_type": "edit",
  "ratio": "adaptive",
  "duration": -1,
  "resolution": "720p",
  "generate_audio": true
}
JSON

TASK_ID=$(jq -er '.id' task.json)
curl --fail-with-body --silent --show-error \
  -H "Authorization: Bearer ${RELAY_API_KEY}" \
  "${RELAY_BASE_URL}/doubao/api/v3/contents/generations/tasks/${TASK_ID}"
```

原生查询返回 `status: "succeeded"` 后取 `content.video_url`，下载外部链接时不要携带中转站令牌。也可以用同一任务 ID 从中转站的 `GET /v1/videos/{id}/content` 下载。

### Seedance 预扣与结算

- 三款新增型号的内置价按 **7 元人民币兑 1 美元**换算。实际扣费还受管理员显式定价和分组倍率影响。
- 预扣按输出时长估算，公式为 `秒数 × 宽 × 高 × 24 / 1024`。省略分辨率时，2.6 和 2.6 Flash 按 1080p 预扣，2.5 Flash 按 720p 预扣。省略时长或传 `-1` 都按 30 秒预扣。预扣档位不会写回请求。预算有限时明确指定分辨率和时长。
- 同为 16:9、5 秒，720p 估算 108,000 tokens，1080p 估算 243,000 tokens。以 2.6 Flash 的 720p 为例，文生视频约为 `108000 × 28 / 1000000 = 3.024` 元。有参考视频时按有视频输入单价预扣，预估不含输入片长。若输入 4 秒、输出 5 秒，方舟报告 194,400 tokens，则结算 `194400 × 17 / 1000000 = 3.3048` 元。
- 成功后先取正数 `usage.completion_tokens`，无有效值时取 `usage.total_tokens`。用实际 tokens 和模型支持的实际分辨率分别覆盖预估，保留提交时的参考视频标记，按提交时的表达式多退少补。缺失或无效的字段沿用预估。任务失败退回预扣。

### 文生视频和参考素材

Seedance 和海螺支持直接提交官方 JSON。原生创建路径分别为 `POST /doubao/api/v3/contents/generations/tasks`、`POST /hailuo/v1/video_generation` 和 H3 的 `POST /hailuo/v2/video_generation`。保留官方字段的层级和 `content` 顺序，模型映射、鉴权、草稿任务 ID 和计费由中转站处理。模型是否已启用以 `/v1/models` 为准。

`POST /v1/videos` 和旧的 `POST /v1/video/generations` 也接受顶层官方参数。例如 Seedance 可以直接传 `content`、`duration`、`resolution`、`generate_audio: false` 和 `seed: 0`。已有的 `prompt`、`seconds`、`size` 和 `metadata` 写法仍可用。同名扩展字段以顶层为准。Seedance 的 `content` 已含文本时优先用该文本。旧入口同时传 `image` 和非空 `images` 时使用 `images`。顶层 `seconds` 和 `duration` 同时提供时必须一致，均优先于 `metadata.duration`。

素材通过 `content` 或 `metadata.content` 数组传入，每项的 URL 放在对应类型的嵌套对象内。

| 用途 | `type` | `role` | URL 字段 |
| --- | --- | --- | --- |
| 首帧图 | `image_url` | `first_frame` | `image_url.url` |
| 尾帧图 | `image_url` | `last_frame` | `image_url.url` |
| 参考图 | `image_url` | `reference_image` | `image_url.url` |
| 参考视频 | `video_url` | `reference_video` | `video_url.url` |
| 参考音频 | `audio_url` | `reference_audio` | `audio_url.url` |

首尾帧和全模态参考分开提交。全模态请求中的参考图、视频和音频可以组合使用。Seedance 2.5 也可以只提供参考音频，Seedance 2.0 的参考音频需要搭配参考图或视频。参考素材 URL 应能由上游直接下载，签名 URL 要覆盖排队和生成时间。Seedance 支持在图像和音频的 URL 字段中使用 Base64 data URL，视频使用 URL。H3 的混合参考示例使用 HTTPS URL。 [Seedance 全模态指南](https://docs.volcengine.com/docs/ark/seedance-2-5?lang=zh) · [MiniMax H3 素材要求](https://platform.minimax.io/docs/api-reference/video-generation-v2-create)

### 上传本地首帧

把示例的 `first.png` 换成实际文件。除换人模型 `wan2.2-animate-mix` 外，表中模型都可以使用 `multipart/form-data` 的 `input_reference` 字段上传一张首帧图。可使用 PNG、JPEG 或 WebP，并声明对应的 MIME 类型。让 HTTP 客户端自动生成 multipart boundary。

```bash
curl --fail-with-body --silent --show-error \
  -H "Authorization: Bearer ${RELAY_API_KEY}" \
  --form-string 'model=doubao-seedance-2-0-260128' \
  --form-string 'prompt=固定镜头，橙色球从左往右滚动。' \
  --form-string 'seconds=4' \
  --form-string 'size=480p' \
  --form-string 'metadata_json={"ratio":"adaptive"}' \
  --form 'input_reference=@first.png;type=image/png' \
  "${RELAY_BASE_URL}/v1/videos" > task.json
```

同时指定尾帧时，把 `metadata_json` 换成下面对象序列化后的字符串。尾帧也可以用支持的图像 data URL。仅指定远程首尾帧时，可以直接用 JSON 的 `metadata.content`，省去 multipart 上传。

```json
{
  "ratio": "adaptive",
  "content": [
    {
      "type": "image_url",
      "role": "last_frame",
      "image_url": {"url": "https://media.example.com/last.png"}
    }
  ]
}
```

### 图片、视频和音频混合参考

把下面内容保存成 `request.json`，换成实际的参考素材 URL。对于 H3，将 `model` 改为 `MiniMax-H3`，`size` 改为 `768P`，并从 `metadata` 中移除 Seedance 专用的 `omni_reference_task_type` 和 `generate_audio`。对于 Seedance 2.0，改模型 ID 并移除 `omni_reference_task_type`。

```json
{
  "model": "doubao-seedance-2-5-260628",
  "prompt": "生成橙色球滚过浅木桌的全新镜头，参考图片的配色、视频的运动节奏和音频的环境声。",
  "seconds": 4,
  "size": "480p",
  "metadata": {
    "ratio": "16:9",
    "omni_reference_task_type": "reference",
    "generate_audio": true,
    "content": [
      {
        "type": "image_url",
        "role": "reference_image",
        "image_url": {"url": "https://media.example.com/ball.png"}
      },
      {
        "type": "video_url",
        "role": "reference_video",
        "video_url": {"url": "https://media.example.com/motion.mp4"}
      },
      {
        "type": "audio_url",
        "role": "reference_audio",
        "audio_url": {"url": "https://media.example.com/ambience.mp3"}
      }
    ]
  }
}
```

```bash
curl --fail-with-body --silent --show-error \
  -H "Authorization: Bearer ${RELAY_API_KEY}" \
  -H 'Content-Type: application/json' \
  --data-binary @request.json \
  "${RELAY_BASE_URL}/v1/videos" > task.json
```

如果客户端统一走 multipart，把 JSON 里的 `metadata` 对象序列化为表单字段 `metadata_json` 即可，`model`、`prompt`、`seconds`、`size` 仍分别传。一个请求使用一种 metadata 字段。

创建后按[轮询和下载](#轮询和下载)取得成片。

Seedance 2.5 还可透传视频编辑和延长参数。编辑时指定 `omni_reference_task_type: "edit"`、`ratio: "adaptive"`、`seconds: -1`，并传一段 4–30 秒的 `reference_video`。延长时用 `omni_reference_task_type: "extend"`、`ratio: "adaptive"` 和 `reference_video`，在提示词中写明延长方向。 [Seedance 2.5 任务类型](https://docs.volcengine.com/docs/ark/seedance-2-5?lang=zh)

历史验收记录仅供回归对照。2026 年 11 月 7 日在当时的生产中转服务验证了 Seedance 2.0 首尾帧、Seedance 2.5 图视频音频混合参考，以及 H3 的首尾帧和混合参考。四个任务都完成了提交、轮询、MP4 下载、解码和计费核对。
