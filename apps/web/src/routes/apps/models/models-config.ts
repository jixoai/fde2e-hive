// FDE2E Hive web —— 模型管理 /apps/models 表单往返/校验（纯函数，供弹窗与单测共用）
//
// 口径对齐后端 modeldoc（Keel v2 归一模型文档）：
// - config = { schemaVersion: 2, providers[], models[], routes?, credentials? }；
// - V1 快速表单：每个 provider 填 id、名称、baseUrl（按 wire 角色自动生成）、
//   credentials 掩码输入（保持掩码/留空＝不改，填新值＝覆盖），模型以「每行一个」录入；
// - 文本模型带视觉勾选：勾选后 capabilities.input 含 image，并自动填入 text/vision 路由；
// - 可选图片/视频/TTS/ASR 模型（V1 可用带视觉文本模型经 skills 模拟，路由可留空）；
// - 编辑时保留原 config 未知字段与额外模型能力字段，避免保存丢数据。
import type { ModelsProfile, ModelsProfileConfig } from "@/lib/api";

export const MODELS_SECRET_MASK = "••••••••";
export const MODELS_PROVIDER_ID_PATTERN = /^[A-Za-z0-9][A-Za-z0-9._-]{0,63}$/;
export const MODELS_MODEL_ID_PATTERN = /^[A-Za-z0-9][A-Za-z0-9._/@+~:-]{0,199}$/;
export const MODELS_CREDENTIAL_NAME_PATTERN = /^[A-Za-z_][A-Za-z0-9_]{0,63}$/;

export type ProviderWireRole = "text" | "image" | "video" | "tts" | "asr";

export const WIRE_FOR_ROLE: Record<ProviderWireRole, { type: string; job?: string }> = {
  text: { type: "openai-chat-completions" },
  image: { type: "openai-images" },
  video: { type: "openai-videos", job: "async" },
  tts: { type: "openai-audio-speech" },
  asr: { type: "openai-audio-transcriptions" },
};

/** 每种模型类型允许的 wire 协议（对齐 Keel modeldoc 校验）。 */
export const ALLOWED_WIRE_TYPES: Record<ProviderWireRole, string[]> = {
  text: ["openai-chat-completions", "openai-responses", "anthropic-messages", "demo"],
  image: ["openai-images", "demo"],
  video: ["openai-videos", "demo"],
  tts: ["openai-audio-speech", "demo"],
  asr: ["openai-audio-transcriptions", "demo"],
};

export const ROUTE_ROLES = [
  { key: "text", label: "文本" },
  { key: "vision", label: "视觉" },
  { key: "image", label: "图片" },
  { key: "video", label: "视频" },
  { key: "tts", label: "语音合成" },
  { key: "asr", label: "语音识别" },
] as const;

export type RouteRole = (typeof ROUTE_ROLES)[number]["key"];

export type ModelFormField =
  | "name"
  | "vision"
  | "description"
  | "providerId"
  | "providerName"
  | "baseUrl"
  | "credentialName"
  | "credentialValue"
  | "textModels"
  | "imageModels"
  | "videoModels"
  | "ttsModels"
  | "asrModels"
  | "route_text"
  | "route_vision"
  | "route_image"
  | "route_video"
  | "route_tts"
  | "route_asr";

export type ModelsFormValues = {
  name: string;
  description: string;
  providerId: string;
  providerName: string;
  baseUrl: string;
  credentialName: string;
  credentialValue: string;
  vision: boolean;
  textModels: string;
  imageModels: string;
  videoModels: string;
  ttsModels: string;
  asrModels: string;
  route_text: string;
  route_vision: string;
  route_image: string;
  route_video: string;
  route_tts: string;
  route_asr: string;
};

export function emptyModelsFormValues(): ModelsFormValues {
  return {
    name: "",
    description: "",
    providerId: "",
    providerName: "",
    baseUrl: "",
    credentialName: "API_KEY",
    credentialValue: "",
    vision: true,
    textModels: "",
    imageModels: "",
    videoModels: "",
    ttsModels: "",
    asrModels: "",
    route_text: "",
    route_vision: "",
    route_image: "",
    route_video: "",
    route_tts: "",
    route_asr: "",
  };
}

function str(value: unknown): string {
  return typeof value === "string" ? value : "";
}

function firstProvider(config: ModelsProfileConfig | undefined): Record<string, unknown> {
  const providers = config?.providers;
  if (!Array.isArray(providers) || providers.length === 0) return {};
  return (providers[0] ?? {}) as Record<string, unknown>;
}

function modelsByKind(
  config: ModelsProfileConfig | undefined,
  kind: string,
  providerId: string,
): string[] {
  const models = config?.models;
  if (!Array.isArray(models)) return [];
  const out: string[] = [];
  for (const raw of models) {
    const model = (raw ?? {}) as Record<string, unknown>;
    if (str(model.kind) !== kind || !str(model.id)) continue;
    if (providerId && str(model.providerId) !== providerId) continue;
    out.push(str(model.id));
  }
  return out;
}

function textModelsHaveImageInput(
  config: ModelsProfileConfig | undefined,
  providerId: string,
): boolean {
  const models = config?.models;
  if (!Array.isArray(models)) return false;
  for (const raw of models) {
    const model = (raw ?? {}) as Record<string, unknown>;
    if (str(model.kind) !== "text") continue;
    if (providerId && str(model.providerId) !== providerId) continue;
    const capabilities = (model.capabilities ?? {}) as Record<string, unknown>;
    const input = Array.isArray(capabilities.input) ? capabilities.input : [];
    if (input.includes("image")) return true;
  }
  return false;
}

function routeValue(config: ModelsProfileConfig | undefined, role: string): string {
  const routes = config?.routes;
  if (!routes || typeof routes !== "object") return "";
  return str((routes as Record<string, unknown>)[role]);
}

function secretRefName(provider: Record<string, unknown>): string {
  const access = (provider.access ?? {}) as Record<string, unknown>;
  const ref = str(access.ref);
  if (ref.startsWith("secret:")) return ref.slice("secret:".length);
  if (ref.startsWith("${") && ref.endsWith("}")) return ref.slice(2, -1);
  if (ref.startsWith("env:")) return ref.slice(4, "env:".length);
  return str(access.env) || "API_KEY";
}

export function modelsFormValuesFromProfile(profile: ModelsProfile | null): ModelsFormValues {
  if (!profile) return emptyModelsFormValues();
  const config = profile.config ?? {};
  const provider = firstProvider(config);
  const providerId = str(provider.id);
  const wire = (provider.wire ?? {}) as Record<string, unknown>;
  const textWire = (wire.text ?? {}) as Record<string, unknown>;
  const credentialName = secretRefName(provider);
  const credentials = (config.credentials ?? {}) as Record<string, unknown>;
  const hasSecret = typeof credentials[credentialName] === "string";
  const textModels = modelsByKind(config, "text", providerId);
  return {
    name: profile.name ?? "",
    description: profile.description ?? "",
    providerId,
    providerName: str(provider.name),
    baseUrl: str(textWire.baseUrl),
    credentialName,
    credentialValue: hasSecret ? MODELS_SECRET_MASK : "",
    vision: textModelsHaveImageInput(config, providerId),
    textModels: textModels.join("\n"),
    imageModels: modelsByKind(config, "image", providerId).join("\n"),
    videoModels: modelsByKind(config, "video", providerId).join("\n"),
    ttsModels: modelsByKind(config, "tts", providerId).join("\n"),
    asrModels: modelsByKind(config, "asr", providerId).join("\n"),
    route_text: routeValue(config, "text"),
    route_vision: routeValue(config, "vision"),
    route_image: routeValue(config, "image"),
    route_video: routeValue(config, "video"),
    route_tts: routeValue(config, "tts"),
    route_asr: routeValue(config, "asr"),
  };
}

function splitLines(text: string): string[] {
  return text
    .split(/\r?\n/)
    .map((line) => line.trim())
    .filter((line) => line.length > 0);
}

function validBaseUrl(raw: string): boolean {
  try {
    const parsed = new URL(raw);
    return parsed.protocol === "http:" || parsed.protocol === "https:";
  } catch {
    return false;
  }
}

export type BuildModelsResult =
  | { ok: true; name: string; description: string; config: ModelsProfileConfig }
  | { ok: false; errors: Partial<Record<ModelFormField, string>> };

/** 表单值 → 创建/更新载荷；错误按字段返回可读中文。 */
export function buildModelsProfilePayload(
  values: ModelsFormValues,
  editing: ModelsProfile | null,
): BuildModelsResult {
  const errors: Partial<Record<ModelFormField, string>> = {};

  const name = values.name.trim();
  if (!name) {
    errors.name = "请输入配置档名称";
  } else if ([...name].length > 64) {
    errors.name = "配置档名称最多 64 个字符";
  }
  const description = values.description.trim();
  if ([...description].length > 500) {
    errors.description = "描述最多 500 个字符";
  }

  const providerId = values.providerId.trim();
  const providerName = values.providerName.trim();
  const baseUrl = values.baseUrl.trim();
  const credentialName = values.credentialName.trim() || "API_KEY";
  const credentialValue = values.credentialValue.trim();
  const textModels = splitLines(values.textModels);
  const imageModels = splitLines(values.imageModels);
  const videoModels = splitLines(values.videoModels);
  const ttsModels = splitLines(values.ttsModels);
  const asrModels = splitLines(values.asrModels);

  if (!providerId) {
    errors.providerId = "请输入供应商 id（例如 a6api）";
  } else if (!MODELS_PROVIDER_ID_PATTERN.test(providerId)) {
    errors.providerId = "供应商标识格式不合法：仅含字母数字及 . _ -，最长 64";
  }
  if (!baseUrl) {
    errors.baseUrl = "请输入 Base URL";
  } else if (!validBaseUrl(baseUrl)) {
    errors.baseUrl = "Base URL 格式不合法（需 http:// 或 https://）";
  }
  if (!MODELS_CREDENTIAL_NAME_PATTERN.test(credentialName)) {
    errors.credentialName = "凭据名称仅允许字母数字下划线，以字母或下划线开头";
  }
  if (credentialValue && credentialValue !== MODELS_SECRET_MASK && /\s/.test(credentialValue)) {
    errors.credentialValue = "API Key 不能包含空白字符";
  }
  if (textModels.length === 0) {
    errors.textModels = "至少填写一个文本模型 ID（V1 需带视觉的文本模型）";
  }
  const allModelLists: Array<{ field: ModelFormField; label: string; list: string[] }> = [
    { field: "textModels", label: "文本模型", list: textModels },
    { field: "imageModels", label: "图片模型", list: imageModels },
    { field: "videoModels", label: "视频模型", list: videoModels },
    { field: "ttsModels", label: "语音合成模型", list: ttsModels },
    { field: "asrModels", label: "语音识别模型", list: asrModels },
  ];
  const seen = new Set<string>();
  for (const entry of allModelLists) {
    if (errors[entry.field]) continue;
    for (const id of entry.list) {
      if (!MODELS_MODEL_ID_PATTERN.test(id)) {
        errors[entry.field] = `${entry.label} ID 格式不合法：${id}`;
        break;
      }
      const key = `${entry.field}:${id}`;
      if (seen.has(key)) {
        errors[entry.field] = `${entry.label} ID 重复：${id}`;
        break;
      }
      seen.add(key);
    }
  }

  const routeInputs: Array<{ role: RouteRole; value: string }> = [
    { role: "text", value: values.route_text.trim() },
    { role: "vision", value: values.vision ? values.route_vision.trim() : "" },
    { role: "image", value: values.route_image.trim() },
    { role: "video", value: values.route_video.trim() },
    { role: "tts", value: values.route_tts.trim() },
    { role: "asr", value: values.route_asr.trim() },
  ];
  for (const { role, value } of routeInputs) {
    if (value && /\s/.test(value)) {
      errors[`route_${role}` as ModelFormField] = "路由值不能包含空白字符";
    }
  }

  if (Object.keys(errors).length > 0) {
    return { ok: false, errors };
  }

  const editingConfig = editing?.config ?? {};
  const editingProvider = firstProvider(editingConfig) as Record<string, unknown>;
  const editingProviderId = str(editingProvider.id);
  const editingWire = (editingProvider.wire ?? {}) as Record<string, Record<string, unknown>>;
  const editingModels = Array.isArray(editingConfig.models)
    ? (editingConfig.models as Array<Record<string, unknown>>)
    : [];
  const editingCredentials = (editingConfig.credentials ?? {}) as Record<string, string>;
  const otherProviders = Array.isArray(editingConfig.providers)
    ? (editingConfig.providers as unknown[]).slice(1)
    : [];

  // Determine which wires this provider needs based on declared model kinds.
  const kindHasModels: Record<string, boolean> = {
    text: textModels.length > 0,
    image: imageModels.length > 0,
    video: videoModels.length > 0,
    tts: ttsModels.length > 0,
    asr: asrModels.length > 0,
  };
  // Which wire roles the form owns. Editing keeps a role's wire only when its
  // kind has models OR a route/role the operator explicitly targets; roles the
  // form does not know (realtime / decision / embedding / rerank) are preserved.
  const formRoles: ProviderWireRole[] = ["text", "image", "video", "tts", "asr"];
  const wire: Record<string, unknown> = {};
  for (const role of formRoles) {
    const hasRoute = routeInputs.some((r) => r.role === role && r.value);
    if (!kindHasModels[role] && !hasRoute) continue;
    const existingKindWire = editingWire[role] ?? {};
    const existingType = typeof existingKindWire.type === "string" ? existingKindWire.type : "";
    const preservedType = ALLOWED_WIRE_TYPES[role].includes(existingType)
      ? existingType
      : WIRE_FOR_ROLE[role].type;
    const nextWire: Record<string, unknown> = {
      ...existingKindWire,
      type: preservedType,
      baseUrl,
    };
    if (role === "video") {
      nextWire.job = existingKindWire.job === "sync" ? "sync" : "async";
    }
    wire[role] = nextWire;
  }
  // Preserve wires the form does not manage at all (realtime, decision,
  // embedding, rerank). Form-owned wires without models or routes are dropped
  // so an emptied optional model field does not leave a dangling wire.
  for (const [role, existingWire] of Object.entries(editingWire)) {
    if (!formRoles.includes(role as ProviderWireRole)) wire[role] = existingWire;
  }
  if (wire.text === undefined) {
    wire.text = {
      ...(editingWire.text ?? {}),
      type: WIRE_FOR_ROLE.text.type,
      baseUrl,
    };
  }

  const access = {
    ...(editingProvider.access as Record<string, unknown> | undefined),
    type: "api-key",
    ref: `secret:${credentialName}`,
  } as Record<string, unknown>;
  delete access.env;

  const provider: Record<string, unknown> = {
    ...editingProvider,
    id: providerId,
    access,
    wire,
  };
  if (providerName) provider.name = providerName;
  else delete provider.name;

  // Preserve extra capability fields of existing models on edit. Only models
  // of the edited (first) provider are matched; other providers' models are
  // kept verbatim below.
  const existingCaps = new Map<string, Record<string, unknown>>();
  const existingExtras = new Map<string, Record<string, unknown>>();
  for (const model of editingModels) {
    if (str(model.providerId) !== editingProviderId) continue;
    const key = `${str(model.kind)}:${str(model.id)}`;
    if (model.capabilities && typeof model.capabilities === "object") {
      existingCaps.set(key, model.capabilities as Record<string, unknown>);
    }
    existingExtras.set(key, model);
  }
  const modelList: Array<Record<string, unknown>> = [];
  const addModel = (id: string, kind: string, caps: Record<string, unknown>) => {
    const key = `${kind}:${id}`;
    const prev = existingExtras.get(key) ?? {};
    const prevCaps = existingCaps.get(key) ?? {};
    modelList.push({
      ...prev,
      id,
      providerId,
      kind,
      capabilities: { ...prevCaps, ...caps },
    });
  };
  for (const id of textModels) {
    addModel(id, "text", { input: values.vision ? ["text", "image"] : ["text"] });
  }
  for (const id of imageModels) addModel(id, "image", { input: ["text"] });
  for (const id of videoModels) addModel(id, "video", { input: ["text"] });
  for (const id of ttsModels) addModel(id, "tts", {});
  for (const id of asrModels) addModel(id, "asr", {});

  // Preserve models the form does not manage: models on any other provider
  // (multi-provider documents) and models of unmanaged kinds (realtime,
  // decision, embedding, rerank) on the edited provider. They round-trip
  // untouched so editing a managed field never drops or rebinds them.
  const managedKinds = new Set(formRoles);
  for (const model of editingModels) {
    const onEditedProvider = str(model.providerId) === editingProviderId;
    const kind = str(model.kind);
    if (onEditedProvider && managedKinds.has(kind as ProviderWireRole)) continue;
    const preserved: Record<string, unknown> = { ...model };
    if (onEditedProvider) preserved.providerId = providerId;
    modelList.push(preserved);
  }

  const firstText = textModels[0] ?? "";
  const routeMap: Record<string, string> = {};
  for (const { role, value } of routeInputs) {
    if (value) routeMap[role] = value;
  }
  // Apply V1 defaults only for routes the user left empty and that can be
  // inferred from the declared models.
  if (!routeMap.text && firstText) routeMap.text = `${providerId}/${firstText}`;
  if (!routeMap.vision && values.vision && firstText) routeMap.vision = `${providerId}/${firstText}`;
  if (!routeMap.image && imageModels[0]) routeMap.image = `${providerId}/${imageModels[0]}`;
  if (!routeMap.video && videoModels[0]) routeMap.video = `${providerId}/${videoModels[0]}`;
  if (!routeMap.tts && ttsModels[0]) routeMap.tts = `${providerId}/${ttsModels[0]}`;
  if (!routeMap.asr && asrModels[0]) routeMap.asr = `${providerId}/${asrModels[0]}`;
  // Preserve any route roles the form does not edit (realtime/decision/embedding/rerank).
  // The vision route is owned by the vision checkbox: unchecked means the text
  // model is text-only and no vision route may survive.
  const editingRoutes = (editingConfig.routes ?? {}) as Record<string, string>;
  for (const [role, value] of Object.entries(editingRoutes)) {
    if (role === "vision") continue;
    if (!(role in routeMap)) routeMap[role] = value;
  }

  const config: ModelsProfileConfig = {
    ...editingConfig,
    schemaVersion: 2,
    providers: [
      provider as ModelsProfileConfig["providers"] extends Array<infer T> ? T : never,
      ...(otherProviders as ModelsProfileConfig["providers"] extends Array<infer T> ? T[] : never),
    ],
    models: modelList as ModelsProfileConfig["models"],
    routes: routeMap,
  };

  // Credentials: omitted keeps server-side secrets; mask keeps; new value
  // overwrites. Existing names are preserved (masked) so renaming a provider
  // does not silently drop unrelated stored secrets.
  if (credentialValue) {
    config.credentials = { ...editingCredentials, [credentialName]: credentialValue };
    if (editingCredentials[credentialName] !== undefined && !credentialValue.startsWith(MODELS_SECRET_MASK)) {
      config.credentials = { ...editingCredentials, [credentialName]: credentialValue };
    }
  } else if (Object.keys(editingCredentials).length > 0) {
    config.credentials = { ...editingCredentials };
  } else {
    delete config.credentials;
  }

  return { ok: true, name, description, config };
}

/** 配置档卡片摘要：路由/模型数量，供卡片渲染。 */
export function modelsProfileSummary(profile: ModelsProfile): {
  providerId: string;
  baseUrl: string;
  routes: Array<{ role: string; value: string }>;
  modelCount: number;
  credentialNames: string[];
} {
  const config = profile.config ?? {};
  const provider = firstProvider(config);
  const wire = (provider.wire ?? {}) as Record<string, Record<string, unknown>>;
  const textWire = (wire.text ?? {}) as Record<string, unknown>;
  const imageWire = (wire.image ?? {}) as Record<string, unknown>;
  const videoWire = (wire.video ?? {}) as Record<string, unknown>;
  const baseUrl = str(textWire.baseUrl) || str(imageWire.baseUrl) || str(videoWire.baseUrl);
  const routes = ROUTE_ROLES.map(({ key }) => ({
    role: key,
    value: routeValue(config, key),
  })).filter((entry) => entry.value);
  const models = Array.isArray(config.models) ? config.models : [];
  return {
    providerId: str(provider.id),
    baseUrl,
    routes,
    modelCount: models.length,
    credentialNames: Object.keys(config.credentials ?? {}),
  };
}
