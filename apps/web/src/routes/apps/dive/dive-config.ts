// FDE2E Hive web —— Dive 配置表单往返/校验（纯函数，供弹窗与单测共用）
//
// 口径对齐后端 splitProfileConfig：
// - base_urls 文本「供应商=URL」，按首个 `=` 切分，能原样往返；
// - api_keys 返回掩码；编辑时保持掩码或留空＝不改，填 null＝删除，填新值＝覆盖；
// - 其余未知 config 字段在编辑时原样保留，避免保存时丢数据。
import type { DiveProfile, DiveProfileConfig } from "@/lib/api";

export const DIVE_SECRET_MASK = "••••••••";
export const DIVE_VENDOR_PATTERN = /^[a-z0-9][a-z0-9._-]{0,63}$/;
// Model/service specs use Freefall's `vendor:model` form (or bare values such
// as `local` / `whisper-local`): model ids may contain `/`, `:`, `@`, `+`, `~`.
export const DIVE_MODEL_SPEC_PATTERN = /^[A-Za-z0-9][A-Za-z0-9._:/@+~-]{0,199}$/;

export const PROFILE_SCALAR_FIELDS = [
  "provider",
  "decider",
  "live_provider",
  "stt",
  "grounder",
] as const;

export type DiveScalarField = (typeof PROFILE_SCALAR_FIELDS)[number];

export type DiveFormValues = {
  name: string;
  description: string;
  provider: string;
  decider: string;
  live_provider: string;
  stt: string;
  grounder: string;
  base_urls: string;
  api_keys: string;
  settings: string;
};

export type DiveFormField = keyof DiveFormValues;

export type KeyValueEntry = { key: string; value: string; line: number };

const VENDOR_ERROR =
  "供应商标识格式不合法：须以小写字母或数字开头，仅含小写字母、数字、. _ -，最长 64 字符";
const MODEL_SPEC_ERROR =
  "模型格式不合法：应形如 供应商:模型（例如 deepseek:deepseek-v4.1-flash）或 local / whisper-local，仅含字母数字及 . _ : / @ + ~ -，最长 200 字符";

/** 多行「key=value」解析：按首个 `=` 切分；忽略空行；校验供应商标识与重复行。 */
export function parseKeyValueLines(
  text: string,
  label: string,
): { entries: KeyValueEntry[]; errors: string[] } {
  const entries: KeyValueEntry[] = [];
  const errors: string[] = [];
  const seen = new Set<string>();
  const lines = text.split(/\r?\n/);
  lines.forEach((rawLine, index) => {
    const line = rawLine.trim();
    if (!line) return;
    const lineNo = index + 1;
    const eq = line.indexOf("=");
    if (eq <= 0) {
      errors.push(`${label} 第 ${lineNo} 行格式应为「供应商=值」`);
      return;
    }
    const key = line.slice(0, eq).trim();
    const value = line.slice(eq + 1).trim();
    if (!key) {
      errors.push(`${label} 第 ${lineNo} 行缺少供应商标识`);
      return;
    }
    if (!DIVE_VENDOR_PATTERN.test(key)) {
      errors.push(`${label} 第 ${lineNo} 行：${VENDOR_ERROR}`);
      return;
    }
    if (seen.has(key)) {
      errors.push(`${label} 第 ${lineNo} 行：供应商「${key}」重复`);
      return;
    }
    seen.add(key);
    entries.push({ key, value, line: lineNo });
  });
  return { entries, errors };
}

export function formatBaseUrlsText(baseUrls: Record<string, string> | undefined): string {
  if (!baseUrls) return "";
  return Object.entries(baseUrls)
    .map(([vendor, url]) => `${vendor}=${url}`)
    .join("\n");
}

/** 已有 key 一律以掩码回填，不把服务端掩码之外的任何值带入表单展示。 */
export function formatApiKeysText(apiKeys: Record<string, string | null> | undefined): string {
  if (!apiKeys) return "";
  return Object.keys(apiKeys)
    .map((vendor) => `${vendor}=${DIVE_SECRET_MASK}`)
    .join("\n");
}

export function formatSettingsText(settings: unknown): string {
  if (settings === undefined || settings === null) return "";
  return JSON.stringify(settings, null, 2);
}

export function parseBaseUrlsText(text: string): {
  value: Record<string, string>;
  errors: string[];
} {
  const { entries, errors } = parseKeyValueLines(text, "base_urls");
  const value: Record<string, string> = {};
  for (const entry of entries) {
    if (!entry.value) {
      errors.push(`base_urls 第 ${entry.line} 行：缺少 URL`);
      continue;
    }
    let valid = false;
    try {
      const url = new URL(entry.value);
      valid = url.protocol === "http:" || url.protocol === "https:";
    } catch {
      valid = false;
    }
    if (!valid) {
      errors.push(`base_urls 第 ${entry.line} 行：URL 格式不合法（需 http:// 或 https://）`);
      continue;
    }
    value[entry.key] = entry.value;
  }
  return { value, errors };
}

/**
 * api_keys 文本解析。existing 是编辑前已配置的供应商名单（新建时为空）。
 * 空值/掩码＝保持；`null`＝删除；其他字符串＝新值覆盖。
 */
export function parseApiKeysText(
  text: string,
  existing: readonly string[],
): { value: Record<string, string | null>; errors: string[] } {
  const { entries, errors } = parseKeyValueLines(text, "api_keys");
  const existingSet = new Set(existing);
  const value: Record<string, string | null> = {};
  for (const entry of entries) {
    const vendor = entry.key;
    const raw = entry.value;
    if (raw === "") {
      if (existingSet.has(vendor)) {
        value[vendor] = DIVE_SECRET_MASK;
      } else {
        errors.push(`api_keys 第 ${entry.line} 行：请填写 API Key，或删除该行`);
      }
      continue;
    }
    if (raw === DIVE_SECRET_MASK || /^•+$/.test(raw)) {
      if (existingSet.has(vendor)) {
        value[vendor] = DIVE_SECRET_MASK;
      } else {
        errors.push(`api_keys 第 ${entry.line} 行：尚未配置，请填写真实 API Key（不能只填掩码）`);
      }
      continue;
    }
    if (raw.toLowerCase() === "null") {
      if (existingSet.has(vendor)) {
        value[vendor] = null;
      } else {
        errors.push(`api_keys 第 ${entry.line} 行：该供应商尚未配置，无需删除`);
      }
      continue;
    }
    value[vendor] = raw;
  }
  return { value, errors };
}

export function emptyDiveFormValues(): DiveFormValues {
  return {
    name: "",
    description: "",
    provider: "",
    decider: "",
    live_provider: "",
    stt: "",
    grounder: "",
    base_urls: "",
    api_keys: "",
    settings: "",
  };
}

export function diveFormValuesFromProfile(profile: DiveProfile | null): DiveFormValues {
  if (!profile) return emptyDiveFormValues();
  const config = profile.config ?? {};
  return {
    name: profile.name ?? "",
    description: profile.description ?? "",
    provider: typeof config.provider === "string" ? config.provider : "",
    decider: typeof config.decider === "string" ? config.decider : "",
    live_provider: typeof config.live_provider === "string" ? config.live_provider : "",
    stt: typeof config.stt === "string" ? config.stt : "",
    grounder: typeof config.grounder === "string" ? config.grounder : "",
    base_urls: formatBaseUrlsText(config.base_urls),
    api_keys: formatApiKeysText(config.api_keys),
    settings: formatSettingsText(config.settings),
  };
}

export type BuildProfileResult =
  | { ok: true; name: string; description: string; config: DiveProfileConfig }
  | { ok: false; errors: Partial<Record<DiveFormField, string>> };

/** 表单值 → 创建/更新载荷；错误按字段返回可读中文。 */
export function buildDiveProfilePayload(
  values: DiveFormValues,
  editing: DiveProfile | null,
): BuildProfileResult {
  const errors: Partial<Record<DiveFormField, string>> = {};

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

  /* 编辑时以原 config 为底，保留前端未知字段；已知字段按表单结果覆盖/删除。 */
  const config: DiveProfileConfig = editing ? { ...(editing.config ?? {}) } : {};

  for (const field of PROFILE_SCALAR_FIELDS) {
    const raw = values[field].trim();
    if (!raw) {
      delete config[field];
      continue;
    }
    if (!DIVE_MODEL_SPEC_PATTERN.test(raw)) {
      errors[field] = `${field} ${MODEL_SPEC_ERROR}`;
      continue;
    }
    config[field] = raw;
  }

  const baseUrls = parseBaseUrlsText(values.base_urls);
  if (baseUrls.errors.length > 0) {
    errors.base_urls = baseUrls.errors.join("；");
  } else if (Object.keys(baseUrls.value).length > 0) {
    config.base_urls = baseUrls.value;
  } else {
    delete config.base_urls;
  }

  const existingVendors = Object.keys(editing?.config?.api_keys ?? {});
  const apiKeys = parseApiKeysText(values.api_keys, existingVendors);
  if (apiKeys.errors.length > 0) {
    errors.api_keys = apiKeys.errors.join("；");
  }
  if (Object.keys(apiKeys.value).length > 0) {
    config.api_keys = apiKeys.value;
  } else {
    /* 省略 api_keys＝不修改服务端已有 key（清空/删行不会误删）。 */
    delete config.api_keys;
  }

  const settingsText = values.settings.trim();
  if (settingsText) {
    try {
      const parsed: unknown = JSON.parse(settingsText);
      if (parsed === null || typeof parsed !== "object" || Array.isArray(parsed)) {
        errors.settings = 'settings 必须是 JSON 对象（例如 {"temperature": 0.2}）';
      } else {
        config.settings = parsed as Record<string, unknown>;
      }
    } catch (error) {
      const reason = error instanceof Error ? error.message : "解析失败";
      errors.settings = `settings 不是合法 JSON：${reason}`;
    }
  } else {
    delete config.settings;
  }

  if (Object.keys(errors).length > 0) {
    return { ok: false, errors };
  }
  return { ok: true, name, description, config };
}
