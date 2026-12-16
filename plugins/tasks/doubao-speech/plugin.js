const TTS = "seed-tts-2.0";
const TTS3 = "doubao-seed-tts-3.0";
const ASR = "volc.seedasr.auc";
const DEFAULT_VOICE = "zh_female_vv_uranus_bigtts";
const DEFAULT_VOICE_V3 = "multi_female_tuanzi_v3_uranus_bigtts";
const MAX_CHARACTERS = 1000;
const MAX_V3_CHARACTERS = 10000;
const MAX_ASR_HOURS = 5;

export const meta = {
  apiVersion: 1,
  key: "doubao-speech",
  name: "Doubao Speech",
  description: {
    en: "Synthesize speech and transcribe recordings with Doubao Speech",
    zh: "使用豆包语音合成语音和转写录音文件",
  },
  version: "1.5.0",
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

// Keep the complete provider JSON. Move only relay shortcuts to their native
// location before validation so billing and submission read the same values.
function optionalObject(value, name) {
  if (value === undefined) return {};
  if (!value || typeof value !== "object" || Array.isArray(value)) throw new Error(name + " must be an object");
  return value;
}

function moveFields(source, target, keys) {
  for (const key of keys) {
    if (source[key] === undefined) continue;
    if (target[key] !== undefined && source[key] !== target[key]) throw new Error("conflicting " + key);
    target[key] = source[key];
    delete source[key];
  }
}

function resolveAlias(name, ...values) {
  const supplied = values.filter(v => v !== undefined);
  if (supplied.some(v => v !== supplied[0])) throw new Error("conflicting " + name);
  return supplied[0];
}

function audioOutput(body, output, v3) {
  moveFields(body, output, ["format", "sample_rate", "bit_rate"]);
  if (output.format === undefined) output.format = "mp3";
  if (!["mp3", "pcm", "ogg_opus"].includes(output.format) && (v3 || output.format !== "wav")) throw new Error("invalid audio format");
  const opus = output.format === "ogg_opus";
  if (output.sample_rate === undefined) output.sample_rate = opus ? 48000 : 24000;
  if (![8000, 16000, 22050, 24000, 32000, 44100, 48000].includes(output.sample_rate) || (opus && output.sample_rate !== 48000)) {
    throw new Error("invalid sample_rate for audio format");
  }
  return output;
}

function speechRequest(payload) {
  const { model, input, voice, voice_id, speaker, speech_rate, ...body } = payload;
  const v3 = model === TTS3;
  const params = v3 ? body : optionalObject(body.req_params, "req_params");
  if (!v3) moveFields(body, params, ["text", "ssml", "audio_params", "additions"]);
  const text = resolveAlias("text", input, params.text);
  if (text !== undefined) params.text = text;
  if (v3 && text !== undefined && params.ssml !== undefined) throw new Error("use either text or ssml");
  const limit = v3 ? MAX_V3_CHARACTERS : MAX_CHARACTERS;
  for (const value of [text, params.ssml]) {
    if (value !== undefined && (typeof value !== "string" || !value.trim() || Array.from(value).length > limit)) {
      throw new Error("input must contain 1 to " + limit + " characters");
    }
  }
  if (text === undefined && params.ssml === undefined) throw new Error("input, text or ssml required");
  const id = resolveAlias("voice", voice, voice_id, speaker, params.speaker);
  const selected = id === undefined ? (v3 ? DEFAULT_VOICE_V3 : DEFAULT_VOICE) : id;
  const voicePattern = v3 ? /^[A-Za-z0-9_\p{Script=Han}-]{1,100}$/u : /^[A-Za-z0-9_-]{1,100}$/;
  if (typeof selected !== "string" || !voicePattern.test(selected)) throw new Error("invalid voice ID");

  if (v3) {
    if (body.model_id !== undefined && body.model_id !== TTS3) throw new Error("model_id must match model");
    body.model_id = TTS3;
    if (body.language_code === undefined) body.language_code = "auto";
    if (typeof body.language_code !== "string" || !/^(auto|[a-zA-Z]{2,3}(-[a-zA-Z0-9]{1,12}){0,4})$/.test(body.language_code)) {
      throw new Error("invalid language_code");
    }
    if (body.language_code.toLowerCase() === "zh-cn") body.language_code = "zh";
    // Auto detection can select a language for which the vendor rejects subtitles.
    if (body.language_code.toLowerCase() === "auto" && body.enable_subtitle === true) body.enable_subtitle = false;
    body.output_format = audioOutput(body, optionalObject(body.output_format, "output_format"), true);
    const settings = optionalObject(body.voice_settings, "voice_settings");
    moveFields(body, settings, ["speed", "volume", "pitch", "instructions", "similarity_boost", "fidelity_boost", "dialect_boost"]);
    if (speech_rate !== undefined) {
      validateRate(speech_rate);
      settings.speed = resolveAlias("speed", settings.speed, (100 + speech_rate) / 100);
    }
    if (settings.speed === undefined) settings.speed = 1;
    if (!Number.isFinite(settings.speed) || settings.speed < 0.5 || settings.speed > 2) throw new Error("invalid voice_settings.speed");
    body.voice_settings = settings;
    return { speaker: selected, body };
  }

  params.speaker = selected;
  const audio = optionalObject(params.audio_params, "req_params.audio_params");
  moveFields(body, audio, ["loudness_rate", "emotion", "emotion_scale", "enable_subtitle"]);
  const rate = resolveAlias("speech_rate", speech_rate, audio.speech_rate);
  audio.speech_rate = rate === undefined ? 0 : rate;
  validateRate(audio.speech_rate);
  params.audio_params = audioOutput(body, audio, false);
  const additions = ["context_texts", "explicit_dialect", "explicit_language", "post_process", "pronunciation_dict", "section_id", "silence_duration"];
  if (additions.some(key => body[key] !== undefined)) {
    const extra = typeof params.additions === "string" ? JSON.parse(params.additions) : params.additions;
    params.additions = optionalObject(extra, "additions");
    moveFields(body, params.additions, additions);
  }
  if (params.additions !== undefined && typeof params.additions !== "string") {
    params.additions = JSON.stringify(optionalObject(params.additions, "additions"));
  }
  body.req_params = params;
  return { body };
}

function validateRate(rate) {
  if (!Number.isInteger(rate) || rate < -50 || rate > 100) throw new Error("speech_rate must be an integer from -50 to 100");
}

export const native = {
  speak(ctx) {
    const payload = requestBody(ctx, TTS, TTS3);
    return { kind: "submit", model: payload.model, action: "synthesize_speech", requestBody: speechRequest(payload) };
  },
  speech(_ctx, task) { return task.data; },
  transcribe(ctx) {
    const { model, audio_url, ...body } = requestBody(ctx, ASR);
    const audio = optionalObject(body.audio, "audio");
    audio.url = resolveAlias("audio URL", audio_url, audio.url);
    if (typeof audio.url !== "string" || audio.url.length > 4096 || !/^https:\/\/[^\s]+$/i.test(audio.url)) {
      throw new Error("audio_url must be an HTTPS file URL");
    }
    moveFields(body, audio, ["format", "language", "codec", "rate", "bits", "channel"]);
    if (!["mp3", "wav", "ogg", "m4a", "aac", "spx", "amr", "raw"].includes(audio.format)) throw new Error("invalid audio format");
    if (audio.language !== undefined && audio.language !== "" && (typeof audio.language !== "string" || !/^[a-z]{2,3}(-[A-Za-z0-9]{2,8})*$/.test(audio.language))) {
      throw new Error("invalid audio language");
    }
    const request = optionalObject(body.request, "request");
    moveFields(body, request, ["model_name", "ssd_version", "corpus", "vad_segment", "end_window_size", "sensitive_words_filter"]);
    moveFields(body, request, Object.keys(body).filter(k => /^(enable_|show_)/.test(k)));
    if (request.model_name !== undefined && request.model_name !== "bigmodel") throw new Error("model_name must be bigmodel");
    body.audio = audio;
    body.request = { model_name: "bigmodel", enable_itn: true, enable_punc: true, show_utterances: true, ...request };
    return { kind: "submit", model, action: "transcribe_audio", requestBody: { body, requestId: utils.uuid() } };
  },
  transcription(_ctx, task) {
    const status = { SUCCESS: "completed", FAILURE: "failed", IN_PROGRESS: "in_progress" }[task.status] || "queued";
    const out = { id: task.task_id, model: ASR, status };
    if (status === "completed") {
      const result = task.data.result;
      out.text = result.text;
      if (result.additions !== undefined) out.additions = result.additions;
      out.duration_seconds = task.data.audio_info.duration / 1000;
      out.utterances = [];
      if (Array.isArray(result.utterances)) {
        for (const part of result.utterances) {
          if (!part || typeof part.text !== "string" || !Number.isInteger(part.start_time) || !Number.isInteger(part.end_time)
              || part.start_time < 0 || part.end_time <= part.start_time) continue;
          const { start_time, end_time, ...details } = part;
          out.utterances.push({ ...details, start_ms: start_time, end_ms: end_time });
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
      body: req.body,
    };
  }
  if (ctx.model === TTS) {
    return {
      url: ctx.baseUrl + "/api/v3/tts/unidirectional",
      method: "POST",
      headers: { ...headers(ctx, TTS, utils.uuid()), "X-Control-Require-Usage-Tokens-Return": "*" },
      body: req.body,
    };
  }
  return {
    url: ctx.baseUrl + "/api/v3/auc/bigmodel/submit",
    method: "POST",
    headers: { ...headers(ctx, ASR, req.requestId), "X-Api-Sequence": "-1" },
    body: req.body,
  };
}

function asrCode(resp) {
  const header = Object.keys(resp.headers || {}).find(key => key.toLowerCase() === "x-api-status-code");
  if (!header) return "";
  const value = resp.headers[header];
  return String(Array.isArray(value) ? value[0] : value);
}

// TTS 3.0 bills input characters. Its JSONL final event has no usage.text_words.
function v3Characters(body) {
  const text = body.ssml === undefined ? body.text : body.ssml;
  let units = 0;
  for (const ch of text) units += /\p{Script=Han}/u.test(ch) ? 2 : 1;
  return units;
}

export function extractUsage(ctx) {
  if (ctx.model === TTS3) return { kilochars: v3Characters(ctx.requestBody.body) / 1000 };
  if (ctx.model === TTS) {
    const params = ctx.requestBody.body.req_params;
    return { kilochars: Array.from(params.ssml === undefined ? params.text : params.ssml).length / 1000 };
  }
  return { hours: MAX_ASR_HOURS };
}

export function parseSubmitResponse(ctx, resp) {
  if (ctx.model === ASR) {
    if (asrCode(resp) !== "20000000") throw new Error("Doubao did not accept the transcription");
    const upstreamId = resp.body && typeof resp.body.task_id === "string" ? resp.body.task_id : ctx.requestBody.requestId;
    return { taskId: upstreamId };
  }
  // For long 3.0 streams the host keeps the audio outside the JS heap.
  // The same events still determine subtitles, terminal status and billing.
  const spooled = ctx.model === TTS3 && Number.isSafeInteger(resp.body?.audioChunkCount) && resp.body.audioChunkCount > 0;
  const events = spooled ? resp.body.events : resp.body;
  if (typeof events !== "string") throw new Error("invalid Doubao speech response");
  const body = ctx.requestBody.body;
  const output = ctx.model === TTS3 ? body.output_format : body.req_params.audio_params;
  const chunks = [];
  const subtitles = [];
  let characters;
  for (const line of events.split(/\r?\n/)) {
    if (!line.trim()) continue;
    const part = JSON.parse(line);
    if (ctx.model === TTS3) {
      if (part.event === "ready") continue;
      if (part.event === "alignment") {
        const { event, ...sentence } = part;
        // Alignment word times are seconds from the start of the synthesis,
        // including gaps between sentences. Keep the original words as well.
        const words = Array.isArray(part.words) ? part.words : [];
        const first = words[0], last = words[words.length - 1];
        if (Number.isFinite(first?.startTime) && Number.isFinite(last?.endTime) && first.startTime >= 0 && last.endTime >= first.startTime) {
          sentence.start_ms = Math.round(first.startTime * 1000);
          sentence.end_ms = Math.round(last.endTime * 1000);
        }
        subtitles.push(sentence);
        continue;
      }
      if (part.event === "audio" && typeof part.audio === "string" && part.audio) {
        chunks.push(part.audio);
        continue;
      }
      if (part.event === "final" && part.is_final === true && part.reason === "TTS_STREAM_FINAL_REASON_CLOSED") {
        // Some successful streams omit usage. Keep the reservation in that case.
        characters = part.usage && part.usage.characters !== undefined
          ? part.usage.characters : v3Characters(body);
        break;
      }
      throw new Error("Doubao TTS 3.0 synthesis failed");
    }
    if (part.sentence) subtitles.push(part.sentence);
    if (part.code === 20000000) {
      characters = part.usage && part.usage.text_words;
      break;
    }
    if (part.code !== 0) throw new Error("Doubao speech synthesis failed");
    if (typeof part.data === "string" && part.data) chunks.push(part.data);
  }
  if ((!spooled && !chunks.length) || !Number.isInteger(characters) || characters < 0 || characters > (ctx.model === TTS3 ? MAX_V3_CHARACTERS * 2 : MAX_CHARACTERS)) {
    throw new Error("Doubao did not return audio and valid character usage");
  }
  const mime = { mp3: "audio/mpeg", wav: "audio/wav", pcm: "audio/pcm", ogg_opus: "audio/ogg" };
  const taskData = { mime_type: mime[output.format], sample_rate: output.sample_rate, characters };
  if (!spooled) taskData.audio_chunks = chunks;
  if (subtitles.length || output.enable_subtitle || body.enable_subtitle) taskData.subtitles = subtitles;
  return {
    taskId: ctx.publicTaskId,
    taskData,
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
