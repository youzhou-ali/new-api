// Sand AI real-time generation, https://platform.sandai.cn/docs/ark-generations/
const MODEL = "magi-2";
const TASKS = "/compatible/ark/api/v3/contents/generations/tasks";
const MAX_SECONDS = 30;
const IMAGE_MIME = /^image\/(jpeg|jpg|png|webp|gif|bmp|tiff|heic|heif)$/;
const FLAGS = ["generate_audio", "enhance_prompt", "watermark"];
const OPTIONS = ["content", "duration", "resolution", "ratio", "seed", "omni_reference_task_type", "safety_identifier", ...FLAGS];

export const meta = {
  apiVersion: 1,
  key: "sandai",
  name: "Sand AI",
  description: {
    en: "Generate videos with MAGI-2 from text, frames or reference media",
    zh: "使用 MAGI-2 根据文字、首尾帧或参考素材生成视频",
  },
  version: "1.0.0",
  author: { name: "Mindshake" },
  baseUrl: "https://api.sandai.cn",
  models: [MODEL],
  protocols: ["openai_video"],
  fetchMode: "per_task",
  usageSchema: {
    seconds: { type: "number", unit: "second", description: { en: "Video generation unit price", zh: "视频生成单价" } },
  },
  usageExamples: [{ label: "5s", facts: { seconds: 5 } }],
};

function isObject(value) {
  return value !== null && typeof value === "object" && !Array.isArray(value);
}

function readFields({ body, upstreamModel }) {
  let fields;
  if (body.kind === "json" && isObject(body.value)) {
    fields = body.value;
  } else if (body.kind === "multipart") {
    fields = Object.create(null);
    for (const [key, values] of Object.entries(body.fields)) {
      if (values.length !== 1) throw new Error(key + " must be provided once");
      fields[key] = ["content", "seed", ...FLAGS].includes(key) ? JSON.parse(values[0]) : values[0];
    }
  } else {
    throw new Error("JSON object or multipart body required");
  }
  const { model, prompt, seconds, size, input_reference, metadata, metadata_json, ...options } = fields;
  if ((upstreamModel || model) !== MODEL) throw new Error("unsupported Sand AI model");
  if (metadata !== undefined && metadata_json !== undefined) throw new Error("provide only one of metadata and metadata_json");
  const raw = metadata ?? metadata_json ?? {};
  const extra = typeof raw === "string" ? JSON.parse(raw) : raw;
  if (!isObject(extra)) throw new Error("metadata must be a JSON object");
  for (const key of Object.keys(options)) {
    if (Object.hasOwn(extra, key)) throw new Error(key + " must be provided once");
  }
  const params = { ...extra, ...options };
  for (const key of Object.keys(params)) {
    if (!OPTIONS.includes(key)) throw new Error("unsupported MAGI-2 option: " + key);
  }
  return { prompt, seconds, size, input_reference, params };
}

function validSeconds(value) {
  return Number.isInteger(value) && value >= 4 && value <= MAX_SECONDS;
}

function duration(value) {
  if (typeof value === "string" && /^(-1|[0-9]+)$/.test(value)) value = Number(value);
  if (value !== -1 && !validSeconds(value)) throw new Error("seconds must be an integer from 4 to 30 or -1");
  return value;
}

// Only the multipart parser may create file placeholders. Vendor assets are
// organization-scoped, so shared relay callers supply their own media URLs.
function mediaURL(type, url) {
  if (typeof url === "string") {
    if (/^https:\/\/[^/?#@\s]+(?:[/?][^\s#]*)?$/.test(url)) return url;
    const match = /^data:([^;,]+);base64,./.exec(url.slice(0, 64));
    if (match && type === "image_url" && IMAGE_MIME.test(match[1])) return url;
    if (match && type === "audio_url" && /^audio\/(mpeg|mp3|wav|x-wav)$/.test(match[1])) return url;
  }
  throw new Error(type + " requires an HTTPS URL or supported image/audio data URL");
}

function videoContent(req, files) {
  const items = req.params.content ?? [];
  if (!Array.isArray(items) || items.length > 21) throw new Error("content must be an array of at most 21 parts");
  const content = [];
  if (req.prompt !== undefined && req.prompt !== "") content.push({ type: "text", text: req.prompt });
  if (files.length > 1 || (files.length && (files[0].field !== "input_reference" || req.input_reference !== undefined)))
    throw new Error("only one input_reference file is supported");
  if (files.length || req.input_reference !== undefined) {
    let url;
    if (files.length) {
      const file = files[0];
      const mimeType = file.mimeType.toLowerCase().split(";", 1)[0];
      if (!IMAGE_MIME.test(mimeType) || file.size <= 0 || file.size >= 30000000)
        throw new Error("input_reference must be a nonempty supported image smaller than 30 MB");
      url = { __fileRef: file.ref, encoding: "dataUrl", mimeType, maxBytes: 29999999 };
    } else {
      url = mediaURL("image_url", req.input_reference);
    }
    content.push({ type: "image_url", role: "first_frame", image_url: { url } });
  }

  for (const item of items) {
    if (!isObject(item)) throw new Error("invalid content part");
    const { type, role } = item;
    if (type === "text") {
      content.push({ type, text: item.text });
      continue;
    }
    if (!["image_url", "audio_url", "video_url"].includes(type)) throw new Error("unsupported content type");
    const url = mediaURL(type, item[type]?.url);
    content.push({ type, role, [type]: { url } });
  }
  if (!content.length || content.length > 21) throw new Error("provide 1 to 21 content parts");
  const text = content.filter((item) => item.type === "text");
  if (text.length > 1) throw new Error("provide only one prompt");
  if (text.length) {
    const prompt = text[0].text;
    // Bound the UTF-16 string before allocating the list of Unicode code points.
    if (typeof prompt !== "string" || prompt.length > 30000 || !prompt.trim() || Array.from(prompt).length > 15000)
      throw new Error("prompt must contain 1 to 15000 characters");
  }

  const media = content.filter((item) => item.type !== "text");
  if (media.length === 1 && media[0].type === "image_url" && media[0].role == null) media[0].role = "first_frame";
  const counts = { first_frame: 0, last_frame: 0, reference_image: 0, reference_video: 0, reference_audio: 0 };
  for (const item of media) {
    const frame = item.role === "first_frame" || item.role === "last_frame";
    if (frame ? item.type !== "image_url" : item.role !== "reference_" + item.type.split("_")[0]) throw new Error("invalid role for " + item.type);
    counts[item.role]++;
  }
  if (counts.first_frame || counts.last_frame) {
    if (counts.first_frame !== 1 || counts.last_frame > 1 || media.length !== 1 + counts.last_frame)
      throw new Error("use one first frame with an optional last frame and no other media");
  } else if (counts.reference_image > 10 || counts.reference_video > 5 || counts.reference_audio > 5) {
    throw new Error("at most 10 reference images, 5 videos and 5 audio clips are supported");
  }
  return content;
}

function decodeRequest(ctx) {
  const req = readFields(ctx);
  const params = req.params;
  if (req.seconds !== undefined && params.duration !== undefined && duration(req.seconds) !== duration(params.duration))
    throw new Error("seconds and duration must match");
  params.duration = duration(req.seconds ?? params.duration ?? 5);
  for (const size of [req.size, params.resolution]) {
    if (size != null && (typeof size !== "string" || size.toLowerCase() !== "1080p")) throw new Error("MAGI-2 only supports 1080p");
  }
  params.resolution = "1080p";
  params.ratio = params.ratio ?? "adaptive";
  if (!["21:9", "16:9", "4:3", "1:1", "3:4", "9:16", "adaptive"].includes(params.ratio)) throw new Error("unsupported ratio");
  for (const key of FLAGS) {
    if (params[key] !== undefined && typeof params[key] !== "boolean") throw new Error(key + " must be boolean");
  }
  if (params.seed !== undefined && (!Number.isInteger(params.seed) || params.seed < -1 || params.seed > 4294967295)) throw new Error("invalid seed");
  if (params.omni_reference_task_type !== undefined && params.omni_reference_task_type !== "auto") throw new Error("omni_reference_task_type must be auto");
  if (params.safety_identifier !== undefined && (typeof params.safety_identifier !== "string" || !/^[!-~]{1,64}$/.test(params.safety_identifier)))
    throw new Error("invalid safety_identifier");

  params.content = videoContent(req, ctx.body.files || []);
  const video = params.content.some((part) => part.type === "video_url");
  const image = params.content.some((part) => part.type === "image_url");
  const action = video ? "video_to_video" : image ? "image_to_video" : "text_to_video";
  return { kind: "submit", model: ctx.model, action, requestBody: { model: MODEL, ...params } };
}

export const protocols = {
  openai_video: {
    decodeRequest,
    render(ctx, task) {
      const data = task.data || {};
      // The host fills in public identity, progress and lifecycle timestamps.
      const output = { size: "1080p" };
      if (task.status === "SUCCESS" && validSeconds(data.duration)) output.seconds = String(data.duration);
      if (task.status === "FAILURE") output.error = { code: data.error?.code || "generation_failed", message: task.fail_reason || "Generation failed" };
      return output;
    },
  },
};

export function buildSubmitRequest(ctx) {
  if ((ctx.upstreamModel || ctx.model) !== MODEL) throw new Error("unsupported Sand AI model");
  return {
    url: ctx.baseUrl + TASKS,
    method: "POST",
    headers: { Authorization: "Bearer " + ctx.apiKey, "Content-Type": "application/json" },
    body: ctx.requestBody,
  };
}

export function parseSubmitResponse(ctx, resp) {
  const id = resp.body?.id;
  if (typeof id !== "string" || !/^[1-9][0-9]*$/.test(id)) throw new Error("invalid Sand AI task id");
  return { taskId: id };
}

export function extractUsage(ctx) {
  if (ctx.usagePurpose === "billing_ratios") return null;
  // Reserve the maximum for automatic length. Use the same duration sent to Ark.
  const seconds = duration(ctx.requestBody.duration);
  return { seconds: seconds === -1 ? MAX_SECONDS : seconds };
}

export function extractUsageOnComplete(task, result, body) {
  const seconds = body?.duration;
  if (result.status === "SUCCESS" && validSeconds(seconds)) return { seconds };
  return null;
}

function query(ctx, id) {
  return { url: ctx.baseUrl + TASKS + "/" + encodeURIComponent(id), method: "GET", headers: { Authorization: "Bearer " + ctx.apiKey } };
}

export function buildQueryRequest(ctx) {
  return query(ctx, ctx.taskId);
}

function videoURL(body) {
  const url = body?.content?.video_url;
  return typeof url === "string" && url.startsWith("https://") ? url : "";
}

export function parseTaskResult(ctx, body) {
  switch (body?.status) {
    case "queued":
      return { status: "QUEUED", progress: "10%" };
    case "running":
      return { status: "IN_PROGRESS", progress: "50%" };
    case "succeeded": {
      const url = videoURL(body);
      if (!url) return { status: "UNKNOWN", reason: "missing Sand AI video URL" };
      return { status: "SUCCESS", progress: "100%", url };
    }
    case "failed":
    case "expired":
    case "cancelled":
      return { status: "FAILURE", progress: "100%", reason: body.error?.message || body.status };
    default:
      return { status: "UNKNOWN", reason: "unrecognized Sand AI status" };
  }
}

export function listArtifacts(task) {
  return task.status === "SUCCESS" && videoURL(task.data) ? [{ key: "video", type: "video", mimeType: "video/mp4" }] : [];
}

export function buildContentRequest(ctx) {
  if (ctx.artifactKey !== "video") throw new Error("artifact_not_found");
  let data = ctx.data;
  // Signed URLs last one hour. Refresh only on late downloads, leaving a minute for clock skew.
  if (!data.updated_at || Date.now() >= (data.updated_at + 3540) * 1000) {
    const response = utils.fetch(query(ctx, ctx.upstreamTaskId));
    if (response.status !== 200) throw new Error("Sand AI video URL refresh failed");
    data = response.body;
  }
  const url = videoURL(data);
  if (!url) throw new Error("artifact_not_found");
  return { url, method: ctx.clientRequest.method, credentialless: true };
}
