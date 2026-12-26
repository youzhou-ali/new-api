// Only the intersection of the public Seedance API and the account's Canvas CLI.
// Throwing during candidate decoding leaves the unmodified request to Doubao.
const MODELS = { "doubao-seedance-2-0-260128": 15, "doubao-seedance-2-5-260628": 30 };
const RATIOS = ["16:9", "9:16", "1:1", "4:3", "3:4", "21:9"];
const IMAGE_LIMIT = 30 * 1024 * 1024;

export const meta = {
  apiVersion: 1,
  key: "jimeng-cli",
  name: "Jimeng Canvas CLI",
  version: "1.0.0",
  icon: "Jimeng.Color",
  author: { name: "Cube" },
  description: { en: "Personal Seedance video generation with Jimeng Canvas CLI", zh: "通过即梦画布 CLI 使用个人账号生成 Seedance 视频" },
  models: Object.keys(MODELS),
  protocols: ["openai_video"],
  fetchMode: "per_task",
  usageSchema: {
    seconds: { type: "number", unit: "second", description: { en: "Video generation unit price", zh: "视频生成单价" } },
  },
};

function check(ok) {
  if (!ok) throw new Error("This request requires the official Seedance channel");
}

function object(value, allowed) {
  check(value && typeof value === "object" && !Array.isArray(value));
  check(Object.keys(value).every((key) => allowed.includes(key)));
}

function reference(value) {
  check(typeof value === "string" && (/^https:\/\//i.test(value) || /^data:(image\/(jpeg|png|webp)|audio\/(wav|wave|x-wav|mp3|mpeg)|video\/(mp4|webm|quicktime));base64,/.test(value)));
  return value;
}

function decodeRequest(ctx) {
  const body = ctx.body;
  const form = body.kind === "multipart";
  check(form || body.kind === "json");
  const req = form ? {} : body.value;
  if (form) {
    for (const key of Object.keys(body.fields)) {
      const values = body.fields[key];
      check(values.length === 1 && key !== "__proto__");
      req[key] = values[0];
    }
  }
  object(req, ["model", "prompt", "seconds", "duration", "size", "resolution", "ratio", "generate_audio", "metadata", "metadata_json", "content", "input_reference", "image"]);
  check(req.model === ctx.model && MODELS[ctx.model] && typeof req.prompt === "string" && req.prompt.trim() && req.prompt.length <= (MODELS[ctx.model] === 15 ? 4000 : 15000) && !req.prompt.includes("\u0000"));
  check(req.metadata_json === undefined || (form && req.metadata === undefined));
  const raw = req.metadata ?? req.metadata_json ?? {};
  const meta = typeof raw === "string" ? JSON.parse(raw || "{}") : raw;
  object(meta, ["content", "ratio", "resolution", "duration", "generate_audio"]);
  const param = (k) => {
    check(req[k] === undefined || meta[k] === undefined);
    return req[k] ?? meta[k];
  };
  const duration = param("duration");
  const seconds = Number(req.seconds ?? duration);
  check((typeof (req.seconds ?? duration) === "number" || typeof (req.seconds ?? duration) === "string") &&
    Number.isInteger(seconds) && seconds >= 4 && seconds <= MODELS[ctx.model] && (duration === undefined || seconds === Number(duration)));
  const resolution = param("resolution");
  const size = String(req.size ?? resolution ?? "720p").toLowerCase();
  check(resolution === undefined || size === String(resolution).toLowerCase());
  check(["480p", "720p", "1080p"].includes(size) || (size === "4k" && MODELS[ctx.model] === 15));
  const ratio = param("ratio");
  check(ratio === undefined || RATIOS.includes(ratio));
  const audio = param("generate_audio");
  check(audio === undefined || audio === true || (form && req.generate_audio === "true"));

  let content = param("content") ?? [];
  if (form && typeof req.content === "string") content = JSON.parse(req.content);
  check(Array.isArray(content));
  const files = body.files || [];
  const frame = req.input_reference ?? req.image;
  check(files.length + Number(req.input_reference !== undefined) + Number(req.image !== undefined) <= 1);
  const refs = [];
  if (files.length || frame !== undefined) {
    let url;
    if (files.length) {
      const f = files[0];
      const mimeType = f.mimeType.toLowerCase().split(";")[0].trim();
      check(f.field === "input_reference" && f.size > 0 && f.size < IMAGE_LIMIT && ["image/jpeg", "image/png", "image/webp"].includes(mimeType));
      url = { __fileRef: f.ref, encoding: "dataUrl", mimeType, maxBytes: IMAGE_LIMIT - 1 };
    } else url = reference(frame);
    refs.push({ type: "image_url", role: "first_frame", image_url: { url } });
  }
  const counts = { image_url: 0, audio_url: 0, video_url: 0 };
  for (const item of content) {
    check(item && ["image_url", "video_url", "audio_url"].includes(item.type));
    object(item, ["type", "role", item.type]);
    object(item[item.type], ["url"]);
    reference(item[item.type].url);
    if (item.role === "first_frame" || item.role === "last_frame") {
      check(item.type === "image_url" && (item.role === "first_frame" ? !refs.length : refs.length === 1 && refs[0].role === "first_frame"));
    } else {
      check(item.role === "reference_" + item.type.split("_")[0]);
      check(!refs.length || refs[0].role !== "first_frame");
      counts[item.type]++;
    }
    refs.push(item);
  }
  const v2 = MODELS[ctx.model] === 15;
  // Ark defaults to adaptive. Canvas follows a first frame, but cannot
  // promise adaptive framing for text or multimodal references.
  check(ratio !== undefined || refs[0]?.role === "first_frame");
  check(refs.length <= (v2 ? 12 : 50) && counts.image_url <= (v2 ? 9 : 30) &&
    counts.audio_url <= (v2 ? 3 : 10) && counts.video_url <= (v2 ? 3 : 10));
  check(!v2 || !counts.audio_url || counts.video_url || counts.image_url);
  const metadata = {};
  if (ratio) metadata.ratio = ratio;
  if (refs.length) metadata.content = refs;
  if (audio !== undefined) metadata.generate_audio = true;
  return {
    kind: "submit", model: ctx.model, action: refs.length ? "image_to_video" : "text_to_video",
    requestBody: { model: ctx.model, prompt: req.prompt, seconds, size, metadata },
  };
}

export const protocols = {
  openai_video: {
    decodeRequest,
    render(ctx, task) {
      const data = task.data || {};
      const statusMap = { NOT_START: "queued", SUBMITTED: "queued", QUEUED: "queued", IN_PROGRESS: "in_progress", SUCCESS: "completed", FAILURE: "failed" };
      const out = {
        id: task.task_id, object: "video", model: task.properties?.origin_model_name || "",
        status: statusMap[task.status] || "unknown", progress: Number(String(task.progress || "0").replace("%", "")),
        created_at: task.created_at, completed_at: task.updated_at,
      };
      if (Number.isInteger(data.duration)) out.seconds = String(data.duration);
      if (data.resolution) out.size = data.resolution;
      if (task.status === "FAILURE") out.error = { code: "generation_failed", message: task.fail_reason || "Generation failed" };
      return out;
    },
  },
};

function job(ctx, id, method) {
  check(/^task_[a-zA-Z0-9_-]{16,80}$/.test(id));
  return { url: ctx.baseUrl + "/jobs/" + id, method, headers: { Authorization: "Bearer " + ctx.apiKey } };
}

export function extractUsage(ctx) {
  if (ctx.usagePurpose === "billing_ratios") return null;
  return { seconds: ctx.requestBody.seconds };
}

export function buildSubmitRequest(ctx) {
  check(!ctx.upstreamModel || ctx.upstreamModel === ctx.model);
  const req = job(ctx, ctx.publicTaskId, "POST");
  req.body = ctx.requestBody;
  req.headers["Content-Type"] = "application/json";
  return req;
}

export function parseSubmitResponse(ctx, resp) {
  check(resp.body?.id === ctx.publicTaskId);
  return { taskId: ctx.publicTaskId, taskData: resp.body };
}

export function buildQueryRequest(ctx) {
  const req = job(ctx, ctx.taskId, "POST");
  req.url += "/poll";
  return req;
}

export function parseTaskResult(ctx, body) {
  if (body?.id !== ctx.taskId) return { status: "UNKNOWN" };
  switch (body.status) {
    case "staged":
    case "queued": return { status: "QUEUED" };
    case "running":
    case "fallback": return { status: "IN_PROGRESS" };
    case "succeeded": return { status: "SUCCESS" };
    case "failed": return { status: "FAILURE", reason: body.reason || "Video generation failed" };
    default: return { status: "UNKNOWN" };
  }
}

export function listArtifacts(task) {
  return task.status === "SUCCESS" ? [{ key: "video", type: "video", mimeType: "video/mp4" }] : [];
}

export function buildContentRequest(ctx) {
  check(ctx.artifactKey === "video");
  const req = job(ctx, ctx.upstreamTaskId, ctx.clientRequest.method);
  req.url += "/content";
  return req;
}
