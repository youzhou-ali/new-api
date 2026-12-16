const TTS = "seed-tts-2.0";
const TTS3 = "doubao-seed-tts-3.0";
const ASR = "volc.seedasr.auc";
const DEFAULT_VOICE = "zh_female_vv_uranus_bigtts";
const DEFAULT_VOICE_V3 = "multi_female_tuanzi_v3_uranus_bigtts";
const MAX_CHARACTERS = 1000;
const MAX_ASR_HOURS = 5;

export const meta = {
  apiVersion: 1,
  key: "doubao-speech",
  name: "Doubao Speech",
  description: {
    en: "Synthesize speech and transcribe recordings with Doubao Speech",
    zh: "使用豆包语音合成语音和转写录音文件",
  },
  version: "1.2.1",
  author: { name: "PackAPI" },
  icon: "Doubao.Color",
  baseUrl: "https://openspeech.bytedance.com",
  allowedHosts: ["voice.cn-beijing.volces.com"],
  models: [TTS, TTS3, ASR],
  fetchMode: "per_task",
  usageProfiles: [
    {
      models: [TTS, TTS3],
      schema: { kilochars: { type: "number", unit: "count", unitLabel: { en: "1,000 characters", zh: "千字符" }, description: { en: "Speech synthesis unit price", zh: "语音合成单价" } } },
      examples: [{ label: "100 characters", facts: { kilochars: 0.1 } }],
    },
    {
      models: [ASR],
      schema: { hours: { type: "number", unit: "count", unitLabel: { en: "hour", zh: "小时" }, description: { en: "Recording transcription unit price", zh: "录音转写单价" } } },
      examples: [{ label: "1 minute", facts: { hours: 1 / 60 } }],
    },
  ],
  routes: [
    { method: "POST", path: "/doubao/api/v3/tts/unidirectional", type: "submit", decode: "speak", render: "speech", models: [TTS, TTS3], retainResult: false },
    { method: "POST", path: "/doubao/api/v3/auc/bigmodel/submit", type: "submit", decode: "transcribe", render: "transcription", models: [ASR] },
    { method: "GET", path: "/doubao/api/v3/auc/bigmodel/tasks/:task_id", type: "query", taskIdParam: "task_id", render: "transcription" },
  ],
};

function requestBody(ctx, ...models) {
  const body = ctx.body.kind === "json" ? ctx.body.value : null;
  if (!body || typeof body !== "object" || Array.isArray(body)) throw new Error("JSON object required");
  if (!models.includes(body.model)) throw new Error("model must be " + models.join(" or "));
  return body;
}

export const native = {
  speak(ctx) {
    const body = requestBody(ctx, TTS, TTS3);
    const v3 = body.model === TTS3;
    const text = body.input;
    if (typeof text !== "string" || !text.trim() || Array.from(text).length > MAX_CHARACTERS) {
      throw new Error("input must contain 1 to 1000 characters");
    }
    const speaker = body.voice === undefined ? (v3 ? DEFAULT_VOICE_V3 : DEFAULT_VOICE) : body.voice;
    const voicePattern = v3 ? /^[A-Za-z0-9_\p{Script=Han}-]{1,100}$/u : /^[A-Za-z0-9_-]{1,100}$/;
    if (typeof speaker !== "string" || !voicePattern.test(speaker)) throw new Error("invalid voice ID");
    const speechRate = body.speech_rate === undefined ? 0 : body.speech_rate;
    if (!Number.isInteger(speechRate) || speechRate < -50 || speechRate > 100) throw new Error("speech_rate must be an integer from -50 to 100");
    const requestBodyData = { text, speaker, speechRate };
    if (v3 && body.language_code !== undefined) {
      if (typeof body.language_code !== "string" || !/^(auto|[a-zA-Z]{2,3}(-[a-zA-Z0-9]{1,12}){0,4})$/.test(body.language_code)) {
        throw new Error("invalid language_code");
      }
      // Mainland Mandarin is "zh". Keep regional dialects such as "zh-CN-x-sichuan" intact.
      requestBodyData.languageCode = body.language_code.toLowerCase() === "zh-cn" ? "zh" : body.language_code;
    }
    return { kind: "submit", model: body.model, action: "synthesize_speech", requestBody: requestBodyData };
  },
  speech(_ctx, task) { return task.data; },
  transcribe(ctx) {
    const body = requestBody(ctx, ASR);
    if (typeof body.audio_url !== "string" || body.audio_url.length > 4096 || !/^https:\/\/[^\s]+$/i.test(body.audio_url)) {
      throw new Error("audio_url must be an HTTPS file URL");
    }
    if (!["mp3", "wav", "ogg", "m4a", "aac"].includes(body.format)) throw new Error("format must be mp3, wav, ogg, m4a, or aac");
    const audio = { url: body.audio_url, format: body.format };
    if (body.language !== undefined) {
      if (typeof body.language !== "string" || !/^[a-z]{2,3}-[A-Z]{2}$/.test(body.language)) throw new Error("language must be a language-region code");
      audio.language = body.language;
    }
    return { kind: "submit", model: ASR, action: "transcribe_audio", requestBody: { audio, requestId: utils.uuid() } };
  },
  transcription(_ctx, task) {
    const status = { SUCCESS: "completed", FAILURE: "failed", IN_PROGRESS: "in_progress" }[task.status] || "queued";
    const out = { id: task.task_id, model: ASR, status };
    if (status === "completed") {
      const result = task.data.result;
      out.text = result.text;
      out.duration_seconds = task.data.audio_info.duration / 1000;
      out.utterances = [];
      if (Array.isArray(result.utterances)) {
        for (const part of result.utterances) {
          if (!part || typeof part.text !== "string" || !Number.isInteger(part.start_time) || !Number.isInteger(part.end_time)
              || part.start_time < 0 || part.end_time <= part.start_time) continue;
          out.utterances.push({ start_ms: part.start_time, end_ms: part.end_time, text: part.text });
        }
      }
    } else if (status === "failed") {
      out.error = task.fail_reason || "Transcription failed";
    }
    return out;
  },
  error(_ctx, error) { return { error: { code: error.code, message: error.message } }; },
};

function headers(ctx, model, requestId) {
  return { "Content-Type": "application/json", "X-Api-Key": ctx.apiKey, "X-Api-Resource-Id": model, "X-Api-Request-Id": requestId };
}

export function buildSubmitRequest(ctx) {
  const req = ctx.requestBody;
  if (ctx.model === TTS3) {
    // Keep custom channel endpoints intact. Only the official default host changes for 3.0.
    const base = ctx.baseUrl === meta.baseUrl ? "https://voice.cn-beijing.volces.com" : ctx.baseUrl;
    return {
      url: base + "/api/v3/text-to-speech/" + encodeURIComponent(req.speaker) + "/streaming",
      method: "POST",
      headers: { "Content-Type": "application/json", "X-Api-Key": ctx.apiKey, "X-Request-Id": utils.uuid() },
      body: {
        model_id: TTS3, text: req.text, language_code: req.languageCode || "auto",
        output_format: { format: "mp3", sample_rate: 24000 },
        voice_settings: { speed: (100 + req.speechRate) / 100 },
      },
    };
  }
  if (ctx.model === TTS) {
    return {
      url: ctx.baseUrl + "/api/v3/tts/unidirectional",
      method: "POST",
      headers: { ...headers(ctx, TTS, utils.uuid()), "X-Control-Require-Usage-Tokens-Return": "*" },
      body: { req_params: { text: req.text, speaker: req.speaker, audio_params: { format: "mp3", sample_rate: 24000, speech_rate: req.speechRate } } },
    };
  }
  return {
    url: ctx.baseUrl + "/api/v3/auc/bigmodel/submit",
    method: "POST",
    headers: { ...headers(ctx, ASR, req.requestId), "X-Api-Sequence": "-1" },
    body: { audio: req.audio, request: { model_name: "bigmodel", enable_itn: true, enable_punc: true, show_utterances: true } },
  };
}

function asrCode(resp) {
  const header = Object.keys(resp.headers || {}).find(key => key.toLowerCase() === "x-api-status-code");
  if (!header) return "";
  const value = resp.headers[header];
  return String(Array.isArray(value) ? value[0] : value);
}

// TTS 3.0 bills input characters. Its JSONL final event has no usage.text_words.
function v3Characters(text) {
  let units = 0;
  for (const ch of text) units += /\p{Script=Han}/u.test(ch) ? 2 : 1;
  return units;
}

export function extractUsage(ctx) {
  if (ctx.model === TTS3) return { kilochars: v3Characters(ctx.requestBody.text) / 1000 };
  if (ctx.model === TTS) return { kilochars: Array.from(ctx.requestBody.text).length / 1000 };
  return { hours: MAX_ASR_HOURS };
}

export function parseSubmitResponse(ctx, resp) {
  if (ctx.model === ASR) {
    if (asrCode(resp) !== "20000000") throw new Error("Doubao did not accept the transcription");
    const upstreamId = resp.body && typeof resp.body.task_id === "string" ? resp.body.task_id : ctx.requestBody.requestId;
    return { taskId: upstreamId };
  }
  if (typeof resp.body !== "string") throw new Error("invalid Doubao speech response");
  const chunks = [];
  let characters;
  for (const line of resp.body.split(/\r?\n/)) {
    if (!line.trim()) continue;
    const part = JSON.parse(line);
    if (ctx.model === TTS3) {
      if (part.event === "ready" || part.event === "alignment") continue;
      if (part.event === "audio" && typeof part.audio === "string" && part.audio) {
        chunks.push(part.audio);
        continue;
      }
      if (part.event === "final" && part.is_final === true && part.reason === "TTS_STREAM_FINAL_REASON_CLOSED") {
        // Some successful streams omit usage. Keep the reservation in that case.
        characters = part.usage && part.usage.characters !== undefined
          ? part.usage.characters : v3Characters(ctx.requestBody.text);
        break;
      }
      throw new Error("Doubao TTS 3.0 synthesis failed");
    }
    if (part.code === 20000000) {
      characters = part.usage && part.usage.text_words;
      break;
    }
    if (part.code !== 0) throw new Error("Doubao speech synthesis failed");
    if (typeof part.data === "string" && part.data) chunks.push(part.data);
  }
  if (!chunks.length || !Number.isInteger(characters) || characters < 0 || characters > MAX_CHARACTERS * (ctx.model === TTS3 ? 2 : 1)) {
    throw new Error("Doubao did not return audio and valid character usage");
  }
  return {
    taskId: ctx.publicTaskId,
    taskData: { audio_chunks: chunks, mime_type: "audio/mpeg", sample_rate: 24000, characters },
    immediate: { status: "SUCCESS", progress: "100%" },
  };
}

export function buildQueryRequest(ctx) {
  return {
    url: ctx.baseUrl + "/api/v3/auc/bigmodel/query",
    method: "POST",
    headers: headers(ctx, ASR, ctx.taskId),
    body: {},
  };
}

export function parseTaskResult(_ctx, body, resp) {
  const code = asrCode(resp);
  if (code === "20000001" || code === "20000002") return { status: "IN_PROGRESS", progress: "50%" };
  if (code === "20000000" && body && body.result && typeof body.result.text === "string" && validDuration(body)) {
    return { status: "SUCCESS", progress: "100%" };
  }
  // Doubao returns 20000003 for a recording with no detected speech.
  if (code.startsWith("45") || code === "20000000" || code === "20000003") {
    return { status: "FAILURE", progress: "100%", reason: "Doubao transcription failed or returned invalid usage" };
  }
  return { status: "UNKNOWN" };
}

function validDuration(body) {
  const ms = body && body.audio_info && body.audio_info.duration;
  return Number.isFinite(ms) && ms > 0 && ms <= MAX_ASR_HOURS * 3600000;
}

export function extractUsageOnComplete(ctx, result, body) {
  if (result.status !== "SUCCESS") return {};
  if (ctx.model === TTS || ctx.model === TTS3) return { kilochars: body.characters / 1000 };
  if (validDuration(body)) return { hours: body.audio_info.duration / 3600000 };
  return {};
}
