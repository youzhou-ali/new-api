# PackAPI 音频 API

生产 Cube 在容器内网调用 `http://relay:3000`，开发环境使用 `https://relay.cubework.me:8443`。提交、查询和模型列表都使用 `Authorization: Bearer <PackAPI API Key>`。`GET /v1/models` 返回当前 Key 可用的模型。调用时可发送 `X-Usage-Tag` 和 `X-Usage-Ref`，分别传 Cube 空间 ID 和 Run ID，便于对账。

使用 `default` 分组的 Key 调用，若 Key 启用了模型白名单，请允许对应的模型 ID。

| 用途 | 模型 ID | 方法和路径 | 响应 |
| --- | --- | --- | --- |
| 语音、音效与配乐生成 | `seed-audio-1.0` | `POST /doubao/api/v3/tts/create` | JSON，含下载 URL 和生成时长 |
| 文生音频、多模态参考、音频分轨、视频翻配 | `doubao-seed-audio-1-5-261128` | `POST /doubao/api/v3/contents/generations` | 同步 JSON，含音轨、用量及可选的视频和字幕 |
| 查询朗读音色 | `seed-tts-2.0`、`doubao-seed-tts-3.0` | `POST /doubao/api/v3/tts/speakers` | JSON，含筛选后的总数和当前页音色 |
| 文本转语音 | `seed-tts-2.0`、`doubao-seed-tts-3.0` | `POST /doubao/api/v3/tts/unidirectional` | JSON，含按顺序排列的音频分片和可选字幕 |
| 提交录音转写 | `volc.seedasr.auc` | `POST /doubao/api/v3/auc/bigmodel/submit` | JSON，含 PackAPI 任务 ID |
| 查询录音转写 | `volc.seedasr.auc` | `GET /doubao/api/v3/auc/bigmodel/tasks/{id}` | JSON，含状态、转写文本和分句时间戳 |

调用豆包官方渠道时，在 JSON 顶层指定中转模型 `model`，其他参数按对应接口的官方层级传入。中转站保留嵌套字段、数组、`false` 和 `0`。上游地址、鉴权、资源 ID、请求 ID 和用量回传由中转站配置。不要在请求体中放凭证。简写和原生字段任选一种，避免同一参数传入不同值。

以下示例在服务端环境中读取 `PACKAPI_API_KEY`。

```bash
PACKAPI_BASE_URL=https://relay.cubework.me:8443
```

## Seed Audio 1.5

同一接口支持[四类任务](https://docs.volcengine.com/docs/ark/seed-audio-1-5?lang=zh)。在顶层传 `model` 和非空 `content` 数组。请求体按[方舟原生格式](https://docs.volcengine.com/docs/ark/generate-audio-api?lang=zh)透传，新增字段、嵌套对象、数组、`null`、`false` 和 `0` 都会保留。配置了渠道模型映射时只替换 `model`。素材组合和参数取值由方舟校验。

| 任务 | 请求内容 | 默认价（元/分钟） |
| --- | --- | --- |
| 文生音频 | `content` 只放 `type: "text"` 的提示词 | 1 |
| 多模态参考生音频 | 提示词加参考素材。音频用 `reference_audio`，图片用 `reference_image`，视频用 `reference_video`，视频也可搭配参考音频 | 含视频 6，其余 1 |
| 音频分轨 | 提示词描述要提取的声音，音频的 `role` 用 `separate_audio` | 每轨 0.35 |
| 视频翻配 | 视频的 `role` 用 `dubbing_video`，在顶层用 `dubbing_config.target_language` 指定目标语种，省略文本 | 4 |

### 文生音频

在服务端设置 `PACKAPI_API_KEY`，然后运行下例。其余任务只需替换请求体，使用同一地址和认证方式。

```bash
curl --fail-with-body --silent --show-error \
  -H "Authorization: Bearer ${PACKAPI_API_KEY}" \
  -H 'Content-Type: application/json' \
  --data-binary '{"model":"doubao-seed-audio-1-5-261128","content":[{"type":"text","text":"生成 5 秒海边环境声，远处有海鸥鸣叫。"}]}' \
  https://relay.cubework.me:8443/doubao/api/v3/contents/generations > generated.json
jq -er '.content.audios[].url' generated.json
```

### 多模态参考生音频

用已获授权的参考音频指定音色时，将 `AUDIO_URL` 设为方舟可下载的链接。

```bash
jq -n --arg url "$AUDIO_URL" '{
  model: "doubao-seed-audio-1-5-261128",
  content: [
    {type: "text", text: "用 @音频1 的音色说：欢迎来到海边。"},
    {type: "audio_url", role: "reference_audio", audio_url: {url: $url}}
  ]
}' | curl --fail-with-body --silent --show-error \
  -H "Authorization: Bearer ${PACKAPI_API_KEY}" \
  -H 'Content-Type: application/json' --data-binary @- \
  "${PACKAPI_BASE_URL}/doubao/api/v3/contents/generations" > generated.json
jq -er '.content.audios[].url' generated.json
```

使用参考图时，素材项可写成 `{"type":"image_url","role":"reference_image","image_url":{"url":"https://media.example.com/scene.jpg"}}`。为视频生成配音或音效时，将素材项换成 `{"type":"video_url","role":"reference_video","video_url":{"url":"https://media.example.com/scene.mp4"}}`，可再附参考音频。要获取合成视频，在顶层传 `"include":["video_url"]`。

### 音频分轨

将示例中的素材链接替换为实际地址。每条输出音轨可按 `type` 和 `description` 区分。

```json
{
  "model": "doubao-seed-audio-1-5-261128",
  "content": [
    {"type":"text","text":"把人声单独提取一轨，背景音乐和音效合并为另一轨。"},
    {"type":"audio_url","role":"separate_audio","audio_url":{"url":"https://media.example.com/mix.wav"}}
  ]
}
```

### 视频翻配

翻配视频时可同时请求成片和双语字幕。下例将带中文对白的视频翻配成英语。

```json
{
  "model": "doubao-seed-audio-1-5-261128",
  "content": [{"type":"video_url","role":"dubbing_video","video_url":{"url":"https://media.example.com/source.mp4"}}],
  "dubbing_config": {"target_language":"en"},
  "include": ["video_url","subtitles.srt","subtitles_source.srt"]
}
```

### 结果与计费

读取 `content.audios[]` 中的全部音轨。按需读取 `content.video_url`、`content.subtitles`、`content.subtitles_source`。结果只随本次响应返回，下载链接有效期 24 小时。下载时不要携带中转站 Key。公网请求体上限 64 MiB，大素材建议传 URL。翻配耗时较长，客户端应预留至少 30 分钟。断线后先查账再重试。

中转站按 360 秒预留，分轨按最多 6 轨共 2,160 秒预留。成功后按 `usage.duration_ms` 和[对应单价](https://console.volcengine.com/ark/region%3Acn-beijing/model/detail?name=doubao-seed-audio-1-5)结算，默认按 7.30 元兑 1 美元折算。分轨的计费毫秒数已包含各轨总时长。后处理时长 `final_duration_ms` 和请求中的自定义用量字段不参与结算。

### 渠道配置

在后台为 1.5 单独创建任务插件渠道（类型 61），插件选 `seed-audio`，模型填 `doubao-seed-audio-1-5-261128`，基础地址填 `https://ark.cn-beijing.volces.com`，使用已开通该模型的方舟 API Key。保留 1.0 的 OpenSpeech 渠道。部署脚本只传镜像，公网入口还需同步 [Nginx 模板](../ops/cube-relay/nginx.conf.template) 中此路径的读取超时。

## Seed Audio 1.0

`text_prompt` 最多 3,000 字符。请求体原样传给豆包，`audio_config` 支持配置格式、采样率、语速、音量、音高和字幕，也可传 `references`、`watermark` 等字段。响应中的 `original_duration` 是计费秒数，`duration` 是后处理后的时长。`url` 是有效期两小时的签名链接，收到后应下载并保存到 Cube 文件存储。下载该链接时无需发送 PackAPI Key。 [豆包音频生成参数](https://docs.volcengine.com/docs/doubao-voice/audio-generation-http?lang=zh)

```bash
curl --fail-with-body --silent --show-error \
  -H "Authorization: Bearer ${PACKAPI_API_KEY}" \
  -H 'Content-Type: application/json' \
  --data-binary '{"model":"seed-audio-1.0","text_prompt":"生成一声清脆的风铃，接着是轻微的风声。","audio_config":{"format":"mp3","sample_rate":24000}}' \
  "${PACKAPI_BASE_URL}/doubao/api/v3/tts/create" > generated.json

curl --fail --silent --show-error "$(jq -er '.url' generated.json)" --output generated.mp3
```

使用参考音频时，传 `references: [{"audio_url":"https://media.example.com/reference.mp3"}]`，并在提示词中用 `@音频1` 引用第一条素材。使用参考图片时，传 `references: [{"image_url":"https://media.example.com/scene.png"}]`。本地文件也可读为原始 Base64 文本，分别放入 `audio_data` 或 `image_data`，省略 data URL 前缀。图片参考与音频参考分开提交。参考音频最多三条，每条最多 30 秒和 10 MB。参考图片最多一张，最大 10 MB。 [参考素材规则](https://docs.volcengine.com/docs/doubao-voice/audio-generation-http?lang=zh)

`text_prompt` 可写目标时长，模型单次最多生成 120 秒。混音时按视频时长裁切、循环或补静音。计费以 `original_duration` 为准。Base64 会把素材体积放大约三分之一，三条 10 MB 参考音频约占 40 MB JSON。中转站公网 Nginx 的整包上限为 64 MiB。 [豆包生成接口](https://docs.volcengine.com/docs/doubao-voice/audio-generation-http?lang=zh)

当前接口是同步提交，结果只在本次响应中返回。请求中断或超时仍可能产生费用，重试前先用 `X-Usage-Ref` 查账，生成接口暂无幂等键。

## 查询朗读音色

使用和朗读相同的中转站 Key。查询不扣额度，仍校验令牌状态、剩余额度、模型白名单和分组权限，并遵守模型请求限流。

```bash
curl --fail-with-body --silent --show-error \
  -H "Authorization: Bearer ${PACKAPI_API_KEY}" \
  -H 'Content-Type: application/json' \
  --data-binary '{"model":"seed-tts-2.0","keyword":"广告","gender":"male","language":"zh-cn","page":1,"limit":20}' \
  "${PACKAPI_BASE_URL}/doubao/api/v3/tts/speakers"
```

仅 `model` 必填。2.0 用 `seed-tts-2.0`，3.0 用 `doubao-seed-tts-3.0`。两版目录和模型权限独立。查询 3.0 中文音色可传 `{"model":"doubao-seed-tts-3.0","language":"zh"}`。省略筛选条件时分页列出全部在线音色。请求体最多 8 KiB。多个条件同时生效。

| 字段 | 规则 |
| --- | --- |
| `keyword` | 在名称、音色 ID、描述、分类、标签中查找子串，忽略大小写 |
| `gender` | `male` 或 `female` |
| `language` | 与上游语言编码匹配，忽略大小写 |
| `page` | 从 1 开始，默认 1 |
| `limit` | 每页 1–100 条，默认 20 |

返回 `model`、`total`（筛选后总数）、`page`、`limit` 和 `speakers`。每项含 `voice`、`name`、`gender`、`age`、`description`、`categories`、`tags`、`languages`、`emotions` 和 `trial_url`。将 `voice` 原样传入朗读接口。试听地址由上游提供，访问时不要携带中转站 Key。空结果返回 `speakers: []`。目录说明模型支持的音色，具体合成权限以语音渠道为准。

中转站进程通过 `VOLCENGINE_SPEECH_ACCESS_KEY_ID` 和 `VOLCENGINE_SPEECH_SECRET_ACCESS_KEY` 读取具备 [ListSpeakers](https://api.volcengine.com/api-docs/view?action=ListSpeakers&serviceCode=speech_saas_prod&version=2025-05-20) 权限的 IAM Access Key。只在服务端配置，轮换时按[部署手册](../ops/cube-relay/README.md#豆包音色目录)重新创建中转站容器。每个进程按账号和模型分别缓存完整目录一小时，按需刷新。刷新失败后 15 秒内返回同一错误，避免短时间反复查询上游。缺少凭证返回 503，查询失败返回 502，超时返回 504，均不影响原有朗读和转写。

## 用指定音色朗读文本

Seed TTS 3.0 的 `input`、`text` 或 `ssml` 单次最多 10,000 个 Unicode 字符，2.0 仍为 1,000 个。可选的 `voice` 使用同一模型查询返回的完整 ID。可选的 `speech_rate` 为 −50 至 100 的整数，默认 0。两版均等上游合成结束后一次返回 JSON，包含 `audio_chunks`、`mime_type`、`sample_rate`、`characters`。默认输出为 24 kHz MP3，逐片解码 Base64 后按顺序拼接。也支持 `pcm`、`ogg_opus`（48 kHz）和仅 2.0 支持的 `wav`。处理 WAV 时请检查每片的文件头，避免直接拼接多个文件头。

3.0 长音频的 Base64 分片由中转站在临时文件中按顺序缓冲，合成和结算完成后返回，随请求释放。上游整条响应上限 1 GiB，字幕等元数据上限 8 MiB。2.0 的 JSON 响应上限仍为 8 MiB。长文建议优先用 MP3 或 Opus，并给客户端留足合成及下载时间。公网入口对此接口的读取超时为 30 分钟。

- [2.0](https://docs.volcengine.com/docs/doubao-voice/unidirectional-streaming-text-to-speech-http?lang=zh) 默认音色为 Vivi（`zh_female_vv_uranus_bigtts`）。
- [3.0](https://docs.volcengine.com/docs/doubao-voice/seed-tts-3-0-http-streaming?lang=zh) 默认音色为团子（`multi_female_tuanzi_v3_uranus_bigtts`）。`language_code` 默认为 `auto`，普通话用 `zh`（中转站也接受 `zh-CN`），方言使用完整代码，例如四川话用 `zh-CN-x-sichuan`。详见[语种表](https://docs.volcengine.com/docs/doubao-voice/seed-tts-3-0-language-support?lang=zh)。语速映射到 0.5–2.0 倍。下例请求体换成 `{"model":"doubao-seed-tts-3.0","input":"你好，世界！"}` 即可调用。

```bash
curl --fail-with-body --silent --show-error \
  -H "Authorization: Bearer ${PACKAPI_API_KEY}" \
  -H 'Content-Type: application/json' \
  --data-binary '{"model":"seed-tts-2.0","input":"你好，这是 Cube 的语音测试。","voice":"zh_female_vv_uranus_bigtts"}' \
  "${PACKAPI_BASE_URL}/doubao/api/v3/tts/unidirectional" > speech.json

python3 - <<'PY'
import base64
import json
from pathlib import Path

speech = json.loads(Path("speech.json").read_text())
Path("speech.mp3").write_bytes(b"".join(base64.b64decode(c) for c in speech["audio_chunks"]))
PY
```

### 传入豆包原生朗读参数

2.0 支持完整的 `req_params`。也可在 `input` 和 `voice` 旁直接给出 `audio_params` 和 `additions`。后者可以传官方要求的 JSON 字符串，传对象时中转站会序列化一次。

```json
{
  "model": "seed-tts-2.0",
  "req_params": {
    "text": "你好，欢迎来到这里。",
    "speaker": "zh_female_vv_uranus_bigtts",
    "audio_params": {"format": "mp3", "sample_rate": 16000, "speech_rate": -10, "loudness_rate": 0, "enable_subtitle": true},
    "additions": {"context_texts": ["温柔自然"], "post_process": {"pitch": 2}}
  }
}
```

3.0 使用顶层 `text` 或 `ssml`，二选一。用 `voice` 或 `voice_id` 指定路径中的音色，`model_id` 由中转站设置。可传 `pronunciation_dictionary`、`session_id`、`watermark` 等官方参数。设置 `voice_settings.speed` 时可省略 `speech_rate`。长文可在每段复用同一个 `session_id`。顶层 `instructions`（字符串数组）、`volume`、`pitch` 和 `fidelity_boost` 会放入 `voice_settings`，顶层 `sample_rate`（含 48000）放入 `output_format`。不传 `fidelity_boost` 时沿用上游默认值，可以显式传 `false`。

3.0 同时指定具体的 `language_code` 和 `enable_subtitle: true` 才开启字幕。省略语种或传 `auto` 会关闭字幕，避免自动识别到不支持字幕的语种时合成失败。`subtitles` 按句保留上游的 `text` 和 `words`，有词级时间时补充 `start_ms`、`end_ms`，均从本次合成音频开头算起。原始词级时间仍以秒为单位。

```json
{
  "model": "doubao-seed-tts-3.0",
  "text": "你好，欢迎来到这里。",
  "voice_id": "multi_female_tuanzi_v3_uranus_bigtts",
  "language_code": "zh",
  "voice_settings": {"speed": 0.9, "volume": 1.1, "pitch": 0, "instructions": ["温柔自然"]},
  "output_format": {"format": "mp3", "sample_rate": 16000, "bit_rate": 64000},
  "enable_subtitle": true,
  "text_normalization": false,
  "silence_duration": 0
}
```

### 已验证的 2.0 音色

以下 2.0 音色均用当前豆包语音 Key 直连合成验证。风格按官方音色库的场景整理。 [豆包官方音色库](https://docs.volcengine.com/docs/doubao-voice/tone-list-3?lang=zh)

| `voice` | 名称 | 性别 | 场景 |
| --- | --- | --- | --- |
| `zh_female_vv_uranus_bigtts` | Vivi 2.0 | 女 | 通用对话 |
| `zh_female_xiaohe_uranus_bigtts` | 小何 2.0 | 女 | 对话、朗读 |
| `zh_male_m191_uranus_bigtts` | 云舟 2.0 | 男 | 通用对话 |
| `zh_male_taocheng_uranus_bigtts` | 小天 2.0 | 男 | 通用对话 |
| `zh_male_dayi_uranus_bigtts` | 大壹 2.0 | 男 | 视频旁白 |
| `zh_male_guanggaojieshuo_uranus_bigtts` | 广告解说 2.0 | 男 | 广告口播 |
| `zh_female_shaoergushi_uranus_bigtts` | 少儿故事 2.0 | 女 | 儿童故事朗读 |
| `ICL_uranus_en_female_charlie_tob` | Charlie 2.0 | 女 | 美式英语 |

## 转写本地录音

Cube 服务端从已授权的会话路径打开录音，用 OSS SDK 直接上传到阿里云私有 Bucket。SDK 可分片读取和上传大文件。上传完成后，为该对象生成豆包可以从公网访问的 HTTPS GET 签名 URL，建议有效期 6 小时，使用临时凭据时也要检查凭据的到期时间。PackAPI 仅接收包含链接的 JSON，豆包从 OSS 下载录音。任务到达终态后由 Cube 清理临时对象，并用 OSS 生命周期规则清理遗留对象和未完成的分片。适用阿里云公网域名限制的中国内地 Bucket 要用绑定了 TLS 证书的自定义域名签名。 [OSS 分片上传](https://www.alibabacloud.com/help/zh/oss/developer-reference/large-file-upload-manager-using-oss-sdk-for-python-v2) · [OSS 签名下载](https://www.alibabacloud.com/help/zh/oss/developer-reference/python-download-using-a-presigned-url) · [OSS 外网域名规则](https://www.alibabacloud.com/help/zh/oss/user-guide/regions-and-endpoints)

`format` 支持 `mp3`、`wav`、`ogg`、`m4a`、`aac`、`spx`、`amr` 和 `raw`，具体编码以豆包模型支持为准。可选 `language` 使用 `zh-CN`、`en-US` 等语种代码。Cube 上传前按豆包标准版限制校验，文件小于 512 MB，时长小于 5 小时。`audio_url` 最长 4,096 字符，签名查询参数原样提交。 [豆包标准版限制](https://docs.volcengine.com/docs/doubao-voice/access-must-read-1?lang=zh) · [豆包提交接口](https://docs.volcengine.com/docs/doubao-voice/task-submission-http-1?lang=zh)

```bash
# ASR_AUDIO_URL 由 Cube 上传文件后生成，以下示例为手机录音 M4A。
jq -n --arg url "$ASR_AUDIO_URL" \
  '{model:"volc.seedasr.auc",audio_url:$url,format:"m4a",language:"zh-CN"}' |
curl --fail-with-body --silent --show-error \
  -H "Authorization: Bearer ${PACKAPI_API_KEY}" \
  -H 'Content-Type: application/json' \
  --data-binary @- \
  "${PACKAPI_BASE_URL}/doubao/api/v3/auc/bigmodel/submit" > transcription.json

TASK_ID=$(jq -er '.id' transcription.json)
curl --fail-with-body --silent --show-error \
  -H "Authorization: Bearer ${PACKAPI_API_KEY}" \
  "${PACKAPI_BASE_URL}/doubao/api/v3/auc/bigmodel/tasks/${TASK_ID}"
```

也可按官方结构传入 `audio`、`request` 和 `user`。`audio.url` 与简写 `audio_url` 均要求 HTTPS。`request.model_name` 使用 `bigmodel`，`enable_itn`、`enable_punc` 和 `show_utterances` 仅在未提供时默认开启。开启说话人分离时需保留分句，读取 `utterances[].additions.speaker`，词级信息在 `utterances[].words`。

```json
{
  "model": "volc.seedasr.auc",
  "audio": {"url": "https://media.example.com/meeting.mp3", "format": "mp3", "language": "zh-CN", "channel": 1},
  "request": {"enable_itn": false, "enable_punc": false, "show_utterances": true, "enable_speaker_info": true, "ssd_version": "200"}
}
```

保存返回的 `id`，每 5–15 秒查询一次。`queued` 和 `in_progress` 继续轮询，`completed` 时读取 `text`、`duration_seconds` 和 `utterances`。每个分句的 `start_ms`、`end_ms` 都以录音开头为基准。历史任务或无可用分句时 `utterances` 为空数组。`failed` 时结束并记录 `error`。豆包报告未检测到人声时，任务进入 `failed` 并退回预扣额度。查询动作本身无生成费。提交超时且未拿到 ID 时，先查任务或使用日志再决定是否重试，避免重复产生费用。 [豆包结果查询](https://docs.volcengine.com/docs/doubao-voice/result-query-http-1?lang=zh)

```json
{
  "id": "task_example",
  "model": "volc.seedasr.auc",
  "status": "completed",
  "text": "你好。录音测试完成。",
  "duration_seconds": 2.4,
  "utterances": [
    {"start_ms": 180, "end_ms": 710, "text": "你好。"},
    {"start_ms": 980, "end_ms": 2150, "text": "录音测试完成。"}
  ]
}
```

## 计费和错误

查询音色不扣费。合成、生成和转写按中转站当前模型价格及调用分组结算，可在中转后台查看。Seed TTS 2.0 按上游实际计费字符数 `usage.text_words` 结算，音色 ID 不参与定价。Seed TTS 3.0 按[火山计费规则](https://docs.volcengine.com/docs/doubao-voice/billing-instructions?lang=zh)预估，汉字计 2 个字符，其余每个字符计 1。默认价为每万计费字符 1.50 元，按 7.30 元兑 1 美元折算。成功后优先按完成帧的 `usage.characters` 结算，未返回用量时沿用预估值。Seed Audio 1.0 按 `original_duration` 秒数结算。录音转写按 5 小时上限预留额度，成功后按 `audio_info.duration` 毫秒数结算并退还差额，失败任务退款。

提交失败时检查 HTTP 状态和 JSON `error`。处理成功的异步任务以查询响应的 `status` 为准。排查时记录 PackAPI 请求 ID 和任务 ID，避免记录 API Key、带签名的素材地址或完整 Base64 音频。

2026-11-08，PackAPI 生产版本 `357951c8b1d5` 的实测结果为语音合成 12 字符扣 1,800 quota（0.36 积分），录音转写 6.312 秒退差后净扣 701 quota（约 0.14 积分）。合成 MP3 已解码验证，转写成功返回文本，两笔账单均保留 `X-Usage-Tag` 和 `X-Usage-Ref`。
