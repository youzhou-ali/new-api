# PackAPI 视频生成 API

Cube 服务端通过 [PackAPI](https://packapi.top) 提交异步生成任务。创建、查询和下载都使用 `Authorization: Bearer <PackAPI API Key>`。用同一个 Key 调用 `GET /v1/models` 可以确认可用的模型 ID。

| 操作 | 方法和路径 | 响应 |
| --- | --- | --- |
| 创建任务 | `POST /v1/videos` | HTTP 200，JSON 中的 `id` 是 PackAPI 任务 ID |
| 查询状态 | `GET /v1/videos/{id}` | JSON，包括 `status` 和 `progress` |
| 下载成片 | `GET /v1/videos/{id}/content` | 视频二进制，默认输出为 MP4 |

| 模型 ID | `size` | `seconds` |
| --- | --- | --- |
| `doubao-seedance-2-0-260128` | `480p`、`720p`、`1080p`、`4k` | 4–15 的整数，或 `-1` |
| `doubao-seedance-2-5-260628` | `480p`、`720p`、`1080p` | 4–30 的整数，或 `-1` |
| `MiniMax-H3` | `768P`、`2K` | 4–15 的整数 |
| `happywan` | `480p`、`720p`、`1080p` | 2–45 的整数，省略或 `-1` 为智能时长 |
| `wan2.2-animate-mix` | 随参考视频 | 随参考视频（2–30 秒） |

Seedance 的 `-1` 让模型决定时长，视频编辑时则沿用参考视频时长。分辨率还受生成模式和输入素材限制。Cube 可以先用 `seconds=4` 验证，Seedance 用 `480p`，H3 用 `768P`。 [火山方舟参数](https://docs.volcengine.com/docs/ark/create-video-generation-task-api?lang=zh) · [MiniMax H3 参数](https://platform.minimax.io/docs/api-reference/video-generation-v2-create)

## 文生视频和参考素材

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

## 上传本地首帧

在服务端环境设置 `PACKAPI_API_KEY`，把示例的 `first.png` 换成实际文件。除换人模型 `wan2.2-animate-mix` 外，表中模型都可以使用 `multipart/form-data` 的 `input_reference` 字段上传一张首帧图。可使用 PNG、JPEG 或 WebP，并声明对应的 MIME 类型。让 HTTP 客户端自动生成 multipart boundary。

```bash
PACKAPI_BASE_URL=https://packapi.top

curl --fail-with-body --silent --show-error \
  -H "Authorization: Bearer ${PACKAPI_API_KEY}" \
  --form-string 'model=doubao-seedance-2-0-260128' \
  --form-string 'prompt=固定镜头，橙色球从左往右滚动。' \
  --form-string 'seconds=4' \
  --form-string 'size=480p' \
  --form-string 'metadata_json={"ratio":"adaptive"}' \
  --form 'input_reference=@first.png;type=image/png' \
  "${PACKAPI_BASE_URL}/v1/videos" > task.json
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

## 图片、视频和音频混合参考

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
  -H "Authorization: Bearer ${PACKAPI_API_KEY}" \
  -H 'Content-Type: application/json' \
  --data-binary @request.json \
  "${PACKAPI_BASE_URL}/v1/videos" > task.json
```

如果客户端统一走 multipart，把 JSON 里的 `metadata` 对象序列化为表单字段 `metadata_json` 即可，`model`、`prompt`、`seconds`、`size` 仍分别传。一个请求使用一种 metadata 字段。

Seedance 2.5 还可透传视频编辑和延长参数。编辑时指定 `omni_reference_task_type: "edit"`、`ratio: "adaptive"`、`seconds: -1`，并传一段 4–30 秒的 `reference_video`。延长时用 `omni_reference_task_type: "extend"`、`ratio: "adaptive"` 和 `reference_video`，在提示词中写明延长方向。本轮线上测试覆盖了混合参考生成，编辑和延长参数按上游约束使用。 [Seedance 2.5 任务类型](https://docs.volcengine.com/docs/ark/seedance-2-5?lang=zh)

## 百炼视频编辑与换人

在中转站创建绑定 `alibaba` 任务插件的渠道，模型填 `happywan,wan2.2-animate-mix`。Base URL 填北京区业务空间专属域名 `https://{WorkspaceId}.cn-beijing.maas.aliyuncs.com`，渠道密钥填该空间有这两个模型推理权限的百炼 API Key。[HappyWan 只支持业务空间专属域名](https://help.aliyun.com/zh/model-studio/happywan-video-generation-api-reference)。

客户端继续使用 PackAPI 密钥。下面的百炼 JSON 可以直接发给 `POST /v1/videos`，再按下节查询和下载。也可以发到各模型的原生创建路径，取响应中的 `output.task_id` 调用 `GET /ali/api/v1/tasks/{task_id}`。中转站保留原生参数和素材顺序。

只有 PackAPI 密钥时，使用百炼能访问的 HTTPS 素材链接。从百炼上传文件获取[临时 URL](https://help.aliyun.com/zh/model-studio/get-temporary-file-url) 需要百炼 API Key，上传和推理所用的 Key 必须属于同一阿里云主账号，且两次指定的模型必须一致。中转站会为临时 URL 添加 `X-DashScope-OssResourceResolve: enable`。

### HappyWan 视频编辑

原生路径为 `POST /ali/api/v1/services/aigc/video-generation/video-synthesis`。编辑时用提示词说明如何使用角色图，`duration` 设为 `-1`，`ratio` 设为 `adaptive`。这两个值也是默认值。成片地址在 `output.video_url`。

在 `/v1/videos` 使用顶层 `input` 时，时长和分辨率取自 `parameters.duration` 和 `parameters.resolution`。不要混用顶层 `seconds`、`size` 或 `metadata`，它们不会覆盖原生参数，省略原生参数会按智能时长和 1080P 预扣。使用前文的兼容写法时，顶层 `seconds` 和 `duration` 必须一致，两者都省略时可用 `metadata.duration`。

需要尾帧时，在原生 `parameters` 或兼容写法的 `metadata` 中设 `return_last_frame: true`。任务完成且百炼返回尾帧后，`GET /v1/videos/{id}` 的 `last_frame_url` 是相对中转站根地址的下载路径，带相同的 PackAPI 密钥发起 GET 即可下载 JPEG。原生查询保留百炼的 `output.last_frame_url`。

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

### Wan Animate Mix 视频换人

原生路径为 `POST /ali/api/v1/services/aigc/image2video/video-synthesis`。[视频换人](https://help.aliyun.com/zh/model-studio/wan-animate-mix-api)需要一张角色图、一段参考视频和 `parameters.mode`。不需要提示词。成片地址在 `output.results.video_url`。百炼[计划于 2027 年 3 月 1 日下线该模型](https://help.aliyun.com/zh/model-studio/model-depreciation)，以实际变更时间为准。

```json
{
  "model": "wan2.2-animate-mix",
  "input": {"image_url": "https://cdn.example/actor.png", "video_url": "https://cdn.example/clip.mp4", "watermark": false},
  "parameters": {"mode": "wan-std", "check_image": true}
}
```

使用前文的 `/v1/videos` 混合参考写法时，HappyWan 在 `metadata` 中指定 `reference_task_type`，换人模型指定 `mode` 并传各一条 `reference_image` 和 `reference_video` 公网链接。

已配置 `wan2.2-animate-mix` 的 Cube 如果把 `reference_images` 编成 Base64，换人请求会被拒。已有可访问的角色图链接时，`VideoGenerate` 可用 `options={"mode":"wan-std","image_url":"https://cdn.example/actor.png"}`，参考片仍填 `reference_videos`，省略 `reference_images`。Cube 会把 `options` 中的字段放进 `metadata_json`。

### 预扣与结算

内置价格按[百炼北京区价目表](https://help.aliyun.com/zh/model-studio/model-pricing)换算，沿用中转站每美元 7.30 元的汇率。失败任务退回预扣。以下单价均为人民币，未叠加管理员自定义价格或分组倍率。

| 模型 | 每秒单价 | 预扣 | 成功后结算 |
| --- | --- | --- | --- |
| HappyWan | 480P 0.30 元、720P 0.60 元、1080P 1.20 元 | 指定输出时长或智能时长上限 45 秒，有参考视频再预扣 45 秒 | 按输出分辨率计输入与输出视频总时长。5 秒输入、4.8 秒输出的 720P 编辑共 5.88 元 |
| Animate Mix | `wan-std` 0.60 元、`wan-pro` 0.90 元 | 输出上限 30 秒 | 仅按 `usage.video_duration` 计输出，5 秒分别为 3 元和 4.50 元 |

HappyWan 的请求上限仍为 45 秒。结算时，中转站为输入和输出各留一帧（按默认 24 帧/秒计算）的取整误差，按百炼返回的小数秒计费。若时长为负、超出容差或总时长与已知分项矛盾，中转站记录用量异常并保留预扣。

## 轮询和下载

保存创建响应中的 `id`。任务可能在 `queued` 或 `in_progress` 停留几分钟，可以每 10–15 秒查询一次。创建请求超时且未拿到 ID 时，先查 PackAPI 任务记录再决定是否重提，以免创建两个计费任务。

```bash
TASK_ID=$(jq -er '.id' task.json)

curl --fail-with-body --silent --show-error \
  -H "Authorization: Bearer ${PACKAPI_API_KEY}" \
  "${PACKAPI_BASE_URL}/v1/videos/${TASK_ID}"
```

`status: "completed"` 后下载视频并保存到 Cube 的文件存储。已完成的查询响应可以返回 `seconds`（字符串）和 `size`。收到 `status: "failed"` 时结束轮询，记录任务 ID 和返回的 `error`（如有）。

```bash
curl --fail-with-body --silent --show-error \
  -H "Authorization: Bearer ${PACKAPI_API_KEY}" \
  "${PACKAPI_BASE_URL}/v1/videos/${TASK_ID}/content" \
  --output result.mp4
```

2026 年 11 月 7 日在生产环境通过此接口验证了 Seedance 2.0 首尾帧、Seedance 2.5 图视频音频混合参考，以及 H3 的首尾帧和混合参考。四个任务都完成了提交、轮询、MP4 下载、解码和计费核对。
