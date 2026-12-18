const MODEL = "seed-audio-1.0";
const MAX_SECONDS = 120;
const ARK_MODEL = "doubao-seed-audio-1-5-261128";
const SECONDS = {
  type: "number",
  unit: "second",
  description: { en: "Audio generation unit price", zh: "音频生成单价" },
};

export const meta = {
  apiVersion: 1,
  key: "seed-audio",
  name: "Doubao Seed Audio",
  description: {
    en: "Generate audio, add sound to videos, dub videos and separate audio tracks",
    zh: "生成音频、为视频配音、翻配视频和分离音轨",
  },
  version: "1.1.0",
  author: { name: "PackAPI" },
  icon: "Doubao.Color",
  baseUrl: "https://openspeech.bytedance.com",
  models: [MODEL, ARK_MODEL],
  fetchMode: "per_task",
  usageSchema: { seconds: SECONDS },
  usageExamples: [{ label: "10s", facts: { seconds: 10 } }],
  usageProfiles: [{
    models: [ARK_MODEL],
    schema: {
      seconds: SECONDS,
      mode: {
        enum: ["generate_audio", "reference_video", "dubbing_video", "separate_audio"],
        description: { en: "Audio task type", zh: "音频任务类型" },
        enumLabels: {
          generate_audio: { en: "Audio generation", zh: "音频生成" },
          reference_video: { en: "Video soundtrack", zh: "视频配音" },
          dubbing_video: { en: "Video dubbing", zh: "视频翻配" },
          separate_audio: { en: "Audio separation", zh: "音频分轨" },
        },
      },
    },
    examples: [
      { label: "Audio · 10s", facts: { mode: "generate_audio", seconds: 10 } },
      { label: "Soundtrack · 10s", facts: { mode: "reference_video", seconds: 10 } },
      { label: "Dubbing · 10s", facts: { mode: "dubbing_video", seconds: 10 } },
      { label: "Separation · 2 × 10s", facts: { mode: "separate_audio", seconds: 20 } },
    ],
  }],
  routes: [
    { method: "POST", path: "/doubao/api/v3/tts/create", type: "submit", decode: "createAudio", render: "audioCreated", models: [MODEL], retainResult: false },
    { method: "POST", path: "/doubao/api/v3/contents/generations", type: "submit", decode: "createArkAudio", render: "audioCreated", models: [ARK_MODEL], retainResult: false },
  ],
};

function isArkAudio(ctx) {
  return ctx.model === ARK_MODEL || ctx.upstreamModel === ARK_MODEL;
}

// Only the input media determines pricing. Ark validates the provider parameters.
function arkMode(content) {
  if (!Array.isArray(content) || !content.length) throw new Error("content must be a non-empty array");
  if (content.some(item => item?.type === "video_url" && item.role !== "dubbing_video")) return "reference_video";
  if (content.some(item => item?.type === "video_url")) return "dubbing_video";
  if (content.some(item => item?.type === "audio_url" && item.role === "separate_audio")) return "separate_audio";
  return "generate_audio";
}

function arkMaxSeconds(mode) {
  // Ark reports the total across all output tracks (up to six minutes each).
  return mode === "separate_audio" ? 6 * 360 : 360;
}

function requestBody(ctx, model) {
  const body = ctx.body.kind === "json" ? ctx.body.value : null;
  if (!body || typeof body !== "object" || Array.isArray(body)) throw new Error("JSON object required");
  if (body.model !== model) throw new Error("model must be " + model);
  return body;
}

export const native = {
  createAudio(ctx) {
    const body = requestBody(ctx, MODEL);
    const prompt = body.text_prompt;
    if (typeof prompt !== "string" || !prompt.trim() || Array.from(prompt).length > 3000) {
      throw new Error("text_prompt must contain 1 to 3000 characters");
    }
    return { kind: "submit", model: MODEL, action: "generate_audio", requestBody: body };
  },
  createArkAudio(ctx) {
    const body = requestBody(ctx, ARK_MODEL);
    return { kind: "submit", model: body.model, action: arkMode(body.content), requestBody: body };
  },
  audioCreated(_ctx, task) {
    return task.data;
  },
  error(_ctx, error) {
    return { error: { code: error.code, message: error.message } };
  },
};

export function buildSubmitRequest(ctx) {
  if (isArkAudio(ctx)) {
    if (ctx.baseUrl === meta.baseUrl) throw new Error("Seed Audio 1.5 requires an Ark channel base URL");
    const body = ctx.requestBody;
    return {
      url: ctx.baseUrl + "/api/v3/contents/generations",
      method: "POST",
      headers: { "Content-Type": "application/json", Accept: "application/json", Authorization: "Bearer " + ctx.apiKey },
      body: ctx.upstreamModel && ctx.upstreamModel !== body.model ? { ...body, model: ctx.upstreamModel } : body,
      action: arkMode(body.content),
    };
  }
  return {
    url: ctx.baseUrl + "/api/v3/tts/create",
    method: "POST",
    headers: {
      "Content-Type": "application/json",
      "Accept": "application/json",
      "X-Api-Key": ctx.apiKey,
      "X-Api-Request-Id": utils.uuid(),
    },
    body: ctx.requestBody,
  };
}

export function extractUsage(ctx) {
  if (isArkAudio(ctx)) {
    const mode = ctx.action || arkMode(ctx.requestBody.content);
    return { mode, seconds: arkMaxSeconds(mode) };
  }
  return { seconds: MAX_SECONDS };
}

export function parseSubmitResponse(ctx, resp) {
  const body = resp.body;
  if (!body || typeof body !== "object" || Array.isArray(body)) throw new Error("invalid Seed Audio response");
  if (isArkAudio(ctx)) {
    const tracks = body.content?.audios;
    if (body.error || !Array.isArray(tracks) || !tracks.length || tracks.some(track => typeof track?.url !== "string" || !track.url.startsWith("https://"))) {
      throw new Error("Seed Audio did not return valid audio tracks");
    }
    const ms = body.usage?.duration_ms;
    if (!Number.isInteger(ms) || ms <= 0 || ms > arkMaxSeconds(ctx.action) * 1000) {
      throw new Error("Seed Audio returned an invalid usage.duration_ms");
    }
    return { taskId: ctx.publicTaskId, taskData: body, immediate: { status: "SUCCESS", progress: "100%" } };
  }
  if (typeof body.url !== "string" || !body.url.startsWith("https://")) {
    throw new Error("Seed Audio did not return an HTTPS audio URL");
  }
  if (!Number.isFinite(body.original_duration) || body.original_duration <= 0 || body.original_duration > MAX_SECONDS) {
    throw new Error("Seed Audio returned an invalid original_duration");
  }
  // The signed URL serves the same audio without returning the large inline copy.
  const taskData = { url: body.url, original_duration: body.original_duration };
  if (Number.isFinite(body.duration) && body.duration > 0) taskData.duration = body.duration;
  if (body.subtitle !== undefined) taskData.subtitle = body.subtitle;
  return {
    taskId: ctx.publicTaskId,
    taskData,
    immediate: { status: "SUCCESS", progress: "100%" },
  };
}

export function extractUsageOnComplete(ctx, _result, data) {
  if (isArkAudio(ctx)) return { seconds: data.usage.duration_ms / 1000 };
  return { seconds: data.original_duration };
}

export function buildQueryRequest() {
  throw new Error("Seed Audio returns its result in the create request");
}

export function parseTaskResult() {
  return { status: "UNKNOWN" };
}
