// Rejected candidates leave the original request to Doubao or Alibaba.
// The bridge checks media bytes and prevents replay of CLI-only inputs.
const SEED20 = { seconds: 15, prompt: 4000, total: 12, images: 9, videos: 3, audio: 3, audioOnly: false };
const SEED25 = { seconds: 30, prompt: 15000, total: 50, images: 30, videos: 10, audio: 10, audioOnly: true, omniReference: true };
const FLASH = { ...SEED25, total: 20, images: 10, videos: 5, audio: 5 };
const MODELS = {
  "doubao-seedance-2-0-260128": { ...SEED20, sizes: ["480p", "720p", "1080p", "4k"] },
  "doubao-seedance-2-0-fast-260128": { ...SEED20, sizes: ["480p", "720p"] },
  "doubao-seedance-2-0-mini-260615": { ...SEED20, sizes: ["480p", "720p"] },
  "doubao-seedance-2-5-260628": { ...SEED25, sizes: ["480p", "720p", "1080p"] },
  "doubao-seedance-2-5-flash-261115": { ...FLASH, sizes: ["480p", "720p"] },
  "doubao-seedance-2-6-261215": { ...SEED25, sizes: ["720p", "1080p", "4k"] },
  "doubao-seedance-2-6-flash-261215": { ...FLASH, sizes: ["720p", "1080p"] },
  happywan: { seconds: 45, prompt: 20000, total: 70, images: 50, videos: 10, audio: 10, audioOnly: false, sizes: ["480p", "720p", "1080p"], defaultSize: "1080p" },
};
const RATIOS = ["16:9", "9:16", "1:1", "4:3", "3:4", "21:9"];
// Indexed by RATIOS. Use the model's pixel presets, never round an arbitrary size.
const PIXELS = {
  "480p": ["854x480", "480x854", "640x640", "752x560", "560x752", "992x432"],
  "720p": ["1280x720", "720x1280", "960x960", "1112x834", "834x1112", "1470x630"],
  "1080p": ["1920x1080", "1080x1920", "1440x1440", "1664x1248", "1248x1664", "2206x946"],
  "4k": ["3840x2160", "2160x3840", "2880x2880", "3326x2494", "2494x3326", "4398x1886"],
};
const PIXELS20 = ["864x496", "496x864", ...PIXELS["480p"].slice(2)];
const OPTIONS = ["ratio", "resolution", "duration", "execution_expires_after", "generate_audio", "audio", "seed", "draft", "watermark", "return_last_frame", "reference_task_type", "omni_reference_task_type"];
const IMAGE_LIMIT = 30 * 1024 * 1024;

export const meta = {
  apiVersion: 1,
  key: "jimeng-cli",
  name: "Jimeng Canvas CLI",
  version: "1.3.5",
  icon: "Jimeng.Color",
  author: { name: "Cube" },
  description: { en: "Personal Seedance and HappyWan video generation with Jimeng Canvas CLI", zh: "通过即梦画布 CLI 使用个人账号生成 Seedance 和 HappyWan 视频" },
  models: Object.keys(MODELS),
  protocols: ["openai_video"],
  fetchMode: "per_task",
  usageSchema: {
    seconds: { type: "number", unit: "second", description: { en: "Video generation unit price", zh: "视频生成单价" } },
  },
};

function check(ok) {
  if (!ok) throw new Error("This request requires the official video channel");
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
  object(req, ["model", "prompt", "seconds", "size", "metadata", "metadata_json", "content", "input_reference", "image", "parameters", ...OPTIONS]);
  const profile = MODELS[ctx.model];
  check(req.model === ctx.model && profile && typeof req.prompt === "string" && req.prompt.trim() && req.prompt.length <= profile.prompt && !req.prompt.includes("\u0000"));
  check(req.metadata_json === undefined || req.metadata === undefined);
  const raw = req.metadata ?? req.metadata_json ?? {};
  const meta = typeof raw === "string" ? JSON.parse(raw || "{}") : raw;
  object(meta, ["content", "parameters", ...OPTIONS]);
  let parameters = {};
  if (req.parameters !== undefined || meta.parameters !== undefined) {
    check(ctx.model === "happywan" && (req.parameters === undefined || meta.parameters === undefined));
    parameters = req.parameters ?? meta.parameters;
    object(parameters, ["duration", "ratio", "resolution", "audio", "watermark", "return_last_frame", "reference_task_type"]);
  }
  const param = (k) => {
    const values = [req[k], meta[k], parameters[k]].filter((v) => v !== undefined);
    check(values.length <= 1);
    return values[0];
  };
  const boolean = (k) => {
    const v = param(k);
    if (form && req[k] !== undefined && (v === "true" || v === "false")) return v === "true";
    check(v === undefined || typeof v === "boolean");
    return v;
  };
  // Only default-equivalent controls can be omitted on a paid replay.
  const seed = param("seed");
  check(seed === undefined || seed === -1 || (form && req.seed === "-1"));
  check(!boolean("draft"));
  const watermark = boolean("watermark");
  check(!watermark);
  const lastFrame = boolean("return_last_frame");
  const duration = param("duration");
  const seconds = Number(req.seconds ?? duration);
  check((typeof (req.seconds ?? duration) === "number" || typeof (req.seconds ?? duration) === "string") &&
    Number.isInteger(seconds) && seconds >= 4 && seconds <= profile.seconds && (duration === undefined || seconds === Number(duration)));
  const resolution = param("resolution");
  check(req.size === undefined || typeof req.size === "string");
  check(resolution === undefined || typeof resolution === "string");
  let size = (req.size ?? resolution ?? profile.defaultSize ?? "720p").toLowerCase().replace("*", "x");
  let ratio = param("ratio");
  if (!profile.sizes.includes(size)) {
    for (const tier of profile.sizes) {
      const pixels = tier === "480p" && ctx.model.startsWith("doubao-seedance-2-0-") ? PIXELS20 : PIXELS[tier];
      const index = pixels.indexOf(size);
      if (index < 0) continue;
      check(ratio === undefined || ratio === RATIOS[index]);
      size = tier;
      ratio = RATIOS[index];
      break;
    }
  }
  check(profile.sizes.includes(size));
  check(resolution === undefined || req.size === undefined || size === resolution.toLowerCase());
  const generate = boolean("generate_audio"), alias = boolean("audio");
  check(generate === undefined || alias === undefined || generate === alias);
  const audio = generate ?? alias;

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
    // Bailian requires a URL for reference videos, including paid replays.
    if (ctx.model === "happywan" && item.type === "video_url") check(/^https:\/\/\S+$/i.test(item.video_url.url));
    if (item.role === "first_frame" || item.role === "last_frame") {
      check(item.type === "image_url" && (item.role === "first_frame" ? !refs.length : refs.length === 1 && refs[0].role === "first_frame"));
    } else {
      check(item.role === "reference_" + item.type.split("_")[0]);
      check(!refs.length || refs[0].role !== "first_frame");
      counts[item.type]++;
    }
    refs.push(item);
  }
  // The bridge checks prompt context and actual visual dimensions before
  // quoting. Keep the original ratio (including omission) for paid replays.
  if (ratio === undefined || ratio === "adaptive") {
    check(refs[0]?.role === "first_frame" || counts.image_url || counts.video_url || /\d[ \t]*[:：][ \t]*\d/.test(req.prompt));
  } else check(RATIOS.includes(ratio));
  check(refs.length <= profile.total && counts.image_url <= profile.images &&
    counts.audio_url <= profile.audio && counts.video_url <= profile.videos);
  check(profile.audioOnly || !counts.audio_url || counts.video_url || counts.image_url);
  const metadata = {};
  // Ark applies this timeout from creation of the official task. Keep it
  // on the sealed replay without changing the CLI's own deadlines.
  let expiry = param("execution_expires_after");
  // Keep JSON metadata_json support scoped to Seedance expiry requests.
  check(form || req.metadata_json === undefined || expiry !== undefined);
  if (expiry !== undefined) {
    check(ctx.model.startsWith("doubao-seedance-"));
    if (form && req.execution_expires_after !== undefined) {
      check(/^[1-9]\d*$/.test(expiry));
      expiry = Number(expiry);
    }
    check(Number.isInteger(expiry) && expiry >= 3600 && expiry <= 259200);
    metadata.execution_expires_after = expiry;
  }
  // Only ordinary references map to m2v. Preserve each provider's explicit
  // selector so a paid replay cannot infer a different mode.
  const hasReferences = refs.length > 0 && refs[0].role !== "first_frame";
  const taskType = param("reference_task_type");
  if (taskType !== undefined) {
    check(ctx.model === "happywan" && (taskType === "auto" || (taskType === "reference" && hasReferences)));
    if (taskType === "reference") metadata.reference_task_type = taskType;
  }
  const omni = param("omni_reference_task_type");
  if (omni !== undefined) {
    check(profile.omniReference && omni === "reference" && hasReferences);
    metadata.omni_reference_task_type = omni;
  }
  if (ratio) metadata.ratio = ratio;
  if (refs.length) metadata.content = refs;
  if (audio !== undefined) metadata.generate_audio = audio;
  if (watermark !== undefined) metadata.watermark = watermark;
  if (lastFrame) metadata.return_last_frame = true;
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
      if (Number.isFinite(data.duration) && data.duration > 0) out.seconds = String(data.duration);
      if (data.resolution) out.size = data.resolution;
      // Match HappyWan's extra video field. Seedance exposes the frame in the artifact list.
      if (task.status === "SUCCESS" && data.last_frame_mime === "image/jpeg") {
        out.last_frame_url = "/v1/tasks/" + encodeURIComponent(task.task_id) + "/artifacts/last_frame/content";
      }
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
  if (task.status !== "SUCCESS") return [];
  const items = [{ key: "video", type: "video", mimeType: "video/mp4" }];
  const mimeType = task.data?.last_frame_mime;
  if (mimeType === "image/png" || mimeType === "image/jpeg") items.push({ key: "last_frame", type: "image", mimeType });
  return items;
}

export function buildContentRequest(ctx) {
  check(ctx.artifactKey === "video" || ctx.artifactKey === "last_frame");
  const req = job(ctx, ctx.upstreamTaskId, ctx.clientRequest.method);
  req.url += ctx.artifactKey === "last_frame" ? "/last_frame" : "/content";
  return req;
}
